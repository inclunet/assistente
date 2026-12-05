package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"time"

	"assistente/internal/commandsecurity"
	"assistente/internal/contextrules"
	"assistente/internal/database"
	"assistente/internal/jobs"
	"assistente/internal/pluginpackage"
	"assistente/internal/portability"
	"assistente/internal/profiles"
	"assistente/internal/providers"
	"assistente/internal/skills"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const nativeVersion = 1

const nativeExtension = "br.com.inclunet.assistente"

type nativeResources struct {
	SourceComponents []string                               `json:"sourceComponents,omitempty"`
	ContextRules     []string                               `json:"contextRules,omitempty"`
	MCPOAuth         map[string]portability.MCPServerExport `json:"mcpOAuth,omitempty"`
	Providers        []string                               `json:"providers,omitempty"`
	Version          int                                    `json:"version"`
	Jobs             []string                               `json:"jobs,omitempty"`
	Profiles         []string                               `json:"profiles,omitempty"`
	TaskLists        []string                               `json:"tasklists,omitempty"`
}

func readNativeResources(raw json.RawMessage) (nativeResources, bool) {
	var def nativeResources
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&def)
	return def, err == nil && def.Version == nativeVersion && len(def.SourceComponents)+len(def.ContextRules)+len(def.Providers)+len(def.TaskLists)+len(def.Profiles)+len(def.Jobs)+len(def.MCPOAuth) <= 2048
}

func nativeComponents(snap *pluginpackage.LocalSnapshot) []Component {
	raw, ok := snap.Manifest.Extensions[nativeExtension]
	if !ok {
		return nil
	}
	def, valid := readNativeResources(raw)
	if !valid {
		return []Component{{Kind: "invalidNative", Key: nativeExtension, Name: nativeExtension, Reason: "manifestConfiguration"}}
	}
	var result []Component
	seen := map[string]bool{}
	for _, key := range def.ContextRules {
		entry := "rules/" + key + ".mdc"
		if !validBuilderSkill(key) || seen[entry] {
			return []Component{{Kind: "invalidNative", Key: nativeExtension, Name: nativeExtension, Reason: "manifestConfiguration"}}
		}
		seen[entry] = true
		c := Component{Kind: "contextRule", Key: entry, Entry: entry, Name: key}
		if r, err := contextrules.ParseCursor(entry, snap.Files[entry]); err != nil {
			c.Reason = "manifestConfiguration"
		} else if r.DisplayName != "" {
			c.Name = r.DisplayName
		}
		result = append(result, c)
	}
	for _, name := range def.TaskLists {
		if !portableSkillName.MatchString(name) || len(name) > 64 || seen[name] {
			return []Component{{Kind: "invalidNative", Key: nativeExtension, Name: nativeExtension, Reason: "manifestConfiguration"}}
		}
		seen[name] = true
		entry := path.Join(nativeExtension, "tasklists", name+".json")
		c := Component{Key: "tasklists/" + name, Kind: "tasklistTemplate", Name: name, Entry: entry}
		raw, found := snap.Files[entry]
		definition, err := portability.ReadTaskListTemplate(raw)
		if !found {
			c.Reason = "missingTemplate"
		} else if err != nil {
			c.Reason = "invalidTemplate"
		} else {
			c.Name = definition.Title
		}
		result = append(result, c)
	}
	for _, name := range def.Profiles {
		if !portableSkillName.MatchString(name) || len(name) > 64 || seen["profiles/"+name] {
			return []Component{{Kind: "invalidNative", Key: nativeExtension, Name: nativeExtension, Reason: "manifestConfiguration"}}
		}
		key := "profiles/" + name
		seen[key] = true
		entry := path.Join(nativeExtension, key+".json")
		c := Component{Key: key, Kind: "profile", Name: name, Entry: entry}
		definition, err := readPackageProfile(snap.Files[entry])
		if err != nil {
			c.Reason = "invalidProfile"
		} else {
			c.Name = definition.Name
			c.ProfileDefinition = string(snap.Files[entry])
		}
		result = append(result, c)
	}
	for _, name := range def.Providers {
		key := "providers/" + name
		if !portableSkillName.MatchString(name) || len(name) > 63 || seen[key] {
			return []Component{{Kind: "invalidNative", Key: nativeExtension, Name: nativeExtension, Reason: "manifestConfiguration"}}
		}
		seen[key] = true
		entry := path.Join(nativeExtension, "providers", "provider-"+name+".json")
		c := Component{Kind: "provider", Key: key, Name: name, Entry: entry, Slug: name}
		p, err := providers.ReadPackageDefinition(snap.Files[entry], name)
		if err != nil {
			c.Reason = "invalidProvider"
		} else {
			c.Name = p.Name
			c.Endpoint = p.BaseURL
			c.Transport = string(p.GetAPIFormat())
			if p.IsACP() {
				c.Endpoint = p.ACPCommand
				c.ProcessArgs = p.ACPArgs
			}
		}
		result = append(result, c)
	}
	for _, name := range def.Jobs {
		key := "jobs/" + name
		if !portableSkillName.MatchString(name) || len(name) > 64 || seen[key] {
			return []Component{{Kind: "invalidNative", Key: nativeExtension, Name: nativeExtension, Reason: "manifestConfiguration"}}
		}
		seen[key] = true
		entry := path.Join(nativeExtension, key+".yaml")
		c := Component{Kind: "job", Key: key, Name: name, Entry: entry}
		def, err := jobs.ParsePackageDefinition(snap.Files[entry])
		if err != nil {
			c.Reason = "invalidJob"
		} else {
			if strings.TrimSpace(def.Name) != "" {
				c.Name = def.Name
			} else {
				c.Name = def.ID
			}
			c.Tool = def.Tool
			c.JobMaxRunsPerHour = def.MaxRunsPerHour
			c.JobTriggers = def.Triggers
		}
		result = append(result, c)
	}
	return result
}

