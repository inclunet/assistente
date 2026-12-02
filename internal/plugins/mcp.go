package plugins

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"assistente/internal/authorization"
	"assistente/internal/commandsecurity"
	"assistente/internal/credentials"
	"assistente/internal/database"
	"assistente/internal/mcp"
	"assistente/internal/oauthflow"
	"assistente/internal/pluginpackage"
	"assistente/internal/portability"
	"assistente/internal/profiles"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type mcpCandidate struct {
	database.MCPServer
	BindingKey          string
	BindingInstallation string
	BindingDigest       string
}

// Limit the number of bind variables per query even for large external manifests.
// A renamed packaged server is still identified by its reviewed component key.
func mcpCandidates(ctx context.Context, db *gorm.DB, owner string, names []string, endpoints map[string]mcp.ServerConfig, retiring map[string]bool, installation, digest string) (map[string]map[string]database.MCPServer, map[string]bool, error) {
	matches := make(map[string]map[string]database.MCPServer, len(names))
	installed := map[string]bool{}
	for _, name := range names {
		matches[name] = map[string]database.MCPServer{}
	}
	for len(names) > 0 {
		n := min(200, len(names))
		batch := names[:n]
		names = names[n:]
		keys := make([]string, 0, n)
		for _, name := range batch {
			keys = append(keys, "mcp/"+name)
		}
		addresses := map[string][]string{}
		var urls []string
		for _, name := range batch {
			if endpoint := endpoints[name].URL; endpoint != "" {
				if _, exists := addresses[endpoint]; !exists {
					urls = append(urls, endpoint)
				}
				addresses[endpoint] = append(addresses[endpoint], name)
			}
		}
		var rows []mcpCandidate
		err := db.WithContext(ctx).Table("mcp_servers AS s").Select("s.*, coalesce(b.component_key,'') AS binding_key, coalesce(b.installation_id,'') AS binding_installation, coalesce(b.digest,'') AS binding_digest").
			Joins("LEFT JOIN plugin_mcp_bindings b ON b.server_id=s.id AND b.component_key IN ? AND EXISTS (SELECT 1 FROM plugin_installations p WHERE p.id=b.installation_id AND p.user_id=s.user_id)", keys).
			Where("s.user_id=? AND (s.slug IN ? OR s.name IN ? OR s.url IN ? OR b.component_key IS NOT NULL)", owner, batch, batch, urls).Scan(&rows).Error
		if err != nil {
			return nil, nil, err
		}
		for _, row := range rows {
			if retiring[row.ID] {
				continue
			}
			candidateNames := []string{row.Slug, row.Name, strings.TrimPrefix(row.BindingKey, "mcp/")}
			candidateNames = append(candidateNames, addresses[row.URL]...)
			for _, name := range candidateNames {
				if group, ok := matches[name]; ok && len(group) < 2 {
					group[row.ID] = row.MCPServer
				}
			}
			if installation != "" && row.BindingInstallation == installation && row.BindingDigest == digest {
				installed[row.BindingKey] = true
			}
		}
	}
	return matches, installed, nil
}

// Compare the connection the package can actually declare. Runtime toggles,
// the native slug and the account identity remain properties of the registration.
func matchMCP(row database.MCPServer, wanted mcp.ServerConfig) (string, error) {
	cfg, err := mcp.ConfigFromServerRecord(row)
	if err != nil {
		return "", err
	}
	token, err := mcpConfigDigest(&cfg)
	if err != nil {
		return "", err
	}
	wanted.ID, wanted.UserID, wanted.Name, wanted.Description, wanted.Slug = cfg.ID, cfg.UserID, cfg.Name, cfg.Description, cfg.Slug
	wanted.Enabled, wanted.AutoConnect = cfg.Enabled, cfg.AutoConnect
	expected, err := mcpConfigDigest(&wanted)
	if err != nil || expected != token {
		return "", err
	}
	return token, nil
}

