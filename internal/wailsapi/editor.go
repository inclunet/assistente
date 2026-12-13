package wailsapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"assistente/internal/apidto"
	"assistente/internal/configdir"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/docextract"
	"assistente/internal/tools/filesystem"
	"assistente/internal/userctx"
)

// EditorHooks agrupa side effects do App que o bind não deve conhecer
// diretamente (AEP-0088): contexto, diálogos nativos, self-write do watcher
// e watch/unwatch. Watcher, eventos editor:fileChanged e assisted writes
// permanecem no *App.
type EditorHooks struct {
	AppContext           func() context.Context
	Dialog               func() ports.SystemDialogPort
	CaptureDialogSession func(context.Context) (validate func() error, err error)
	MarkSelfWrite        func(path string) func(bool)
	WatchFile            func(path string) error
	UnwatchFile          func(path string) error
	CommandTarget        func(context.Context, string, string) (operation string, path string, err error)
	CommandPrepare       func(context.Context, apidto.EditorCommandPrepareRequest, string, string, filesystem.FileVersion, *apidto.EditorOpenResult) (string, error)
	CommandCommit        func(context.Context, apidto.EditorCommandCommitRequest, func(context.Context, string, string, filesystem.FileVersion) error) (*apidto.EditorCommandResult, error)
}

// Editor é o bind Wails do domínio editor (AEP-0088).
// Auth só via WithUser — sem chamar o helper de auth do App no call site.
// Editor é sensível: nenhum método aqui roda sem sessão autenticada (fail-closed).
type Editor struct {
	mu          sync.RWMutex
	migrationMu sync.Mutex
	session     Session
	hooks       EditorHooks
	cache       *docextract.ProjectionCache
	prepared    map[string]struct{}
}

var editorLegacyMigrationMu sync.Mutex
var editorPrivateFileMu sync.RWMutex
var publishEditorMigrationClaim = os.Link

// NewEditor cria o bind vazio; AttachEditor preenche deps no startup.
func NewEditor() *Editor {
	return &Editor{
		cache:    docextract.NewProjectionCache(docextract.DefaultCacheConfig()),
		prepared: map[string]struct{}{},
	}
}

func (api *Editor) projectionCache() *docextract.ProjectionCache {
	api.mu.Lock()
	defer api.mu.Unlock()
	if api.cache == nil {
		api.cache = docextract.NewProjectionCache(docextract.DefaultCacheConfig())
	}
	return api.cache
}

func readEditorFilePrefix(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, docextract.DetectPrefixBytes)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf[:n], nil
}

func editorWarningCode(result *docextract.Result) string {
	if result == nil || len(result.Warnings) == 0 {
		return ""
	}
	if result.Kind == docextract.KindPDF && strings.TrimSpace(result.Markdown) == "" {
		return "no_extractable_text"
	}
	return "partial_extraction"
}

// AttachEditor associa Session e hooks após o startup.
// Função de pacote (não método) para não entrar no Bind do Wails.
func AttachEditor(api *Editor, session Session, hooks EditorHooks) {
	if api == nil {
		return
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	api.session = session
	api.hooks = hooks
}

func (api *Editor) deps() (Session, EditorHooks, error) {
	api.mu.RLock()
	defer api.mu.RUnlock()
	if api.session == nil ||
		api.hooks.AppContext == nil ||
		api.hooks.Dialog == nil ||
		api.hooks.MarkSelfWrite == nil ||
		api.hooks.WatchFile == nil ||
		api.hooks.UnwatchFile == nil {
		return nil, EditorHooks{}, ErrEditorNotWired
	}
	return api.session, api.hooks, nil
}

const editorMigrationVersion = 1

type editorMigrationClaim struct {
	Version   int    `json:"version"`
	UserID    string `json:"userId"`
	ClaimedAt int64  `json:"claimedAt"`
}

type editorUserPaths struct {
	root     string
	draftDir string
	state    string
}

func legacyEditorDir() string {
	return filepath.Join(configdir.GetHomeDir(), "editor")
}

func editorMigrationClaimPath() string {
	return filepath.Join(legacyEditorDir(), "user-scope-migration.json")
}

func editorPathsForUser(userID string) (editorUserPaths, error) {
	userID = strings.TrimSpace(userID)
	if err := configdir.ValidateFilename(userID); err != nil {
		return editorUserPaths{}, fmt.Errorf("userID inválido: %w", err)
	}
	root := filepath.Join(configdir.GetHomeDir(), "users", userID, "editor")
	return editorUserPaths{
		root:     root,
		draftDir: filepath.Join(root, "drafts"),
		state:    filepath.Join(root, "state.json"),
	}, nil
}

func editorDraftPath(paths editorUserPaths, draftId string) (string, error) {
	id := strings.TrimSpace(draftId)
	if err := configdir.ValidateFilename(id); err != nil {
		return "", fmt.Errorf("draftId inválido: %w", err)
	}
	return filepath.Join(paths.draftDir, id+".md"), nil
}

func createJSONPrivateAtomic(path string, value any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".editor-migration-claim-*.tmp")
	if err != nil {
		return err
	}
	tempPath := f.Name()
	defer func() { _ = os.Remove(tempPath) }()
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		return err
	}
	encoder := json.NewEncoder(f)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// Link publica o inode completo de forma atômica e falha com IsExist sem
	// substituir o claim vencedor. Um crash durante encode/fsync deixa apenas
	// o temporário, que nunca é interpretado como claim.
	return publishEditorMigrationClaim(tempPath, path)
}

