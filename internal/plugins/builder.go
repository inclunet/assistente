package plugins

import (
	"archive/zip"
	"assistente/internal/profiles"
	"assistente/internal/skills"
	"assistente/internal/slug"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"reflect"
	"slices"
	"sort"
	"strings"

	"assistente/internal/contextrules"
	"assistente/internal/database"
	"assistente/internal/jobprofilegrant"
	"assistente/internal/jobs"
	"assistente/internal/pluginpackage"
	"assistente/internal/portability"
	"assistente/internal/providers"
	"assistente/internal/tools"
	"gorm.io/gorm"
)

type BuilderTaskList struct {
	ID           string `json:"id"`
	Key          string `json:"key"`
	IncludeTasks bool   `json:"includeTasks"`
}

type BuilderRequest struct {
	SourceComponents      []string          `json:"sourceComponents,omitempty"`
	ContextRules          map[string]string `json:"contextRules,omitempty"`
	MCPDistributionTokens map[string]string `json:"mcpDistributionTokens,omitempty"`
	MCPServers            []string          `json:"mcpServers,omitempty"`
	Description           string            `json:"description,omitempty"`
	Providers             []string          `json:"providers,omitempty"`
	Jobs                  []string          `json:"jobs,omitempty"`
	Profiles              []string          `json:"profiles,omitempty"`
	Skills                []string          `json:"skills,omitempty"`
	Name                  string            `json:"name"`
	Version               string            `json:"version"`
	TaskLists             []BuilderTaskList `json:"tasklists"`
}

// Windows reserves device names even when they are followed by an extension.
func reservedDevice(name string) bool {
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	return len(base) == 4 && (base[:3] == "COM" || base[:3] == "LPT") && base[3] >= '1' && base[3] <= '9'
}

func (i *Inventory) WithProfileDefinitions(discover func() (profiles.PortableDefinitions, error)) *Inventory {
	copy := *i
	copy.profileDefinitions = discover
	return &copy
}

func (i *Inventory) WithBuilderSkillFiles(read func([]string, int) (map[string][]byte, error)) *Inventory {
	copy := *i
	copy.builderSkillFiles = read
	return &copy
}

func (i *Inventory) WithSkillDefinitions(discover func() (skills.PortableDefinitions, error)) *Inventory {
	copy := *i
	copy.skillDefinitions = discover
	return &copy
}

type BuilderResourceCatalog struct {
	Names   []string `json:"names"`
	Partial bool     `json:"partial"`
}

func (i *Inventory) BuilderSkillNames() BuilderResourceCatalog {
	catalog := BuilderResourceCatalog{Names: []string{}}
	if i.skillDefinitions != nil {
		definitions, err := i.skillDefinitions()
		catalog.Partial = err != nil
		for key := range definitions {
			if validBuilderSkill(key) {
				catalog.Names = append(catalog.Names, key)
			}
		}
		sort.Strings(catalog.Names)
	}
	return catalog
}

func (i *Inventory) WithBuilderProjectDirectory(directory func() string) *Inventory {
	copy := *i
	copy.builderProjectDirectory = directory
	return &copy
}

func builderRuleFiles(selection map[string]string) map[string]string {
	names := make(map[string]int, len(selection))
	for _, name := range selection {
		names[slug.Slugify(name, "")]++
	}
	var tokens []string
	owners := make(map[string]string, len(selection))
	for id, name := range selection {
		token := slug.Slugify(name, "")
		if names[token] != 1 || !validBuilderSkill(token) {
			token = "rule:" + id
		}
		tokens = append(tokens, token)
		owners[token] = id
	}
	files := make(map[string]string, len(selection))
	for token, key := range builderResourceKeys(tokens, "rule") {
		files[owners[token]] = "rules/" + key + ".mdc"
	}
	return files
}

func (i *Inventory) authorRules(tx *gorm.DB, owner string) *gorm.DB {
	project := ""
	if i.builderProjectDirectory != nil {
		project = i.builderProjectDirectory()
	}
	return tx.Model(&database.ContextRule{}).Where("user_id=? AND (origin=? OR (origin=? AND source=? AND source<>?))", owner, contextrules.Personal, contextrules.Project, project, "")
}