// A local program can read every packaged file. Matching only command and argv
// would share code or assets from a different revision.
func matchPackagedMCP(ctx context.Context, db *gorm.DB, candidate database.MCPServer, cfg mcp.ServerConfig, snap *pluginpackage.LocalSnapshot, key string, oauth map[string]oauthCandidate) (string, error) {
	token, err := matchRemoteMCP(db, candidate, cfg, oauth)
	if err != nil || token == "" || cfg.Transport != mcp.TransportPackageStdio {
		return token, err
	}
	var count int64
	err = db.WithContext(ctx).Model(&database.PluginMCPBinding{}).Joins("JOIN plugin_installations p ON p.id=plugin_mcp_bindings.installation_id AND p.digest=plugin_mcp_bindings.digest").
		Where("p.user_id=? AND p.disabled=? AND server_id=? AND component_key=? AND plugin_mcp_bindings.digest=?", candidate.UserID, false, candidate.ID, key, snap.Digest).Count(&count).Error
	if err != nil || count == 0 {
		return "", err
	}
	return token, nil
}

func (i *Inventory) DescribeExistingMCP(ctx context.Context, components []Component, snap *pluginpackage.LocalSnapshot, installation string, retiring []string) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	_, servers, _ := mcpEntries(snap)
	clients, validClients := packagedOAuth(snap)
	var names []string
	endpoints := map[string]mcp.ServerConfig{}
	for _, c := range components {
		if c.Kind == "mcp" && c.Reason == "" && !c.Active {
			names = append(names, c.Name)
			endpoints[c.Name], _ = packagedConfig(snap, servers[c.Name], c.Name, clients, validClients)
		}
	}
	excluded := make(map[string]bool, len(retiring))
	for _, id := range retiring {
		excluded[id] = true
	}
	oauth, err := i.oauthCandidates(ctx, owner, endpoints)
	if err != nil {
		return err
	}
	matches, installed, err := mcpCandidates(ctx, i.db, owner, names, endpoints, excluded, installation, snap.Digest)
	if err != nil {
		return err
	}
	conflicts := make(map[string][]int)
	slugs := make(map[string]string)
	for n := range components {
		c := &components[n]
		rows := matches[c.Name]
		if c.Kind != "mcp" || c.Reason != "" || c.Active || len(rows) == 0 || installed[c.Key] {
			continue
		}
		if len(rows) != 1 {
			c.Reason = "mcpAmbiguous"
			continue
		}
		c.Reason = "mcpConflict"
		cfg, _ := packagedConfig(snap, servers[c.Name], c.Name, clients, validClients)
		var candidate database.MCPServer
		for _, row := range rows {
			candidate = row
		}
		revision, err := matchPackagedMCP(ctx, i.db, candidate, cfg, snap, c.Key, oauth)
		if err != nil {
			return err
		}
		if revision != "" {
			c.Reason = "mcpAlreadyAvailable"
			c.MCPRevision = revision
		} else {
			conflicts[candidate.ID] = append(conflicts[candidate.ID], n)
			slugs[candidate.ID] = candidate.Slug
			c.MCPExistingSlug = candidate.Slug
			if installation != "" {
				token, err := reviewTransport(ctx, i.db, candidate, cfg, snap, c.Key, installation, oauth)
				if err != nil {
					return err
				}
				if token == "" && i.authorizeReplacement != nil {
					c.MCPOAuthReview, err = reviewedOAuthChange(ctx, i.db, candidate, cfg, installation, snap.Digest, c.Key, oauth)
					if err != nil {
						return err
					}
					if c.MCPOAuthReview != "" {
						c.MCPPreviousEndpoint = candidate.URL
						requested := publicOAuthConfig(cfg)
						c.MCPRequestedOAuth = &requested
					}
				}
				if token != "" {
					c.MCPTransportReview = token
					c.MCPExistingTransport = candidate.Transport
				}
			}
			if string(cfg.Transport) != candidate.Transport {
				c.MCPChangedFields = append(c.MCPChangedFields, "transport")
			}
			if cfg.URL != candidate.URL {
				c.MCPChangedFields = append(c.MCPChangedFields, "url")
			}
			authChanged := string(cfg.AuthType) != candidate.AuthType || cfg.OAuthManaged != candidate.OAuthManaged
			if public, ok := oauth[candidate.ID]; ok && public.public.AuthType != "" && cfg.OAuthManaged && cfg.URL == candidate.URL {
				authChanged = authChanged || !samePackageOAuth(public.public, cfg)
			}
			if authChanged {
				c.MCPChangedFields = append(c.MCPChangedFields, "authentication")
			}
		}
	}
	return i.describeMCPConsumers(ctx, owner, components, conflicts, slugs)
}