func readEditorMigrationClaim(path string) (editorMigrationClaim, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return editorMigrationClaim{}, err
	}
	var claim editorMigrationClaim
	if err := json.Unmarshal(data, &claim); err != nil {
		return editorMigrationClaim{}, fmt.Errorf("marcador de migração do editor inválido: %w", err)
	}
	if claim.Version != editorMigrationVersion || strings.TrimSpace(claim.UserID) == "" {
		return editorMigrationClaim{}, fmt.Errorf("marcador de migração do editor incompatível")
	}
	return claim, nil
}

func ensurePrivateDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	expected, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if expected.Mode()&os.ModeSymlink != 0 || !expected.IsDir() {
		return fmt.Errorf("diretório privado inválido ou symlink: %s", path)
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	actual, err := dir.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(expected, actual) {
		return fmt.Errorf("diretório privado substituído durante validação: %s", path)
	}
	if err := dir.Chmod(0700); err != nil {
		return fmt.Errorf("falha ao restringir diretório privado: %w", err)
	}
	return nil
}

func samePath(base, candidate string) bool {
	return pathInside(base, candidate) && pathInside(candidate, base)
}

func validateEditorStorageRoot(userID string, paths editorUserPaths) (string, error) {
	usersRoot := filepath.Join(configdir.GetHomeDir(), "users")
	resolvedUsersRoot, err := filesystem.ResolveForComparison(usersRoot)
	if err != nil {
		return "", fmt.Errorf("falha ao resolver raiz de usuários: %w", err)
	}
	resolvedUserRoot, err := filesystem.ResolveForComparison(filepath.Dir(paths.root))
	if err != nil {
		return "", fmt.Errorf("falha ao resolver diretório do usuário: %w", err)
	}
	resolvedEditorRoot, err := filesystem.ResolveForComparison(paths.root)
	if err != nil {
		return "", fmt.Errorf("falha ao resolver diretório do editor: %w", err)
	}
	resolvedDraftDir, err := filesystem.ResolveForComparison(paths.draftDir)
	if err != nil {
		return "", fmt.Errorf("falha ao resolver diretório de drafts: %w", err)
	}

	expectedUserRoot := filepath.Join(resolvedUsersRoot, userID)
	expectedEditorRoot := filepath.Join(expectedUserRoot, "editor")
	expectedDraftDir := filepath.Join(expectedEditorRoot, "drafts")
	if samePath(resolvedUsersRoot, resolvedEditorRoot) ||
		!pathInside(resolvedUsersRoot, resolvedEditorRoot) ||
		!samePath(expectedUserRoot, resolvedUserRoot) ||
		!samePath(expectedEditorRoot, resolvedEditorRoot) ||
		!samePath(expectedDraftDir, resolvedDraftDir) {
		return "", database.ErrUserScopeRequired
	}
	return resolvedUsersRoot, nil
}

func preparePrivateEditorStorage(userID string, paths editorUserPaths) error {
	resolvedUsersRoot, err := validateEditorStorageRoot(userID, paths)
	if err != nil {
		return err
	}
	for _, dir := range []string{filepath.Dir(paths.root), paths.root, paths.draftDir} {
		if err := ensurePrivateDirectory(dir); err != nil {
			return err
		}
	}
	resolvedUsersRootAfter, err := validateEditorStorageRoot(userID, paths)
	if err != nil {
		return err
	}
	if !samePath(resolvedUsersRoot, resolvedUsersRootAfter) {
		return fmt.Errorf("raiz de usuários substituída durante validação")
	}
	return nil
}

