package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/plugins"
	"assistente/internal/testutil/dbfixture"
	"gorm.io/gorm"
)

func TestListUsesInvocationAccountAndRechecksAdmission(t *testing.T) {
	dbfixture.Open(t)
	db := database.DB()
	for _, owner := range []string{"alice", "bob"} {
		if err := db.Create(&database.PluginInstallation{Origin: "/private/location/" + owner, UserID: owner, Name: owner + "-plugin", Digest: owner + "-digest"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	revoked := errors.New("session changed")
	var deny bool
	inventory := plugins.NewInventory(db)
	tool := New(func() *plugins.Inventory { return inventory }, func(context.Context) (commandsecurity.Admission, error) {
		return func(_ *gorm.DB, commit func() error) error {
			if deny {
				return revoked
			}
			return commit()
		}, nil
	})
	ctx := database.WithUserID(t.Context(), "alice")
	result, err := tool.Execute(ctx, json.RawMessage(`{"action":"list"}`))
	if err != nil || result.IsError || !strings.Contains(result.Content, "alice-plugin") || strings.Contains(result.Content, "bob-plugin") || strings.Contains(result.Content, "/private/location") {
		t.Fatal(result, err)
	}
	deny = true
	result, err = tool.Execute(ctx, json.RawMessage(`{"action":"list"}`))
	if !errors.Is(err, revoked) || result.Content != "" {
		t.Fatal(result, err)
	}
}

func TestGetChecksAccountAndRevisionBeforeReturningComponents(t *testing.T) {
	dbfixture.Open(t)
	db := database.DB()
	row := database.PluginInstallation{UserID: "alice", Name: "pack", Origin: "test", Digest: "current"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	files, err := json.Marshal(map[string][]byte{
		"plugin.json":           []byte(`{"$schema":"` + pluginpackage.ManifestSchema + `","name":"pack"}`),
		"skills/notes/SKILL.md": []byte("---\nname: notes\ndescription: Notes\n---\nprivate skill content"),
		"skills/draft/SKILL.md": []byte("---\nname: draft\ndescription: Draft\n---\nDraft instructions"),
		"hooks/hooks.json":      []byte(`{"hooks":{"Stop":[{}]}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.PluginRevision{InstallationID: row.ID, Digest: row.Digest, Files: files}).Error; err != nil {
		t.Fatal(err)
	}
	tool := New(func() *plugins.Inventory { return plugins.NewInventory(db) }, func(context.Context) (commandsecurity.Admission, error) {
		return func(_ *gorm.DB, fn func() error) error { return fn() }, nil
	})
	if err := db.Create(&database.PluginSkillActivation{InstallationID: row.ID, Digest: row.Digest, ComponentKey: "skills/notes", Slug: "notes"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		user, digest string
		ok           bool
	}{{"alice", "current", true}, {"bob", "current", false}, {"alice", "stale", false}} {
		args, err := json.Marshal(map[string]string{"action": "get", "id": row.ID, "digest": tc.digest})
		if err != nil {
			t.Fatal(err)
		}
		out, err := tool.Execute(database.WithUserID(t.Context(), tc.user), args)
		if tc.ok {
			if err != nil || out.IsError || strings.Contains(out.Content, "private skill content") {
				t.Fatal(out, err)
			}
			var components []struct {
				Key    string
				Active json.RawMessage
			}
			if err := json.Unmarshal([]byte(out.Content), &components); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"skills/notes": "true", "skills/draft": "false", "hooks/hooks.json#Stop": ""}
			for _, component := range components {
				key := component.Key
				expected, ok := want[key]
				if !ok || string(component.Active) != expected {
					t.Fatalf("%s: active=%q, esperado %q, componente previsto=%t", key, component.Active, expected, ok)
				}
				delete(want, key)
			}
			if len(want) != 0 {
				t.Fatalf("componentes ausentes: %v", want)
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) || out.Content != "" {
			t.Fatal(out, err)
		}
	}
}
