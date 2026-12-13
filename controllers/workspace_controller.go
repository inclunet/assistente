package controllers

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"assistente/internal/core/ports"
	"assistente/internal/userctx"
	"assistente/internal/workspace"
)

// WorkspaceControllerConfig agrupa as dependências do WorkspaceController.
type WorkspaceControllerConfig struct {
	WorkspaceMgr *workspace.Manager
	Dialog       ports.SystemDialogPort
	Emitter      ports.Emitter
	// OnWorkspaceSwitched é chamado após a troca persistida e antes do evento
	// público, para o bootstrap interno reconstruir a geração dependente.
	OnWorkspaceSwitched func()
}

// WorkspaceController é o Inbound Adapter para gerenciamento de workspaces e abas.
type WorkspaceController struct {
	workspaceMgr        *workspace.Manager
	dialog              ports.SystemDialogPort
	emitter             ports.Emitter
	switchMu            sync.Mutex
	onWorkspaceSwitched func()
}

// NewWorkspaceController cria um WorkspaceController com as dependências injetadas.
func NewWorkspaceController(cfg WorkspaceControllerConfig) *WorkspaceController {
	return &WorkspaceController{
		workspaceMgr:        cfg.WorkspaceMgr,
		dialog:              cfg.Dialog,
		emitter:             cfg.Emitter,
		onWorkspaceSwitched: cfg.OnWorkspaceSwitched,
	}
}

func (c *WorkspaceController) GetActiveWorkspace() *workspace.Workspace {
	if c.workspaceMgr == nil {
		return nil
	}
	return c.workspaceMgr.Active()
}

func (c *WorkspaceController) ListWorkspaces() ([]workspace.WorkspaceInfo, error) {
	if c.workspaceMgr == nil {
		return nil, fmt.Errorf("workspace manager not initialized")
	}
	return c.workspaceMgr.List()
}

func (c *WorkspaceController) SwitchWorkspace(workspaceID string) (*workspace.Workspace, error) {
	return c.SwitchWorkspaceFrom("", workspaceID, nil, func(commit func() error) error { return commit() })
}

// SwitchWorkspaceFrom serializes the switch and publishes it after commit
// admission has released its security gate.
func (c *WorkspaceController) SwitchWorkspaceFrom(originID, workspaceID string, preparedEditors map[string]bool, admit func(func() error) error) (*workspace.Workspace, error) {
	c.switchMu.Lock()
	defer c.switchMu.Unlock()
	if c.workspaceMgr == nil {
		return nil, fmt.Errorf("workspace manager not initialized")
	}
	var ws *workspace.Workspace
	if err := admit(func() error {
		var err error
		ws, err = c.workspaceMgr.SwitchFrom(originID, workspaceID, preparedEditors)
		return err
	}); err != nil {
		return nil, err
	}
	if c.onWorkspaceSwitched != nil {
		c.onWorkspaceSwitched()
	}
	c.emitter.Emit("workspace:switched", ws)
	return ws, nil
}

func (c *WorkspaceController) RenameWorkspace(workspaceID, newName string) error {
	return c.RenameWorkspaceFrom("", workspaceID, newName)
}

func (c *WorkspaceController) RenameWorkspaceFrom(originID, workspaceID, newName string) error {
	if c.workspaceMgr == nil {
		return fmt.Errorf("workspace manager not initialized")
	}
	if err := c.workspaceMgr.RenameFrom(originID, workspaceID, newName); err != nil {
		return err
	}
	c.emitter.Emit("workspace:renamed", c.workspaceMgr.Active())
	return nil
}

func (c *WorkspaceController) DeleteWorkspace(workspaceID string) error {
	if c.workspaceMgr == nil {
		return fmt.Errorf("workspace manager not initialized")
	}
	if err := c.workspaceMgr.Delete(workspaceID); err != nil {
		return err
	}
	c.emitter.Emit("workspace:deleted", workspaceID)
	return nil
}

func (c *WorkspaceController) DeleteConfirmedWorkspace(originID string, selection workspace.WorkspaceDeletion) error {
	if c.workspaceMgr == nil {
		return fmt.Errorf("workspace manager not initialized")
	}
	if err := c.workspaceMgr.DeleteConfirmed(originID, selection); err != nil {
		return err
	}
	c.emitter.Emit("workspace:deleted", selection.ID)
	return nil
}

func (c *WorkspaceController) SaveWorkspace() error {
	if c.workspaceMgr == nil {
		return fmt.Errorf("workspace manager not initialized")
	}
	return c.workspaceMgr.Save()
}

