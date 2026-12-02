package mcp

import (
	"errors"
	"strings"
	"testing"

	"gorm.io/gorm"
)

func TestApprovedStdioSaveRequiresCurrentSnapshotAndSession(t *testing.T) {
	repo, ctx, anotherUser := setupRepositoryTest(t)
	m := NewManager(nil, nil, nil)
	t.Cleanup(m.CloseAll)
	m.SetRepository(repo)
	admit := func(tx *gorm.DB, commit func() error) error {
		if tx == nil {
			t.Fatal("a admissão deve usar a transação que já tem o lock de escrita")
		}
		return commit()
	}
	cfg := ServerConfig{Slug: "local", Name: "Local", Transport: TransportStdio, Command: "test-server", Enabled: true, AutoConnect: true}
	stale := errors.New("sessão mudou")
	err := m.SaveApprovedStdioConfig(ctx, cfg, nil, func(*gorm.DB, func() error) error { return stale })
	if !errors.Is(err, stale) {
		t.Fatalf("save com sessão expirada = %v", err)
	}
	if _, err := repo.GetServer(ctx, cfg.Slug); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("cadastro apareceu sem admissão: %v", err)
	}
	if err := m.SaveApprovedStdioConfig(ctx, cfg, nil, admit); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetServer(anotherUser, cfg.Slug); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("cadastro apareceu na conta incorreta: %v", err)
	}
	previous, err := repo.GetServer(ctx, cfg.Slug)
	if err != nil || !previous.AutoConnect {
		t.Fatalf("criação aprovada não persistida: %#v, %v", previous, err)
	}
	if err := m.SaveApprovedStdioConfig(ctx, cfg, nil, admit); !errors.Is(err, errStdioConfigChanged) {
		t.Fatalf("criação sobre cadastro concorrente = %v", err)
	}
	edited := *previous
	edited.Description = "edição concorrente"
	if err := repo.SaveServer(ctx, &edited); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveApprovedStdioConfig(ctx, cfg, previous, admit); !errors.Is(err, errStdioConfigChanged) {
		t.Fatalf("edição sobre cadastro concorrente = %v", err)
	}
	current, err := repo.GetServer(ctx, cfg.Slug)
	if err != nil || current.Description != edited.Description {
		t.Fatalf("edição concorrente não preservada: %#v, %v", current, err)
	}
}

func TestApprovedStdioSaveLeavesRemoteAuthenticationForDesktop(t *testing.T) {
	repo, ctx, _ := setupRepositoryTest(t)
	m := NewManager(nil, nil, nil)
	t.Cleanup(m.CloseAll)
	m.SetRepository(repo)
	remote := ServerConfig{Slug: "remote", Name: "Remote", Transport: TransportStreamable, URL: "https://example.test/mcp", AuthType: AuthBearer}
	if err := repo.SaveServer(ctx, &remote); err != nil {
		t.Fatal(err)
	}
	local := remote
	local.Transport, local.Command, local.AuthType = TransportStdio, "test-server", AuthNone
	err := m.SaveApprovedStdioConfig(ctx, local, &remote, func(_ *gorm.DB, commit func() error) error {
		t.Error("a troca de transporte com desvinculação não deve chegar ao commit")
		return commit()
	})
	if err == nil || !strings.Contains(err.Error(), "tela de servidores MCP") {
		t.Fatalf("a troca de transporte deve encaminhar à UI, recebido %v", err)
	}
	stored, err := repo.GetServer(ctx, remote.Slug)
	if err != nil || stored.Transport != TransportStreamable || stored.AuthType != AuthBearer {
		t.Fatalf("cadastro remoto deve permanecer intacto: %#v, %v", stored, err)
	}
}
