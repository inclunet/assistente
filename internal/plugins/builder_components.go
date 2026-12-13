package plugins

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"slices"
	"sort"
	"strings"

	"assistente/internal/pluginpackage"
)

const sourcePrefix = nativeExtension + "/sources/"

func portableSourceKind(c Component) bool { return c.Kind == "hook" || c.Kind == "agent" }

// A pasta conserva a raiz que o interpretador original apresenta ao componente.
func sourceSnapshot(snap *pluginpackage.LocalSnapshot, digest string) (*pluginpackage.LocalSnapshot, bool) {
	if len(digest) != 64 {
		return nil, false
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return nil, false
	}
	prefix := sourcePrefix + digest + "/"
	files := make(map[string][]byte)
	for file, raw := range snap.Files {
		if name, ok := strings.CutPrefix(file, prefix); ok {
			files[name] = raw
		}
	}
	if len(files) == 0 || pluginpackage.FilesDigest(files) != digest {
		return nil, false
	}
	_, manifest, warnings, err := pluginpackage.CapturedManifest(files)
	if err != nil {
		return nil, false
	}
	return &pluginpackage.LocalSnapshot{Files: files, Manifest: manifest, Warnings: warnings, Digest: digest}, true
}

func sourceComponents(snap *pluginpackage.LocalSnapshot) []Component {
	def, ok := readNativeResources(snap.Manifest.Extensions[nativeExtension])
	if !ok || len(def.SourceComponents) == 0 {
		return nil
	}
	grouped := make(map[string]map[string]bool)
	invalid := []Component{{Kind: "invalidNative", Key: nativeExtension, Name: nativeExtension, Reason: "manifestConfiguration"}}
	for _, ref := range def.SourceComponents {
		digest, key, ok := strings.Cut(ref, "/")
		if !ok || key == "" {
			return invalid
		}
		if grouped[digest] == nil {
			grouped[digest] = make(map[string]bool)
		}
		if grouped[digest][key] {
			return invalid
		}
		grouped[digest][key] = true
	}
	var result []Component
	for digest, keys := range grouped {
		source, ok := sourceSnapshot(snap, digest)
		if !ok {
			return invalid
		}
		copilot := source.Manifest.Format == pluginpackage.CopilotCLI
		if copilot {
			support := map[string][]byte{}
			copilot = copyCopilotSupport(source, support)
			for file, raw := range support {
				exported, ok := snap.Files[file]
				if !ok || !bytes.Equal(exported, raw) {
					copilot = false
					break
				}
			}
		}
		for _, c := range discoverComponents(source, false) {
			if !portableSourceKind(c) || !keys[c.Key] {
				continue
			}
			if copilot && c.Kind == "agent" && bytes.Equal(snap.Files["com.github.copilot/"+c.Entry], source.Files[c.Entry]) {
				c.BuilderClient = "Copilot CLI"
			}
			delete(keys, c.Key)
			prefix := sourcePrefix + digest + "/"
			c.Key = prefix + c.Key
			c.Entry = prefix + c.Entry
			if c.HookScript != "" {
				c.HookScript = prefix + c.HookScript
			}
			result = append(result, c)
		}
		if len(keys) != 0 {
			return invalid
		}
	}
	return result
}

// A seleção da revisão externa é conferida antes de devolver a raiz ao executor.
func selectedSource(snap *pluginpackage.LocalSnapshot, key string) (*pluginpackage.LocalSnapshot, string, error) {
	ref, embedded := strings.CutPrefix(key, sourcePrefix)
	if !embedded {
		return snap, key, nil
	}
	def, ok := readNativeResources(snap.Manifest.Extensions[nativeExtension])
	if !ok || !slices.Contains(def.SourceComponents, ref) {
		return nil, "", ErrComponentUnavailable
	}
	digest, entry, ok := strings.Cut(ref, "/")
	if !ok {
		return nil, "", ErrComponentUnavailable
	}
	src, ok := sourceSnapshot(snap, digest)
	if !ok {
		return nil, "", ErrComponentUnavailable
	}
	return src, entry, nil
}

func sourceEvent(key string) string {
	if ref, ok := strings.CutPrefix(key, sourcePrefix); ok {
		_, event, _ := strings.Cut(ref, "/")
		return event
	}
	return key
}

type BuilderSourceCatalog struct {
	Options []BuilderOption `json:"options"`
	Partial bool            `json:"partial"`
}

func (i *Inventory) BuilderSourceComponents(ctx context.Context, includeOrigin bool) (*BuilderSourceCatalog, error) {
	rows, err := i.List(ctx)
	if err != nil {
		return nil, err
	}
	catalog := &BuilderSourceCatalog{}
	for _, row := range rows {
		snap, err := i.installedSnapshot(ctx, row.ID, row.Digest)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			catalog.Partial = true
			continue
		}
		label := row.Name
		if includeOrigin {
			label += " · " + row.Origin
		}
		for _, c := range DiscoverComponents(snap) {
			if portableSourceKind(c) {
				catalog.Options = append(catalog.Options, BuilderOption{Slug: row.ID + "/" + row.Digest + "/" + c.Key, Name: c.Name, Type: c.Kind, Entry: c.Entry, Description: label + " · " + row.Digest + " · " + c.Entry, UnavailableReason: c.Reason})
			}
		}
	}
	return catalog, nil
}

func (i *Inventory) includeSourceComponents(ctx context.Context, refs []string, files map[string][]byte, extension *nativeResources, total *int) error {
	grouped := make(map[string][]string)
	for _, ref := range refs {
		id, rest, ok := strings.Cut(ref, "/")
		digest, key, valid := strings.Cut(rest, "/")
		if !ok || !valid || key == "" {
			return ErrComponentUnavailable
		}
		grouped[id+"/"+digest] = append(grouped[id+"/"+digest], key)
	}
	for revision, keys := range grouped {
		id, digest, _ := strings.Cut(revision, "/")
		snap, err := i.installedSnapshot(ctx, id, digest)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("PLUGIN_BUILDER_SOURCE_UNAVAILABLE:%s/%s", revision, keys[0])
		}
		if err != nil {
			return err
		}
		available := make(map[string]bool)
		for _, c := range DiscoverComponents(snap) {
			if portableSourceKind(c) && c.Reason == "" {
				available[c.Key] = true
			}
		}
		for _, key := range keys {
			if !available[key] {
				return fmt.Errorf("PLUGIN_BUILDER_SOURCE_UNAVAILABLE:%s/%s", revision, key)
			}
			src, entry, err := selectedSource(snap, key)
			if err != nil {
				return err
			}
			ref := src.Digest + "/" + entry
			if slices.Contains(extension.SourceComponents, ref) {
				continue
			}
			prefix := sourcePrefix + src.Digest + "/"
			for name, raw := range src.Files {
				if _, exists := files[prefix+name]; exists {
					continue
				}
				*total += len(raw)
				if *total > 31<<20 {
					return ErrComponentUnavailable
				}
				files[prefix+name] = raw
			}
			extension.SourceComponents = append(extension.SourceComponents, ref)
		}
	}
	sort.Strings(extension.SourceComponents)
	return nil
}
