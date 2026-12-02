package plugins

import (
	"context"
	"crypto/sha256"
	"errors"
	"reflect"
	"slices"

	"assistente/internal/database"
	"assistente/internal/mcp"
	"assistente/internal/oauthflow"
	"assistente/internal/portability"
	"gorm.io/gorm"
)

type oauthCandidate struct {
	public portability.MCPServerExport
	grant  [32]byte
}

func envelopeDigest(tx *gorm.DB, owner, id string) ([32]byte, error) {
	var row database.CredentialEntry
	err := tx.Select("oauth_enc").Where("user_id=? AND id=? AND source='oauth'", owner, id).Take(&row).Error
	return sha256.Sum256([]byte(row.OAuthEnc)), err
}

// Project before entering the SQLite writer. Recheck the encrypted version
// on the transaction connection so an edit cannot silently change a grant.
func (i *Inventory) oauthCandidates(ctx context.Context, owner string, wanted map[string]mcp.ServerConfig) (map[string]oauthCandidate, error) {
	var urls []string
	for _, cfg := range wanted {
		if cfg.OAuthManaged {
			urls = append(urls, cfg.URL)
		}
	}
	if len(urls) == 0 {
		return nil, nil
	}
	var rows []database.MCPServer
	db := i.db.WithContext(ctx)
	if err := db.Where("user_id=? AND oauth_managed AND url IN ?", owner, urls).Find(&rows).Error; err != nil {
		return nil, err
	}
	projected := make(map[string]oauthCandidate, len(rows))
	for _, row := range rows {
		if i.projectOAuth == nil {
			return nil, ErrComponentUnavailable
		}
		hash, err := envelopeDigest(db, owner, row.OAuthAuthorizationID)
		if err != nil {
			return nil, err
		}
		public, err := i.projectOAuth(ctx, row)
		if err != nil && !errors.Is(err, oauthflow.ErrClientConfiguration) {
			return nil, err
		}
		projected[row.ID] = oauthCandidate{public: public, grant: hash}
	}
	return projected, nil
}

func matchRemoteMCP(db *gorm.DB, row database.MCPServer, wanted mcp.ServerConfig, candidates map[string]oauthCandidate) (string, error) {
	if !wanted.OAuthManaged || !row.OAuthManaged || wanted.URL != row.URL {
		return matchMCP(row, wanted)
	}
	projected, ok := candidates[row.ID]
	if !ok {
		return "", ErrInstallationChanged
	}
	current, err := envelopeDigest(db, row.UserID, row.OAuthAuthorizationID)
	if err != nil {
		return "", err
	}
	if current != projected.grant {
		return "", ErrInstallationChanged
	}
	if projected.public.AuthType == "" {
		return "", nil
	}
	cfg, err := mcp.ConfigFromServerRecord(row)
	if err != nil {
		return "", err
	}
	nativeDigest, err := mcpConfigDigest(&cfg)
	if err != nil {
		return "", err
	}
	applyPublicOAuth(&cfg, projected.public)
	normalizeOAuthComparison(&cfg, &wanted)
	wanted.OAuthAuthorizationID = cfg.OAuthAuthorizationID
	wanted.ID, wanted.UserID, wanted.Name, wanted.Description, wanted.Slug = cfg.ID, cfg.UserID, cfg.Name, cfg.Description, cfg.Slug
	wanted.Enabled, wanted.AutoConnect = cfg.Enabled, cfg.AutoConnect
	a, err := mcpConfigDigest(&cfg)
	if err != nil {
		return "", err
	}
	b, err := mcpConfigDigest(&wanted)
	if err != nil || a != b {
		return "", err
	}
	return nativeDigest, nil
}

func samePackageOAuth(current portability.MCPServerExport, wanted mcp.ServerConfig) bool {
	cfg := wanted
	applyPublicOAuth(&cfg, current)
	normalizeOAuthComparison(&cfg, &wanted)
	return reflect.DeepEqual(cfg, wanted)
}

func normalizeOAuthComparison(cfg, wanted *mcp.ServerConfig) {
	// Omissão de metadados delega a escolha ao discovery. O login pode
	// materializar esses valores sem alterar a declaração do consumidor.
	if wanted.OAuth2CallbackPort == 0 {
		cfg.OAuth2CallbackPort = 0
	}
	if wanted.OAuth2CallbackHost == "" {
		cfg.OAuth2CallbackHost = ""
	}
	if wanted.OAuth2AuthURL == "" {
		cfg.OAuth2AuthURL = ""
	}
	if wanted.OAuth2TokenURL == "" {
		cfg.OAuth2TokenURL = ""
	}
	if wanted.OAuth2RegistrationURL == "" {
		cfg.OAuth2RegistrationURL = ""
	}
	if wanted.OAuth2DeviceAuthURL == "" {
		cfg.OAuth2DeviceAuthURL = ""
	}
	if len(wanted.OAuth2Scopes) == 0 {
		cfg.OAuth2Scopes = nil
		wanted.OAuth2Scopes = nil
	} else {
		cfg.OAuth2Scopes = append([]string(nil), cfg.OAuth2Scopes...)
		wanted.OAuth2Scopes = append([]string(nil), wanted.OAuth2Scopes...)
		slices.Sort(cfg.OAuth2Scopes)
		slices.Sort(wanted.OAuth2Scopes)
	}
}
