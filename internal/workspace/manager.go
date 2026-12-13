package workspace

import (
	"assistente/internal/logging"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"assistente/internal/configdir"
	"assistente/internal/database"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
)

const (
	assistenteDir = ".assistente"
	workspaceFile = "workspace.yaml"
	indexFile     = "index.yaml"
	workspacesDir = "workspaces"
)

// ErrMigrationSaveFailed indicates that a workspace was loaded and migrated
// in memory, but persisting the migrated version to disk failed.
// The returned *Workspace is still usable; only the on-disk state is stale.
var ErrMigrationSaveFailed = errors.New("workspace migration save failed")

// isValidUUIDv7 checks if a string is a valid UUIDv7 with RFC 4122 variant.
func isValidUUIDv7(s string) bool {
	parsed, err := uuid.Parse(s)
	return err == nil && parsed.Version() == 7 && parsed.Variant() == uuid.RFC4122
}

// Manager gerencia workspaces: CRUD, persistência YAML e índice global.
type Manager struct {
	indexDB     func() *gorm.DB
	indexClient string
	mu          sync.RWMutex
	snapshotState
	active                *Workspace
	defaultProfile        string // projeção em memória do padrão do aplicativo; nunca persistida no workspace
	activePath            string // diretório base do workspace ativo (contém .assistente/)
	homeDir               string // ~/.assistente/
	activeMigrationFailed bool   // true se o workspace ativo falhou ao salvar migração
	commandEpoch          uint64 // época monotônica das mutações semânticas observáveis
	startupFallback       bool
	startupBlockedPath    string
	checkStartupWritable  func(string) error // opcional para testes
}

// NewManager cria um novo workspace manager.
// homeDir é o diretório ~/.assistente/ (onde ficam workspaces avulsos e o índice).
func NewManager(homeDir string, indexDB func() *gorm.DB) *Manager {
	return &Manager{
		indexDB:       indexDB,
		homeDir:       homeDir,
		snapshotState: snapshotState{snapshotEpoch: newSnapshotEpoch()},
	}
}

// replaceActiveLocked troca o workspace ativo e registra a troca semântica
// como uma única mutação atômica. O chamador já deve possuir m.mu.
func (m *Manager) replaceActiveLocked(ws *Workspace, path string) {
	before, beforeValid := m.commandMutationFingerprintLocked()
	m.active = ws
	m.activePath = path
	after, afterValid := m.commandMutationFingerprintLocked()
	if beforeValid != afterValid || (beforeValid && before != after) {
		m.commandMutationEpochLocked()
	}
}

// Initialize carrega ou cria o workspace conforme a lógica de resolução da AEP.
// workDir é o diretório de trabalho atual (pode ser vazio para abrir sem diretório).
func (m *Manager) Initialize(workDir string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.startupFallback = false
	m.startupBlockedPath = ""
	explicitWorkspace := workDir != ""
	if err := m.importLegacyIndex(); err != nil {
		return fmt.Errorf("workspace index: %w", err)
	}
	defaultWorkspace := false
	preserveLastOpened := ""
	if workDir == "" {
		index, err := m.loadIndex()
		if err != nil {
			return err
		}
		for _, entry := range index.Workspaces {
			if entry.ID != index.LastOpened {
				continue
			}
			document := filepath.Join(entry.Path, assistenteDir, workspaceFile)
			if _, err := os.Stat(document); err == nil {
				check := m.checkStartupWritable
				if check == nil {
					check = checkWorkspaceWritable
				}
				if err := check(entry.Path); err != nil {
					if !isWorkspacePermissionError(err) || sameWorkspaceDirectory(entry.Path, filepath.Dir(m.homeDir)) {
						return fmt.Errorf("last workspace write check: %w", err)
					}
					preserveLastOpened = index.LastOpened
					m.startupFallback = true
					m.startupBlockedPath = entry.Path
				} else {
					workDir = entry.Path
				}
			} else if errors.Is(err, os.ErrPermission) && !sameWorkspaceDirectory(entry.Path, filepath.Dir(m.homeDir)) {
				preserveLastOpened = index.LastOpened
				m.startupFallback = true
				m.startupBlockedPath = entry.Path
			} else if !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("last workspace: %w", err)
			} else {
				preserveLastOpened = index.LastOpened
			}
			break
		}
		if workDir == "" {
			workDir = filepath.Dir(m.homeDir)
			defaultWorkspace = true
		}
	}
	absolute, err := filepath.Abs(workDir)
	if err != nil {
		return err
	}
	workDir = absolute
	document := filepath.Join(workDir, assistenteDir, workspaceFile)
	if defaultWorkspace || explicitWorkspace {
		if _, err := os.Stat(document); err == nil {
			check := m.checkStartupWritable
			if check == nil {
				check = checkWorkspaceWritable
			}
			if err := check(workDir); err != nil {
				return fmt.Errorf("workspace write check: %w", err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("workspace: %w", err)
		}
	}
	ws, err := m.loadWorkspaceFile(document)
	if err != nil && !errors.Is(err, ErrMigrationSaveFailed) {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("load workspace %s: %w", document, err)
		}
		name := filepath.Base(workDir)
		if defaultWorkspace {
			name = "Default"
		}
		ws = m.newWorkspace(name)
		if err := m.createWorkspaceDocument(ws, workDir); err != nil {
			return err
		}
		if defaultWorkspace || explicitWorkspace {
			check := m.checkStartupWritable
			if check == nil {
				check = checkWorkspaceWritable
			}
			if err := check(workDir); err != nil {
				return fmt.Errorf("workspace write check: %w", err)
			}
		}
	}
	m.activeMigrationFailed = errors.Is(err, ErrMigrationSaveFailed)
	if err := m.touchIndexPreservingLast(ws, workDir, preserveLastOpened); err != nil {
		return err
	}
	m.replaceActiveLocked(ws, workDir)
	m.migrateAllWorkspacesAndCleanupRemap()
	return nil
}

