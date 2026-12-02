package mcp

import (
	"context"
	"errors"
	"slices"
	"testing"

	"assistente/internal/tools/invocationctx"
)

func TestStdioCommandPolicyRunsBeforeCreatingTransport(t *testing.T) {
	m := &Manager{}
	blocked := errors.New("blocked by policy")
	cfg := ServerConfig{Transport: TransportStdio, Command: "test-server", Args: []string{"an argument"}, AutoConnect: true}
	m.SetStdioCommandPolicy(func(_ context.Context, got ServerConfig) error {
		if got.Command != cfg.Command || !slices.Equal(got.Args, cfg.Args) || !got.AutoConnect {
			t.Fatalf("policy received a different launch configuration: %#v", got)
		}
		return blocked
	})
	transport, err := m.createTransport(t.Context(), "local", cfg)
	if transport != nil || !errors.Is(err, blocked) {
		t.Fatalf("transport = %T, err = %v", transport, err)
	}
}

func TestStdioCommandPolicyUsesConnectingProfile(t *testing.T) {
	m := NewManager(nil, nil, nil)
	t.Cleanup(m.CloseAll)
	m.servers["local"] = &ServerStatus{Config: ServerConfig{
		Slug: "local", Transport: TransportStdio, Command: "test-server", Enabled: true,
	}}
	blocked := errors.New("blocked by profile")
	m.SetStdioCommandPolicy(func(ctx context.Context, _ ServerConfig) error {
		inv, _ := invocationctx.Get(ctx)
		if inv.ProfileSlug != "restrictive" {
			t.Errorf("policy lost profile of connection action: %q", inv.ProfileSlug)
		}
		return blocked
	})
	ctx := invocationctx.With(t.Context(), invocationctx.InvocationContext{ProfileSlug: "restrictive"})
	if err := m.ConnectWithContext(ctx, "local"); !errors.Is(err, blocked) {
		t.Fatalf("connect error = %v, want policy denial", err)
	}
}