func reviewTransport(ctx context.Context, db *gorm.DB, row database.MCPServer, wanted mcp.ServerConfig, snap *pluginpackage.LocalSnapshot, key, installation string, oauth map[string]oauthCandidate) (string, error) {
	remote := func(t string) bool { return t == string(mcp.TransportSSE) || t == string(mcp.TransportStreamable) }
	if row.Transport == string(wanted.Transport) || !remote(row.Transport) || !remote(string(wanted.Transport)) || row.URL != wanted.URL {
		return "", nil
	}
	original, err := mcp.ConfigFromServerRecord(row)
	if err != nil {
		return "", err
	}
	row.Transport = string(wanted.Transport)
	compatible, err := matchPackagedMCP(ctx, db, row, wanted, snap, key, oauth)
	if err != nil || compatible == "" {
		return "", err
	}
	before, err := mcpConfigDigest(&original)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal([]string{installation, snap.Digest, key, before, compatible})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (i *Inventory) describeMCPConsumers(ctx context.Context, owner string, components []Component, conflicts map[string][]int, slugs map[string]string) error {
	if len(conflicts) == 0 {
		return nil
	}
	var ids []string
	for id := range conflicts {
		ids = append(ids, id)
	}
	for len(ids) > 0 {
		n := min(200, len(ids))
		var consumers []struct{ ServerID, Name, Origin string }
		err := i.db.WithContext(ctx).Table("plugin_mcp_bindings b").Select("b.server_id,p.name,p.origin").
			Joins("JOIN plugin_installations p ON p.id=b.installation_id AND p.digest=b.digest").
			Where("p.user_id=? AND b.server_id IN ?", owner, ids[:n]).Group("b.server_id,p.id,p.name,p.origin").Order("p.name,p.origin").Scan(&consumers).Error
		if err != nil {
			return err
		}
		for _, consumer := range consumers {
			for _, index := range conflicts[consumer.ServerID] {
				components[index].MCPPluginConsumers = append(components[index].MCPPluginConsumers, consumer.Name+" ("+consumer.Origin+")")
			}
		}
		var jobs []struct{ ServerID, Slug string }
		err = i.db.WithContext(ctx).Table("jobs j").Select("t.mcp_server_id AS server_id,j.slug").
			Joins("JOIN tool_catalog t ON t.id=j.tool_catalog_id").
			Where("j.user_id=? AND t.mcp_server_id IN ?", owner, ids[:n]).Order("j.slug").Scan(&jobs).Error
		if err != nil {
			return err
		}
		for _, job := range jobs {
			for _, index := range conflicts[job.ServerID] {
				components[index].MCPJobConsumers = append(components[index].MCPJobConsumers, job.Slug)
			}
		}
		ids = ids[n:]
	}
	var administrative []struct{ Slug, Inputs string }
	if err := i.db.WithContext(ctx).Table("jobs j").Select("j.slug,j.inputs").
		Joins("JOIN tool_catalog t ON t.id=j.tool_catalog_id").
		Where("j.user_id=? AND t.origin='builtin' AND t.name='mcp_server'", owner).
		Order("j.slug").Scan(&administrative).Error; err != nil {
		return err
	}
	bySlug := make(map[string][]int, len(conflicts))
	for id, indexes := range conflicts {
		bySlug[slugs[id]] = indexes
	}
	jobsComplete := true
	for _, job := range administrative {
		var args struct{ Slug, Action string }
		if strings.TrimSpace(job.Inputs) == "" {
			continue
		}
		if json.Unmarshal([]byte(job.Inputs), &args) != nil {
			jobsComplete = false
			continue
		}
		switch strings.ToLower(strings.TrimSpace(args.Action)) {
		case "list", "reload":
			continue
		}
		if strings.Contains(args.Slug, "{{") {
			jobsComplete = false
			continue
		}
		for _, index := range bySlug[strings.TrimSpace(args.Slug)] {
			if strings.Contains(args.Action, "{{") {
				components[index].MCPReviewIncomplete = true
				continue
			}
			components[index].MCPJobConsumers = append(components[index].MCPJobConsumers, job.Slug)
		}
	}
	query, err := i.profileQuery(ctx)
	if err != nil {
		return err
	}
	var activated []database.PluginProfileActivation
	if err := query.Select("plugin_profile_activations.slug,plugin_profile_activations.definition").Find(&activated).Error; err != nil {
		return err
	}
	read := func(refs map[string][]string, complete bool) error {
		for _, row := range activated {
			p, err := profiles.ReadPortableDefinition(row.Definition)
			if err != nil {
				complete = false
				continue
			}
			if i.indexToolConsumers == nil {
				complete = false
				continue
			}
			i.indexToolConsumers(*p, refs, row.Slug)
		}
		for id, indexes := range conflicts {
			names := slices.Clone(refs["mcp/"+slugs[id]+"/*"])
			prefix := mcp.BuildToolName(slugs[id], "")
			for tool, consumers := range refs {
				if strings.HasPrefix(tool, prefix) && len(tool) > len(prefix) {
					names = append(names, consumers...)
				}
			}
			slices.Sort(names)
			names = slices.Compact(names)
			for _, index := range indexes {
				components[index].MCPReviewIncomplete = components[index].MCPReviewIncomplete || !complete || !jobsComplete
				components[index].MCPProfileConsumers = names
				c := &components[index]
				if mcpHasReplacementBlockers(*c) {
					c.MCPTransportReview = ""
					c.MCPOAuthReview = ""
				}
			}
		}
		return nil
	}
	if i.toolConsumers == nil {
		return read(map[string][]string{}, false)
	}
	return i.toolConsumers(i.indexToolConsumers, read)
}

// The native profile reader stays locked around the transaction. Copy its
// index before adding the activated plugin profiles read on this transaction.
func (i *Inventory) checkMCPReplacementConsumers(ctx context.Context, tx *gorm.DB, owner string, server database.MCPServer, refs map[string][]string) error {
	scoped := *i
	scoped.db = tx
	scoped.toolConsumers = func(_ profiles.ConsumerIndexer, use func(map[string][]string, bool) error) error {
		cloned := make(map[string][]string, len(refs))
		for key, names := range refs {
			cloned[key] = slices.Clone(names)
		}
		return use(cloned, true)
	}
	checked := []Component{{}}
	if err := scoped.describeMCPConsumers(ctx, owner, checked, map[string][]int{server.ID: {0}}, map[string]string{server.ID: server.Slug}); err != nil {
		return err
	}
	if mcpHasReplacementBlockers(checked[0]) {
		return ErrInstallationChanged
	}
	return nil
}

func mcpHasReplacementBlockers(c Component) bool {
	return c.MCPReviewIncomplete || len(c.MCPProfileConsumers)+len(c.MCPJobConsumers)+len(c.MCPPluginConsumers) > 0
}

var ErrComponentEdited = errors.New("PLUGIN_COMPONENT_EDITED")

const packageBearerHeader = "Bearer ${MCP_BEARER_TOKEN}"
const packageBasicHeader = "Basic ${MCP_BASIC_CREDENTIALS}"

// portableMCP maps only transports and connection fields that the native
// client can honor for a package. It never contacts the endpoint.
func portableMCP(raw json.RawMessage) (mcp.ServerConfig, string) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return mcp.ServerConfig{}, "invalid"
	}
	var name, address string
	if json.Unmarshal(fields["type"], &name) != nil {
		return mcp.ServerConfig{}, "invalid"
	}
	var transport mcp.TransportType
	switch name {
	case "streamable-http":
		transport = mcp.TransportStreamable
	case "sse":
		transport = mcp.TransportSSE
	default:
		return mcp.ServerConfig{}, "transport"
	}
	if json.Unmarshal(fields["url"], &address) != nil {
		return mcp.ServerConfig{}, "invalid"
	}
	if strings.Contains(address, "${") {
		return mcp.ServerConfig{}, "configuration"
	}
	u, err := mcp.RemoteCredentialURL(address)
	if err != nil {
		return mcp.ServerConfig{}, "invalid"
	}
	// Query parameters and headers may carry credentials. A pending declaration
	// exposes only its validated endpoint for inspection.
	auth := mcp.AuthNone
	var headers map[string]string
	if json.Unmarshal(fields["headers"], &headers) == nil && len(headers) == 1 {
		for name, value := range headers {
			if strings.EqualFold(name, "Authorization") {
				switch value {
				case packageBearerHeader:
					auth = mcp.AuthBearer
					delete(fields, "headers")
				case packageBasicHeader:
					auth = mcp.AuthBasic
					delete(fields, "headers")
				}
			}
		}
	}
	if u.RawQuery != "" || u.ForceQuery || len(fields) > 2 {
		u.RawQuery, u.ForceQuery = "", false
		return mcp.ServerConfig{URL: u.String()}, "configuration"
	}
	return mcp.ServerConfig{URL: address, Transport: transport, AuthType: auth, Enabled: true, AutoConnect: false}, ""
}