// checkWorkspaceWritable verifica os locais usados para artefatos e para a
// substituição do documento sem alterar o conteúdo do workspace existente.
func checkWorkspaceWritable(base string) error {
	for _, dir := range []string{base, filepath.Join(base, assistenteDir)} {
		f, err := os.CreateTemp(dir, ".assistente-write-check-*")
		if err != nil {
			return err
		}
		name := f.Name()
		closeErr := f.Close()
		removeErr := os.Remove(name)
		if closeErr != nil {
			return closeErr
		}
		if removeErr != nil {
			return removeErr
		}
	}
	f, err := os.OpenFile(filepath.Join(base, assistenteDir, workspaceFile), os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	return f.Close()
}

// createWorkspaceDocument publica somente um documento novo; uma pasta já
// vinculada nunca tem seu workspace sobrescrito pela criação.
func (m *Manager) createWorkspaceDocument(ws *Workspace, directory string) error {
	return m.createWorkspaceDocumentContext(context.Background(), ws, directory)
}

func (m *Manager) createWorkspaceDocumentContext(ctx context.Context, ws *Workspace, directory string) error {
	path := filepath.Join(directory, assistenteDir, workspaceFile)
	data, err := yaml.Marshal(ws)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".workspace-*")
	if err != nil {
		return err
	}
	defer func() { _ = file.Close(); _ = os.Remove(file.Name()) }()
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Publica bytes completos sem substituir um criador concorrente.
	return publishNewWorkspaceDocument(file.Name(), path)
}

// Active retorna o workspace ativo (pode ser nil antes de Initialize).
func (m *Manager) Active() *Workspace {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cloneActiveSnapshotLocked(m.active)
}

// ActiveID retorna apenas a identidade do workspace ativo, sem copiar o
// estado completo. É apropriado para checks quentes de dependências.
func (m *Manager) ActiveID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.active == nil {
		return ""
	}
	return m.active.ID
}

// cloneWorkspace cria uma cópia independente para APIs de leitura. O
// chamador controla o lock; esta função não adquire mutex.
func cloneWorkspace(source *Workspace) *Workspace {
	if source == nil {
		return nil
	}
	cloned := *source
	cloned.Tabs.Items = make([]Tab, len(source.Tabs.Items))
	for i, tab := range source.Tabs.Items {
		cloned.Tabs.Items[i] = cloneTab(tab)
	}
	return &cloned
}

// ActivePath retorna o diretório base do workspace ativo.
func (m *Manager) ActivePath() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.activePath
}

// Save persiste o workspace ativo em disco.
func (m *Manager) Save() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.active == nil {
		return fmt.Errorf("no active workspace")
	}

	m.active.LastUsed = time.Now()
	return m.saveWorkspace(m.active, m.activePath)
}

// List retorna todos os workspaces conhecidos no índice.
func (m *Manager) List() ([]WorkspaceInfo, error) {
	return m.ListContext(context.Background())
}

func (m *Manager) ListContext(ctx context.Context) ([]WorkspaceInfo, error) {
	return m.workspaceInfos(ctx, "")
}

// GetInfo reads the matching entry only, leaving unrelated volumes untouched.
func (m *Manager) GetInfo(ctx context.Context, workspaceID string) (WorkspaceInfo, error) {
	if workspaceID == "" {
		return WorkspaceInfo{}, errors.New("workspace ID is required")
	}
	infos, err := m.workspaceInfos(ctx, workspaceID)
	if err != nil {
		return WorkspaceInfo{}, err
	}
	if len(infos) == 0 {
		return WorkspaceInfo{}, errors.New("workspace not found")
	}
	return infos[0], nil
}

func (m *Manager) workspaceInfos(ctx context.Context, workspaceID string) ([]WorkspaceInfo, error) {
	m.mu.Lock()
	idx, err := m.loadIndex()
	activeID, blockedPath := "", m.startupBlockedPath
	var activeTabs int
	if m.active != nil {
		activeID = m.active.ID
		activeTabs = len(m.active.Tabs.Items)
	}
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}

	// Known workspaces can be on removable or network volumes. Read their
	// metadata outside the manager lock so they cannot stall desktop state.
	var result []WorkspaceInfo
	for _, entry := range idx.Workspaces {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if workspaceID != "" && entry.ID != workspaceID {
			continue
		}
		info := WorkspaceInfo{
			ID:       entry.ID,
			Name:     entry.Name,
			Path:     entry.Path,
			IsActive: activeID == entry.ID,
		}

		if info.IsActive {
			info.TabCount = activeTabs
		} else if blockedPath == "" || !sameWorkspaceDirectory(entry.Path, blockedPath) {
			wsPath := filepath.Join(entry.Path, assistenteDir, workspaceFile)
			if ws, err := readWorkspaceDocument(wsPath); err == nil && ws.ID == entry.ID {
				info.TabCount = len(ws.Tabs.Items)
			}
		}

		result = append(result, info)
		if workspaceID != "" {
			break
		}
	}

	return result, ctx.Err()
}

// Switch alterna para outro workspace pelo ID.
func (m *Manager) Switch(workspaceID string) (*Workspace, error) {
	return m.SwitchFrom(context.Background(), "", workspaceID, nil)
}

