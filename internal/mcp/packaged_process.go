package mcp

import (
	"assistente/internal/osutil"
	"context"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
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
	ctx = WithInteractiveOAuth(context.WithValue(ctx, packageDesktopAction{}, true))
	if reconnect {
		_ = m.Disconnect(slug)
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
	close   func() error
	closing atomic.Bool
}

func (c *revisionConnection) Close() error {
	c.closing.Store(true)
	return c.close()
}

func (c *revisionConnection) Read(ctx context.Context) (jsonrpc.Message, error) {
	msg, err := c.Connection.Read(ctx)
	// Wait pode fechar stdout enquanto a última leitura ainda está pendente.
	// O transporte continua responsável por reportar falhas do processo em Close.
	if c.closing.Load() && errors.Is(err, os.ErrClosed) {
		return nil, io.EOF
	}
	return msg, err
}

func (p LocalProcess) transport(ctx context.Context) mcpsdk.Transport {
	cmd := exec.CommandContext(ctx, p.Command, p.Args...)
	// O gerente cancela a sessão antes de Close. Deixe o transporte fechar
	// stdin para que o servidor possa terminar e gravar dados antes do kill.
	// WaitDelay mantém limitado o processo mesmo se o handshake falhar.
	cmd.Cancel = nil
	cmd.WaitDelay = 10 * time.Second
	osutil.HideConsoleWindow(cmd)
	cmd.Dir = p.Directory
	cmd.Env = buildEnv(p.Env)
	return &revisionTransport{Transport: &mcpsdk.CommandTransport{Command: cmd}, validate: p.Validate, cleanup: sync.OnceValue(p.Cleanup)}
}