// BoundMCPServer identifies the native registration affected by an update.
type BoundMCPServer struct {
	ID, Name, Slug, ComponentKey string
	Preserved                    bool
	Edited                       bool
}

func (i *Inventory) BoundMCPServers(ctx context.Context, id, digest string) ([]BoundMCPServer, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	return boundMCPServers(ctx, i.db, owner, id, digest)
}

func boundMCPServers(ctx context.Context, db *gorm.DB, owner, id, digest string) ([]BoundMCPServer, error) {
	var rows []struct {
		database.MCPServer         `gorm:"embedded"`
		ConfigDigest, ComponentKey string
		Preserved                  bool
	}
	err := db.WithContext(ctx).Table("plugin_mcp_bindings AS b").Select("s.*, b.config_digest, b.component_key, ((b.consumer_only AND s.transport <> 'plugin-stdio') OR EXISTS (SELECT 1 FROM plugin_mcp_bindings other WHERE other.server_id=b.server_id AND (other.installation_id<>b.installation_id OR other.component_key<>b.component_key))) AS preserved").
		Joins("JOIN plugin_installations p ON p.id = b.installation_id AND p.digest = b.digest").
		Joins("JOIN mcp_servers s ON s.id = b.server_id AND s.user_id = p.user_id").
		Where("p.id = ? AND p.user_id = ? AND p.digest = ?", id, owner, digest).Order("s.name, s.id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	servers := make([]BoundMCPServer, 0, len(rows))
	for _, row := range rows {
		cfg, err := mcp.ConfigFromServerRecord(row.MCPServer)
		if err != nil {
			return nil, err
		}
		digest, err := mcpConfigDigest(&cfg)
		if err != nil {
			return nil, err
		}
		servers = append(servers, BoundMCPServer{ID: cfg.ID, Name: cfg.Name, Slug: cfg.Slug, ComponentKey: row.ComponentKey, Preserved: row.Preserved, Edited: cfg.Transport != mcp.TransportPackageStdio && !row.Preserved && digest != row.ConfigDigest})
	}
	return servers, nil
}

func mcpConfigDigest(cfg *mcp.ServerConfig) (string, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:]), nil
}