// SwitchFrom checks the originating workspace under the same lock as the switch.
func (m *Manager) SwitchFrom(ctx context.Context, originID, workspaceID string, preparedEditors map[string]bool) (*Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.checkMutationOriginLocked(ctx, originID); err != nil {
		return nil, err
	}

	if preparedEditors != nil && m.active != nil {
		for _, tab := range m.active.Tabs.Items {
			if tab.Type == TabTypeEditor && !preparedEditors[tab.ID] {
				return nil, errors.New("an editor was opened before the workspace switch")
			}
		}
	}
	idx, err := m.loadIndex()
	if err != nil {
		return nil, fmt.Errorf("failed to load index: %w", err)
	}

	for _, entry := range idx.Workspaces {
		if entry.ID == workspaceID {
			check := m.checkStartupWritable
			if check == nil {
				check = checkWorkspaceWritable
			}
			if err := check(entry.Path); err != nil {
				return nil, fmt.Errorf("workspace is not writable: %w", err)
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			wsPath := filepath.Join(entry.Path, assistenteDir, workspaceFile)
			ws, err := m.loadWorkspaceFileWithID(ctx, wsPath, workspaceID)
			if err != nil && !errors.Is(err, ErrMigrationSaveFailed) {
				return nil, fmt.Errorf("failed to load workspace %s: %w", workspaceID, err)
			}

			if m.active != nil {
				if m.active.ID == workspaceID && sameWorkspaceDirectory(m.activePath, entry.Path) {
					// A failed write can leave the active workspace ahead of disk.
					// The validated document identifies the destination only.
					ws = m.active
				}
				m.active.LastUsed = time.Now()
				if err := m.saveWorkspaceContext(ctx, m.active, m.activePath); err != nil && originID != "" {
					return nil, fmt.Errorf("failed to save originating workspace: %w", err)
				}
			}

			// Atualiza last_opened no índice
			idx.LastOpened = workspaceID
			if err := m.saveIndexWithTimeout(ctx, idx); err != nil {
				return nil, err
			}
			m.replaceActiveLocked(ws, entry.Path)
			m.startupFallback = false
			if sameWorkspaceDirectory(entry.Path, m.startupBlockedPath) {
				m.startupBlockedPath = ""
			}

			return m.cloneActiveSnapshotLocked(ws), nil
		}
	}

	return nil, fmt.Errorf("workspace not found: %s", workspaceID)
}

// Rename renomeia a entrada selecionada sem trocar o workspace ativo.
func (m *Manager) Rename(workspaceID, newName string) error {
	return m.RenameFrom(context.Background(), "", workspaceID, newName)
}

// RenameFrom checks the originating workspace under the same lock as the rename.
func (m *Manager) RenameFrom(ctx context.Context, originID, workspaceID, newName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.checkMutationOriginLocked(ctx, originID); err != nil {
		return err
	}
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return fmt.Errorf("name cannot be empty")
	}
	index, err := m.loadIndex()
	if err != nil {
		return err
	}
	for i, entry := range index.Workspaces {
		if entry.ID != workspaceID {
			continue
		}
		ws, err := m.loadWorkspaceFileWithID(ctx, filepath.Join(entry.Path, assistenteDir, workspaceFile), workspaceID)
		if err != nil {
			return err
		}
		if m.active != nil && m.active.ID == workspaceID {
			ws = cloneWorkspace(m.active)
		}
		previous := cloneWorkspace(ws)
		ws.Name = newName
		if err := m.saveWorkspaceForCommand(ctx, ws, entry.Path); err != nil {
			return err
		}
		index.Workspaces[i].Name = newName
		if err := m.saveIndexWithTimeout(ctx, index); err != nil {
			return errors.Join(err, m.saveWorkspaceForCommand(context.Background(), previous, entry.Path))
		}
		if m.active != nil && m.active.ID == workspaceID {
			m.active.Name = newName
		}
		return nil
	}
	return fmt.Errorf("workspace not found: %s", workspaceID)
}

// Delete remove um workspace pelo ID (não pode ser o ativo).
func (m *Manager) Delete(workspaceID string) error {
	return m.deleteWorkspace(context.Background(), "", workspaceID, nil)
}

func (m *Manager) deleteWorkspace(ctx context.Context, originID, workspaceID string, expected *WorkspaceDeletion) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.checkMutationOriginLocked(ctx, originID); err != nil {
		return err
	}

	if m.active != nil && m.active.ID == workspaceID {
		return fmt.Errorf("cannot delete the active workspace")
	}

	idx, err := m.loadIndex()
	if err != nil {
		return err
	}

	var newEntries []IndexEntry
	var deletePath string
	for _, entry := range idx.Workspaces {
		if entry.ID == workspaceID {
			if expected != nil && (entry.Path != expected.Path || entry.Name != expected.Name) {
				return errWorkspaceDeletionChanged
			}
			deletePath = entry.Path
			continue
		}
		newEntries = append(newEntries, entry)
	}

	if deletePath == "" {
		return fmt.Errorf("workspace not found: %s", workspaceID)
	}

	idx.Workspaces = newEntries
	if idx.LastOpened == workspaceID {
		idx.LastOpened = ""
	}
	// Remove workspace.yaml (mas não o diretório inteiro, pode ter outros arquivos)
	wsFile := filepath.Join(deletePath, assistenteDir, workspaceFile)
	if m.active != nil && sameWorkspaceDirectory(deletePath, m.activePath) {
		return fmt.Errorf("cannot delete the active workspace directory")
	}
	if document, readErr := readWorkspaceDocument(wsFile); readErr == nil && document.ID != workspaceID {
		return fmt.Errorf("workspace document identity changed")
	} else if readErr != nil && !os.IsNotExist(readErr) {
		return readErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	backup := wsFile + ".removing-" + generateID()
	renamed := false
	if err := os.Rename(wsFile, backup); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		renamed = true
	}
	if expected != nil {
		if renamed != expected.document.present {
			return restoreWorkspaceDeletion(wsFile, backup, renamed, errWorkspaceDeletionChanged)
		}
		if renamed {
			document, err := readDeletionDocument(backup)
			if err != nil || document != expected.document {
				return restoreWorkspaceDeletion(wsFile, backup, true, errors.Join(errWorkspaceDeletionChanged, err))
			}
		}
	}
	if err := m.saveIndexWithTimeout(ctx, idx); err != nil {
		return restoreWorkspaceDeletion(wsFile, backup, renamed, err)
	}
	if renamed {
		if err := os.Remove(backup); err != nil {
			logging.Warnf(context.Background(), "workspace.manager", "Workspace removido do índice; cópia residual preservada em %s: %v", backup, err)
		}
	}

	return nil
}

