package authorization

import (
	"context"
	"encoding/json"
	"errors"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"gorm.io/gorm"
)

const PluginMCPDomain = "plugin_mcp"

// PluginMCP identifies one registered server from one currently installed revision.
type PluginMCP struct {
	InstallationID string `json:"installationId"`
	Digest         string `json:"digest"`
	ServerID       string `json:"serverId"`
	Component      string `json:"component"`
}

func (id PluginMCP) binding(db *gorm.DB, owner string) *gorm.DB {
	return db.Table("plugin_mcp_bindings AS b").Joins("JOIN plugin_installations AS p ON p.id=b.installation_id AND p.digest=b.digest").Joins("JOIN mcp_servers AS s ON s.id=b.server_id AND s.user_id=p.user_id").
		Where("p.user_id=? AND p.disabled=? AND s.enabled=? AND b.installation_id=? AND b.digest=? AND b.server_id=? AND b.component_key=?", owner, false, true, id.InstallationID, id.Digest, id.ServerID, id.Component)
}
func (id PluginMCP) check(db *gorm.DB, owner string) error {
	var count int64
	if err := id.binding(db, owner).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return ErrNotFound
	}
	return nil
}
func (r *Repository) PackagedMCPDecision(ctx context.Context, id PluginMCP) (Decision, error) {
	db, owner, err := r.query(ctx)
	if err != nil {
		return Decision{}, err
	}
	if err = id.check(db, owner); err != nil {
		return Decision{}, err
	}
	key, err := json.Marshal(id)
	if err != nil {
		return Decision{}, err
	}
	rows, err := listScopes(db, owner, PluginMCPDomain, map[string]string{"global": ""}, string(key))
	if err != nil {
		return Decision{}, err
	}
	if len(rows) == 0 {
		return Decision{Effect: "ask"}, nil
	}
	return Decision{Effect: rows[0].Effect, Scope: ScopeGlobal}, nil
}
func (r *Repository) RememberPackagedMCP(ctx context.Context, id PluginMCP, effect string, admit commandsecurity.Admission) error {
	if effect != "allow" && effect != "deny" {
		return errors.New("decisão de MCP inválida")
	}
	db, owner, err := r.query(ctx)
	if err != nil {
		return err
	}
	key, err := json.Marshal(id)
	if err != nil {
		return err
	}
	return database.WithSQLiteAdmittedCommit(ctx, db, "authorization.plugin_mcp", func(tx *gorm.DB) error {
		if err := id.check(tx, owner); err != nil {
			return err
		}
		return upsert(tx, &database.AuthorizationRule{UserID: owner, Domain: PluginMCPDomain, Operation: "connect", Scope: "global", Selector: string(key), SelectorKey: string(key), SelectorVersion: 1, Effect: effect, Origin: "consent"})
	}, admit)
}
func DeletePackagedMCPRule(tx *gorm.DB, owner string, id PluginMCP) error {
	key, err := json.Marshal(id)
	if err != nil {
		return err
	}
	return tx.Where("user_id=? AND domain=? AND selector_key=?", owner, PluginMCPDomain, string(key)).Delete(&database.AuthorizationRule{}).Error
}
