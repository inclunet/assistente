package plugins

import (
	"context"
	"slices"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/mcp"
	"gorm.io/gorm"
)

// Only a connection created by a plugin can be offered for deletion. Reused
// account connections have consumer-only bindings throughout their lifecycle.
type ownedOAuthConnection struct{ ID, Name, Slug, URL, AuthorizationID string }

func lastOAuthConnections(tx *gorm.DB, owner, installation, key string) ([]ownedOAuthConnection, error) {
	var rows []ownedOAuthConnection
	q := tx.Table("plugin_mcp_bindings AS b").Select("DISTINCT s.id, s.name, s.slug, s.url, s.oauth_authorization_id AS authorization_id").
		Joins("JOIN mcp_servers s ON s.id=b.server_id AND s.user_id=?", owner).
		Where("b.installation_id=? AND NOT b.consumer_only AND s.oauth_managed AND s.oauth_authorization_id<>''", installation).
		Where("NOT EXISTS (SELECT 1 FROM plugin_mcp_bindings other WHERE other.server_id=b.server_id AND (other.installation_id<>b.installation_id OR (?<>'' AND other.component_key<>?)))", key, key)
	if key != "" {
		q = q.Where("b.component_key=?", key)
	}
	err := q.Order("s.id").Scan(&rows).Error
	return rows, err
}

type oauthRemovalPlan struct {
	connections []ownedOAuthConnection
	revisions   map[string]uint64
}

func (i *Inventory) reviewOAuthRemoval(ctx context.Context, owner, id, key string) (oauthRemovalPlan, error) {
	var plan oauthRemovalPlan
	var err error
	plan.connections, err = lastOAuthConnections(i.db.WithContext(ctx), owner, id, key)
	if err != nil || len(plan.connections) == 0 {
		return plan, err
	}
	if i.vault == nil || i.chooseOAuthRemoval == nil {
		return plan, ErrComponentUnavailable
	}
	store, err := i.vault.OAuthStore(ctx)
	if err != nil {
		return plan, err
	}
	names := make([]string, 0, len(plan.connections))
	revisions := map[string]uint64{}
	for _, conn := range plan.connections {
		record, err := store.Load(ctx, conn.AuthorizationID)
		if err != nil {
			return plan, err
		}
		if record.Resource != conn.URL || record.Integration != "mcp" || record.ConsumerID != conn.ID || record.UserID != owner {
			return plan, ErrInstallationChanged
		}
		resource, err := mcp.RemoteCredentialURL(conn.URL)
		if err != nil {
			return plan, err
		}
		names = append(names, conn.Name+" ("+resource.Scheme+"://"+resource.Host+")")
		revisions[record.ID] = record.Revision
	}
	choice, err := i.chooseOAuthRemoval(ctx, names)
	if err != nil {
		return plan, err
	}
	switch choice {
	case "keep":
	case "delete":
		plan.revisions = revisions
	default:
		return plan, ErrMCPDataCanceled
	}
	return plan, nil
}

func (i *Inventory) commitWithOAuthRemoval(ctx context.Context, operation string, plan oauthRemovalPlan, admit commandsecurity.Admission, mutation func(*gorm.DB, func(*gorm.DB) error) error) error {
	write := func(deleteGrants func(*gorm.DB) error) error {
		return database.WithSQLiteAdmittedCommit(ctx, i.db, operation, func(tx *gorm.DB) error { return mutation(tx, deleteGrants) }, admit)
	}
	if len(plan.revisions) == 0 {
		return write(nil)
	}
	store, err := i.vault.OAuthStore(ctx)
	if err != nil {
		return err
	}
	local, ok := store.(interface {
		RemoveLocalOAuthWithConsumers(context.Context, map[string]uint64, func(func(*gorm.DB) error) error) error
	})
	if !ok {
		return ErrComponentUnavailable
	}
	return local.RemoveLocalOAuthWithConsumers(ctx, plan.revisions, write)
}

func (plan oauthRemovalPlan) apply(ctx context.Context, tx *gorm.DB, owner, id, key string, deleteGrants func(*gorm.DB) error) error {
	current, err := lastOAuthConnections(tx, owner, id, key)
	if err != nil {
		return err
	}
	if !slices.Equal(plan.connections, current) {
		return ErrInstallationChanged
	}
	if deleteGrants == nil {
		return nil
	}
	if err := deleteGrants(tx); err != nil {
		return err
	}
	for _, conn := range current {
		if err := mcp.DeletePackagedServer(ctx, tx, conn.ID, conn.Slug); err != nil {
			return err
		}
	}
	return nil
}