// SetDefaultProfile publica a projeção do padrão do aplicativo.
// Não altera workspace.yaml nem depende de haver workspace ativo.
func (m *Manager) SetDefaultProfile(profileSlug string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.defaultProfile != profileSlug {
		m.defaultProfile = profileSlug
		m.commandMutationEpochLocked()
		return true
	}
	return false
}

// === Tab operations ===

// findDuplicateTab verifica se já existe uma aba equivalente no workspace ativo.
// Dedup por conversationId (chat) ou por state key (editor/terminal/tasklist).
func (m *Manager) findDuplicateTab(tab *Tab) *Tab {
	switch tab.Type {
	case TabTypeChat:
		if tab.ConversationID != "" {
			return m.active.FindTabByConversation(tab.ConversationID)
		}
	case TabTypeEditor:
		if fp, ok := tab.State["filePath"].(string); ok && fp != "" {
			return m.active.FindTabByState(TabTypeEditor, "filePath", fp)
		}
	case TabTypeTerminal:
		if sid, ok := tab.State["sessionId"].(string); ok && sid != "" {
			return m.active.FindTabByState(TabTypeTerminal, "sessionId", sid)
		}
	case TabTypeTasklist:
		if tid, ok := tab.State["tasklistId"].(string); ok && tid != "" {
			return m.active.FindTabByState(TabTypeTasklist, "tasklistId", tid)
		}
	}
	return nil
}

// AddTab adiciona uma aba ao workspace ativo.
func (m *Manager) AddTab(tab Tab) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.active == nil {
		return fmt.Errorf("no active workspace")
	}

	if err := tab.Validate(); err != nil {
		return err
	}
	// O workspace não pode manter aliases para objetos mutáveis do caller.
	tab = cloneTab(tab)
	if err := m.addTabLocked(tab); err != nil {
		return err
	}
	return m.saveWorkspace(m.active, m.activePath)
}

// addTabLocked aplica a mutação de aba ao workspace ativo. O chamador deve
// possuir m.mu e já ter validado/desanexado tab; persistência fica a cargo do
// chamador para permitir operações transacionais sobre um clone.
func (m *Manager) addTabLocked(tab Tab) error {
	if m.active == nil {
		return fmt.Errorf("no active workspace")
	}

	// Regra: no máximo 1 aba por conteúdo por workspace
	if existing := m.findDuplicateTab(&tab); existing != nil {
		// Já existe — ativa essa aba em vez de criar duplicata
		if m.active.Tabs.Active != existing.ID {
			m.active.Tabs.Active = existing.ID
			m.commandMutationEpochLocked()
		}
		return nil
	}

	// Posição no final se não especificada
	if tab.Position == 0 && len(m.active.Tabs.Items) > 0 {
		tab.Position = len(m.active.Tabs.Items)
	}

	m.active.Tabs.Items = append(m.active.Tabs.Items, tab)
	m.active.Tabs.Active = tab.ID
	m.commandMutationEpochLocked()

	return nil
}

// RemoveTab remove uma aba do workspace ativo.
func (m *Manager) RemoveTab(tabID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.active == nil {
		return fmt.Errorf("no active workspace")
	}
	if err := m.removeTabLocked(tabID); err != nil {
		return err
	}
	m.commandMutationEpochLocked()

	return m.saveWorkspace(m.active, m.activePath)
}

// SetActiveTab define a aba ativa.
func (m *Manager) SetActiveTab(tabID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.active == nil {
		return fmt.Errorf("no active workspace")
	}

	if m.active.FindTab(tabID) == nil {
		return fmt.Errorf("tab not found: %s", tabID)
	}
	if m.active.Tabs.Active != tabID {
		m.active.Tabs.Active = tabID
		m.commandMutationEpochLocked()
	}
	return m.saveWorkspace(m.active, m.activePath)
}