func (c *WorkspaceController) AddWorkspaceTab(tab workspace.Tab) (*workspace.Workspace, error) {
	if c.workspaceMgr == nil {
		return nil, fmt.Errorf("workspace manager not initialized")
	}
	if err := c.workspaceMgr.AddTab(tab); err != nil {
		return nil, err
	}
	ws := c.workspaceMgr.Active()
	c.emitter.Emit("workspace:tab_added", ws)
	return ws, nil
}

func (c *WorkspaceController) RemoveWorkspaceTab(tabID string) (*workspace.Workspace, error) {
	if c.workspaceMgr == nil {
		return nil, fmt.Errorf("workspace manager not initialized")
	}
	if err := c.workspaceMgr.RemoveTab(tabID); err != nil {
		return nil, err
	}
	ws := c.workspaceMgr.Active()
	c.emitter.Emit("workspace:tab_removed", ws)
	return ws, nil
}

func (c *WorkspaceController) SetActiveWorkspaceTab(tabID string) error {
	if c.workspaceMgr == nil {
		return fmt.Errorf("workspace manager not initialized")
	}
	if err := c.workspaceMgr.SetActiveTab(tabID); err != nil {
		return err
	}
	// O evento carrega uma reconciliação do estado atual, já carimbada pelo
	// Manager. Não é uma auditoria da operação nem depende do tabID isolado.
	c.emitter.Emit("workspace:tab_activated", c.workspaceMgr.Active())
	return nil
}

// SetActiveWorkspaceTabForWorkspace seleciona uma aba somente no workspace
// explicitamente capturado pelo caller e publica o snapshot resultante.
func (c *WorkspaceController) SetActiveWorkspaceTabForWorkspace(ctx context.Context, workspaceID, tabID string) (*workspace.Workspace, error) {
	if c.workspaceMgr == nil {
		return nil, fmt.Errorf("workspace manager not initialized")
	}
	ws, err := c.workspaceMgr.SetActiveWorkspaceTabForWorkspace(ctx, workspaceID, tabID)
	if err != nil {
		return nil, err
	}
	c.emitter.Emit("workspace:tab_activated", ws)
	return ws, nil
}

func (c *WorkspaceController) UpdateWorkspaceTab(tabID string, updates map[string]any) error {
	if c.workspaceMgr == nil {
		return fmt.Errorf("workspace manager not initialized")
	}
	return c.workspaceMgr.UpdateTab(tabID, updates)
}

func (c *WorkspaceController) ReorderWorkspaceTabs(orderedIDs []string) error {
	if c.workspaceMgr == nil {
		return fmt.Errorf("workspace manager not initialized")
	}
	return c.workspaceMgr.ReorderTabs(orderedIDs)
}

func (c *WorkspaceController) MoveWorkspaceTabTo(tabID, targetWorkspaceID string) (*workspace.Workspace, error) {
	if c.workspaceMgr == nil {
		return nil, fmt.Errorf("workspace manager not initialized")
	}
	if err := c.workspaceMgr.MoveTabToWorkspace(tabID, targetWorkspaceID); err != nil {
		return nil, err
	}
	ws := c.workspaceMgr.Active()
	c.emitter.Emit("workspace:tab_removed", ws)
	return ws, nil
}

func (c *WorkspaceController) ExportWorkspace() (string, error) {
	if c.workspaceMgr == nil {
		return "", fmt.Errorf("workspace manager not initialized")
	}
	data, err := c.workspaceMgr.ExportWorkspace()
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (c *WorkspaceController) ImportWorkspace(ctx context.Context, yamlData, directory string) (*workspace.Workspace, error) {
	if c.workspaceMgr == nil {
		return nil, fmt.Errorf("workspace manager not initialized")
	}
	userID, _ := userctx.UserIDFromContext(ctx)
	sessionID, _ := userctx.SessionIDFromContext(ctx)
	ws, err := c.workspaceMgr.ImportWorkspace([]byte(yamlData), directory)
	if err != nil {
		var recovery *workspace.CreationRegistrationError
		if errors.As(err, &recovery) && c.emitter != nil && userID != "" && sessionID != "" {
			c.emitter.Emit("workspace:creation-recovery", workspace.CreationRecoveryEvent{UserID: userID, SessionID: sessionID, Path: recovery.Path})
		}
		return nil, err
	}
	c.emitter.Emit("workspace:created", ws)
	return ws, nil
}

// SelectWorkspaceDirectory não escreve arquivos nem altera o workspace ativo.
func (c *WorkspaceController) SelectWorkspaceDirectory() (string, error) {
	if c.dialog == nil {
		return "", fmt.Errorf("directory dialog unavailable")
	}
	return c.dialog.OpenDirectoryDialog()
}