func (i *Inventory) RegisterMCP(ctx context.Context, id, digest, key string, admit commandsecurity.Admission) error {
	return i.registerMCP(ctx, id, digest, key, "", false, admit)
}

func (i *Inventory) ReuseMCP(ctx context.Context, id, digest, key, revision string, admit commandsecurity.Admission) error {
	if revision == "" {
		return ErrInstallationChanged
	}
	return i.registerMCP(ctx, id, digest, key, revision, false, admit)
}

var ErrMCPReviewChanged = errors.New("PLUGIN_MCP_REVIEW_CHANGED")

func (i *Inventory) ReplaceMCPTransport(ctx context.Context, id, digest, key, revision string, admit commandsecurity.Admission) error {
	if revision == "" || i.toolConsumers == nil || i.indexToolConsumers == nil || i.syncAccountMCP == nil {
		return ErrInstallationChanged
	}
	err := i.registerMCP(ctx, id, digest, key, revision, true, admit)
	if errors.Is(err, ErrInstallationChanged) || errors.Is(err, gorm.ErrRecordNotFound) {
		return errors.Join(ErrMCPReviewChanged, err)
	}
	return err
}

func installedMCPConfig(snap *pluginpackage.LocalSnapshot, key string) (mcp.ServerConfig, error) {
	_, servers, _ := mcpEntries(snap)
	clients, validClients := packagedOAuth(snap)
	var cfg mcp.ServerConfig
	for _, component := range DiscoverComponents(snap) {
		if component.Key == key && component.Kind == "mcp" && component.Reason == "" {
			var reason string
			cfg, reason = packagedConfig(snap, servers[component.Name], component.Name, clients, validClients)
			if reason != "" {
				return cfg, ErrComponentUnavailable
			}
			cfg.Name = component.Name
			break
		}
	}
	if cfg.URL == "" && cfg.Transport != mcp.TransportPackageStdio {
		return cfg, ErrComponentUnavailable
	}
	return cfg, nil
}

