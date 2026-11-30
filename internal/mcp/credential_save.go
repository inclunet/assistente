package mcp

import (
	"assistente/internal/credentials"
	"assistente/internal/database"
	"assistente/internal/oauthflow"
	"context"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"net"
	"net/url"
	"strings"
)

// SaveConfigWithCredential saves the consumer and vault entry atomically.
func (m *Manager) SaveConfigWithCredential(ctx context.Context, slug string, cfg ServerConfig, pattern string, auth *credentials.AuthConfig) error {
	user, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if m.credMgr == nil {
		return credentials.ErrStoreNotReady
	}
	captured, err := m.credMgr.OAuthStore(ctx)
	if err != nil {
		return err
	}
	atomicStore, ok := captured.(interface {
		SaveWithConsumer(context.Context, string, *credentials.AuthConfig, *oauthflow.Record, func(*gorm.DB) error, func()) error
	})
	if !ok {
		return credentials.ErrStoreNotReady
	}
	owner, _ := database.UserIDFromContext(m.credentialContext())
	if owner != user {
		return oauthflow.ErrConflict
	}
	slug = strings.TrimSpace(slug)
	if err := validateServerSlug(slug); err != nil {
		return err
	}
	if auth == nil || auth.Type != string(cfg.AuthType) || (cfg.AuthType != AuthBearer && cfg.AuthType != AuthBasic) || (cfg.Transport != TransportSSE && cfg.Transport != TransportStreamable) {
		return credentials.ErrCredentialResolution
	}
	repo, ok := m.repository().(*DBRepository)
	if !ok {
		return credentials.ErrStoreNotReady
	}
	existing, err := repo.GetServer(ctx, slug)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	var retire *oauthflow.Record
	if existing != nil && existing.OAuthAuthorizationID != "" {
		_, record, _, err := m.managedOAuth(ctx, *existing)
		if err != nil {
			return err
		}
		retire = &record
	}
	effective, err := m.credMgr.PatternForURLWithContext(ctx, cfg.URL)
	if err != nil {
		return err
	}
	if effective == "" {
		effective = hostnameFromURL(cfg.URL)
	}
	if effective == "" || effective != pattern {
		return credentials.ErrCredentialResolution
	}
	cfg.Slug = slug
	cfg.UserID = user
	cfg.OAuthAuthorizationID = ""
	cfg.OAuthManaged = false
	clearOAuthConfiguration(&cfg)
	cfg.applyDefaults(slug)
	err = atomicStore.SaveWithConsumer(ctx, pattern, auth, retire, func(tx *gorm.DB) error {
		current, loadErr := NewDBRepository(tx).GetServer(ctx, slug)
		if existing == nil {
			if !errors.Is(loadErr, gorm.ErrRecordNotFound) {
				return oauthflow.ErrConflict
			}
		} else if loadErr != nil || current.ID != existing.ID || current.OAuthAuthorizationID != existing.OAuthAuthorizationID {
			return oauthflow.ErrConflict
		}
		return NewDBRepository(tx).saveServer(ctx, &cfg, retire != nil)
	}, func() { m.publishManagedOAuth(cfg) })
	if err != nil {
		return err
	}
	if retire != nil {
		_ = m.Disconnect(slug)
	}
	m.emit("mcp:config_changed", map[string]string{"slug": slug})
	return nil
}

// SetCredentialPrompt is configured at startup. Only a desktop user action can invoke it.
func (m *Manager) SetCredentialPrompt(prompt func(context.Context, ServerConfig) (*credentials.AuthConfig, error)) {
	m.promptCredential = prompt
}

// RemoteCredentialURL validates the literal host before a plugin or interactive
// connection can derive a vault binding from the server URL.
func RemoteCredentialURL(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || strings.Contains(u.Hostname(), "*") || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return nil, credentials.ErrCredentialResolution
	}
	if u.Scheme != "https" && (u.Scheme != "http" || (!strings.EqualFold(u.Hostname(), "localhost") && !net.ParseIP(u.Hostname()).IsLoopback())) {
		return nil, credentials.ErrCredentialResolution
	}
	return u, nil
}

func (m *Manager) ensureInteractiveCredential(ctx context.Context, cfg ServerConfig) error {
	if m.promptCredential == nil || m.credMgr == nil {
		return nil
	}
	owner, err := database.RequireUserID(ctx)
	if err != nil || owner != cfg.UserID {
		return credentials.ErrCredentialResolution
	}
	resource, err := RemoteCredentialURL(cfg.URL)
	if err != nil {
		return err
	}
	pattern, kind, err := m.credMgr.BindingForURL(ctx, cfg.URL)
	if err != nil {
		return err
	}
	if pattern != "" {
		if kind != string(cfg.AuthType) {
			return fmt.Errorf("o servidor exige autenticação %s e a credencial cadastrada para este domínio é de outro tipo: %w", cfg.AuthType, credentials.ErrCredentialResolution)
		}
		return nil
	}
	captured, err := m.credMgr.OAuthStore(ctx)
	if err != nil {
		return err
	}
	creator, ok := captured.(interface {
		CreateCredentialWithConsumer(context.Context, string, *credentials.AuthConfig, func(*gorm.DB) error, func()) error
	})
	if !ok {
		return credentials.ErrStoreNotReady
	}
	scope, ok := ctx.Value(interactiveOAuthKey{}).(*interactiveOAuthScope)
	if !ok {
		return credentials.ErrCredentialResolution
	}
	return scope.once(ctx, "credential:"+cfg.ID, func() error {
		auth, err := m.promptCredential(ctx, cfg)
		if err != nil {
			return err
		}
		if auth == nil || auth.Type != string(cfg.AuthType) {
			return credentials.ErrCredentialResolution
		}
		return creator.CreateCredentialWithConsumer(ctx, resource.Hostname(), auth, func(tx *gorm.DB) error {
			current, err := NewDBRepository(tx).GetServerByID(ctx, cfg.ID)
			if err != nil {
				return err
			}
			if !current.Enabled || current.Slug != cfg.Slug || current.URL != cfg.URL || current.AuthType != cfg.AuthType {
				return oauthflow.ErrConflict
			}
			return ctx.Err()
		}, nil)
	})
}