func (i *Inventory) BuilderRules(ctx context.Context) ([]BuilderOption, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var rules []database.ContextRule
	if err := i.authorRules(i.db.WithContext(ctx), owner).Select("id", "name", "patterns", "origin").Order("name, origin, id").Find(&rules).Error; err != nil {
		return nil, err
	}
	options := make([]BuilderOption, 0, len(rules))
	for _, r := range rules {
		options = append(options, BuilderOption{Slug: r.ID, Name: r.Name, Description: strings.Join(r.Patterns, ", "), Type: r.Origin})
	}
	return options, nil
}

func validBuilderSkill(key string) bool {
	return portableSkillName.MatchString(key) && len(key) <= 64 && !reservedDevice(key)
}

// Keep existing portable slugs, even when one is also a generated key.
func builderResourceKeys(slugs []string, prefix string) map[string]string {
	keys := make(map[string]string, len(slugs))
	used := make(map[string]bool, len(slugs))
	for _, slug := range slugs {
		if validBuilderSkill(slug) {
			keys[slug] = slug
			used[slug] = true
		}
	}
	for _, slug := range slices.Sorted(slices.Values(slugs)) {
		if _, ok := keys[slug]; ok {
			continue
		}
		digest := sha256.Sum256([]byte(slug))
		base := fmt.Sprintf("%s-%x", prefix, digest[:16])
		key := base
		for suffix := 2; used[key]; suffix++ {
			key = fmt.Sprintf("%s-%d", base, suffix)
		}
		keys[slug] = key
		used[key] = true
	}
	return keys
}

// PreviewComponents associates package entries with the resources selected in the authoring account.
func (request BuilderRequest) PreviewComponents(snapshot *pluginpackage.LocalSnapshot) []Component {
	sourceSlugs := make(map[string]string)
	for slug, key := range builderResourceKeys(request.Jobs, "job") {
		sourceSlugs["jobs/"+key] = slug
	}
	for slug, key := range builderResourceKeys(request.MCPServers, "server") {
		sourceSlugs["mcp/"+key] = slug
	}
	for id, file := range builderRuleFiles(request.ContextRules) {
		sourceSlugs[file] = id
	}
	sourceRefs := map[string][]string{}
	for _, ref := range request.SourceComponents {
		_, key, _ := strings.Cut(ref, "/")
		digest, entry, _ := strings.Cut(key, "/")
		if !strings.HasPrefix(entry, sourcePrefix) {
			entry = sourcePrefix + digest + "/" + entry
		}
		sourceRefs[entry] = append(sourceRefs[entry], ref)
	}
	var claude, cursor struct {
		Agents []string `json:"agents"`
	}
	if raw := snapshot.Files[".claude-plugin/plugin.json"]; raw != nil {
		_ = json.Unmarshal(raw, &claude)
	}
	if raw := snapshot.Files[".cursor-plugin/plugin.json"]; raw != nil {
		_ = json.Unmarshal(raw, &cursor)
	}
	components := DiscoverComponents(snapshot)
	for index, component := range components {
		ref, embedded := strings.CutPrefix(component.Key, sourcePrefix)
		if embedded {
			digest, key, _ := strings.Cut(ref, "/")
			switch {
			case slices.Contains(claude.Agents, "./"+component.Entry):
				components[index].BuilderClient = "Claude Code"
			case slices.Contains(cursor.Agents, "./"+component.Entry):
				components[index].BuilderClient = "Cursor"
			case component.Kind == "agent" && strings.HasSuffix(component.Entry, ".agent.md") &&
				bytes.Equal(snapshot.Files["com.github.copilot/"+key], snapshot.Files[component.Entry]):
				components[index].BuilderClient = "Copilot CLI"
			case component.Kind == "hook":
				launcher := nativeExtension + "/launch/" + digest + path.Ext(component.HookScript)
				if key == codexPreToolKey && snapshot.Files["codex/"+launcher] != nil {
					components[index].BuilderClient = "Codex"
				} else if snapshot.Files[launcher] != nil {
					components[index].BuilderClient = "Cursor"
				}
			}
		}
		if refs := sourceRefs[component.Key]; len(refs) > 0 {
			components[index].Slug = refs[0]
			for _, ref := range refs[1:] {
				equivalent := components[index]
				equivalent.Slug = ref
				components = append(components, equivalent)
			}
		}
		if slug, ok := sourceSlugs[component.Key]; ok {
			components[index].Slug = slug
		}
	}
	return components
}