func (i *Inventory) registerMCP(ctx context.Context, id, digest, key, revision string, replaceTransport bool, admit commandsecurity.Admission) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	snap, err := i.installedSnapshot(ctx, id, digest)
	if err != nil {
		return err
	}
	cfg, err := installedMCPConfig(snap, key)
	if err != nil {
		return err
	}
	cfg.Slug = "plugin-" + strings.ToLower(rand.Text())
	endpoints := map[string]mcp.ServerConfig{cfg.Name: cfg}
	oauth, err := i.oauthCandidates(ctx, owner, endpoints)
	if err != nil {
		return err
	}
	alreadyRegistered := errors.New("plugin MCP binding already exists")
	var changedID string
	var toolSnapshot map[string][]string
	write := func(tx *gorm.DB) error {
		var install database.PluginInstallation
		if err := tx.Where("user_id=? AND id=? AND digest=?", owner, id, digest).Take(&install).Error; err != nil {
			return err
		}
		if install.Disabled {
			return ErrInstallationDisabled
		}
		var binding database.PluginMCPBinding
		err := tx.Where("installation_id=? AND component_key=?", id, key).Take(&binding).Error
		if err == nil {
			if replaceTransport {
				return ErrInstallationChanged
			}
			if binding.Digest != digest {
				return ErrInstallationChanged
			}
			existing, lookup := mcp.NewDBRepository(tx).GetServerByID(ctx, binding.ServerID)
			if lookup == nil && revision != "" {
				current, err := mcpConfigDigest(existing)
				if err != nil {
					return err
				}
				if !binding.ConsumerOnly || current != revision || binding.ConfigDigest != revision {
					return ErrInstallationChanged
				}
			}
			if lookup == nil {
				return alreadyRegistered
			}
			if !errors.Is(lookup, gorm.ErrRecordNotFound) {
				return lookup
			}
			if err := tx.Delete(&binding).Error; err != nil {
				return err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		byName, _, err := mcpCandidates(ctx, tx, owner, []string{cfg.Name}, endpoints, nil, "", "")
		candidates := byName[cfg.Name]
		if err != nil {
			return err
		}
		if revision != "" {
			if len(candidates) != 1 {
				return ErrInstallationChanged
			}
			var candidate database.MCPServer
			for _, row := range candidates {
				candidate = row
			}
			if replaceTransport {
				token, err := reviewTransport(ctx, tx, candidate, cfg, snap, key, id, oauth)
				if err != nil {
					return err
				}
				if token != revision {
					return ErrInstallationChanged
				}
				if err := i.checkMCPReplacementConsumers(ctx, tx, owner, candidate, toolSnapshot); err != nil {
					return err
				}
				if err := credentials.CheckLegacyOAuthMutation(ctx, tx, owner, candidate.Slug); err != nil {
					return err
				}
				if err := tx.Model(&candidate).Update("transport", string(cfg.Transport)).Error; err != nil {
					return err
				}
				candidate.Transport = string(cfg.Transport)
				changedID = candidate.ID
			}
			current, err := matchPackagedMCP(ctx, tx, candidate, cfg, snap, key, oauth)
			if err != nil {
				return err
			}
			if current == "" || (!replaceTransport && current != revision) {
				return ErrInstallationChanged
			}

			if cfg.Transport == mcp.TransportPackageStdio {
				if err := bindMCPData(tx, install, key, candidate.ID, true); err != nil {
					return err
				}
			}
			return tx.Create(&database.PluginMCPBinding{InstallationID: id, ComponentKey: key, Digest: digest, ServerID: candidate.ID, Slug: candidate.Slug, ConfigDigest: current, ConsumerOnly: true}).Error
		}
		if len(candidates) > 0 {
			return ErrInstallationChanged
		}
		serverID, err := mcp.CreatePackagedServer(ctx, tx, cfg)
		if err != nil {
			return err
		}
		saved, err := mcp.NewDBRepository(tx).GetServerByID(ctx, serverID)
		if err != nil {
			return err
		}
		fingerprint, err := mcpConfigDigest(saved)
		if err != nil {
			return err
		}
		if cfg.Transport == mcp.TransportPackageStdio {
			if err := bindMCPData(tx, install, key, serverID, false); err != nil {
				return err
			}
		}
		return tx.Create(&database.PluginMCPBinding{InstallationID: id, ComponentKey: key, Digest: digest, ServerID: serverID, Slug: cfg.Slug, ConfigDigest: fingerprint}).Error
	}
	if cfg.OAuthManaged && revision == "" {
		if i.vault == nil {
			return ErrComponentUnavailable
		}
		store, err := i.vault.OAuthStore(ctx)
		if err != nil {
			return err
		}
		creator, ok := store.(interface {
			CreateWithAdmittedConsumer(context.Context, oauthflow.Record, func(*gorm.DB) error, func(*gorm.DB, func() error) error) error
		})
		if !ok {
			return ErrComponentUnavailable
		}
		serverID, err := uuid.NewV7()
		if err != nil {
			return err
		}
		grantID, err := uuid.NewV7()
		if err != nil {
			return err
		}
		cfg.ID, cfg.OAuthAuthorizationID = serverID.String(), grantID.String()
		row := database.MCPServer{UUIDModel: database.UUIDModel{ID: cfg.ID}, UserID: owner, URL: cfg.URL, OAuthAuthorizationID: cfg.OAuthAuthorizationID}
		grant, failure := portability.PendingMCPOAuth(row, publicOAuthConfig(cfg))
		if failure != nil {
			return failure
		}
		failure = creator.CreateWithAdmittedConsumer(ctx, grant, write, admit)
		if failure != nil && !errors.Is(failure, alreadyRegistered) {
			return failure
		}
	} else if replaceTransport {
		err = i.toolConsumers(i.indexToolConsumers, func(refs map[string][]string, complete bool) error {
			if !complete {
				return ErrInstallationChanged
			}
			toolSnapshot = refs
			return database.WithSQLiteAdmittedCommit(ctx, i.db, "plugins.mcp.replace_transport", write, admit)
		})
	} else {
		err = database.WithSQLiteAdmittedCommit(ctx, i.db, "plugins.mcp.register", write, admit)
	}
	if errors.Is(err, alreadyRegistered) {
		err = nil
	}
	if err != nil {
		return err
	}
	if replaceTransport {
		if err := admit.Check(); err != nil {
			return errors.Join(ErrMCPSyncPending, err)
		}
		if err := i.syncAccountMCP(ctx, changedID); err != nil {
			return errors.Join(ErrMCPSyncPending, err)
		}
		return nil
	}
	if revision != "" {
		return nil
	}
	return i.SyncMCP(ctx, admit)
}

// removeMCPBindings is called inside the same writer transaction that
// retires the package. A modified native config needs an explicit choice.
func removeMCPBindings(ctx context.Context, tx *gorm.DB, id, key string, preserve bool) error {
	var rows []database.PluginMCPBinding
	query := tx.Where("installation_id=?", id)
	if key != "" {
		query = query.Where("component_key=?", key)
	}
	if err := query.Find(&rows).Error; err != nil {
		return err
	}
	repo := mcp.NewDBRepository(tx)
	for _, row := range rows {
		cfg, err := repo.GetServerByID(ctx, row.ServerID)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var others int64
		if err := tx.Model(&database.PluginMCPBinding{}).Where("server_id=? AND (installation_id<>? OR component_key<>?)", row.ServerID, row.InstallationID, row.ComponentKey).Count(&others).Error; err != nil {
			return err
		}
		packaged := err == nil && cfg.Transport == mcp.TransportPackageStdio
		if packaged && preserve && others == 0 {
			return ErrComponentUnavailable
		}
		managedOAuth := err == nil && cfg.OAuthManaged && cfg.OAuthAuthorizationID != ""
		if managedOAuth && !row.ConsumerOnly && others > 0 && !preserve {
			var successor database.PluginMCPBinding
			q := tx.Where("server_id=?", row.ServerID)
			if key == "" {
				q = q.Where("installation_id<>?", id)
			} else {
				q = q.Where("installation_id<>? OR component_key<>?", id, key)
			}
			if lookup := q.Order("installation_id,component_key").Take(&successor).Error; lookup == nil {
				if err := tx.Model(&row).UpdateColumn("consumer_only", true).Error; err != nil {
					return err
				}
				if err := tx.Model(&successor).UpdateColumn("consumer_only", false).Error; err != nil {
					return err
				}
			} else if !errors.Is(lookup, gorm.ErrRecordNotFound) {
				return lookup
			}
		}
		if err == nil && !managedOAuth && !preserve && (!row.ConsumerOnly || packaged) && others == 0 {
			current, err := mcpConfigDigest(cfg)
			if err != nil {
				return err
			}
			if !packaged && current != row.ConfigDigest {
				return ErrComponentEdited
			}
			if err := mcp.DeletePackagedServer(ctx, tx, row.ServerID, row.Slug); err != nil {
				return err
			}
		}
		owner, err := database.RequireUserID(ctx)
		if err != nil {
			return err
		}
		if err := authorization.DeletePackagedMCPRule(tx, owner, authorization.PluginMCP{InstallationID: row.InstallationID, Digest: row.Digest, ServerID: row.ServerID, Component: row.ComponentKey}); err != nil {
			return err
		}
		if err := tx.Delete(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func (i *Inventory) RemoveMCP(ctx context.Context, id, digest, key string, preserve bool, admit commandsecurity.Admission) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if key == "" {
		return ErrComponentUnavailable
	}
	var plan oauthRemovalPlan
	if !preserve {
		plan, err = i.reviewOAuthRemoval(ctx, owner, id, key)
		if err != nil {
			return err
		}
	}
	err = i.commitWithOAuthRemoval(ctx, "plugins.mcp.remove", plan, admit, func(tx *gorm.DB, deleteGrants func(*gorm.DB) error) error {
		var install database.PluginInstallation
		if err := tx.Where("user_id=? AND id=? AND digest=?", owner, id, digest).Take(&install).Error; err != nil {
			return err
		}
		if !preserve {
			if err := plan.apply(ctx, tx, owner, id, key, deleteGrants); err != nil {
				return err
			}
		}
		return removeMCPBindings(ctx, tx, id, key, preserve)

	})
	if err != nil {
		return err
	}
	return i.SyncMCP(ctx, admit)
}

func publicOAuthConfig(cfg mcp.ServerConfig) portability.MCPServerExport {
	return portability.MCPServerExport{OAuth2ClientID: cfg.OAuth2ClientID, OAuth2AuthURL: cfg.OAuth2AuthURL, OAuth2TokenURL: cfg.OAuth2TokenURL, OAuth2RegistrationURL: cfg.OAuth2RegistrationURL, OAuth2DeviceAuthURL: cfg.OAuth2DeviceAuthURL, OAuth2CallbackHost: cfg.OAuth2CallbackHost, OAuth2CallbackPort: cfg.OAuth2CallbackPort, OAuth2Scopes: cfg.OAuth2Scopes}
}
