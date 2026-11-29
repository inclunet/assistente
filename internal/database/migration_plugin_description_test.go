package database

import (
	"encoding/json"
	"testing"
)

func TestBackfillPluginDescriptionsUsesInstalledRevision(t *testing.T) {
	db := newMigratorTestDB(t)
	if err := db.AutoMigrate(&PluginInstallation{}, &PluginRevision{}); err != nil {
		t.Fatal(err)
	}
	row := PluginInstallation{UserID: "alice", Origin: "loja", Name: "demo", Digest: "atual"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&row).UpdateColumn("description", nil).Error; err != nil {
		t.Fatal(err)
	}
	for _, digest := range []string{"antiga", "atual"} {
		files, err := json.Marshal(map[string][]byte{".claude-plugin/plugin.json": []byte(`{"name":"demo","description":"` + digest + `"}`)})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&PluginRevision{InstallationID: row.ID, Digest: digest, Files: files}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := backfillPluginDescriptions(db); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&row, "id = ?", row.ID).Error; err != nil || row.Description != "atual" {
		t.Fatalf("descrição %q: %v", row.Description, err)
	}
}
