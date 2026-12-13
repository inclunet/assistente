package wails

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// EmitterAdapter implementa ports.Emitter delegando para runtime.EventsEmit.
type EmitterAdapter struct {
	ctx context.Context
}

// NewEmitterAdapter cria um EmitterAdapter a partir do contexto Wails.
func NewEmitterAdapter(ctx context.Context) *EmitterAdapter {
	return &EmitterAdapter{ctx: ctx}
}

// SetContext atualiza o contexto Wails (chamado em OnDomReady/OnStartup).
func (e *EmitterAdapter) SetContext(ctx context.Context) {
	e.ctx = ctx
}

// Emit emite um evento para o frontend via Wails runtime.
func (e *EmitterAdapter) Emit(event string, data any) {
	runtime.EventsEmit(e.ctx, event, data)
}

// PrepareEditorClose waits for the webview to flush the editor before removing its tab.
func (e *EmitterAdapter) PrepareEditorClose(ctx context.Context, workspaceID, tabID, sessionID string) (func(), error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return nil, err
	}
	token := id.String()
	started := make(chan struct{}, 1)
	stopStarted := runtime.EventsOn(e.ctx, "workspace:editor_close_started:"+token, func(...interface{}) {
		select {
		case started <- struct{}{}:
		default:
		}
	})
	defer stopStarted()
	ready := make(chan bool, 1)
	unsubscribe := runtime.EventsOn(e.ctx, "workspace:editor_close_ready:"+token, func(args ...interface{}) {
		var ok bool
		if len(args) == 1 {
			ok, _ = args[0].(bool)
		}
		select {
		case ready <- ok:
		default:
		}
	})
	defer unsubscribe()
	release := func() { e.Emit("workspace:editor_close_finished:"+token, nil) }
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	unavailable := timer.C
	e.Emit("workspace:prepare_editor_close", map[string]string{"workspaceId": workspaceID, "sessionId": sessionID, "tabId": tabID, "requestId": token})
	for {
		select {
		case <-started:
			unavailable = nil // Once acknowledged, wait for the actual write.
		case ok := <-ready:
			if ok {
				return release, nil
			}
			release()
			return nil, errors.New("editor changes could not be saved")
		case <-unavailable:
			release()
			return nil, errors.New("editor did not acknowledge close")
		case <-ctx.Done():
			release()
			return nil, ctx.Err()
		}
	}
}