// UpdateTab atualiza campos de uma aba (título, estado, etc.).
//
// state é merge (patch): chaves fornecidas são adicionadas/sobrescritas, chaves omitidas
// permanecem inalteradas. Para remover uma chave de state, defina-a como nil — o caller
// pode então limpar nils antes de persistir se necessário. Esse comportamento é intencional
// para evitar que updates parciais (ex.: salvar filePath) apaguem o restante do state.
func (m *Manager) UpdateTab(tabID string, updates map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.active == nil {
		return fmt.Errorf("no active workspace")
	}
	if expected, present := updates["expected_workspace_id"]; present {
		id, ok := expected.(string)
		if !ok || id == "" || id != m.active.ID {
			return errors.New("originating workspace changed")
		}
	}

	tab := m.active.FindTab(tabID)
	if tab == nil {
		return fmt.Errorf("tab not found: %s", tabID)
	}
	previousTab := cloneTab(*tab)

	if title, ok := updates["title"].(string); ok {
		tab.Title = title
	}
	if convID, ok := updates["conversation_id"].(string); ok {
		// Only accept valid UUIDv7; legacy numeric strings and other UUID versions are discarded.
		if isValidUUIDv7(convID) {
			tab.ConversationID = convID
		} else {
			tab.ConversationID = ""
		}
	} else if _, ok := updates["conversation_id"].(float64); ok {
		// Legacy numeric conversation_id — discard (post-UUIDv7 migration, numeric IDs are invalid).
		tab.ConversationID = ""
	}
	if state, ok := updates["state"].(map[string]any); ok {
		if tab.State == nil {
			tab.State = make(map[string]any)
		}
		for k, v := range state {
			if v == nil {
				delete(tab.State, k)
			} else {
				tab.State[k] = cloneWorkspaceValue(v)
			}
		}
	}
	if model, exists := updates["model_override"]; exists {
		tab.ModelProvider, _ = updates["model_provider"].(string)
		switch value := model.(type) {
		case nil:
			tab.ModelOverride = ""
			tab.ModelProvider = ""
		case string:
			tab.ModelOverride = value
		default:
			*tab = previousTab
			return fmt.Errorf("modelo da aba inválido")
		}
	}

	if err := tab.Validate(); err != nil {
		*tab = previousTab
		return err
	}

	if err := m.saveWorkspace(m.active, m.activePath); err != nil {
		*tab = previousTab
		return err
	}
	if commandTabSemanticallyChanged(&previousTab, tab) {
		m.commandMutationEpochLocked()
	}
	return nil
}

func cloneTab(tab Tab) Tab {
	if tab.State != nil {
		tab.State = cloneWorkspaceMap(tab.State)
	}
	return tab
}

func cloneWorkspaceMap(source map[string]any) map[string]any {
	cloned := make(map[string]any, len(source))
	for key, value := range source {
		cloned[key] = cloneWorkspaceValue(value)
	}
	return cloned
}

// cloneWorkspaceValue desanexa os contêineres mutáveis aceitos em State e
// State, preservando seus tipos concretos para não alterar o YAML.
func cloneWorkspaceValue(value any) any {
	if value == nil {
		return nil
	}
	return cloneWorkspaceReflect(reflect.ValueOf(value)).Interface()
}

func cloneWorkspaceReflect(value reflect.Value) reflect.Value {
	switch value.Kind() {
	case reflect.Interface:
		if value.IsNil() {
			return reflect.Zero(value.Type())
		}
		cloned := cloneWorkspaceReflect(value.Elem())
		wrapped := reflect.New(value.Type()).Elem()
		wrapped.Set(cloned)
		return wrapped
	case reflect.Map:
		if value.IsNil() {
			return reflect.Zero(value.Type())
		}
		cloned := reflect.MakeMapWithSize(value.Type(), value.Len())
		for _, key := range value.MapKeys() {
			cloned.SetMapIndex(key, cloneWorkspaceReflect(value.MapIndex(key)))
		}
		return cloned
	case reflect.Slice:
		if value.IsNil() {
			return reflect.Zero(value.Type())
		}
		cloned := reflect.MakeSlice(value.Type(), value.Len(), value.Len())
		for i := 0; i < value.Len(); i++ {
			cloned.Index(i).Set(cloneWorkspaceReflect(value.Index(i)))
		}
		return cloned
	default:
		return value
	}
}

// ValidateTabConversation confirma o alvo antes de abrir uma decisão. A
// atualização revalida sob lock próprio depois da resposta.
func (m *Manager) ValidateTabConversation(tabID, conversationID string) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.validateTabConversationLocked(tabID, conversationID)
}

func (m *Manager) validateTabConversationLocked(tabID, conversationID string) error {
	if m.active == nil {
		return fmt.Errorf("no active workspace")
	}
	tabID = strings.TrimSpace(tabID)
	conversationID = strings.TrimSpace(conversationID)
	tab := m.active.FindTab(tabID)
	if tab == nil {
		return fmt.Errorf("tab not found: %s", tabID)
	}
	if strings.TrimSpace(tab.ConversationID) != conversationID {
		return fmt.Errorf("tab %s não pertence à conversa %s", tabID, conversationID)
	}
	return nil
}

// ChangeConversationProfile serializa a gravação com a admissão de comandos.
// Quando a solicitação veio de uma aba, revalida seu vínculo no mesmo lock.
func (m *Manager) ChangeConversationProfile(tabID, conversationID string, persist func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if tabID != "" {
		if err := m.validateTabConversationLocked(tabID, conversationID); err != nil {
			return err
		}
	}
	if err := persist(); err != nil {
		return err
	}
	if m.active != nil {
		for _, tab := range m.active.Tabs.Items {
			if tab.ConversationID == conversationID {
				m.commandMutationEpochLocked()
				break
			}
		}
	}
	return nil
}