func copyLegacyEditorFile(source, destination string, overwriteIncomplete bool) error {
	sourceInfo, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if sourceInfo.Mode()&os.ModeSymlink != 0 || !sourceInfo.Mode().IsRegular() {
		return fmt.Errorf("origem legada não é arquivo regular")
	}
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	openedSourceInfo, err := src.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(sourceInfo, openedSourceInfo) {
		return fmt.Errorf("origem legada substituída durante validação")
	}

	if err := ensurePrivateDirectory(filepath.Dir(destination)); err != nil {
		return err
	}

	var dst *os.File
	created := false
	destinationInfo, statErr := os.Lstat(destination)
	switch {
	case statErr == nil:
		if destinationInfo.Mode()&os.ModeSymlink != 0 || !destinationInfo.Mode().IsRegular() {
			return fmt.Errorf("destino migrado não é arquivo regular")
		}
		openFlags := os.O_RDONLY
		if overwriteIncomplete {
			openFlags = os.O_RDWR
		}
		dst, err = os.OpenFile(destination, openFlags, 0)
		if err != nil {
			return err
		}
		openedDestinationInfo, infoErr := dst.Stat()
		if infoErr != nil {
			_ = dst.Close()
			return infoErr
		}
		if !os.SameFile(destinationInfo, openedDestinationInfo) {
			_ = dst.Close()
			return fmt.Errorf("destino migrado substituído durante validação")
		}
		if err := dst.Chmod(0600); err != nil {
			_ = dst.Close()
			return fmt.Errorf("falha ao restringir arquivo migrado: %w", err)
		}
		if !overwriteIncomplete {
			return dst.Close()
		}
		if err := dst.Truncate(0); err != nil {
			_ = dst.Close()
			return err
		}
		if _, err := dst.Seek(0, io.SeekStart); err != nil {
			_ = dst.Close()
			return err
		}
	case os.IsNotExist(statErr):
		dst, err = os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		created = true
		if err := dst.Chmod(0600); err != nil {
			_ = dst.Close()
			_ = os.Remove(destination)
			return fmt.Errorf("falha ao restringir arquivo migrado: %w", err)
		}
	default:
		return statErr
	}

	ok := false
	defer func() {
		_ = dst.Close()
		if created && !ok {
			_ = os.Remove(destination)
		}
	}()
	if _, err := io.Copy(dst, src); err != nil {
		return err
	}
	if err := dst.Sync(); err != nil {
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

func writeMigratedEditorFile(paths editorUserPaths, destination string, content []byte, overwriteIncomplete bool) error {
	editorPrivateFileMu.Lock()
	defer editorPrivateFileMu.Unlock()

	resolved, err := resolvePrivateEditorFile(paths, destination)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(resolved, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	created := err == nil
	if os.IsExist(err) {
		expected, statErr := os.Lstat(resolved)
		if statErr != nil {
			return statErr
		}
		if expected.Mode()&os.ModeSymlink != 0 || !expected.Mode().IsRegular() {
			return fmt.Errorf("destino migrado não é arquivo regular")
		}
		openFlags := os.O_RDONLY
		if overwriteIncomplete {
			openFlags = os.O_RDWR
		}
		existing, openErr := os.OpenFile(resolved, openFlags, 0)
		if openErr != nil {
			return openErr
		}
		actual, infoErr := existing.Stat()
		if infoErr != nil || !os.SameFile(expected, actual) {
			_ = existing.Close()
			return database.ErrUserScopeRequired
		}
		if chmodErr := existing.Chmod(0600); chmodErr != nil {
			_ = existing.Close()
			return chmodErr
		}
		if !overwriteIncomplete {
			return existing.Close()
		}
		if truncateErr := existing.Truncate(0); truncateErr != nil {
			_ = existing.Close()
			return truncateErr
		}
		if _, seekErr := existing.Seek(0, io.SeekStart); seekErr != nil {
			_ = existing.Close()
			return seekErr
		}
		file = existing
		err = nil
	}
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = file.Close()
		if created && !ok {
			_ = os.Remove(resolved)
		}
	}()
	resolvedAfter, err := resolvePrivateEditorFile(paths, destination)
	if err != nil || !samePath(resolved, resolvedAfter) {
		return database.ErrUserScopeRequired
	}
	if err := file.Chmod(0600); err != nil {
		return err
	}
	if _, err := file.Write(content); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

func migrateLegacyEditorDatabaseData(paths editorUserPaths, overwriteIncomplete bool) error {
	legacy, err := database.LoadLegacyEditorData()
	if err != nil {
		return fmt.Errorf("falha ao ler editor legado do banco: %w", err)
	}

	// A sessão 0.1.9 também carregava abas, perfil e preferências que hoje
	// pertencem ao workspace. Só os campos com equivalente no EditorState atual
	// são transportados; o JSON e as tabelas de origem permanecem intactos.
	if strings.TrimSpace(legacy.SessionJSON) != "" {
		var state struct {
			FileModeByPath       map[string]string                    `json:"fileModeByPath,omitempty"`
			MergeSessionsByTabId map[string]apidto.EditorMergeSession `json:"mergeSessionsByTabId,omitempty"`
		}
		if json.Unmarshal([]byte(legacy.SessionJSON), &state) == nil {
			migrated := apidto.EditorState{
				FileModeByPath:       state.FileModeByPath,
				MergeSessionsByTabId: state.MergeSessionsByTabId,
			}
			payload, marshalErr := json.MarshalIndent(migrated, "", "  ")
			if marshalErr != nil {
				return marshalErr
			}
			if err := writeMigratedEditorFile(paths, paths.state, payload, overwriteIncomplete); err != nil {
				return fmt.Errorf("falha ao migrar sessão do editor 0.1.9: %w", err)
			}
		}
	}

	for _, document := range legacy.Documents {
		destination, err := editorDraftPath(paths, document.ID)
		if err != nil {
			// A 0.1.9 aplicava a mesma validação antes de persistir IDs; uma row
			// externa inválida não deve atravessar o limite do storage privado.
			continue
		}
		if err := writeMigratedEditorFile(paths, destination, []byte(document.Markdown), overwriteIncomplete); err != nil {
			return fmt.Errorf("falha ao migrar draft do editor 0.1.9 %q: %w", document.ID, err)
		}
	}
	return nil
}

func migrateLegacyEditorData(userID string, paths editorUserPaths) error {
	// O storage próprio precisa ser validado para todo usuário, mesmo quando
	// ele não vence o claim legado ou quando a adoção é desabilitada.
	if err := preparePrivateEditorStorage(userID, paths); err != nil {
		return fmt.Errorf("falha ao preparar storage privado do editor: %w", err)
	}

	legacyDir := legacyEditorDir()
	claimPath := editorMigrationClaimPath()
	claim, err := readEditorMigrationClaim(claimPath)
	newClaim := false
	if os.IsNotExist(err) {
		claim = editorMigrationClaim{
			Version:   editorMigrationVersion,
			UserID:    userID,
			ClaimedAt: time.Now().UnixMilli(),
		}
		if err := createJSONPrivateAtomic(claimPath, claim); err != nil {
			if !os.IsExist(err) {
				// Hardlinks podem não existir em alguns filesystems. Sem a
				// publicação atômica, não arriscamos um claim parcial: apenas
				// desabilitamos a adoção legada; o storage novo segue útil.
				return nil
			}
			claim, err = readEditorMigrationClaim(claimPath)
			if err != nil {
				// Outro processo publicou algo ilegível/incompatível entre a
				// leitura e o create. Falhamos fechado só para a adoção.
				return nil
			}
		} else {
			newClaim = true
		}
	} else if err != nil {
		// Sem um claim legível não é seguro decidir quem pode adotar o legado.
		// Falha fechada somente para a adoção: preserva marcador/dados para
		// recuperação manual, enquanto o storage novo do usuário segue útil.
		return nil
	}

	// A reserva é instance-wide e imutável: somente o primeiro usuário que a
	// adquiriu pode adotar os dados legados. Outros usuários começam vazios.
	if claim.UserID != userID {
		return nil
	}
	completionPath := filepath.Join(paths.root, ".legacy-migration-v1-complete")
	if info, err := os.Lstat(completionPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("marcador de conclusão da migração inválido")
		}
		completion, openErr := os.OpenFile(completionPath, os.O_RDONLY, 0)
		if openErr != nil {
			return openErr
		}
		openedInfo, statErr := completion.Stat()
		if statErr != nil || !os.SameFile(info, openedInfo) {
			_ = completion.Close()
			return fmt.Errorf("marcador de conclusão substituído durante validação")
		}
		if chmodErr := completion.Chmod(0600); chmodErr != nil {
			_ = completion.Close()
			return fmt.Errorf("falha ao restringir marcador de conclusão: %w", chmodErr)
		}
		return completion.Close()
	} else if !os.IsNotExist(err) {
		return err
	}

	overwriteIncomplete := !newClaim
	legacyState := filepath.Join(legacyDir, "state.json")
	if info, err := os.Lstat(legacyState); err == nil {
		if info.Mode().IsRegular() {
			if err := copyLegacyEditorFile(legacyState, paths.state, overwriteIncomplete); err != nil {
				return fmt.Errorf("falha ao migrar estado legado do editor: %w", err)
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	legacyDraftDir := filepath.Join(legacyDir, "drafts")
	entries, err := os.ReadDir(legacyDraftDir)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("falha ao listar drafts legados: %w", err)
	}
	for _, entry := range entries {
		if err := configdir.ValidateFilename(entry.Name()); err != nil {
			continue
		}
		source := filepath.Join(legacyDraftDir, entry.Name())
		info, err := os.Lstat(source)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		destination := filepath.Join(paths.draftDir, entry.Name())
		if err := copyLegacyEditorFile(source, destination, overwriteIncomplete); err != nil {
			return fmt.Errorf("falha ao migrar draft legado %q: %w", entry.Name(), err)
		}
	}
	if err := migrateLegacyEditorDatabaseData(paths, overwriteIncomplete); err != nil {
		return err
	}

	completion, err := os.OpenFile(completionPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil && !os.IsExist(err) {
		return fmt.Errorf("falha ao concluir migração legada do editor: %w", err)
	}
	if err == nil {
		if chmodErr := completion.Chmod(0600); chmodErr != nil {
			_ = completion.Close()
			return fmt.Errorf("falha ao restringir marcador de conclusão: %w", chmodErr)
		}
		if closeErr := completion.Close(); closeErr != nil {
			return fmt.Errorf("falha ao concluir migração legada do editor: %w", closeErr)
		}
	}
	return nil
}

func (api *Editor) userPaths(ctx context.Context) (editorUserPaths, error) {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return editorUserPaths{}, err
	}
	paths, err := editorPathsForUser(userID)
	if err != nil {
		return editorUserPaths{}, err
	}
	api.migrationMu.Lock()
	defer api.migrationMu.Unlock()
	if _, ok := api.prepared[userID]; ok {
		if _, err := validateEditorStorageRoot(userID, paths); err != nil {
			delete(api.prepared, userID)
			return editorUserPaths{}, fmt.Errorf("storage preparado do editor ficou inválido: %w", err)
		}
		return paths, nil
	}
	editorLegacyMigrationMu.Lock()
	defer editorLegacyMigrationMu.Unlock()
	if err := migrateLegacyEditorData(userID, paths); err != nil {
		return editorUserPaths{}, err
	}
	if api.prepared == nil {
		api.prepared = map[string]struct{}{}
	}
	api.prepared[userID] = struct{}{}
	return paths, nil
}

// PrepareEditorUserStorage reserva/adota o storage legado durante o login.
// É função de pacote (não método) para não ampliar a superfície Wails.
func PrepareEditorUserStorage(api *Editor, ctx context.Context) error {
	if api == nil {
		return nil
	}
	_, err := api.userPaths(ctx)
	return err
}

func requireEditorUser(ctx context.Context) error {
	_, err := database.RequireUserID(ctx)
	return err
}

func pathInside(base, candidate string) bool {
	base = filepath.Clean(base)
	candidate = filepath.Clean(candidate)
	if runtime.GOOS == "windows" {
		base = strings.ToLower(base)
		candidate = strings.ToLower(candidate)
	}
	rel, err := filepath.Rel(base, candidate)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// resolveUserFilePath mantém a liberdade do editor para abrir arquivos
// escolhidos pelo usuário fora do storage interno, mas impede que um path
// preservado no workspace seja reinterpretado como arquivo comum e atravesse
// a fronteira de drafts/estado de outra conta. O retorno já tem symlinks
// resolvidos e deve ser usado no I/O para não voltar ao path lexical validado.
func (api *Editor) resolveUserFilePath(ctx context.Context, path string) (string, error) {
	trimmedPath := strings.TrimSpace(path)
	if trimmedPath == "" {
		return "", fmt.Errorf("path vazio")
	}
	paths, err := api.userPaths(ctx)
	if err != nil {
		return "", err
	}
	resolved, err := filesystem.ResolveForComparison(trimmedPath)
	if err != nil {
		return "", err
	}

	usersRoot, err := filesystem.ResolveForComparison(filepath.Join(configdir.GetHomeDir(), "users"))
	if err != nil {
		return "", err
	}
	userRoot, err := filesystem.ResolveForComparison(filepath.Dir(paths.root))
	if err != nil {
		return "", err
	}
	legacyRoot, err := filesystem.ResolveForComparison(legacyEditorDir())
	if err != nil {
		return "", err
	}
	if pathInside(usersRoot, resolved) && !pathInside(userRoot, resolved) {
		return "", database.ErrUserScopeRequired
	}
	if pathInside(legacyRoot, resolved) {
		claim, err := readEditorMigrationClaim(editorMigrationClaimPath())
		if err != nil {
			return "", database.ErrUserScopeRequired
		}
		userID, _ := database.UserIDFromContext(ctx)
		if claim.UserID != userID {
			return "", database.ErrUserScopeRequired
		}
	}
	return resolved, nil
}

func resolvePrivateEditorFile(paths editorUserPaths, filePath string) (string, error) {
	resolvedRoot, err := filesystem.ResolveForComparison(paths.root)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(paths.root, filePath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", database.ErrUserScopeRequired
	}
	expected := filepath.Join(resolvedRoot, rel)
	resolved, err := filesystem.ResolveForComparison(filePath)
	if err != nil {
		return "", err
	}
	if !pathInside(resolvedRoot, resolved) || !samePath(expected, resolved) {
		return "", database.ErrUserScopeRequired
	}
	return resolved, nil
}

func readPrivateEditorFile(paths editorUserPaths, filePath string) ([]byte, error) {
	editorPrivateFileMu.RLock()
	defer editorPrivateFileMu.RUnlock()

	resolved, err := resolvePrivateEditorFile(paths, filePath)
	if err != nil {
		return nil, err
	}
	expectedInfo, err := os.Lstat(resolved)
	if err != nil {
		return nil, err
	}
	if expectedInfo.Mode()&os.ModeSymlink != 0 || !expectedInfo.Mode().IsRegular() {
		return nil, database.ErrUserScopeRequired
	}
	file, err := os.Open(resolved)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	actualInfo, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(expectedInfo, actualInfo) {
		return nil, database.ErrUserScopeRequired
	}
	resolvedAfter, err := resolvePrivateEditorFile(paths, filePath)
	if err != nil || !samePath(resolved, resolvedAfter) {
		return nil, database.ErrUserScopeRequired
	}
	return io.ReadAll(file)
}

func writePrivateEditorFile(paths editorUserPaths, filePath string, content []byte) error {
	editorPrivateFileMu.Lock()
	defer editorPrivateFileMu.Unlock()

	dir := filepath.Dir(filePath)
	if filepath.Base(dir) == "drafts" {
		if err := ensurePrivateDirectory(filepath.Dir(dir)); err != nil {
			return err
		}
	}
	if err := ensurePrivateDirectory(dir); err != nil {
		return err
	}
	resolved, err := resolvePrivateEditorFile(paths, filePath)
	if err != nil {
		return err
	}
	var file *os.File
	created := false
	expectedInfo, statErr := os.Lstat(resolved)
	switch {
	case statErr == nil:
		if expectedInfo.Mode()&os.ModeSymlink != 0 || !expectedInfo.Mode().IsRegular() {
			return database.ErrUserScopeRequired
		}
		file, err = os.OpenFile(resolved, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		actualInfo, infoErr := file.Stat()
		if infoErr != nil || !os.SameFile(expectedInfo, actualInfo) {
			_ = file.Close()
			return database.ErrUserScopeRequired
		}
	case os.IsNotExist(statErr):
		file, err = os.OpenFile(resolved, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		created = true
	default:
		return statErr
	}
	ok := false
	defer func() {
		_ = file.Close()
		if created && !ok {
			_ = os.Remove(resolved)
		}
	}()

	resolvedAfter, err := resolvePrivateEditorFile(paths, filePath)
	if err != nil || !samePath(resolved, resolvedAfter) {
		return database.ErrUserScopeRequired
	}
	if err := file.Chmod(0600); err != nil {
		return fmt.Errorf("falha ao restringir arquivo privado: %w", err)
	}
	if !created {
		if err := file.Truncate(0); err != nil {
			return err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	if _, err := file.Write(content); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

func emptyEditorState() *apidto.EditorState {
	return &apidto.EditorState{
		FileModeByPath:       map[string]string{},
		MergeSessionsByTabId: map[string]apidto.EditorMergeSession{},
	}
}

// EditorGetDraftPath retorna o caminho em disco de um draft (sem criá-lo).
func (api *Editor) EditorGetDraftPath(draftId string) (string, error) {
	session, _, err := api.deps()
	if err != nil {
		return "", err
	}
	return WithUser(session, func(ctx context.Context) (string, error) {
		paths, err := api.userPaths(ctx)
		if err != nil {
			return "", err
		}
		return editorDraftPath(paths, draftId)
	})
}

// EditorFindSavedDraft retorna o caminho somente quando o rascunho existe para a sessão.
func (api *Editor) EditorFindSavedDraft(expected, draftID string) (string, error) {
	session, _, err := api.deps()
	if err != nil {
		return "", err
	}
	return WithUser(session, func(ctx context.Context) (string, error) {
		if current, ok := userctx.SessionIDFromContext(ctx); !ok || current != expected || expected == "" {
			return "", errors.New("editor session changed")
		}
		paths, err := api.userPaths(ctx)
		if err != nil {
			return "", err
		}
		p, err := editorDraftPath(paths, draftID)
		if err != nil {
			return "", err
		}
		editorPrivateFileMu.RLock()
		defer editorPrivateFileMu.RUnlock()
		resolved, err := resolvePrivateEditorFile(paths, p)
		if err != nil {
			return "", err
		}
		info, err := os.Lstat(resolved)
		if os.IsNotExist(err) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", database.ErrUserScopeRequired
		}
		return p, nil
	})
}

// EditorWriteDraft persiste o conteúdo de um draft em disco.
func (api *Editor) EditorWriteDraft(draftId string, content string) error {
	_, err := api.writeDraft("", draftId, content)
	return err
}

// EditorSaveDraftForSession grava o rascunho e devolve o caminho da mesma sessão.
func (api *Editor) EditorSaveDraftForSession(expected, draftId, content string) (string, error) {
	if expected == "" {
		return "", errors.New("editor session required")
	}
	return api.writeDraft(expected, draftId, content)
}

func (api *Editor) writeDraft(expected, draftId, content string) (string, error) {
	session, hooks, err := api.deps()
	if err != nil {
		return "", err
	}
	return WithUser(session, func(ctx context.Context) (string, error) {
		if expected != "" {
			if current, ok := userctx.SessionIDFromContext(ctx); !ok || current != expected {
				return "", errors.New("editor session changed")
			}
		}
		paths, err := api.userPaths(ctx)
		if err != nil {
			return "", err
		}
		p, err := editorDraftPath(paths, draftId)
		if err != nil {
			return "", err
		}
		commit := hooks.MarkSelfWrite(p)
		if err := writePrivateEditorFile(paths, p, []byte(content)); err != nil {
			if commit != nil {
				commit(false)
			}
			return "", fmt.Errorf("falha ao salvar draft: %w", err)
		}
		if commit != nil {
			commit(true)
		}
		return p, nil
	})
}

// EditorReadDraft lê o conteúdo de um draft do disco.
func (api *Editor) EditorReadDraft(draftId string) (string, error) {
	session, _, err := api.deps()
	if err != nil {
		return "", err
	}
	return WithUser(session, func(ctx context.Context) (string, error) {
		paths, err := api.userPaths(ctx)
		if err != nil {
			return "", err
		}
		p, err := editorDraftPath(paths, draftId)
		if err != nil {
			return "", err
		}
		data, err := readPrivateEditorFile(paths, p)
		if err != nil {
			if os.IsNotExist(err) {
				return "", fmt.Errorf("draft não encontrado")
			}
			return "", fmt.Errorf("falha ao ler draft: %w", err)
		}
		return string(data), nil
	})
}

// EditorDeleteDraft remove o arquivo de draft do disco.
func (api *Editor) EditorDeleteDraft(draftId string) error {
	session, _, err := api.deps()
	if err != nil {
		return err
	}
	_, err = WithUser(session, func(ctx context.Context) (struct{}, error) {
		paths, err := api.userPaths(ctx)
		if err != nil {
			return struct{}{}, err
		}
		p, err := editorDraftPath(paths, draftId)
		if err != nil {
			return struct{}{}, err
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return struct{}{}, fmt.Errorf("falha ao remover draft: %w", err)
		}
		return struct{}{}, nil
	})
	return err
}

// EditorLoadState carrega o estado global do editor do arquivo state.json.
func (api *Editor) EditorLoadState() (*apidto.EditorState, error) {
	session, _, err := api.deps()
	if err != nil {
		return nil, err
	}
	return WithUser(session, func(ctx context.Context) (*apidto.EditorState, error) {
		paths, err := api.userPaths(ctx)
		if err != nil {
			return nil, err
		}
		p := paths.state
		data, err := readPrivateEditorFile(paths, p)
		if err != nil {
			if os.IsNotExist(err) {
				return emptyEditorState(), nil
			}
			return nil, fmt.Errorf("falha ao ler estado user-scoped do editor: %w", err)
		}

		var state apidto.EditorState
		if err := json.Unmarshal(data, &state); err != nil {
			return emptyEditorState(), nil
		}
		if state.FileModeByPath == nil {
			state.FileModeByPath = map[string]string{}
		}
		if state.MergeSessionsByTabId == nil {
			state.MergeSessionsByTabId = map[string]apidto.EditorMergeSession{}
		}
		return &state, nil
	})
}

// EditorSaveState persiste o estado global do editor no arquivo state.json.
func (api *Editor) EditorSaveState(state apidto.EditorState) error {
	session, _, err := api.deps()
	if err != nil {
		return err
	}
	_, err = WithUser(session, func(ctx context.Context) (struct{}, error) {
		paths, err := api.userPaths(ctx)
		if err != nil {
			return struct{}{}, err
		}
		p := paths.state
		b, err := json.MarshalIndent(&state, "", "  ")
		if err != nil {
			return struct{}{}, fmt.Errorf("falha ao serializar editor state: %w", err)
		}
		if err := writePrivateEditorFile(paths, p, b); err != nil {
			return struct{}{}, fmt.Errorf("falha ao salvar estado user-scoped do editor: %w", err)
		}
		return struct{}{}, nil
	})
	return err
}

// orDefault devolve v se não for vazio; senão fallback.
// Não é i18n: o SO renderiza a string crua. O frontend envia rótulos já
// traduzidos; o fallback pt-BR evita diálogo com título/filtro em branco
// quando CLI, testes ou chamadas antigas passam FileDialogLabels{} zerado
// (degradação segura, não tradução).
func orDefault(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return strings.TrimSpace(v)
}

func dialogFilters(labels apidto.FileDialogLabels, includeDocuments bool) []ports.FileFilter {
	if includeDocuments {
		return []ports.FileFilter{
			{DisplayName: orDefault(labels.MarkdownFilter, "Documentos e texto"), Pattern: "*.md;*.markdown;*.txt;*.pdf;*.docx;*.xlsx;*.pptx;*.odt;*.ods;*.odp;*.epub"},
			{DisplayName: orDefault(labels.AllFilesFilter, "Todos os arquivos"), Pattern: "*.*"},
		}
	}
	return []ports.FileFilter{
		{DisplayName: orDefault(labels.MarkdownFilter, "Markdown"), Pattern: "*.md;*.markdown;*.txt"},
		{DisplayName: orDefault(labels.AllFilesFilter, "Todos os arquivos"), Pattern: "*.*"},
	}
}

func (api *Editor) readDocument(ctx context.Context, path string) (*apidto.EditorOpenResult, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return nil, fmt.Errorf("path vazio")
	}
	p, err := api.resolveUserFilePath(ctx, p)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(p)
	if err != nil {
		return nil, fmt.Errorf("falha ao acessar arquivo: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("o path aponta para um diretório")
	}
	// O prefixo basta para classificar. Ler o arquivo inteiro aqui desperdiçaria
	// I/O justamente no caso que o cache existe para evitar: reabrir um documento
	// grande já projetado.
	prefix, err := readEditorFilePrefix(p)
	if err != nil {
		return nil, fmt.Errorf("falha ao ler arquivo: %w", err)
	}
	kind := docextract.Detect(prefix, p)
	if !docextract.IsOpaqueDocument(kind) {
		if !docextract.IsWritableText(kind) {
			return nil, docextract.ErrUnsupportedBinary()
		}
		data, err := filesystem.ReadFileBytes(p)
		if err != nil {
			return nil, fmt.Errorf("falha ao ler arquivo: %w", err)
		}
		// A confirmação é sobre o conteúdo todo: um NUL no meio do arquivo
		// desmente o prefixo textual.
		if !docextract.IsLikelyText(data) {
			return nil, docextract.ErrUnsupportedBinary()
		}
		return &apidto.EditorOpenResult{Path: p, Content: string(data)}, nil
	}

	identity := docextract.FileIdentityFromStat(info.Size(), info.ModTime().UnixNano())
	result, _, err := api.projectionCache().GetOrLoad(ctx, p+"\x00editor-view", identity, func(loadCtx context.Context) (*docextract.Result, error) {
		data, err := filesystem.ReadFileBytes(p)
		if err != nil {
			return nil, fmt.Errorf("falha ao ler arquivo: %w", err)
		}
		return docextract.ExtractModeContext(loadCtx, data, p, docextract.ModeAuto)
	})
	if err != nil {
		return nil, err
	}
	return &apidto.EditorOpenResult{
		Path:        p,
		Content:     result.Markdown,
		Projected:   true,
		Format:      string(result.Kind),
		ReadOnly:    true,
		Pages:       result.Pages,
		Warnings:    append([]string(nil), result.Warnings...),
		WarningCode: editorWarningCode(result),
	}, nil
}

// EditorOpenFile abre o diálogo nativo e retorna conteúdo + path.
// labels deve vir já traduzido do frontend (i18n); campos vazios usam fallback pt-BR.
func (api *Editor) EditorOpenFile(labels apidto.FileDialogLabels) (*apidto.EditorOpenResult, error) {
	session, hooks, err := api.deps()
	if err != nil {
		return nil, err
	}
	return WithUser(session, func(ctx context.Context) (*apidto.EditorOpenResult, error) {
		if err := requireEditorUser(ctx); err != nil {
			return nil, err
		}
		validateDialog, err := api.captureDialogSession(ctx)
		if err != nil {
			return nil, err
		}
		if hooks.AppContext() == nil {
			return nil, fmt.Errorf("app não inicializado")
		}
		dialog := hooks.Dialog()
		if dialog == nil {
			return nil, fmt.Errorf("app não inicializado")
		}

		path, err := dialog.OpenFileDialog(ports.OpenFileOptions{
			Title:   orDefault(labels.Title, "Abrir arquivo"),
			Filters: dialogFilters(labels, true),
		})
		if err != nil {
			return nil, err
		}
		if err := validateDialog(); err != nil {
			return nil, err
		}
		if strings.TrimSpace(path) == "" {
			return &apidto.EditorOpenResult{Path: "", Content: ""}, nil
		}
		result, err := api.readDocument(ctx, path)
		if err != nil {
			return nil, err
		}
		if err := validateDialog(); err != nil {
			return nil, err
		}
		return result, nil
	})
}

// EditorReadFile lê um arquivo por path (usado na restauração da sessão).
func (api *Editor) EditorReadFile(path string) (*apidto.EditorOpenResult, error) {
	session, _, err := api.deps()
	if err != nil {
		return nil, err
	}
	return WithUser(session, func(ctx context.Context) (*apidto.EditorOpenResult, error) {
		return api.readDocument(ctx, path)
	})
}

// EditorGetFileInfo retorna metadados simples do arquivo para detectar mudanças externas.
func (api *Editor) EditorGetFileInfo(path string) (*apidto.EditorFileInfo, error) {
	session, _, err := api.deps()
	if err != nil {
		return nil, err
	}
	return WithUser(session, func(ctx context.Context) (*apidto.EditorFileInfo, error) {
		if err := requireEditorUser(ctx); err != nil {
			return nil, err
		}
		p := strings.TrimSpace(path)
		if p == "" {
			return nil, fmt.Errorf("path vazio")
		}
		p, err := api.resolveUserFilePath(ctx, p)
		if err != nil {
			return nil, err
		}

		info, err := os.Stat(p)
		if err != nil {
			if os.IsNotExist(err) {
				return &apidto.EditorFileInfo{Path: p, Exists: false, IsDir: false, Size: 0, ModTimeMs: 0}, nil
			}
			return nil, fmt.Errorf("falha ao stat arquivo: %w", err)
		}

		return &apidto.EditorFileInfo{
			Path:      p,
			Exists:    true,
			IsDir:     info.IsDir(),
			Size:      info.Size(),
			ModTimeMs: info.ModTime().UnixMilli(),
		}, nil
	})
}

// EditorWriteFile escreve conteúdo em um arquivo existente/destino escolhido.
func (api *Editor) EditorWriteFile(path string, content string) error {
	return api.writeFile("", path, content)
}

func (api *Editor) EditorSaveFileForSession(expected, path, content string) error {
	if expected == "" {
		return errors.New("editor session required")
	}
	return api.writeFile(expected, path, content)
}

func (api *Editor) writeFile(expected, path, content string) error {
	session, hooks, err := api.deps()
	if err != nil {
		return err
	}
	_, err = WithUser(session, func(ctx context.Context) (struct{}, error) {
		if expected != "" {
			if current, ok := userctx.SessionIDFromContext(ctx); !ok || current != expected {
				return struct{}{}, errors.New("editor session changed")
			}
		}
		if err := requireEditorUser(ctx); err != nil {
			return struct{}{}, err
		}
		p := strings.TrimSpace(path)
		if p == "" {
			return struct{}{}, fmt.Errorf("path vazio")
		}
		p, err := api.resolveUserFilePath(ctx, p)
		if err != nil {
			return struct{}{}, err
		}
		if existing, readErr := readEditorFilePrefix(p); readErr == nil {
			if err := docextract.CheckWritable(existing, p); err != nil {
				return struct{}{}, err
			}
		} else if !os.IsNotExist(readErr) {
			return struct{}{}, fmt.Errorf("não foi possível classificar o arquivo antes de salvar: %w", readErr)
		}
		if err := docextract.CheckWritableString(content, p); err != nil {
			return struct{}{}, err
		}
		perm := os.FileMode(0644)
		if info, statErr := os.Stat(p); statErr == nil {
			perm = info.Mode().Perm()
		}
		commit := hooks.MarkSelfWrite(p)
		if err := filesystem.WriteFileBytesReplacing(p, []byte(content), perm); err != nil {
			if commit != nil {
				commit(false)
			}
			return struct{}{}, fmt.Errorf("falha ao salvar arquivo: %w", err)
		}
		if commit != nil {
			commit(true)
		}
		return struct{}{}, nil
	})
	return err
}

// EditorRenameFile renomeia um arquivo existente no disco.
func (api *Editor) EditorRenameFile(oldPath string, newBaseName string) (string, error) {
	session, _, err := api.deps()
	if err != nil {
		return "", err
	}
	return WithUser(session, func(ctx context.Context) (string, error) {
		resolvedOldPath, err := api.resolveUserFilePath(ctx, oldPath)
		if err != nil {
			return "", err
		}
		return filesystem.RenameFileSameDirWithPolicy(resolvedOldPath, newBaseName, filesystem.EditorPolicy())
	})
}

// EditorSaveFileDialog abre o diálogo nativo de salvar e retorna o path escolhido.
// labels deve vir já traduzido do frontend (i18n); campos vazios usam fallback pt-BR.
// Precedência do nome sugerido: suggestedFilename > labels.DefaultFilename > "documento.md".
func (api *Editor) EditorSaveFileDialog(suggestedFilename string, labels apidto.FileDialogLabels) (string, error) {
	session, hooks, err := api.deps()
	if err != nil {
		return "", err
	}
	return WithUser(session, func(ctx context.Context) (string, error) {
		if err := requireEditorUser(ctx); err != nil {
			return "", err
		}
		validateDialog, err := api.captureDialogSession(ctx)
		if err != nil {
			return "", err
		}
		if hooks.AppContext() == nil {
			return "", fmt.Errorf("app não inicializado")
		}
		dialog := hooks.Dialog()
		if dialog == nil {
			return "", fmt.Errorf("app não inicializado")
		}
		def := strings.TrimSpace(suggestedFilename)
		if def == "" {
			def = orDefault(labels.DefaultFilename, "documento.md")
		}
		path, err := dialog.SaveFileDialog(ports.SaveFileOptions{
			Title:           orDefault(labels.Title, "Salvar arquivo"),
			DefaultFilename: def,
			Filters:         dialogFilters(labels, false),
		})
		if err != nil {
			return "", err
		}
		if err := validateDialog(); err != nil {
			return "", err
		}
		return path, nil
	})
}

// captureDialogSession exige a prova de sessão do wiring de produção.
// Identidade de usuário isolada não detecta logout/login da mesma conta.
func (api *Editor) captureDialogSession(ctx context.Context) (func() error, error) {
	api.mu.RLock()
	hook := api.hooks.CaptureDialogSession
	api.mu.RUnlock()
	if hook == nil {
		return nil, ErrEditorNotWired
	}
	validate, err := hook(ctx)
	if err != nil {
		return nil, err
	}
	if validate == nil {
		return nil, ErrEditorNotWired
	}
	return validate, nil
}

// EditorWatchFile observa mudanças externas no arquivo.
func (api *Editor) EditorWatchFile(path string) error {
	session, hooks, err := api.deps()
	if err != nil {
		return err
	}
	_, err = WithUser(session, func(ctx context.Context) (struct{}, error) {
		if err := requireEditorUser(ctx); err != nil {
			return struct{}{}, err
		}
		if hooks.AppContext() == nil {
			return struct{}{}, fmt.Errorf("app não inicializado")
		}
		p := strings.TrimSpace(path)
		if p == "" {
			return struct{}{}, fmt.Errorf("path vazio")
		}
		p, err := api.resolveUserFilePath(ctx, p)
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, hooks.WatchFile(p)
	})
	return err
}

// EditorUnwatchFile deixa de observar o arquivo.
func (api *Editor) EditorUnwatchFile(path string) error {
	session, hooks, err := api.deps()
	if err != nil {
		return err
	}
	_, err = WithUser(session, func(ctx context.Context) (struct{}, error) {
		if err := requireEditorUser(ctx); err != nil {
			return struct{}{}, err
		}
		if hooks.AppContext() == nil {
			return struct{}{}, fmt.Errorf("app não inicializado")
		}
		p := strings.TrimSpace(path)
		if p == "" {
			return struct{}{}, fmt.Errorf("path vazio")
		}
		p, err := api.resolveUserFilePath(ctx, p)
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, hooks.UnwatchFile(p)
	})
	return err
}