func (i *Inventory) BuildPackage(ctx context.Context, request BuilderRequest) ([]byte, *pluginpackage.LocalSnapshot, error) {
	return i.BuildPackageWithDistributions(ctx, request, nil)
}

func (i *Inventory) BuildPackageWithDistributions(ctx context.Context, request BuilderRequest, sources map[string]MCPDistribution) ([]byte, *pluginpackage.LocalSnapshot, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, nil, err
	}
	count := len(request.SourceComponents) + len(request.ContextRules) + len(request.MCPServers) + len(request.Providers) + len(request.TaskLists) + len(request.Skills) + len(request.Profiles) + len(request.Jobs)
	packageName := request.Name
	if !pluginpackage.ValidManifestName(packageName) {
		packageName = slug.Slugify(packageName, "")
	}
	if !pluginpackage.ValidManifestName(packageName) || reservedDevice(packageName) || reservedDevice(request.Name) {
		return nil, nil, errors.New("PLUGIN_BUILDER_NAME")
	}
	if count == 0 || count > 100 {
		return nil, nil, errors.New("PLUGIN_BUILDER_SELECTION")
	}
	files := map[string][]byte{}
	extension := nativeResources{Version: nativeVersion}
	total := 0
	if err := i.includeSourceComponents(ctx, request.SourceComponents, files, &extension, &total); err != nil {
		return nil, nil, err
	}
	var profileFiles profiles.PortableDefinitions
	if len(request.Profiles) > 0 && i.profileDefinitions != nil {
		profileFiles, _ = i.profileDefinitions()
	}
	for _, key := range request.Profiles {
		if !validBuilderSkill(key) {
			return nil, nil, errors.New("PLUGIN_BUILDER_KEY")
		}
		file := path.Join(nativeExtension, "profiles", key+".json")
		if _, exists := files[file]; exists {
			return nil, nil, errors.New("PLUGIN_BUILDER_KEY")
		}
		read := profileFiles[key]
		if read == nil {
			return nil, nil, fmt.Errorf("PLUGIN_BUILDER_PROFILE_UNAVAILABLE:%s", key)
		}
		raw, err := read()
		if err != nil {
			return nil, nil, fmt.Errorf("PLUGIN_BUILDER_PROFILE_UNAVAILABLE:%s", key)
		}
		total += len(raw)
		if total > 31<<20 {
			return nil, nil, errors.New("PLUGIN_BUILDER_SIZE")
		}
		files[file] = raw
		extension.Profiles = append(extension.Profiles, key)
	}
	sort.Strings(extension.Profiles)
	if len(request.Skills) > 0 {
		if i.builderSkillFiles == nil {
			return nil, nil, errors.New("PLUGIN_BUILDER_SKILL_UNAVAILABLE")
		}
		for _, key := range request.Skills {
			if !validBuilderSkill(key) {
				return nil, nil, errors.New("PLUGIN_BUILDER_SKILL_UNAVAILABLE")
			}
		}
		bundle, err := i.builderSkillFiles(request.Skills, 31<<20-total)
		if err != nil {
			return nil, nil, err
		}
		for name, data := range bundle {
			files[path.Join("skills", name)] = data
			total += len(data)
		}
	}
	if len(request.MCPServers) > 0 {
		raw, err := i.buildMCPFile(ctx, i.db.WithContext(ctx), request.MCPServers, sources, files, &total, &extension)
		if err != nil {
			return nil, nil, err
		}
		total += len(raw)
		if total > 31<<20 {
			return nil, nil, errors.New("PLUGIN_BUILDER_SIZE")
		}
		files["mcp.json"] = raw
	}
	err = i.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(request.ContextRules) > 0 {
			scope := i.authorRules(tx, owner).Session(&gorm.Session{})
			for id, file := range builderRuleFiles(request.ContextRules) {
				var rule database.ContextRule
				if err := scope.Where("id=?", id).Take(&rule).Error; err != nil {
					if !errors.Is(err, gorm.ErrRecordNotFound) {
						return err
					}
					return fmt.Errorf("PLUGIN_BUILDER_RULE_UNAVAILABLE:%s", id)
				}
				raw, err := contextrules.MarshalCursor(rule)
				if err != nil {
					return fmt.Errorf("PLUGIN_BUILDER_RULE_UNAVAILABLE:%s", id)
				}
				files[file] = raw
				extension.ContextRules = append(extension.ContextRules, strings.TrimSuffix(path.Base(file), ".mdc"))
				total += len(raw)
				if total > 31<<20 {
					return errors.New("PLUGIN_BUILDER_SIZE")
				}
			}
		}
		for _, key := range extension.Profiles {
			file := path.Join(nativeExtension, "profiles", key+".json")
			p, err := readPackageProfile(files[file])
			if err != nil {
				return fmt.Errorf("PLUGIN_BUILDER_PROFILE_UNAVAILABLE:%s", key)
			}
			repo := database.NewProviderRepository(tx)
			if err := p.MapProviderReferences(func(id string) (string, error) {
				row, err := repo.GetLLMProvider(ctx, id)
				if err != nil {
					return "", err
				}
				if row.Slug == "" {
					return "", ErrComponentUnavailable
				}
				return row.Slug, nil
			}); err != nil {
				return fmt.Errorf("PLUGIN_BUILDER_PROFILE_UNAVAILABLE:%s: %w", key, err)
			}
			raw, err := json.Marshal(p)
			if err != nil {
				return err
			}
			total += len(raw) - len(files[file])
			if total > 31<<20 {
				return errors.New("PLUGIN_BUILDER_SIZE")
			}
			files[file] = raw
		}
		for _, slug := range request.Providers {
			if !portableSkillName.MatchString(slug) || len(slug) > 63 {
				return errors.New("PLUGIN_BUILDER_KEY")
			}
			file := path.Join(nativeExtension, "providers", "provider-"+slug+".json")
			if _, dup := files[file]; dup {
				return errors.New("PLUGIN_BUILDER_KEY")
			}
			p, err := database.NewProviderRepository(tx).GetBySlug(ctx, slug)
			if err != nil {
				return err
			}
			raw, err := providers.MarshalPackageDefinition(p)
			if err != nil {
				return fmt.Errorf("PLUGIN_BUILDER_PROVIDER_UNAVAILABLE: %s", slug)
			}
			total += len(raw)
			if total > 31<<20 {
				return errors.New("PLUGIN_BUILDER_SIZE")
			}
			files[file] = raw
			extension.Providers = append(extension.Providers, slug)
		}
		sort.Strings(extension.Providers)
		incorporatedProfiles := map[string]string{}
		externalSkills := map[string]bool{}
		jobKeys := builderResourceKeys(request.Jobs, "job")
		for _, slug := range request.Jobs {
			key := jobKeys[slug]
			file := path.Join(nativeExtension, "jobs", key+".yaml")
			if _, exists := files[file]; exists {
				return errors.New("PLUGIN_BUILDER_KEY")
			}
			job, err := jobs.NewDBRepository(tx).GetJob(ctx, slug)
			if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && job.ID != slug) {
				return errors.New("PLUGIN_BUILDER_JOB_UNAVAILABLE: " + slug)
			}
			if err != nil {
				return err
			}
			if job.Tool == jobprofilegrant.ToolSubagent && job.ToolOrigin == tools.ToolOriginBuiltin {
				target, _ := job.Inputs["profile"].(string)
				target = strings.TrimSpace(target)
				if public, found := incorporatedProfiles[target]; found {
					job.Inputs["profile"] = public
				} else if profiles.IsPluginProfile(target) {
					sourceInventory := *i
					sourceInventory.db = tx
					_, activation, err := sourceInventory.resolvePluginProfile(ctx, target)
					if err != nil {
						return fmt.Errorf("PLUGIN_BUILDER_JOB_UNAVAILABLE: %s: %w", slug, err)
					}
					public := strings.TrimPrefix(activation.ComponentKey, "profiles/")
					source, err := sourceInventory.installedSnapshot(ctx, activation.InstallationID, activation.Digest)
					if err != nil {
						return err
					}
					if err := includeProfileJobDependencies(files, &extension, &total, activation, source, externalSkills); err != nil {
						return err
					}
					file := path.Join(nativeExtension, "profiles", public+".json")
					if selected, exists := files[file]; exists {
						packaged, err := readPackageProfile(selected)
						original, sourceErr := readPackageProfile(activation.Definition)
						if err != nil || sourceErr != nil || !reflect.DeepEqual(packaged, original) {
							return fmt.Errorf("PLUGIN_BUILDER_JOB_PROFILE_REQUIRED:%s", public)
						}
					} else {
						if _, err := readPackageProfile(activation.Definition); err != nil {
							return err
						}
						total += len(activation.Definition)
						if total > 31<<20 {
							return errors.New("PLUGIN_BUILDER_SIZE")
						}
						files[file] = activation.Definition
						extension.Profiles = append(extension.Profiles, public)
					}
					incorporatedProfiles[target] = public
					job.Inputs["profile"] = public
				}
			}
			raw, err := jobs.MarshalPackageDefinition(job)
			if err != nil {
				return errors.New("PLUGIN_BUILDER_JOB_UNAVAILABLE: " + slug)
			}
			total += len(raw)
			if total > 31<<20 {
				return errors.New("PLUGIN_BUILDER_SIZE")
			}
			files[file] = raw
			extension.Jobs = append(extension.Jobs, key)
		}
		sort.Strings(extension.Profiles)
		for slug := range externalSkills {
			if _, bundled := files["skills/"+slug+"/SKILL.md"]; bundled {
				return fmt.Errorf("PLUGIN_BUILDER_SKILL_UNAVAILABLE:%s", slug)
			}
		}
		sort.Strings(extension.Jobs)
		for _, item := range request.TaskLists {
			if !portableSkillName.MatchString(item.Key) || len(item.Key) > 64 || reservedDevice(item.Key) {
				return errors.New("PLUGIN_BUILDER_KEY")
			}
			file := path.Join(nativeExtension, "tasklists", item.Key+".json")
			if _, dup := files[file]; dup {
				return errors.New("PLUGIN_BUILDER_KEY")
			}
			template, err := portability.ExportTaskListTemplate(ctx, tx, item.ID, item.IncludeTasks)
			if err != nil {
				return err
			}
			raw, err := template.MarshalTemplate()
			if err != nil {
				return err
			}
			if _, err = portability.ReadTaskListTemplate(raw); err != nil {
				return err
			}
			total += len(raw)
			if total > 31<<20 {
				return errors.New("PLUGIN_BUILDER_SIZE")
			}
			files[file] = raw
			extension.TaskLists = append(extension.TaskLists, item.Key)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	sort.Strings(extension.ContextRules)
	sort.Strings(extension.TaskLists)
	manifest := map[string]any{"$schema": pluginpackage.ManifestSchema, "name": packageName}
	if len(extension.SourceComponents)+len(extension.ContextRules)+len(extension.Providers)+len(extension.TaskLists)+len(extension.Profiles)+len(extension.Jobs)+len(extension.MCPOAuth) > 0 {
		manifest["extensions"] = map[string]nativeResources{nativeExtension: extension}
	}
	if request.Description != "" {
		manifest["description"] = request.Description
	}
	if request.Version != "" {
		manifest["version"] = request.Version
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	files["plugin.json"] = raw
	if err := addSharedManifests(files, packageName, request, extension); err != nil {
		return nil, nil, err
	}
	if err := addOriginManifests(files, request, extension, packageName, len(request.ContextRules) == count); err != nil {
		return nil, nil, err
	}
	data, err := builderZIP(files, pluginpackage.MaxPackageBytes)
	if err != nil {
		return nil, nil, err
	}
	archive, err := pluginpackage.OpenArchive(data)
	if err != nil {
		return nil, nil, err
	}
	snapshot, err := archive.Package(packageName, ".")
	if err != nil {
		return nil, nil, err
	}
	// Every ZIP entry must be covered by the digest used to authorize saving.
	if len(snapshot.Files) != len(files) {
		return nil, nil, errors.New("PLUGIN_BUILDER_KEY")
	}
	for name, contents := range files {
		captured, ok := snapshot.Files[name]
		if !ok || !bytes.Equal(captured, contents) {
			return nil, nil, errors.New("PLUGIN_BUILDER_KEY")
		}
	}
	for _, c := range DiscoverComponents(snapshot) {
		// A document-bearing skill can be distributed unchanged even when this
		// runtime cannot activate it. Installation keeps its existing reason.
		if c.Kind == "skill" && (c.Reason == "supportingFiles" || c.Reason == "supportingFilesFrontmatter") {
			continue
		}
		if (c.Kind == "skill" && c.Reason != "") || c.Kind == "invalidSkill" {
			return nil, nil, fmt.Errorf("PLUGIN_BUILDER_SKILL_UNAVAILABLE:%s", strings.TrimPrefix(c.Key, "skills/"))
		}
		if c.Reason != "" || (c.Kind != "agent" && c.Kind != "hook" && c.Kind != "contextRule" && c.Kind != "tasklistTemplate" && c.Kind != "skill" && c.Kind != "profile" && c.Kind != "job" && c.Kind != "provider" && c.Kind != "mcp") {
			return nil, nil, ErrComponentUnavailable
		}
	}
	return data, snapshot, nil
}

// As dependências de um perfil reexportado continuam vinculadas à definição
// original. Um recurso homônimo escolhido no Builder precisa ser equivalente.
func includeProfileJobDependencies(files map[string][]byte, extension *nativeResources, total *int, activation database.PluginProfileActivation, source *pluginpackage.LocalSnapshot, externalSkills map[string]bool) error {
	profile, err := readPackageProfile(activation.Definition)
	if err != nil {
		return err
	}
	components := nativeComponents(source)
	providerDefinitions := map[string]Component{}
	for _, c := range components {
		if c.Kind == "provider" {
			providerDefinitions[c.Slug] = c
		}
	}
	add := func(file string, raw []byte) error {
		if *total+len(raw) > 31<<20 {
			return errors.New("PLUGIN_BUILDER_SIZE")
		}
		files[file] = raw
		*total += len(raw)
		return nil
	}
	if err := profile.MapProviderReferences(func(slug string) (string, error) {
		c, found := providerDefinitions[slug]
		if !found {
			return slug, nil
		}
		file := path.Join(nativeExtension, "providers", "provider-"+slug+".json")
		raw := source.Files[c.Entry]
		if selected, ok := files[file]; ok {
			want, err := providers.PackageDefinitionDigest(raw, slug)
			got, selectedErr := providers.PackageDefinitionDigest(selected, slug)
			if err != nil || selectedErr != nil || got != want {
				return "", fmt.Errorf("PLUGIN_BUILDER_PROVIDER_UNAVAILABLE:%s", slug)
			}
			return slug, nil
		}
		if err := add(file, raw); err != nil {
			return "", err
		}
		extension.Providers = append(extension.Providers, slug)
		return slug, nil
	}); err != nil {
		return err
	}
	var required map[string]string
	if len(activation.SkillRequirements) > 0 {
		if err := json.Unmarshal(activation.SkillRequirements, &required); err != nil {
			return err
		}
	}
	if !profile.Chat.DisableSkills {
		for _, slug := range profile.Chat.EnabledSkills {
			if _, bundled := required[slug]; !bundled {
				externalSkills[slug] = true
			}
		}
	}
	for slug, revision := range required {
		key := "skills/" + slug
		prefix := key + "/"
		selected := false
		for file := range files {
			if strings.HasPrefix(file, prefix) {
				selected = true
				break
			}
		}
		if selected {
			snap := pluginpackage.LocalSnapshot{Manifest: source.Manifest, Files: files}
			if skillRevisions(&snap, []string{key})[key] != revision {
				return fmt.Errorf("PLUGIN_BUILDER_SKILL_UNAVAILABLE:%s", slug)
			}
			continue
		}
		for file, raw := range source.Files {
			if strings.HasPrefix(file, prefix) {
				if err := add(file, raw); err != nil {
					return err
				}
			}
		}
	}
	sort.Strings(extension.Providers)
	return nil
}

func builderZIP(files map[string][]byte, limit int) ([]byte, error) {
	for {
		data, err := encodeBuilderZIP(files)
		if err != nil {
			return nil, err
		}
		if len(data) <= limit {
			return data, nil
		}
		if _, ok := files["gemini-extension.json"]; ok {
			delete(files, "gemini-extension.json")
			continue
		}
		if _, ok := files[".claude-plugin/plugin.json"]; !ok {
			return nil, errors.New("PLUGIN_BUILDER_SIZE")
		}
		// ZIP headers and filenames also count towards the local archive reader's byte limit.
		delete(files, ".claude-plugin/plugin.json")
		delete(files, ".mcp.json")
	}
}

func encodeBuilderZIP(files map[string][]byte) ([]byte, error) {
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		if strings.HasPrefix(strings.TrimPrefix(name, "codex/"), sourcePrefix) && path.Ext(name) == ".sh" && bytes.HasPrefix(files[name], []byte("#!")) {
			header.SetMode(0755)
		}
		entry, err := writer.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		if _, err := entry.Write(files[name]); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

// Vendor manifests refer to the same skill files and portable servers. The native extension remains part of
// the root manifest alone; a native-only selection has no Claude entry point.
func addSharedManifests(files map[string][]byte, name string, request BuilderRequest, extension nativeResources) error {
	hasSkill := false
	for file := range files {
		if strings.HasPrefix(file, "skills/") && path.Base(file) == "SKILL.md" {
			hasSkill = true
			break
		}
	}
	var claudeAgents []string
	for _, ref := range extension.SourceComponents {
		digest, key, _ := strings.Cut(ref, "/")
		if !strings.HasSuffix(key, ".md") {
			continue
		}
		root := sourcePrefix + digest + "/"
		if _, ok := files[root+".claude-plugin/plugin.json"]; !ok {
			continue
		}
		// Só a definição escolhida aparece no manifesto externo.
		entry := strings.TrimPrefix(key, declaredAgentKeyPrefix)
		if _, ok := files[root+entry]; ok {
			claudeAgents = append(claudeAgents, "./"+root+entry)
		}
	}
	if !hasSkill && len(request.MCPServers) == 0 && len(claudeAgents) == 0 || len(extension.MCPOAuth) != 0 {
		return nil
	}
	for _, format := range []string{pluginpackage.AgentPlugins, pluginpackage.ClaudeCode} {
		view := pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: format}, Files: files}
		for _, c := range DiscoverComponents(&view) {
			if c.Kind == "invalidSkill" || c.Kind == "skill" && (c.Reason != "" || c.RequestsShell) {
				return nil
			}
		}
	}
	geminiServers := map[string]map[string]string{}
	var mcpFile []byte
	if len(request.MCPServers) > 0 {
		view := pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.AgentPlugins}, Files: files}
		_, entries, _ := mcpEntries(&view)
		if len(entries) != len(request.MCPServers) {
			return nil
		}
		for key, raw := range entries {
			var remote struct {
				Type string `json:"type"`
				URL  string `json:"url"`
			}
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.DisallowUnknownFields()
			if decoder.Decode(&remote) != nil || remote.URL == "" {
				return nil
			}
			switch remote.Type {
			case "streamable-http":
				remote.Type = "http"
				geminiServers[key] = map[string]string{"httpUrl": remote.URL}
			case "sse":
				geminiServers[key] = map[string]string{"url": remote.URL}
			default:
				return nil
			}
			entry, err := json.Marshal(remote)
			if err != nil {
				return err
			}
			entries[key] = entry
		}
		raw, err := json.MarshalIndent(map[string]any{"mcpServers": entries}, "", "  ")
		if err != nil {
			return err
		}
		mcpFile = raw
	}
	meta := map[string]any{"name": name}
	if len(claudeAgents) > 0 {
		meta["agents"] = claudeAgents
	}
	if request.Description != "" {
		meta["description"] = request.Description
	}
	if request.Version != "" {
		meta["version"] = request.Version
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	// Directory import counts directory entries as well as files.
	dirs := map[string]bool{".claude-plugin": true}
	for name := range files {
		for dir := path.Dir(name); dir != "." && !dirs[dir]; dir = path.Dir(dir) {
			dirs[dir] = true
		}
	}
	count := len(files) + len(dirs) + 1
	if len(mcpFile) > 0 {
		count++
	}
	size := int64(len(raw)) + int64(len(mcpFile))
	for _, data := range files {
		size += int64(len(data))
	}
	if !pluginpackage.FitsSnapshotLimits(count, size) {
		return nil
	}
	if len(mcpFile) > 0 {
		files[".mcp.json"] = mcpFile
	}
	files[".claude-plugin/plugin.json"] = raw
	if !hasSkill && len(request.MCPServers) == 0 || strings.TrimSpace(request.Version) == "" || strings.Contains(name, ".") {
		return nil
	}
	gemini := map[string]any{"name": name, "version": request.Version}
	if request.Description != "" {
		gemini["description"] = request.Description
	}
	if len(geminiServers) > 0 {
		gemini["mcpServers"] = geminiServers
	}
	manifest, err := json.MarshalIndent(gemini, "", "  ")
	if err != nil {
		return err
	}
	if len(manifest) <= 1<<20 && pluginpackage.FitsSnapshotLimits(count+1, size+int64(len(manifest))) {
		files["gemini-extension.json"] = manifest
	}
	return nil
}