// MoveTabToWorkspace move uma aba do workspace ativo para outro workspace.
func (m *Manager) MoveTabToWorkspace(tabID, targetWorkspaceID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.active == nil {
		return fmt.Errorf("no active workspace")
	}
	if m.active.ID == targetWorkspaceID {
		return fmt.Errorf("tab is already in this workspace")
	}

	// Encontra a aba no workspace ativo
	var tab *Tab
	tabIdx := -1
	for i := range m.active.Tabs.Items {
		if m.active.Tabs.Items[i].ID == tabID {
			tab = &m.active.Tabs.Items[i]
			tabIdx = i
			break
		}
	}
	if tab == nil {
		return fmt.Errorf("tab not found: %s", tabID)
	}
	tabCopy := *tab

	// Localiza o workspace alvo via índice
	idx, err := m.loadIndex()
	if err != nil {
		return fmt.Errorf("failed to load index: %w", err)
	}

	var targetPath string
	for _, entry := range idx.Workspaces {
		if entry.ID == targetWorkspaceID {
			targetPath = entry.Path
			break
		}
	}
	if targetPath == "" {
		return fmt.Errorf("target workspace not found: %s", targetWorkspaceID)
	}

	// Carrega workspace alvo
	targetWsFile := filepath.Join(targetPath, assistenteDir, workspaceFile)
	targetWs, err := m.loadWorkspaceFile(targetWsFile)
	if err != nil && !errors.Is(err, ErrMigrationSaveFailed) {
		return fmt.Errorf("failed to load target workspace: %w", err)
	}

	// Regra: no máximo 1 aba por conteúdo por workspace
	targetMgr := &Manager{active: targetWs}
	if existing := targetMgr.findDuplicateTab(&tabCopy); existing != nil {
		return fmt.Errorf("content already open in target workspace")
	}

	// Remove do workspace ativo
	m.active.Tabs.Items = append(m.active.Tabs.Items[:tabIdx], m.active.Tabs.Items[tabIdx+1:]...)
	if m.active.Tabs.Active == tabID {
		if len(m.active.Tabs.Items) > 0 {
			next := tabIdx
			if next >= len(m.active.Tabs.Items) {
				next = len(m.active.Tabs.Items) - 1
			}
			m.active.Tabs.Active = m.active.Tabs.Items[next].ID
		} else {
			m.active.Tabs.Active = ""
		}
	}
	for i := range m.active.Tabs.Items {
		m.active.Tabs.Items[i].Position = i
	}
	m.commandMutationEpochLocked()

	// Adiciona ao workspace alvo
	tabCopy.Position = len(targetWs.Tabs.Items)
	targetWs.Tabs.Items = append(targetWs.Tabs.Items, tabCopy)

	// Salva ambos
	if err := m.saveWorkspace(m.active, m.activePath); err != nil {
		return fmt.Errorf("failed to save active workspace: %w", err)
	}
	if err := m.saveWorkspace(targetWs, targetPath); err != nil {
		return fmt.Errorf("failed to save target workspace: %w", err)
	}

	return nil
}

// ReorderTabs reordena as abas conforme a lista de IDs fornecida.
func (m *Manager) ReorderTabs(orderedIDs []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.active == nil {
		return fmt.Errorf("no active workspace")
	}
	beforeIDs := make([]string, len(m.active.Tabs.Items))
	for i := range m.active.Tabs.Items {
		beforeIDs[i] = m.active.Tabs.Items[i].ID
	}

	tabMap := make(map[string]*Tab, len(m.active.Tabs.Items))
	for i := range m.active.Tabs.Items {
		tabMap[m.active.Tabs.Items[i].ID] = &m.active.Tabs.Items[i]
	}

	reordered := make([]Tab, 0, len(orderedIDs))
	for i, id := range orderedIDs {
		if t, ok := tabMap[id]; ok {
			t.Position = i
			reordered = append(reordered, *t)
			delete(tabMap, id)
		}
	}

	// Adiciona tabs que não estavam na lista (edge case)
	for _, t := range tabMap {
		t.Position = len(reordered)
		reordered = append(reordered, *t)
	}

	m.active.Tabs.Items = reordered
	if len(beforeIDs) != len(reordered) {
		m.commandMutationEpochLocked()
	} else {
		changed := false
		for i := range reordered {
			if beforeIDs[i] != reordered[i].ID {
				changed = true
				break
			}
		}
		if changed {
			m.commandMutationEpochLocked()
		}
	}
	return m.saveWorkspace(m.active, m.activePath)
}

// ExportWorkspace serializa o workspace ativo como YAML (estrutura apenas, sem conteúdo).
// Omite content_id das abas — conteúdo é local e não faz sentido em outro ambiente.
func (m *Manager) ExportWorkspace() ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.active == nil {
		return nil, fmt.Errorf("no active workspace")
	}

	exported := *m.active
	exported.Tabs.Items = make([]Tab, len(m.active.Tabs.Items))
	for i, tab := range m.active.Tabs.Items {
		exported.Tabs.Items[i] = Tab{
			ID:       tab.ID,
			Type:     tab.Type,
			Title:    tab.Title,
			Position: tab.Position,
		}
	}

	return yaml.Marshal(&exported)
}

// ImportWorkspace cria um novo workspace a partir de dados YAML exportados.
// Gera novos IDs para o workspace e todas as abas, zerando content_id (conteúdo é local).
func (m *Manager) ImportWorkspace(data []byte, directory string) (*Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var imported Workspace
	if err := yaml.Unmarshal(data, &imported); err != nil {
		return nil, fmt.Errorf("invalid workspace data: %w", err)
	}

	imported.Name = strings.TrimSpace(imported.Name)
	if imported.Name == "" {
		return nil, fmt.Errorf("name cannot be empty")
	}

	// Gera novos IDs
	ws := m.newWorkspaceBase(imported.Name)

	for _, tab := range imported.Tabs.Items {
		newTab := Tab{
			ID:       fmt.Sprintf("tab-%s", generateID()),
			Type:     tab.Type,
			Title:    tab.Title,
			Position: tab.Position,
		}
		ws.Tabs.Items = append(ws.Tabs.Items, newTab)
	}

	if len(ws.Tabs.Items) == 0 {
		defaultTab := newDefaultChatTab()
		ws.Tabs.Items = []Tab{defaultTab}
		ws.Tabs.Active = defaultTab.ID
	} else {
		ws.Tabs.Active = ws.Tabs.Items[0].ID
	}

	return m.createInDirectoryLocked(context.Background(), ws, directory)
}

// === Persistência YAML ===

func (m *Manager) newWorkspace(name string) *Workspace {
	ws := m.newWorkspaceBase(name)
	defaultTab := newDefaultChatTab()
	ws.Tabs = TabsState{
		Active: defaultTab.ID,
		Items:  []Tab{defaultTab},
	}
	return ws
}