func (i *Inventory) WithListCreated(emit func(context.Context, *database.TaskList, commandsecurity.Admission)) *Inventory {
	copy := *i
	copy.listCreated = emit
	return &copy
}

func (i *Inventory) CreateListFromTemplate(ctx context.Context, id, digest, key, request string, admit commandsecurity.Admission) (string, error) {
	return i.CreateListFromReviewedTemplate(ctx, id, digest, key, request, "", admit)
}

func (i *Inventory) CreateListFromReviewedTemplate(ctx context.Context, id, digest, key, request, token string, admit commandsecurity.Admission) (string, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return "", err
	}
	requestID, err := uuid.Parse(request)
	if err != nil || admit == nil {
		return "", ErrComponentUnavailable
	}
	snap, err := i.installedSnapshot(ctx, id, digest)
	if err != nil {
		return "", err
	}
	var definition *portability.TaskListExport
	for _, c := range DiscoverComponents(snap) {
		if c.Key == key && c.Kind == "tasklistTemplate" && c.Reason == "" {
			definition, err = portability.ReadTaskListTemplate(snap.Files[c.Entry])
			if err != nil {
				return "", err
			}
			break
		}
	}
	if definition == nil {
		return "", ErrComponentUnavailable
	}
	revision, err := definition.TemplateRevision()
	if err != nil {
		return "", err
	}
	model := templateSlug(definition, key)
	var listID string
	publish, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var created *database.TaskList
	err = database.WithSQLiteAdmittedCommit(publish, i.db, "plugins.tasklist.create", func(tx *gorm.DB) error {
		created = nil
		var installed database.PluginInstallation
		if err := tx.Where("id=? AND user_id=? AND digest=? AND disabled=?", id, owner, digest, false).Take(&installed).Error; err != nil {
			return err
		}
		receipt := database.PluginListReceipt{InstallationID: id, Digest: digest, ComponentKey: key, RequestID: requestID.String()}
		err := tx.Where(&receipt).Take(&receipt).Error
		if err == nil {
			listID = receipt.ListID
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		groups, err := templateBindings(tx, owner, []string{model})
		if err != nil {
			return err
		}
		reason, expected, _ := templateReview(groups[model], id, digest, key, revision)
		if reason == "templateConflict" || token != expected {
			return errors.Join(ErrInstallationChanged, errors.New("PLUGIN_TEMPLATE_REVIEW_CHANGED"))
		}
		binding := database.PluginTemplateBinding{Generation: uuid.NewString(), InstallationID: id, ComponentKey: key, Digest: digest, ModelSlug: model, ModelRevision: revision}
		if err := tx.Where("installation_id=? AND component_key=?", id, key).FirstOrCreate(&binding).Error; err != nil {
			return err
		}
		if err := database.CheckTaskListCapacity(ctx, tx); err != nil {
			return err
		}
		fresh, err := uuid.NewV7()
		if err != nil {
			return err
		}
		listID = fresh.String()
		receipt.ListID = listID
		if err := tx.Create(&receipt).Error; err != nil {
			return err
		}
		if err := definition.InstantiateTemplate(ctx, tx, listID); err != nil {
			return err
		}
		var list database.TaskList
		if err := tx.Preload("Workflow").Where("id=? AND user_id=?", listID, owner).Take(&list).Error; err != nil {
			return err
		}
		list.TaskCount = int64(len(definition.Tasks))
		created = &list
		return nil
	}, admit)
	if err != nil {
		return "", err
	}
	if created != nil && i.listCreated != nil {
		i.listCreated(ctx, created, admit)
	}
	return listID, nil
}

func readPackageProfile(raw []byte) (*profiles.Profile, error) {
	p, err := profiles.ReadPortableDefinition(raw)
	if err != nil {
		return nil, err
	}
	for _, slug := range p.Chat.EnabledSkills {
		if strings.HasPrefix(slug, skills.PluginPrefix) {
			return nil, errors.New("PLUGIN_PROFILE_INSTALLATION_SKILL")
		}
	}
	return p, nil
}
