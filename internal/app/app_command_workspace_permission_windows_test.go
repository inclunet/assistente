//go:build windows

package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"assistente/internal/workspace"
)

func TestWorkspaceCommandReportsPersistencePermissionFailure(t *testing.T) {
	a := readyCommandProduct(t)
	emitter := &testEmitter{}
	a.emitter = emitter
	p := a.commandProduct.Load()
	id := a.workspaceMgr.ActiveID()
	reservation := beginUICommand(t, a, commandWorkspaceTabChatCreateID)
	handoff := takeUICommandFor(t, a, reservation.Ticket, commandWorkspaceTabChatCreateID)
	path := filepath.Join(a.workspaceMgr.ActivePath(), ".assistente", "workspace.yaml")
	if err := os.Chmod(path, 0444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0644) })
	err := a.CommitWorkspaceTabCommand(reservation.Ticket, handoff.HandoffID)
	if !errors.Is(err, workspace.ErrWorkspaceWritePermission) {
		t.Fatalf("expected permission error, got %v", err)
	}
	events := emitter.find("workspace:write_permission_failed")
	if len(events) != 1 {
		t.Fatalf("events: %+v", events)
	}
	data, ok := events[0].data.(map[string]string)
	if !ok || data["workspaceId"] != id || data["userId"] != p.principal.UserID || data["sessionId"] != p.principal.SessionID {
		t.Fatalf("payload: %+v", events[0].data)
	}
}

func TestUnrelatedPermissionFailureDoesNotReportWorkspace(t *testing.T) {
	a := readyCommandProduct(t)
	emitter := &testEmitter{}
	a.emitter = emitter
	a.reportWorkspaceWriteFailure(a.commandProduct.Load(), &commandUIRun{}, os.ErrPermission)
	if events := emitter.find("workspace:write_permission_failed"); len(events) != 0 {
		t.Fatalf("unexpected events: %+v", events)
	}
}
