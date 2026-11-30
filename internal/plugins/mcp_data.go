package plugins

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var ErrMCPDataCanceled = errors.New("PLUGIN_MCP_DATA_CANCELED")

func (i *Inventory) WithMCPDataDecision(choose func(context.Context, []string) (string, error)) *Inventory {
	copy := *i
	copy.chooseMCPData = choose
	return &copy
}

func bindMCPData(tx *gorm.DB, install database.PluginInstallation, key, serverID string, shared bool) error {
	volume := serverID
	if shared {
		var existing database.PluginMCPData
		err := tx.Model(&database.PluginMCPData{}).Joins("JOIN plugin_mcp_bindings AS b ON b.installation_id=plugin_mcp_data.installation_id AND b.component_key=plugin_mcp_data.component_key").
			Where("plugin_mcp_data.user_id=? AND b.server_id=? AND state='bound'", install.UserID, serverID).Take(&existing).Error
		if err != nil {
			return err
		}
		volume = existing.VolumeID
	}
	var previous database.PluginMCPData
	err := tx.Where("user_id=? AND origin=? AND package_name=? AND component_key=? AND state IN ('bound','kept')", install.UserID, install.Origin, install.Name, key).Take(&previous).Error
	if err == nil {
		if shared && previous.VolumeID != volume {
			return ErrInstallationChanged
		}
		if previous.State == "bound" {
			if previous.InstallationID != install.ID {
				return ErrInstallationChanged
			}
			return nil
		}
		return tx.Model(&previous).Updates(map[string]any{"installation_id": install.ID, "state": "bound"}).Error
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return tx.Create(&database.PluginMCPData{InstallationID: install.ID, ComponentKey: key, UserID: install.UserID, Origin: install.Origin, PackageName: install.Name, VolumeID: volume, State: "bound"}).Error
}

func mcpDataDirectory(volume string, create bool) (string, error) {
	id, err := uuid.Parse(volume)
	if err != nil || id.String() != volume {
		return "", ErrInstallationChanged
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(config, "assistente", "plugin-mcp-data", volume)
	if create {
		err = os.MkdirAll(dir, 0700)
	}
	return dir, err
}

type mcpDataRemoval struct {
	ComponentKey string
	VolumeID     string
	Consumers    int
}

func dataRemovalPlan(tx *gorm.DB, owner, id string) ([]mcpDataRemoval, error) {
	var rows []mcpDataRemoval
	err := tx.Table("plugin_mcp_data AS d").Select(`d.component_key,d.volume_id,(SELECT COUNT(*) FROM plugin_mcp_data other WHERE other.user_id=d.user_id AND other.volume_id=d.volume_id AND other.installation_id<>d.installation_id AND other.state='bound') AS consumers`).
		Where("d.user_id=? AND d.installation_id=? AND d.state='bound'", owner, id).Order("d.component_key").Scan(&rows).Error
	return rows, err
}

func (i *Inventory) reviewMCPDataRemoval(ctx context.Context, owner, id, digest string) ([]mcpDataRemoval, string, error) {
	var install database.PluginInstallation
	db := i.db.WithContext(ctx)
	if err := db.Where("user_id=? AND id=? AND digest=?", owner, id, digest).Take(&install).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", nil
		}
		return nil, "", err
	}
	plan, err := dataRemovalPlan(db, owner, id)
	if err != nil {
		return nil, "", err
	}
	var names []string
	for _, r := range plan {
		if r.Consumers == 0 {
			names = append(names, r.ComponentKey)
		}
	}
	if len(names) == 0 {
		return plan, "", nil
	}
	if i.chooseMCPData == nil {
		return nil, "", ErrComponentUnavailable
	}
	choice, err := i.chooseMCPData(ctx, names)
	if err != nil {
		return nil, "", err
	}
	if choice != "keep" && choice != "delete" {
		return nil, "", ErrMCPDataCanceled
	}
	return plan, choice, nil
}

func applyMCPDataRemoval(tx *gorm.DB, owner, id, choice string, reviewed []mcpDataRemoval) error {
	rows, err := dataRemovalPlan(tx, owner, id)
	if err != nil {
		return err
	}
	if !slices.Equal(rows, reviewed) {
		return ErrInstallationChanged
	}
	for _, r := range rows {
		query := tx.Where("user_id=? AND installation_id=? AND component_key=? AND volume_id=? AND state='bound'", owner, id, r.ComponentKey, r.VolumeID)
		if r.Consumers > 0 {
			err = query.Delete(&database.PluginMCPData{}).Error
		} else {
			state := "kept"
			switch choice {
			case "delete":
				state = "purge"
			case "keep":
			default:
				return ErrInstallationChanged
			}
			err = query.Model(&database.PluginMCPData{}).Update("state", state).Error
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Only retired identities can reach this queue. A new registration gets a new
// identity while deletion is pending. A failed cleanup remains retryable.
// RecoverMCPData retries only deletions previously confirmed by this account.
func (i *Inventory) RecoverMCPData(ctx context.Context, admit commandsecurity.Admission) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	pending, err := i.pendingMCPData(ctx, owner)
	if err != nil {
		return errors.Join(ErrMCPSyncPending, err)
	}
	if len(pending) == 0 {
		return nil
	}
	return i.SyncMCP(ctx, admit)
}

func (i *Inventory) pendingMCPData(ctx context.Context, owner string) ([]string, error) {
	var volumes []string
	err := i.db.WithContext(ctx).Model(&database.PluginMCPData{}).Where("user_id=? AND state='purge'", owner).Distinct().Order("volume_id").Pluck("volume_id", &volumes).Error
	return volumes, err
}

func (i *Inventory) purgeRemovedMCPData(ctx context.Context, owner string, volumes []string) error {
	db := i.db.WithContext(ctx)
	for _, volume := range volumes {
		dir, err := mcpDataDirectory(volume, false)
		if err != nil {
			return err
		}
		root, err := os.OpenRoot(filepath.Dir(dir))
		if err == nil {
			err = errors.Join(root.RemoveAll(filepath.Base(dir)), root.Close())
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := db.Where("user_id=? AND volume_id=? AND state='purge'", owner, volume).Delete(&database.PluginMCPData{}).Error; err != nil {
			return err
		}
	}
	return nil
}
