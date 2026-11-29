package mcp

import (
	"assistente/internal/osutil"
	"context"
	"errors"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"os/exec"
	"sync"
)

type LocalProcess struct {
	Command   string
	Args      []string
	Env       map[string]string
	Directory string
	Cleanup   func() error
	Validate  func(context.Context) error
}
type packageDesktopAction struct{}

// ConnectFromDesktop carries the authenticated action through an initial or renewed connection.
func (m *Manager) ConnectFromDesktop(ctx context.Context, slug string, reconnect bool) error {
	ctx = context.WithValue(ctx, packageDesktopAction{}, true)
	if reconnect {
		return m.reconnectWithContext(ctx, slug)
	}
	return m.connectWithParentContext(ctx, slug, true, 0, false)
}

// SetPackagedLauncher is configured before the manager starts accepting connections.
func (m *Manager) SetPackagedLauncher(prepare func(context.Context, ServerConfig, bool) (LocalProcess, error)) {
	m.preparePackage = prepare
}

type revisionTransport struct {
	mcpsdk.Transport
	validate func(context.Context) error
	cleanup  func() error
}

func (t *revisionTransport) Connect(ctx context.Context) (mcpsdk.Connection, error) {
	if err := t.validate(ctx); err != nil {
		return nil, errors.Join(err, t.cleanup())
	}
	conn, err := t.Transport.Connect(ctx)
	if err != nil {
		return nil, errors.Join(err, t.cleanup())
	}
	return &revisionConnection{Connection: conn, close: sync.OnceValue(func() error { return errors.Join(conn.Close(), t.cleanup()) })}, nil
}

type revisionConnection struct {
	mcpsdk.Connection
	close func() error
}

func (c *revisionConnection) Close() error { return c.close() }
func (p LocalProcess) transport(ctx context.Context) mcpsdk.Transport {
	cmd := exec.CommandContext(ctx, p.Command, p.Args...)
	osutil.HideConsoleWindow(cmd)
	cmd.Dir = p.Directory
	cmd.Env = buildEnv(p.Env)
	return &revisionTransport{Transport: &mcpsdk.CommandTransport{Command: cmd}, validate: p.Validate, cleanup: sync.OnceValue(p.Cleanup)}
}