func (m *Manager) newWorkspaceBase(name string) *Workspace {
	now := time.Now()
	return &Workspace{
		ID:        fmt.Sprintf("ws-%s", generateID()),
		Name:      name,
		CreatedAt: now,
		LastUsed:  now,
		Tabs:      TabsState{Items: []Tab{}},
	}
}

func newDefaultChatTab() Tab {
	return Tab{
		ID:       fmt.Sprintf("tab-%s", generateID()),
		Type:     TabTypeChat,
		Position: 0,
	}
}

// loadIDRemap searches for the UUID migration remap file across all config
// directories, checking highest-priority first (workdir > home > exe) —
// the same precedence used by configdir.Resolve() for conversations.db.
// Returns the parsed data and the directory where it was found,
// or nil/"" if not found.
func loadIDRemap() (*database.IDRemapData, string) {
	paths := configdir.GetBasePaths() // ascending priority: exe, home, workdir
	for i := len(paths) - 1; i >= 0; i-- {
		if data := database.LoadIDRemapFile(paths[i]); data != nil {
			return data, paths[i]
		}
	}
	return nil, ""
}

// migrateAllWorkspacesAndCleanupRemap loads every workspace in the index,
// triggering legacy-ID migration via loadWorkspaceFile, then deletes the
// remap file. This ensures ALL workspaces are migrated before the remap is
// consumed — not just the first one loaded.
// Must be called under m.mu lock.
func (m *Manager) migrateAllWorkspacesAndCleanupRemap() {
	if m.startupFallback {
		return
	}
	remap, remapDir := loadIDRemap()
	if remap == nil {
		return
	}

	allSaved := true
	idx, _ := m.loadIndex()
	if idx != nil {
		for _, entry := range idx.Workspaces {
			// Skip active workspace — already loaded by Initialize.
			if m.active != nil && m.active.ID == entry.ID {
				continue
			}
			wsPath := filepath.Join(entry.Path, assistenteDir, workspaceFile)
			if _, statErr := os.Stat(wsPath); statErr == nil {
				if _, err := m.loadWorkspaceFile(wsPath); err != nil {
					if errors.Is(err, ErrMigrationSaveFailed) {
						allSaved = false
						logging.Warnf(context.Background(), "workspace.manager", "[Workspace] Aviso: migração do workspace %s não foi persistida: %v", entry.ID, err)
					} else {
						logging.Warnf(context.Background(), "workspace.manager", "[Workspace] Aviso: falha ao migrar workspace %s: %v", entry.ID, err)
					}
				}
			}
		}
	}

	if !allSaved || m.activeMigrationFailed || m.startupFallback {
		logging.Warnf(context.Background(), "workspace.manager", "[Workspace] Remap preservado: nem todos os workspaces foram migrados com sucesso")
		return
	}

	database.DeleteIDRemapFile(remapDir)
}

func readWorkspaceDocument(path string) (*Workspace, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var ws Workspace
	if err := yaml.Unmarshal(data, &ws); err != nil {
		return nil, fmt.Errorf("failed to parse workspace file: %w", err)
	}

	if strings.TrimSpace(ws.ID) == "" || strings.TrimSpace(ws.Name) == "" {
		return nil, fmt.Errorf("workspace document has no valid identity or name")
	}

	return &ws, nil
}

func (m *Manager) loadWorkspaceFile(path string) (*Workspace, error) {
	return m.loadWorkspaceFileWithID(context.Background(), path, "")
}

