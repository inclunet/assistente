package database

import (
	"encoding/json"

	"assistente/internal/pluginpackage"
	"gorm.io/gorm"
)

// Recupera a descrição da revisão instalada, mesmo que sua origem já tenha sido removida.
func backfillPluginDescriptions(db *gorm.DB) error {
	if !db.Migrator().HasColumn(&PluginInstallation{}, "Description") || !db.Migrator().HasTable(&PluginRevision{}) {
		return errMigrationDeferred
	}
	var installed []PluginInstallation
	if err := db.Select("id", "digest").Where("description IS NULL").Find(&installed).Error; err != nil {
		return err
	}
	for _, row := range installed {
		var revision PluginRevision
		result := db.Select("files").Where("installation_id = ? AND digest = ?", row.ID, row.Digest).Limit(1).Find(&revision)
		if result.Error != nil {
			return result.Error
		}
		var files map[string][]byte
		if result.RowsAffected == 0 || json.Unmarshal(revision.Files, &files) != nil {
			continue
		}
		_, manifest, _, err := pluginpackage.CapturedManifest(files)
		if err != nil {
			continue
		}
		if err := db.Model(&PluginInstallation{}).Where("id = ? AND digest = ? AND description IS NULL", row.ID, row.Digest).UpdateColumn("description", manifest.Description).Error; err != nil {
			return err
		}
	}
	return nil
}
