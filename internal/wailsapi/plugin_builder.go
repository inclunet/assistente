package wailsapi

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"assistente/internal/commandsecurity"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/logging"
	"assistente/internal/plugins"
	"assistente/internal/userctx"
)

var errBuilderDestination = errors.New("PLUGIN_BUILDER_DESTINATION")

type BuilderPreview struct {
	Contents   map[string]string   `json:"contents"`
	Name       string              `json:"name"`
	Digest     string              `json:"digest"`
	Files      []string            `json:"files"`
	Components []plugins.Component `json:"components"`
}

func AttachPluginDialogs(api *Plugins, archive func(ports.OpenFileOptions) (string, error), dialog func(ports.SaveFileOptions) (string, error)) {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.chooseArchive = archive
	api.savePackage = dialog
}

// Registra somente a categoria. O erro original pode conter caminhos ou dados do pacote.
func logBuilderFailure(ctx context.Context, operation string, err error) {
	code, _, _ := strings.Cut(err.Error(), ":")
	switch code {
	case "PLUGIN_BUILDER_NAME", "PLUGIN_BUILDER_SELECTION", "PLUGIN_BUILDER_KEY", "PLUGIN_BUILDER_SIZE",
		"PLUGIN_BUILDER_JOB_UNAVAILABLE", "PLUGIN_BUILDER_SKILL_UNAVAILABLE", "PLUGIN_BUILDER_PROFILE_UNAVAILABLE",
		"PLUGIN_BUILDER_PROVIDER_UNAVAILABLE", "PLUGIN_BUILDER_MCP_UNAVAILABLE", "PLUGIN_BUILDER_DESTINATION":
	default:
		code = "package"
	}
	logging.Warnf(ctx, "plugins.builder", "operação=%s motivo=%s", operation, code)
}

func (api *Plugins) PreviewBuilder(request plugins.BuilderRequest) (*BuilderPreview, error) {
	var preview *BuilderPreview
	err := api.withRepositorySession(func(ctx context.Context, i *plugins.Inventory, _ func() (string, error), admit commandsecurity.Admission) error {
		_, snap, err := i.BuildPackage(ctx, request)
		if err != nil {
			logBuilderFailure(ctx, "preview", err)
			return err
		}
		p := &BuilderPreview{Contents: make(map[string]string, len(snap.Files)), Name: snap.Manifest.Name, Digest: snap.Digest, Components: plugins.DiscoverComponents(snap)}
		for file, contents := range snap.Files {
			if utf8.Valid(contents) && bytes.IndexFunc(contents, func(r rune) bool {
				return unicode.IsControl(r) && r != '\t' && r != '\r' && r != '\n'
			}) < 0 {
				p.Contents[file] = string(contents)
			}
			p.Files = append(p.Files, file)
		}
		sort.Strings(p.Files)
		if err := admit.Check(); err != nil {
			return err
		}
		preview = p
		return nil
	})
	return preview, err
}

func (api *Plugins) SaveBuilder(request plugins.BuilderRequest, expectedDigest string) (bool, error) {
	saved := false
	err := api.withRepositorySession(func(ctx context.Context, i *plugins.Inventory, _ func() (string, error), admit commandsecurity.Admission) error {
		data, snap, err := i.BuildPackage(ctx, request)
		if err != nil {
			logBuilderFailure(ctx, "export", err)
			return err
		}
		if expectedDigest == "" || snap.Digest != expectedDigest {
			return errors.Join(plugins.ErrPackageChanged, errors.New("PLUGIN_BUILDER_CHANGED"))
		}
		api.mu.Lock()
		saveDialog := api.savePackage
		api.mu.Unlock()
		if saveDialog == nil {
			return errors.New("save dialog unavailable")
		}
		if err := admit.Check(); err != nil {
			return err
		}
		file, err := saveDialog(ports.SaveFileOptions{DefaultFilename: snap.Manifest.Name + ".zip", Filters: []ports.FileFilter{{DisplayName: "ZIP", Pattern: "*.zip"}}})
		if err != nil {
			return errBuilderDestination
		}
		if file == "" {
			return nil
		}
		if err := admit.Check(); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(file), ".assistente-plugin-*.tmp")
		if err != nil {
			return errBuilderDestination
		}
		defer func() { _ = os.Remove(tmp.Name()) }()
		_, err = tmp.Write(data)
		if err == nil {
			err = tmp.Sync()
		}
		closeErr := tmp.Close()
		if err != nil || closeErr != nil {
			return errBuilderDestination
		}
		err = admit(nil, func() error {
			if err := os.Rename(tmp.Name(), file); err != nil {
				return errBuilderDestination
			}
			return nil
		})
		saved = err == nil
		return err
	})
	return saved, err
}

func (api *Plugins) BuilderSkillNames() (*plugins.BuilderResourceCatalog, error) {
	return api.builderCatalog((*plugins.Inventory).BuilderSkillNames)
}

func (api *Plugins) BuilderProfileNames() (*plugins.BuilderResourceCatalog, error) {
	return api.builderCatalog((*plugins.Inventory).BuilderProfileNames)
}

func (api *Plugins) builderCatalog(list func(*plugins.Inventory) plugins.BuilderResourceCatalog) (*plugins.BuilderResourceCatalog, error) {
	var catalog plugins.BuilderResourceCatalog
	err := api.withRepositorySession(func(ctx context.Context, i *plugins.Inventory, _ func() (string, error), admit commandsecurity.Admission) error {
		catalog = list(i)
		return admit.Check()
	})
	if err != nil {
		return nil, err
	}
	return &catalog, nil
}
func (api *Plugins) BuilderJobs() ([]plugins.BuilderOption, error) {
	return api.builderOptions((*plugins.Inventory).BuilderJobs)
}
func (api *Plugins) BuilderProviders() ([]plugins.BuilderOption, error) {
	return api.builderOptions((*plugins.Inventory).BuilderProviders)
}
func (api *Plugins) BuilderMCPServers() ([]plugins.BuilderOption, error) {
	return api.builderOptions((*plugins.Inventory).BuilderMCPServers)
}
func (api *Plugins) builderOptions(list func(*plugins.Inventory, context.Context) ([]plugins.BuilderOption, error)) ([]plugins.BuilderOption, error) {
	var options []plugins.BuilderOption
	err := api.withRepositorySession(func(ctx context.Context, i *plugins.Inventory, _ func() (string, error), admit commandsecurity.Admission) error {
		var err error
		options, err = list(i, ctx)
		if err != nil {
			return err
		}
		return admit.Check()
	})
	if err != nil {
		return nil, err
	}
	return options, nil
}

func (api *Plugins) BuilderProjects(expectedSession string) ([]plugins.BuilderProject, error) {
	var projects []plugins.BuilderProject
	err := api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		if session, ok := userctx.SessionIDFromContext(ctx); !ok || session != expectedSession {
			return database.ErrUserScopeRequired
		}
		var err error
		projects, err = i.Projects(ctx)
		if err != nil {
			return err
		}
		return admit.Check()
	})
	if err != nil {
		return nil, err
	}
	return projects, nil
}

func (api *Plugins) SaveBuilderProject(expectedSession string, project plugins.BuilderProject) (plugins.BuilderProject, error) {
	var saved plugins.BuilderProject
	err := api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		if session, ok := userctx.SessionIDFromContext(ctx); !ok || session != expectedSession {
			return database.ErrUserScopeRequired
		}
		var err error
		saved, err = i.SaveProject(ctx, project, admit)
		return err
	})
	return saved, err
}