func (m *Manager) loadWorkspaceFileWithID(ctx context.Context, path, expectedID string) (*Workspace, error) {
	document, err := readWorkspaceDocument(path)
	if err != nil {
		return nil, err
	}
	if expectedID != "" && document.ID != expectedID {
		return nil, errors.New("workspace document identity changed")
	}
	ws := *document

	// Migração de formato antigo: content_id → campos corretos
	needsSave := false
	remap, _ := loadIDRemap()
	for i := range ws.Tabs.Items {
		t := &ws.Tabs.Items[i]
		if t.ContentID == "" {
			continue
		}
		needsSave = true
		switch t.Type {
		case TabTypeChat:
			// content_id era o conversation ID — migrar apenas se for UUIDv7 válido
			if t.ConversationID == "" {
				if isValidUUIDv7(t.ContentID) {
					t.ConversationID = t.ContentID
				} else if remap != nil {
					if newID, ok := remap.Conversations[t.ContentID]; ok {
						t.ConversationID = newID
					}
				}
			}
		case TabTypeTerminal:
			if t.State == nil {
				t.State = map[string]any{}
			}
			if _, ok := t.State["sessionId"]; !ok {
				t.State["sessionId"] = t.ContentID
			}
		case TabTypeTasklist:
			if t.State == nil {
				t.State = map[string]any{}
			}
			if _, ok := t.State["tasklistId"]; !ok {
				// Remap old numeric content_id to new UUIDv7
				tasklistID := t.ContentID
				if !isValidUUIDv7(tasklistID) {
					if remap != nil {
						if newID, ok := remap.TaskLists[tasklistID]; ok {
							tasklistID = newID
						}
					}
					// If still not valid after remap attempt, clear it
					if !isValidUUIDv7(tasklistID) {
						tasklistID = ""
					}
				}
				t.State["tasklistId"] = tasklistID
			}
		case TabTypeEditor:
			// UUID interno do editor — descartado; filePath vem de state
		}
		t.ContentID = "" // limpa campo legado
	}

	// Sanitize: chat tabs must have valid UUID conversation IDs (post-migration).
	// Legacy numeric IDs (e.g. "42") are remapped if possible, otherwise cleared
	// so the frontend creates a fresh conversation.
	for i := range ws.Tabs.Items {
		t := &ws.Tabs.Items[i]
		if t.Type == TabTypeChat && t.ConversationID != "" {
			if !isValidUUIDv7(t.ConversationID) {
				if remap != nil {
					if newID, ok := remap.Conversations[t.ConversationID]; ok {
						t.ConversationID = newID
						needsSave = true
						continue
					}
				}
				t.ConversationID = ""
				needsSave = true
			}
		}
	}

	// Also remap/clear tasklistId in state for tasklist tabs
	for i := range ws.Tabs.Items {
		t := &ws.Tabs.Items[i]
		if t.Type == TabTypeTasklist && t.State != nil {
			if tlID, ok := t.State["tasklistId"].(string); ok && tlID != "" && !isValidUUIDv7(tlID) {
				remapped := false
				if remap != nil {
					if newID, ok := remap.TaskLists[tlID]; ok {
						t.State["tasklistId"] = newID
						needsSave = true
						remapped = true
					}
				}
				if !remapped {
					// Clear invalid tasklistId — frontend will create a new list if needed
					t.State["tasklistId"] = ""
					needsSave = true
				}
			}
		}
	}

	// Ordena tabs por posição
	sort.Slice(ws.Tabs.Items, func(i, j int) bool {
		return ws.Tabs.Items[i].Position < ws.Tabs.Items[j].Position
	})

	// Workspaces criados por versões anteriores podiam persistir sem abas ou
	// com uma referência ativa ausente. Restaura a invariável da AEP-0034 para
	// que a interface sempre tenha uma superfície utilizável ao reabrir o app.
	if len(ws.Tabs.Items) == 0 {
		defaultTab := newDefaultChatTab()
		ws.Tabs.Items = []Tab{defaultTab}
		ws.Tabs.Active = defaultTab.ID
		needsSave = true
	} else if ws.FindTab(ws.Tabs.Active) == nil {
		ws.Tabs.Active = ws.Tabs.Items[0].ID
		needsSave = true
	}

	// Persiste migração imediatamente para não repetir no próximo load.
	// O remap NÃO é apagado aqui — Initialize() cuida de processar todos os
	// workspaces conhecidos antes de remover o arquivo de remap.
	if needsSave {
		if err := m.saveWorkspaceContext(ctx, &ws, filepath.Dir(filepath.Dir(path))); err != nil {
			logging.Warnf(context.Background(), "workspace.manager", "[Workspace] Aviso: falha ao salvar migração de workspace: %v", err)
			return &ws, fmt.Errorf("%w: %v", ErrMigrationSaveFailed, err)
		}
	}

	return &ws, nil
}

func (m *Manager) saveWorkspace(ws *Workspace, basePath string) error {
	return m.saveWorkspaceContext(context.Background(), ws, basePath)
}

func (m *Manager) saveWorkspaceContext(ctx context.Context, ws *Workspace, basePath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Join(basePath, assistenteDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}

	data, err := yaml.Marshal(ws)
	if err != nil {
		return fmt.Errorf("failed to marshal workspace: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, workspaceFile), data, 0644)
}

func (m *Manager) touchIndexPreservingLast(ws *Workspace, basePath, lastOpened string) error {
	idx, err := m.loadIndex()
	if err != nil {
		return err
	}

	idx.LastOpened = ws.ID
	if lastOpened != "" {
		idx.LastOpened = lastOpened
	}
	// A document has a single current identity. Recreated files replace obsolete
	// references for the same folder atomically with the current index entry.
	entries := idx.Workspaces[:0]
	for _, entry := range idx.Workspaces {
		if entry.ID != ws.ID && sameWorkspaceDirectory(entry.Path, basePath) {
			if idx.LastOpened == entry.ID {
				idx.LastOpened = ws.ID
			}
			continue
		}
		entries = append(entries, entry)
	}
	idx.Workspaces = entries

	found := false
	for i, entry := range idx.Workspaces {
		if entry.ID == ws.ID {
			idx.Workspaces[i].Name = ws.Name
			idx.Workspaces[i].Path = basePath
			idx.Workspaces[i].LastUsed = time.Now()
			found = true
			break
		}
	}

	if !found {
		idx.Workspaces = append(idx.Workspaces, IndexEntry{
			ID:       ws.ID,
			Name:     ws.Name,
			Path:     basePath,
			LastUsed: time.Now(),
		})
	}

	return m.saveIndex(idx)
}

// OpenEditorFilePaths retorna os caminhos absolutos de todos os arquivos abertos em abas de editor
// no workspace ativo. Usado para permitir que filesystem tools acessem esses arquivos
// mesmo que estejam fora do workDir.
func (m *Manager) OpenEditorFilePaths() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.active == nil {
		return nil
	}

	var paths []string
	for _, tab := range m.active.Tabs.Items {
		if tab.Type != TabTypeEditor {
			continue
		}
		if tab.State == nil {
			continue
		}
		fp, ok := tab.State["filePath"].(string)
		if !ok || fp == "" {
			continue
		}
		fp = filepath.Clean(fp)
		if !filepath.IsAbs(fp) {
			continue
		}
		paths = append(paths, fp)
	}
	return paths
}

func generateID() string {
	// ID curto baseado em timestamp + random suffix
	return fmt.Sprintf("%x", time.Now().UnixNano()&0xFFFFFFFFFF)
}

func sameWorkspaceDirectory(left, right string) bool {
	a, errA := filepath.EvalSymlinks(left)
	b, errB := filepath.EvalSymlinks(right)
	if errA == nil && errB == nil {
		left, right = a, b
	}
	left, right = filepath.Clean(left), filepath.Clean(right)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}