func (i *Inventory) BuilderProfileNames() BuilderResourceCatalog {
	catalog := BuilderResourceCatalog{Names: []string{}}
	if i.profileDefinitions != nil {
		files, err := i.profileDefinitions()
		catalog.Partial = err != nil
		for key := range files {
			if validBuilderSkill(key) {
				catalog.Names = append(catalog.Names, key)
			}
		}
		sort.Strings(catalog.Names)
	}
	return catalog
}

// BuilderOption contém apenas os campos públicos de apresentação do seletor.
type BuilderOption struct {
	Entry             string `json:"entry,omitempty"`
	UnavailableReason string `json:"unavailableReason,omitempty"`
	Slug              string `json:"slug"`
	Name              string `json:"name"`
	Description       string `json:"description,omitempty"`
	Type              string `json:"type,omitempty"`
}

func (i *Inventory) BuilderJobs(ctx context.Context) ([]BuilderOption, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var names []BuilderOption
	err = i.db.WithContext(ctx).Model(&database.Job{}).Select("slug", "name", "description").Where("user_id=?", owner).Order("slug").Scan(&names).Error
	return names, err
}

// BuilderProviders lista apenas os campos públicos dos provedores que a conta pode distribuir.
func (i *Inventory) BuilderProviders(ctx context.Context) ([]BuilderOption, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var slugs []BuilderOption
	err = i.db.WithContext(ctx).Model(&database.LLMProvider{}).Select("slug", "name", "type").Where("user_id = ? AND slug <> ''", owner).Order("slug").Scan(&slugs).Error
	return slugs, err
}
