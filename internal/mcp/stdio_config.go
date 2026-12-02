package mcp

import (
	"context"
	"errors"
	"reflect"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"

	"gorm.io/gorm"
)

var errStdioConfigChanged = errors.New("o cadastro MCP mudou durante a autorização. Consulte a configuração atual e peça nova autorização")

// SaveApprovedStdioConfig commits only the configuration reviewed by the user.
// The writer revalidates the prior configuration and admits the commit under
// the same account/session that answered the desktop decision.
func (m *Manager) SaveApprovedStdioConfig(ctx context.Context, cfg ServerConfig, previous *ServerConfig, admit commandsecurity.Admission) error {
	if _, err := database.RequireUserID(ctx); err != nil {
		return err
	}
	cfg.applyDefaults(cfg.Slug)
	if cfg.Transport != TransportStdio {
		return errors.New("a autorização é exclusiva de servidores MCP stdio")
	}
	repo, ok := m.repository().(*DBRepository)
	if !ok || admit == nil {
		return errors.New("persistência autorizada de MCP indisponível")
	}
	err := saveServerWithTransaction(ctx, &cfg, false, func(write func(*gorm.DB) error) error {
		return database.WithSQLiteAdmittedCommit(ctx, repo.db, "mcp.stdio.approved_config", func(tx *gorm.DB) error {
			current, err := NewDBRepository(tx).GetServer(ctx, cfg.Slug)
			switch {
			case previous == nil && errors.Is(err, gorm.ErrRecordNotFound):
			case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
				return err
			case previous == nil || current == nil || !reflect.DeepEqual(persistedLegacyConfig(*current), persistedLegacyConfig(*previous)):
				return errStdioConfigChanged
			case current.OAuthManaged || current.OAuthAuthorizationID != "" ||
				(cfg.AuthType == AuthNone && (current.AuthType != AuthNone || hostnameFromURL(current.URL) != "")):
				return errors.New("conclua a desvinculação da autenticação ou a troca de transporte na tela de servidores MCP")
			}
			return write(tx)
		}, func(tx *gorm.DB, commit func() error) error {
			return admit(tx, func() error {
				// Um escritor posterior pode obter o lock SQLite logo após o
				// COMMIT. A publicação dele precisa aguardar a nossa.
				m.mu.Lock()
				defer m.mu.Unlock()
				if err := commit(); err != nil {
					return err
				}
				m.publishSavedConfigLocked(cfg)
				return nil
			})
		})
	})
	if err != nil {
		return err
	}
	m.emit("mcp:config_changed", map[string]string{"slug": cfg.Slug})
	return nil
}
