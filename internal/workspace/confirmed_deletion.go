package workspace

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

var errWorkspaceDeletionChanged = errors.New("workspace changed since confirmation was requested")

type deletionDocument struct {
	present bool
	digest  [sha256.Size]byte
}

// WorkspaceDeletion binds a confirmation to one registered workspace and to
// the exact configuration document that was present when it was requested.
type WorkspaceDeletion struct {
	ID, Name, Path string
	document       deletionDocument
}

func (m *Manager) checkMutationOriginLocked(ctx context.Context, originID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if originID != "" && (m.active == nil || m.active.ID != originID) {
		return errors.New("originating workspace changed")
	}
	return nil
}

func (m *Manager) CaptureDeletion(ctx context.Context, originID, workspaceID string) (WorkspaceDeletion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.checkMutationOriginLocked(ctx, originID); err != nil {
		return WorkspaceDeletion{}, err
	}
	if m.active != nil && m.active.ID == workspaceID {
		return WorkspaceDeletion{}, errors.New("cannot delete the active workspace")
	}
	idx, err := m.loadIndex()
	if err != nil {
		return WorkspaceDeletion{}, err
	}
	for _, entry := range idx.Workspaces {
		if entry.ID != workspaceID {
			continue
		}
		if m.active != nil && sameWorkspaceDirectory(entry.Path, m.activePath) {
			return WorkspaceDeletion{}, errors.New("cannot delete the active workspace directory")
		}
		document, err := readDeletionDocument(filepath.Join(entry.Path, assistenteDir, workspaceFile))
		if err != nil {
			return WorkspaceDeletion{}, err
		}
		return WorkspaceDeletion{ID: entry.ID, Name: entry.Name, Path: entry.Path, document: document}, ctx.Err()
	}
	return WorkspaceDeletion{}, fmt.Errorf("workspace not found: %s", workspaceID)
}

func (m *Manager) DeleteConfirmed(ctx context.Context, originID string, selection WorkspaceDeletion) error {
	return m.deleteWorkspace(ctx, originID, selection.ID, &selection)
}

func readDeletionDocument(path string) (deletionDocument, error) {
	payload, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return deletionDocument{}, nil
	}
	if err != nil {
		return deletionDocument{}, err
	}
	return deletionDocument{present: true, digest: sha256.Sum256(payload)}, nil
}

func restoreWorkspaceDeletion(path, backup string, renamed bool, cause error) error {
	if !renamed {
		return cause
	}
	if err := publishNewWorkspaceDocument(backup, path); err != nil {
		return errors.Join(cause, fmt.Errorf("restore workspace document; backup preserved at %s: %w", backup, err))
	}
	return cause
}
