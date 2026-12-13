package wailsapi

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"assistente/internal/apidto"
	"assistente/internal/configdir"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/docextract"
	sqlitegorm "assistente/internal/sqlite"
	"assistente/internal/tools/filesystem"
	"assistente/internal/userctx"
	"gorm.io/gorm"
)

const editorTestUserID = "01991f7c-1000-7000-8000-000000000001"

func writeEditorTestDOCX(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range map[string]string{
		"[Content_Types].xml": `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`,
		"word/document.xml":   `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`,
	} {
		entry, createErr := zw.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, writeErr := entry.Write([]byte(content)); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestEditorNotWired(t *testing.T) {
	t.Parallel()
	api := NewEditor()
	if _, err := api.EditorGetDraftPath("x"); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorGetDraftPath: got %v", err)
	}
	if err := api.EditorWriteDraft("x", ""); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorWriteDraft: got %v", err)
	}
	if _, err := api.EditorReadDraft("x"); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorReadDraft: got %v", err)
	}
	if err := api.EditorDeleteDraft("x"); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorDeleteDraft: got %v", err)
	}
	if _, err := api.EditorLoadState(); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorLoadState: got %v", err)
	}
	if err := api.EditorSaveState(apidto.EditorState{}); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorSaveState: got %v", err)
	}
	if _, err := api.EditorOpenFile(apidto.FileDialogLabels{}); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorOpenFile: got %v", err)
	}
	if _, err := api.EditorReadFile("x"); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorReadFile: got %v", err)
	}
	if _, err := api.EditorGetFileInfo("x"); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorGetFileInfo: got %v", err)
	}
	if err := api.EditorWriteFile("x", ""); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorWriteFile: got %v", err)
	}
	if _, err := api.EditorRenameFile("a", "b"); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorRenameFile: got %v", err)
	}
	if _, err := api.EditorSaveFileDialog("x", apidto.FileDialogLabels{}); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorSaveFileDialog: got %v", err)
	}
	if err := api.EditorWatchFile("x"); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorWatchFile: got %v", err)
	}
	if err := api.EditorUnwatchFile("x"); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("EditorUnwatchFile: got %v", err)
	}
}

func TestEditorAttachNilHooksStillNotWired(t *testing.T) {
	t.Parallel()
	api := NewEditor()
	AttachEditor(api, stubSession{}, EditorHooks{})
	if _, err := api.EditorLoadState(); !errors.Is(err, ErrEditorNotWired) {
		t.Fatalf("hooks vazios: got %v", err)
	}
}

func TestEditorUsesWithUserNotRequireAuth(t *testing.T) {
	t.Parallel()
	semAuth := errors.New("sessão não autenticada")
	api := NewEditor()
	AttachEditor(api, stubSession{err: semAuth}, EditorHooks{
		AppContext:    func() context.Context { return nil },
		Dialog:        func() ports.SystemDialogPort { return nil },
		MarkSelfWrite: func(path string) func(bool) { return nil },
		WatchFile:     func(path string) error { return nil },
		UnwatchFile:   func(path string) error { return nil },
	})

	casos := []struct {
		nome string
		fn   func() error
	}{
		{"EditorGetDraftPath", func() error {
			_, err := api.EditorGetDraftPath("x")
			return err
		}},
		{"EditorWriteDraft", func() error {
			return api.EditorWriteDraft("x", "")
		}},
		{"EditorReadDraft", func() error {
			_, err := api.EditorReadDraft("x")
			return err
		}},
		{"EditorDeleteDraft", func() error {
			return api.EditorDeleteDraft("x")
		}},
		{"EditorLoadState", func() error {
			_, err := api.EditorLoadState()
			return err
		}},
		{"EditorSaveState", func() error {
			return api.EditorSaveState(apidto.EditorState{})
		}},
		{"EditorOpenFile", func() error {
			_, err := api.EditorOpenFile(apidto.FileDialogLabels{})
			return err
		}},
		{"EditorReadFile", func() error {
			_, err := api.EditorReadFile("x")
			return err
		}},
		{"EditorGetFileInfo", func() error {
			_, err := api.EditorGetFileInfo("x")
			return err
		}},
		{"EditorWriteFile", func() error {
			return api.EditorWriteFile("x", "")
		}},
		{"EditorRenameFile", func() error {
			_, err := api.EditorRenameFile("a", "b")
			return err
		}},
		{"EditorSaveFileDialog", func() error {
			_, err := api.EditorSaveFileDialog("x", apidto.FileDialogLabels{})
			return err
		}},
		{"EditorWatchFile", func() error {
			return api.EditorWatchFile("x")
		}},
		{"EditorUnwatchFile", func() error {
			return api.EditorUnwatchFile("x")
		}},
	}
	for _, c := range casos {
		c := c
		t.Run(c.nome, func(t *testing.T) {
			t.Parallel()
			if err := c.fn(); !errors.Is(err, semAuth) {
				t.Fatalf("erro = %v, quer o da sessão", err)
			}
		})
	}
}

func TestEditorUsesWithUserNotRequireAuthSource(t *testing.T) {
	t.Parallel()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller")
	}
	src, err := os.ReadFile(filepath.Join(filepath.Dir(thisFile), "editor.go"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	if strings.Contains(body, "requireAuthenticatedContext(") {
		t.Fatal("editor.go não deve chamar requireAuthenticatedContext(; use WithUser")
	}
	if !strings.Contains(body, "WithUser(session,") {
		t.Fatal("editor.go deve chamar WithUser(session,")
	}
}

func setupEditorAPITest(t *testing.T) *Editor {
	t.Helper()
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	api := NewEditor()
	AttachEditor(api, stubSession{ctx: database.WithUserID(context.Background(), editorTestUserID)}, EditorHooks{
		AppContext:    func() context.Context { return context.Background() },
		Dialog:        func() ports.SystemDialogPort { return nil },
		MarkSelfWrite: func(path string) func(bool) { return func(bool) {} },
		WatchFile:     func(path string) error { return nil },
		UnwatchFile:   func(path string) error { return nil },
	})
	return api
}

func attachEditorForUser(userID string) *Editor {
	api := NewEditor()
	AttachEditor(api, stubSession{ctx: database.WithUserID(context.Background(), userID)}, EditorHooks{
		AppContext:    func() context.Context { return context.Background() },
		Dialog:        func() ports.SystemDialogPort { return nil },
		MarkSelfWrite: func(path string) func(bool) { return func(bool) {} },
		WatchFile:     func(path string) error { return nil },
		UnwatchFile:   func(path string) error { return nil },
	})
	return api
}

func editorTestPaths(t *testing.T) editorUserPaths {
	t.Helper()
	paths, err := editorPathsForUser(editorTestUserID)
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestEditorSaveDraftForSession(t *testing.T) {
	api := setupEditorAPITest(t)
	ctx := userctx.WithSessionID(database.WithUserID(t.Context(), editorTestUserID), "current")
	api.session = stubSession{ctx: ctx}
	file := filepath.Join(t.TempDir(), "external.md")
	if err := api.EditorSaveFileForSession("previous", file, "private"); err == nil {
		t.Fatal("stale file write")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := api.EditorSaveFileForSession("current", file, "saved"); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"previous", ""} {
		if _, err := api.EditorSaveDraftForSession(expected, "draft", "private"); err == nil {
			t.Fatal("accepted stale session")
		}
	}
	if _, err := api.EditorReadDraft("draft"); err == nil {
		t.Fatal("unexpected draft")
	}
	if p, err := api.EditorFindSavedDraft("current", "draft"); err != nil || p != "" {
		t.Fatal(p, err)
	}
	path, err := api.EditorSaveDraftForSession("current", "draft", "saved")
	if err != nil {
		t.Fatal(err)
	}
	if p, err := api.EditorFindSavedDraft("previous", "draft"); err == nil || p != "" {
		t.Fatal(p, err)
	}
	if p, err := api.EditorFindSavedDraft("current", "draft"); err != nil || p != path {
		t.Fatal(p, err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "saved" {
		t.Fatal(string(content), err)
	}
}

func TestEditorRejectsContextWithoutUserID(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	api := NewEditor()
	AttachEditor(api, stubSession{ctx: context.Background()}, EditorHooks{
		AppContext:    func() context.Context { return context.Background() },
		Dialog:        func() ports.SystemDialogPort { return &fakeDialog{} },
		MarkSelfWrite: func(path string) func(bool) { return func(bool) {} },
		WatchFile:     func(path string) error { return nil },
		UnwatchFile:   func(path string) error { return nil },
	})

	if _, err := api.EditorGetDraftPath("draft"); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("draft sem userID: %v", err)
	}
	if _, err := api.EditorReadFile(filepath.Join(tempDir, "doc.md")); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("arquivo sem userID: %v", err)
	}
	if err := api.EditorWatchFile(filepath.Join(tempDir, "doc.md")); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("watch sem userID: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tempDir, ".assistente", "users")); !os.IsNotExist(err) {
		t.Fatalf("operação sem userID criou storage: %v", err)
	}
}

func TestEditorRejectsEmptyFilePathBeforePreparingStorage(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	api := attachEditorForUser(editorTestUserID)
	if _, err := api.EditorRenameFile(" \t ", "novo.md"); err == nil || !strings.Contains(err.Error(), "path vazio") {
		t.Fatalf("rename com path vazio: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tempDir, ".assistente", "users")); !os.IsNotExist(err) {
		t.Fatalf("path vazio preparou storage inesperadamente: %v", err)
	}
}

func TestEditorPathInsideIsCaseInsensitiveOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("semântica específica de paths Windows")
	}
	base := `C:\Users\Pessoa\.assistente\users`
	candidate := `c:\users\pessoa\.ASSISTENTE\USERS\outro\editor\state.json`
	if !pathInside(base, candidate) {
		t.Fatalf("pathInside deveria ignorar casing no Windows: base=%q candidate=%q", base, candidate)
	}
}

func TestEditorIsolatesDraftsAndStateBetweenUsers(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	userA := "01991f7c-1000-7000-8000-00000000000a"
	userB := "01991f7c-1000-7000-8000-00000000000b"
	apiA := attachEditorForUser(userA)
	apiB := attachEditorForUser(userB)

	if err := apiA.EditorWriteDraft("mesmo-id", "segredo A"); err != nil {
		t.Fatal(err)
	}
	if err := apiB.EditorWriteDraft("mesmo-id", "segredo B"); err != nil {
		t.Fatal(err)
	}
	if err := apiA.EditorSaveState(apidto.EditorState{FileModeByPath: map[string]string{"a.md": "rich"}}); err != nil {
		t.Fatal(err)
	}
	if err := apiB.EditorSaveState(apidto.EditorState{FileModeByPath: map[string]string{"b.md": "markdown"}}); err != nil {
		t.Fatal(err)
	}

	gotA, err := apiA.EditorReadDraft("mesmo-id")
	if err != nil || gotA != "segredo A" {
		t.Fatalf("draft A = %q, %v", gotA, err)
	}
	gotB, err := apiB.EditorReadDraft("mesmo-id")
	if err != nil || gotB != "segredo B" {
		t.Fatalf("draft B = %q, %v", gotB, err)
	}
	stateA, err := apiA.EditorLoadState()
	if err != nil || stateA.FileModeByPath["a.md"] != "rich" || stateA.FileModeByPath["b.md"] != "" {
		t.Fatalf("state A inesperado: %+v, %v", stateA, err)
	}
	stateB, err := apiB.EditorLoadState()
	if err != nil || stateB.FileModeByPath["b.md"] != "markdown" || stateB.FileModeByPath["a.md"] != "" {
		t.Fatalf("state B inesperado: %+v, %v", stateB, err)
	}

	pathA, _ := apiA.EditorGetDraftPath("mesmo-id")
	pathB, _ := apiB.EditorGetDraftPath("mesmo-id")
	if pathA == pathB || !strings.Contains(pathA, filepath.Join("users", userA)) || !strings.Contains(pathB, filepath.Join("users", userB)) {
		t.Fatalf("paths não isolados: A=%q B=%q", pathA, pathB)
	}
	if _, err := apiB.EditorReadFile(pathA); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("usuário B abriu draft A como arquivo comum: %v", err)
	}
	if err := apiB.EditorWriteFile(pathA, "sobrescrito"); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("usuário B escreveu draft A como arquivo comum: %v", err)
	}
	if err := apiB.EditorWatchFile(pathA); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("usuário B observou draft A como arquivo comum: %v", err)
	}
	if len(apiA.prepared) != 1 || len(apiB.prepared) != 1 {
		t.Fatalf("preparação deveria ser cacheada uma vez por API: A=%d B=%d", len(apiA.prepared), len(apiB.prepared))
	}
}

func TestEditorAllowsFilesInAuthenticatedUserRootOutsideEditor(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	userA := "01991f7c-1000-7000-8000-000000000074"
	userB := "01991f7c-1000-7000-8000-000000000075"
	apiA := attachEditorForUser(userA)
	apiB := attachEditorForUser(userB)
	if _, err := apiA.EditorLoadState(); err != nil {
		t.Fatal(err)
	}
	if _, err := apiB.EditorLoadState(); err != nil {
		t.Fatal(err)
	}
	pathsA, _ := editorPathsForUser(userA)
	ownFile := filepath.Join(filepath.Dir(pathsA.root), "anexos", "proprio.md")
	if err := os.MkdirAll(filepath.Dir(ownFile), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ownFile, []byte("arquivo próprio"), 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := apiA.EditorReadFile(ownFile); err != nil {
		t.Fatalf("usuário não abriu arquivo da própria raiz: %v", err)
	}
	if err := apiA.EditorWriteFile(ownFile, "atualizado"); err != nil {
		t.Fatalf("usuário não escreveu arquivo da própria raiz: %v", err)
	}
	if _, err := apiB.EditorReadFile(ownFile); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("outro usuário abriu arquivo de A: %v", err)
	}
}

func TestEditorBlocksCrossUserSymlinkPaths(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	userA := "01991f7c-1000-7000-8000-00000000005a"
	userB := "01991f7c-1000-7000-8000-00000000005b"
	apiA := attachEditorForUser(userA)
	apiB := attachEditorForUser(userB)
	if err := apiB.EditorWriteDraft("segredo", "conteúdo B"); err != nil {
		t.Fatal(err)
	}
	pathsA, _ := editorPathsForUser(userA)
	pathsB, _ := editorPathsForUser(userB)
	if err := os.MkdirAll(pathsA.root, 0700); err != nil {
		t.Fatal(err)
	}

	dirLink := filepath.Join(pathsA.root, "atalho-b")
	if err := os.Symlink(pathsB.draftDir, dirLink); err != nil {
		t.Skipf("symlink indisponível neste ambiente: %v", err)
	}
	escapedExisting := filepath.Join(dirLink, "segredo.md")
	if _, err := apiA.EditorReadFile(escapedExisting); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("leitura via symlink atravessou usuário: %v", err)
	}
	if err := apiA.EditorWatchFile(escapedExisting); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("watch via symlink atravessou usuário: %v", err)
	}

	danglingLink := filepath.Join(pathsA.root, "novo-b.md")
	targetB := filepath.Join(pathsB.draftDir, "novo-b.md")
	if err := os.Symlink(targetB, danglingLink); err != nil {
		t.Fatal(err)
	}
	if err := apiA.EditorWriteFile(danglingLink, "não autorizado"); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("escrita via symlink pendurado atravessou usuário: %v", err)
	}
	if _, err := os.Stat(targetB); !os.IsNotExist(err) {
		t.Fatalf("alvo de B foi criado: %v", err)
	}
}

func TestEditorBlocksSymlinksInPrivateDraftAndStateFiles(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	userA := "01991f7c-1000-7000-8000-000000000072"
	userB := "01991f7c-1000-7000-8000-000000000073"
	apiA := attachEditorForUser(userA)
	apiB := attachEditorForUser(userB)
	if err := apiA.EditorWriteDraft("inicial", "A"); err != nil {
		t.Fatal(err)
	}
	if err := apiB.EditorWriteDraft("segredo", "segredo B"); err != nil {
		t.Fatal(err)
	}
	stateB := apidto.EditorState{FileModeByPath: map[string]string{"b.md": "rich"}}
	if err := apiB.EditorSaveState(stateB); err != nil {
		t.Fatal(err)
	}
	pathsA, _ := editorPathsForUser(userA)
	pathsB, _ := editorPathsForUser(userB)

	draftLink := filepath.Join(pathsA.draftDir, "atalho.md")
	draftB := filepath.Join(pathsB.draftDir, "segredo.md")
	if err := os.Symlink(draftB, draftLink); err != nil {
		t.Skipf("symlink de arquivo indisponível neste ambiente: %v", err)
	}
	if _, err := apiA.EditorReadDraft("atalho"); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("leitura de draft seguiu symlink cross-user: %v", err)
	}
	if err := apiA.EditorWriteDraft("atalho", "sobrescrito"); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("escrita de draft seguiu symlink cross-user: %v", err)
	}
	if got, err := apiB.EditorReadDraft("segredo"); err != nil || got != "segredo B" {
		t.Fatalf("draft de B foi alterado: %q, %v", got, err)
	}

	if err := apiA.EditorSaveState(apidto.EditorState{}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(pathsA.state); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(pathsB.state, pathsA.state); err != nil {
		t.Fatal(err)
	}
	if _, err := apiA.EditorLoadState(); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("leitura de state seguiu symlink cross-user: %v", err)
	}
	if err := apiA.EditorSaveState(apidto.EditorState{FileModeByPath: map[string]string{"ataque.md": "rich"}}); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("escrita de state seguiu symlink cross-user: %v", err)
	}
	gotStateB, err := apiB.EditorLoadState()
	if err != nil || gotStateB.FileModeByPath["b.md"] != "rich" || gotStateB.FileModeByPath["ataque.md"] != "" {
		t.Fatalf("state de B foi alterado: %+v, %v", gotStateB, err)
	}
}

func TestEditorLegacyMigrationBelongsOnlyToFirstEligibleUser(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	legacyDir := legacyEditorDir()
	if err := os.MkdirAll(filepath.Join(legacyDir, "drafts"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "drafts", "legado.md"), []byte("conteúdo legado"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "state.json"), []byte(`{"fileModeByPath":{"legado.md":"rich"}}`), 0600); err != nil {
		t.Fatal(err)
	}

	userA := "01991f7c-1000-7000-8000-00000000001a"
	userB := "01991f7c-1000-7000-8000-00000000001b"
	apiA := attachEditorForUser(userA)
	apiB := attachEditorForUser(userB)

	got, err := apiA.EditorReadDraft("legado")
	if err != nil || got != "conteúdo legado" {
		t.Fatalf("primeiro usuário não adotou draft: %q, %v", got, err)
	}
	state, err := apiA.EditorLoadState()
	if err != nil || state.FileModeByPath["legado.md"] != "rich" {
		t.Fatalf("primeiro usuário não adotou state: %+v, %v", state, err)
	}
	pathsB, err := editorPathsForUser(userB)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pathsB.draftDir, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pathsB.root, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pathsB.draftDir, 0777); err != nil {
		t.Fatal(err)
	}
	if _, err := apiB.EditorReadDraft("legado"); err == nil {
		t.Fatal("segundo usuário herdou draft legado")
	}
	if _, err := apiB.EditorReadFile(filepath.Join(legacyDir, "drafts", "legado.md")); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("segundo usuário abriu legado como arquivo comum: %v", err)
	}
	stateB, err := apiB.EditorLoadState()
	if err != nil || len(stateB.FileModeByPath) != 0 {
		t.Fatalf("segundo usuário herdou state: %+v, %v", stateB, err)
	}
	if data, err := os.ReadFile(filepath.Join(legacyDir, "drafts", "legado.md")); err != nil || string(data) != "conteúdo legado" {
		t.Fatalf("migração apagou/alterou legado: %q, %v", data, err)
	}

	var claim editorMigrationClaim
	data, err := os.ReadFile(editorMigrationClaimPath())
	if err != nil || json.Unmarshal(data, &claim) != nil {
		t.Fatalf("claim inválido: %s, %v", data, err)
	}
	if claim.UserID != userA {
		t.Fatalf("claim inesperado: %+v", claim)
	}
	if runtime.GOOS != "windows" {
		for _, path := range []string{pathsB.root, pathsB.draftDir} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0700 {
				t.Fatalf("diretório do segundo usuário %s perm = %04o, quer 0700", path, got)
			}
		}
	}
	pathsA, err := editorPathsForUser(userA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pathsA.root, ".legacy-migration-v1-complete")); err != nil {
		t.Fatalf("marcador de conclusão ausente: %v", err)
	}
}

func TestPublishedEditor019UpgradesDirectlyFromDatabase(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	dbFile := filepath.Join(tempDir, ".assistente", "conversations.db")
	if err := os.MkdirAll(filepath.Dir(dbFile), 0700); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join("..", "database", "testdata", "published", "0.1.9.sql"))
	if err != nil {
		t.Fatal(err)
	}
	seed, err := gorm.Open(sqlitegorm.Open(dbFile), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Exec(string(fixture)).Error; err != nil {
		t.Fatalf("carregar fixture do editor 0.1.9: %v", err)
	}
	sqlSeed, err := seed.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlSeed.Close(); err != nil {
		t.Fatal(err)
	}

	restore := database.SetDB(nil, t.TempDir())
	if err := database.Init(); err != nil {
		t.Fatalf("startup direto da 0.1.9: %v", err)
	}
	t.Cleanup(func() {
		_ = database.Close()
		restore()
	})

	userA := "01991f7c-1000-7000-8000-000000000091"
	apiA := attachEditorForUser(userA)
	state, err := apiA.EditorLoadState()
	if err != nil {
		t.Fatal(err)
	}
	if state.FileModeByPath["documento-sintetico.md"] != "rich" ||
		state.MergeSessionsByTabId["tab-publicada"].MineDraftId != "rascunho-publicado" {
		t.Fatalf("estado 0.1.9 não preservado: %+v", state)
	}
	if got, err := apiA.EditorReadDraft("rascunho-publicado"); err != nil || got != "# Conteúdo sintético 0.1.9" {
		t.Fatalf("draft 0.1.9 não preservado: %q, %v", got, err)
	}
	if got, err := apiA.EditorReadDraft("rascunho-conflito"); err != nil || got != "versão sintética local" {
		t.Fatalf("draft de merge 0.1.9 não preservado: %q, %v", got, err)
	}

	if err := apiA.EditorWriteDraft("rascunho-publicado", "edição posterior"); err != nil {
		t.Fatal(err)
	}
	if _, err := apiA.EditorLoadState(); err != nil {
		t.Fatal(err)
	}
	if got, _ := apiA.EditorReadDraft("rascunho-publicado"); got != "edição posterior" {
		t.Fatalf("segunda passagem sobrescreveu edição: %q", got)
	}

	userB := "01991f7c-1000-7000-8000-000000000092"
	apiB := attachEditorForUser(userB)
	if _, err := apiB.EditorReadDraft("rascunho-publicado"); err == nil {
		t.Fatal("segundo usuário herdou dados do editor 0.1.9")
	}
	stateB, err := apiB.EditorLoadState()
	if err != nil || len(stateB.FileModeByPath) != 0 {
		t.Fatalf("segundo usuário herdou estado 0.1.9: %+v, %v", stateB, err)
	}

	var sourceCount int64
	if err := database.DB().Table("editor_documents").Count(&sourceCount).Error; err != nil || sourceCount != 2 {
		t.Fatalf("tabelas de origem foram alteradas: count=%d err=%v", sourceCount, err)
	}
	assertPrivateEditorFixturePermissions(t, userA)
}

func TestPublishedEditorFilesystemLayoutsUpgradeDirectly(t *testing.T) {
	for _, version := range []string{"0.2.0", "0.3.0", "0.4.0", "0.5.0"} {
		t.Run(version, func(t *testing.T) {
			tempDir := t.TempDir()
			t.Setenv("HOME", tempDir)
			t.Setenv("USERPROFILE", tempDir)
			configdir.ResetForTests()
			t.Cleanup(configdir.ResetForTests)

			fixtureRoot := filepath.Join("testdata", "published", version, "editor")
			stateBytes, err := os.ReadFile(filepath.Join(fixtureRoot, "state.json"))
			if err != nil {
				t.Fatal(err)
			}
			draftID := "rascunho-" + version
			draftBytes, err := os.ReadFile(filepath.Join(fixtureRoot, "drafts", draftID+".md"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(legacyEditorDir(), "drafts"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(legacyEditorDir(), "state.json"), stateBytes, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(legacyEditorDir(), "drafts", draftID+".md"), draftBytes, 0600); err != nil {
				t.Fatal(err)
			}

			userA := "01991f7c-1000-7000-8000-0000000000a1"
			apiA := attachEditorForUser(userA)
			state, err := apiA.EditorLoadState()
			if err != nil {
				t.Fatal(err)
			}
			pathKey := "documento-sintetico-" + version + ".md"
			if state.FileModeByPath[pathKey] == "" || state.MergeSessionsByTabId["tab-"+version].MineDraftId != draftID {
				t.Fatalf("estado %s não preservado: %+v", version, state)
			}
			if got, err := apiA.EditorReadDraft(draftID); err != nil || string(draftBytes) != got {
				t.Fatalf("draft %s não preservado: %q, %v", version, got, err)
			}

			if err := apiA.EditorWriteDraft(draftID, "edição posterior "+version); err != nil {
				t.Fatal(err)
			}
			if _, err := apiA.EditorLoadState(); err != nil {
				t.Fatal(err)
			}
			if got, _ := apiA.EditorReadDraft(draftID); got != "edição posterior "+version {
				t.Fatalf("segunda passagem %s sobrescreveu edição: %q", version, got)
			}

			apiB := attachEditorForUser("01991f7c-1000-7000-8000-0000000000b2")
			if _, err := apiB.EditorReadDraft(draftID); err == nil {
				t.Fatalf("segundo usuário herdou fixture %s", version)
			}
			if source, err := os.ReadFile(filepath.Join(legacyEditorDir(), "drafts", draftID+".md")); err != nil || string(source) != string(draftBytes) {
				t.Fatalf("origem %s foi alterada: %q, %v", version, source, err)
			}
			assertPrivateEditorFixturePermissions(t, userA)
		})
	}
}

func assertPrivateEditorFixturePermissions(t *testing.T, userID string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	paths, err := editorPathsForUser(userID)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{paths.root, paths.draftDir} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("permissão de diretório %s: %v, %v", path, info, err)
		}
	}
	files := []string{paths.state}
	entries, err := os.ReadDir(paths.draftDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		files = append(files, filepath.Join(paths.draftDir, entry.Name()))
	}
	for _, path := range files {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("permissão de arquivo %s: %v, %v", path, info, err)
		}
	}
}

func TestEditorLegacyMigrationRejectsStorageSymlinkForNonOwner(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	legacyDir := legacyEditorDir()
	if err := os.MkdirAll(legacyDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "state.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	ownerID := "01991f7c-1000-7000-8000-00000000006c"
	if _, err := attachEditorForUser(ownerID).EditorLoadState(); err != nil {
		t.Fatalf("dono não adquiriu claim legado: %v", err)
	}

	otherID := "01991f7c-1000-7000-8000-00000000006d"
	otherPaths, err := editorPathsForUser(otherID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(otherPaths.root), 0700); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	sentinel := filepath.Join(external, "sentinela.txt")
	if err := os.WriteFile(sentinel, []byte("não alterar"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, otherPaths.root); err != nil {
		t.Skipf("symlink de diretório indisponível neste ambiente: %v", err)
	}

	if _, err := attachEditorForUser(otherID).EditorLoadState(); err == nil {
		t.Fatal("storage symlinkado do segundo usuário não falhou fechado")
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "não alterar" {
		t.Fatalf("destino externo foi alterado: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(external, "drafts")); !os.IsNotExist(err) {
		t.Fatalf("migração seguiu symlink e criou drafts externos: %v", err)
	}
}

func TestEditorRejectsSymlinkedUserDirectory(t *testing.T) {
	for _, targetKind := range []string{"outside-users", "other-user"} {
		t.Run(targetKind, func(t *testing.T) {
			tempDir := t.TempDir()
			t.Setenv("HOME", tempDir)
			t.Setenv("USERPROFILE", tempDir)
			configdir.ResetForTests()
			t.Cleanup(configdir.ResetForTests)

			userID := "01991f7c-1000-7000-8000-00000000006e"
			paths, err := editorPathsForUser(userID)
			if err != nil {
				t.Fatal(err)
			}
			usersRoot := filepath.Dir(filepath.Dir(paths.root))
			if err := os.MkdirAll(usersRoot, 0700); err != nil {
				t.Fatal(err)
			}
			target := t.TempDir()
			if targetKind == "other-user" {
				target = filepath.Join(usersRoot, "01991f7c-1000-7000-8000-00000000006f")
				if err := os.MkdirAll(target, 0700); err != nil {
					t.Fatal(err)
				}
			}
			sentinel := filepath.Join(target, "sentinela.txt")
			if err := os.WriteFile(sentinel, []byte("não alterar"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Dir(paths.root)); err != nil {
				t.Skipf("symlink de diretório indisponível neste ambiente: %v", err)
			}

			if _, err := attachEditorForUser(userID).EditorLoadState(); !errors.Is(err, database.ErrUserScopeRequired) {
				t.Fatalf("diretório de usuário symlinkado não falhou fechado: %v", err)
			}
			if data, err := os.ReadFile(sentinel); err != nil || string(data) != "não alterar" {
				t.Fatalf("destino externo foi alterado: %q, %v", data, err)
			}
			if _, err := os.Stat(filepath.Join(target, "editor")); !os.IsNotExist(err) {
				t.Fatalf("storage foi criado através do symlink pai: %v", err)
			}
		})
	}
}

func TestEditorRevalidatesPreparedStorageAfterSymlinkSwap(t *testing.T) {
	for _, component := range []string{"user", "editor", "drafts"} {
		t.Run(component, func(t *testing.T) {
			tempDir := t.TempDir()
			t.Setenv("HOME", tempDir)
			t.Setenv("USERPROFILE", tempDir)
			configdir.ResetForTests()
			t.Cleanup(configdir.ResetForTests)

			userID := "01991f7c-1000-7000-8000-000000000071"
			api := attachEditorForUser(userID)
			if err := api.EditorWriteDraft("antes", "conteúdo inicial"); err != nil {
				t.Fatalf("preparação inicial: %v", err)
			}
			paths, err := editorPathsForUser(userID)
			if err != nil {
				t.Fatal(err)
			}

			var replacedPath string
			switch component {
			case "user":
				replacedPath = filepath.Dir(paths.root)
			case "editor":
				replacedPath = paths.root
			default:
				replacedPath = paths.draftDir
			}
			if err := os.RemoveAll(replacedPath); err != nil {
				t.Fatal(err)
			}
			external := t.TempDir()
			sentinel := filepath.Join(external, "sentinela.txt")
			if err := os.WriteFile(sentinel, []byte("não alterar"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(external, replacedPath); err != nil {
				t.Skipf("symlink de diretório indisponível neste ambiente: %v", err)
			}

			if err := api.EditorWriteDraft("depois", "não gravar"); !errors.Is(err, database.ErrUserScopeRequired) {
				t.Fatalf("cache aceitou troca por symlink em %s: %v", component, err)
			}
			if data, err := os.ReadFile(sentinel); err != nil || string(data) != "não alterar" {
				t.Fatalf("alvo externo foi alterado: %q, %v", data, err)
			}
			entries, err := os.ReadDir(external)
			if err != nil || len(entries) != 1 || entries[0].Name() != "sentinela.txt" {
				t.Fatalf("storage foi criado no alvo externo: %+v, %v", entries, err)
			}
			if len(api.prepared) != 0 {
				t.Fatalf("cache inválido não foi removido: %+v", api.prepared)
			}
		})
	}
}

func TestEditorLegacyMigrationTightensPreexistingDestinations(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	legacyDir := legacyEditorDir()
	if err := os.MkdirAll(filepath.Join(legacyDir, "drafts"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "state.json"), []byte(`{"fileModeByPath":{"legado.md":"rich"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "drafts", "legado.md"), []byte("origem legada"), 0600); err != nil {
		t.Fatal(err)
	}

	userID := "01991f7c-1000-7000-8000-00000000006a"
	paths, err := editorPathsForUser(userID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.draftDir, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(paths.root, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(paths.draftDir, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.state, []byte(`{"fileModeByPath":{"destino.md":"source"}}`), 0666); err != nil {
		t.Fatal(err)
	}
	draftPath := filepath.Join(paths.draftDir, "legado.md")
	if err := os.WriteFile(draftPath, []byte("destino preservado"), 0666); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if err := os.Chmod(paths.state, 0666); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(draftPath, 0666); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.Chmod(paths.state, 0400); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(draftPath, 0400); err != nil {
			t.Fatal(err)
		}
	}

	api := attachEditorForUser(userID)
	state, err := api.EditorLoadState()
	if err != nil {
		t.Fatalf("migração falhou ao restringir destinos: %v", err)
	}
	if state.FileModeByPath["destino.md"] != "source" {
		t.Fatalf("state preexistente foi sobrescrito: %+v", state)
	}
	if got, err := api.EditorReadDraft("legado"); err != nil || got != "destino preservado" {
		t.Fatalf("draft preexistente foi sobrescrito: %q, %v", got, err)
	}

	for _, path := range []string{paths.root, paths.draftDir, paths.state, draftPath} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatalf("Lstat(%s): %v", path, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("destino privado virou symlink: %s", path)
		}
	}
	if runtime.GOOS == "windows" {
		// Windows não expõe o modelo POSIX completo em FileMode; o contrato
		// portável aqui é a operação concluir sem seguir links nem perder dados.
		return
	}
	for _, path := range []string{paths.root, paths.draftDir} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0700 {
			t.Fatalf("%s perm = %04o, quer 0700", path, got)
		}
	}
	for _, path := range []string{paths.state, draftPath} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0600 {
			t.Fatalf("%s perm = %04o, quer 0600", path, got)
		}
	}
}

func TestEditorLegacyMigrationRejectsDestinationSymlinks(t *testing.T) {
	for _, target := range []string{"state", "draft"} {
		t.Run(target, func(t *testing.T) {
			tempDir := t.TempDir()
			t.Setenv("HOME", tempDir)
			t.Setenv("USERPROFILE", tempDir)
			configdir.ResetForTests()
			t.Cleanup(configdir.ResetForTests)

			userID := "01991f7c-1000-7000-8000-00000000006b"
			paths, err := editorPathsForUser(userID)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(legacyEditorDir(), "drafts"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(paths.draftDir, 0700); err != nil {
				t.Fatal(err)
			}

			external := filepath.Join(tempDir, "externo-"+target+".txt")
			if err := os.WriteFile(external, []byte("não alterar"), 0600); err != nil {
				t.Fatal(err)
			}
			var legacy, destination string
			if target == "state" {
				legacy = filepath.Join(legacyEditorDir(), "state.json")
				destination = paths.state
			} else {
				legacy = filepath.Join(legacyEditorDir(), "drafts", "legado.md")
				destination = filepath.Join(paths.draftDir, "legado.md")
			}
			if err := os.WriteFile(legacy, []byte("conteúdo legado"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(external, destination); err != nil {
				t.Skipf("symlink indisponível neste ambiente: %v", err)
			}

			if _, err := attachEditorForUser(userID).EditorLoadState(); err == nil {
				t.Fatalf("migração seguiu symlink de destino de %s", target)
			}
			data, err := os.ReadFile(external)
			if err != nil || string(data) != "não alterar" {
				t.Fatalf("alvo externo foi alterado ou apagado: %q, %v", data, err)
			}
		})
	}
}

func TestEditorLegacyMigrationIgnoresSymlinks(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	external := t.TempDir()
	externalState := filepath.Join(external, "state.json")
	externalDraft := filepath.Join(external, "draft.md")
	if err := os.WriteFile(externalState, []byte(`{"fileModeByPath":{"vazou":"rich"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(externalDraft, []byte("segredo externo"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(legacyEditorDir(), "drafts"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(externalState, filepath.Join(legacyEditorDir(), "state.json")); err != nil {
		t.Skipf("symlink indisponível neste ambiente: %v", err)
	}
	if err := os.Symlink(externalDraft, filepath.Join(legacyEditorDir(), "drafts", "link.md")); err != nil {
		t.Fatal(err)
	}

	api := attachEditorForUser("01991f7c-1000-7000-8000-00000000007a")
	state, err := api.EditorLoadState()
	if err != nil || len(state.FileModeByPath) != 0 {
		t.Fatalf("state via symlink foi migrado: %+v, %v", state, err)
	}
	if _, err := api.EditorReadDraft("link"); err == nil {
		t.Fatal("draft via symlink foi migrado")
	}
	if data, err := os.ReadFile(externalDraft); err != nil || string(data) != "segredo externo" {
		t.Fatalf("alvo externo foi alterado: %q, %v", data, err)
	}
}

func TestEditorUnavailableAtomicPublishDisablesOnlyLegacyAdoption(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	if err := os.MkdirAll(filepath.Join(legacyEditorDir(), "drafts"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyEditorDir(), "drafts", "legado.md"), []byte("não adotar"), 0600); err != nil {
		t.Fatal(err)
	}
	originalPublisher := publishEditorMigrationClaim
	publishEditorMigrationClaim = func(_, _ string) error {
		return errors.New("hardlink indisponível")
	}
	t.Cleanup(func() { publishEditorMigrationClaim = originalPublisher })

	api := attachEditorForUser("01991f7c-1000-7000-8000-00000000008a")
	if err := api.EditorWriteDraft("novo", "funciona"); err != nil {
		t.Fatalf("falha de hardlink bloqueou editor novo: %v", err)
	}
	if got, err := api.EditorReadDraft("novo"); err != nil || got != "funciona" {
		t.Fatalf("storage novo indisponível: %q, %v", got, err)
	}
	if _, err := api.EditorReadDraft("legado"); err == nil {
		t.Fatal("legado foi adotado sem claim atômico")
	}
	if _, err := os.Stat(editorMigrationClaimPath()); !os.IsNotExist(err) {
		t.Fatalf("claim parcial foi publicado: %v", err)
	}
}

func TestEditorLegacyMigrationIsIdempotentAndConcurrent(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	if err := os.MkdirAll(filepath.Join(legacyEditorDir(), "drafts"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyEditorDir(), "drafts", "race.md"), []byte("legado"), 0600); err != nil {
		t.Fatal(err)
	}

	userA := "01991f7c-1000-7000-8000-00000000002a"
	userB := "01991f7c-1000-7000-8000-00000000002b"
	apis := []*Editor{attachEditorForUser(userA), attachEditorForUser(userB)}
	errs := make(chan error, 2)
	for _, api := range apis {
		go func(api *Editor) {
			_, err := api.EditorLoadState()
			errs <- err
		}(api)
	}
	for range apis {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}

	owners := 0
	var ownerAPI *Editor
	for _, api := range apis {
		if got, err := api.EditorReadDraft("race"); err == nil && got == "legado" {
			owners++
			ownerAPI = api
		}
	}
	if owners != 1 {
		t.Fatalf("draft legado teve %d donos, quer 1", owners)
	}
	if err := ownerAPI.EditorWriteDraft("race", "novo"); err != nil {
		t.Fatal(err)
	}
	if _, err := ownerAPI.EditorLoadState(); err != nil {
		t.Fatal(err)
	}
	got, err := ownerAPI.EditorReadDraft("race")
	if err != nil || got != "novo" {
		t.Fatalf("rerun sobrescreveu dado novo: %q, %v", got, err)
	}
}

func TestEditorLegacyMigrationRecoversIncompleteCopy(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	userID := "01991f7c-1000-7000-8000-00000000003a"
	paths, err := editorPathsForUser(userID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(legacyEditorDir(), "drafts"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyEditorDir(), "drafts", "crash.md"), []byte("conteúdo completo"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := createJSONPrivateAtomic(editorMigrationClaimPath(), editorMigrationClaim{
		Version:   editorMigrationVersion,
		UserID:    userID,
		ClaimedAt: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.draftDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.draftDir, "crash.md"), []byte("parcial"), 0600); err != nil {
		t.Fatal(err)
	}

	api := attachEditorForUser(userID)
	got, err := api.EditorReadDraft("crash")
	if err != nil || got != "conteúdo completo" {
		t.Fatalf("retomada não reparou cópia parcial: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(paths.root, ".legacy-migration-v1-complete")); err != nil {
		t.Fatalf("retomada não concluiu migração: %v", err)
	}
}

func TestEditorLegacyDatabaseMigrationRecoversIncompleteCopy(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	legacyDB, err := gorm.Open(sqlitegorm.Open(filepath.Join(tempDir, "editor-0.1.9.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := legacyDB.Exec(`
		CREATE TABLE editor_session_states (id TEXT PRIMARY KEY, json TEXT);
		CREATE TABLE editor_documents (id TEXT PRIMARY KEY, markdown TEXT);
		INSERT INTO editor_session_states (id, json)
		VALUES ('default', '{"fileModeByPath":{"recuperado.md":"rich"}}');
		INSERT INTO editor_documents (id, markdown)
		VALUES ('recuperado', 'conteúdo completo do banco');
	`).Error; err != nil {
		t.Fatal(err)
	}
	previousDB := database.DB()
	database.SetDB(legacyDB)
	t.Cleanup(func() {
		sqlDB, _ := legacyDB.DB()
		if sqlDB != nil {
			_ = sqlDB.Close()
		}
		database.SetDB(previousDB)
	})

	userID := "01991f7c-1000-7000-8000-00000000003b"
	paths, err := editorPathsForUser(userID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(legacyEditorDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := createJSONPrivateAtomic(editorMigrationClaimPath(), editorMigrationClaim{
		Version:   editorMigrationVersion,
		UserID:    userID,
		ClaimedAt: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.draftDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.state, []byte(`{"fileModeByPath":`), 0600); err != nil {
		t.Fatal(err)
	}
	draftPath := filepath.Join(paths.draftDir, "recuperado.md")
	if err := os.WriteFile(draftPath, []byte("parcial"), 0600); err != nil {
		t.Fatal(err)
	}

	api := attachEditorForUser(userID)
	state, err := api.EditorLoadState()
	if err != nil || state.FileModeByPath["recuperado.md"] != "rich" {
		t.Fatalf("retomada não reparou estado do banco: %+v, %v", state, err)
	}
	if got, err := api.EditorReadDraft("recuperado"); err != nil || got != "conteúdo completo do banco" {
		t.Fatalf("retomada não reparou draft do banco: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(paths.root, ".legacy-migration-v1-complete")); err != nil {
		t.Fatalf("retomada não concluiu migração do banco: %v", err)
	}

	if err := api.EditorWriteDraft("recuperado", "edição posterior"); err != nil {
		t.Fatal(err)
	}
	if _, err := api.EditorLoadState(); err != nil {
		t.Fatal(err)
	}
	if got, err := api.EditorReadDraft("recuperado"); err != nil || got != "edição posterior" {
		t.Fatalf("migração concluída sobrescreveu edição: %q, %v", got, err)
	}
}

func TestEditorLegacyMigrationIgnoresPartialClaimTemporaryFile(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	if err := os.MkdirAll(legacyEditorDir(), 0700); err != nil {
		t.Fatal(err)
	}
	partial := filepath.Join(legacyEditorDir(), ".editor-migration-claim-crash.tmp")
	if err := os.WriteFile(partial, []byte(`{"version":`), 0600); err != nil {
		t.Fatal(err)
	}

	userID := "01991f7c-1000-7000-8000-00000000004a"
	if _, err := attachEditorForUser(userID).EditorLoadState(); err != nil {
		t.Fatalf("temporário parcial bloqueou migração: %v", err)
	}
	claim, err := readEditorMigrationClaim(editorMigrationClaimPath())
	if err != nil || claim.UserID != userID {
		t.Fatalf("claim final inválido: %+v, %v", claim, err)
	}
	if data, err := os.ReadFile(partial); err != nil || string(data) != `{"version":` {
		t.Fatalf("temporário legado foi apagado silenciosamente: %q, %v", data, err)
	}
}

func TestEditorCorruptedLegacyClaimDisablesOnlyAdoption(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	if err := os.MkdirAll(filepath.Join(legacyEditorDir(), "drafts"), 0700); err != nil {
		t.Fatal(err)
	}
	corrupted := []byte(`{"version":`)
	if err := os.WriteFile(editorMigrationClaimPath(), corrupted, 0600); err != nil {
		t.Fatal(err)
	}
	legacyDraft := filepath.Join(legacyEditorDir(), "drafts", "legado.md")
	if err := os.WriteFile(legacyDraft, []byte("não adotar"), 0600); err != nil {
		t.Fatal(err)
	}

	userID := "01991f7c-1000-7000-8000-00000000006a"
	api := attachEditorForUser(userID)
	if err := api.EditorWriteDraft("novo", "storage funcional"); err != nil {
		t.Fatalf("claim corrompido bloqueou storage novo: %v", err)
	}
	if got, err := api.EditorReadDraft("novo"); err != nil || got != "storage funcional" {
		t.Fatalf("storage novo indisponível: %q, %v", got, err)
	}
	if _, err := api.EditorReadDraft("legado"); err == nil {
		t.Fatal("claim corrompido permitiu adoção legada")
	}
	if _, err := api.EditorReadFile(legacyDraft); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("claim corrompido permitiu acesso ao legado: %v", err)
	}
	if data, err := os.ReadFile(editorMigrationClaimPath()); err != nil || string(data) != string(corrupted) {
		t.Fatalf("claim corrompido foi alterado: %q, %v", data, err)
	}
	if data, err := os.ReadFile(legacyDraft); err != nil || string(data) != "não adotar" {
		t.Fatalf("legado foi alterado: %q, %v", data, err)
	}
}

func TestEditorClaimRaceWithIncompatibleWinnerDisablesOnlyAdoption(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	if err := os.MkdirAll(filepath.Join(legacyEditorDir(), "drafts"), 0700); err != nil {
		t.Fatal(err)
	}
	legacyDraft := filepath.Join(legacyEditorDir(), "drafts", "legado.md")
	if err := os.WriteFile(legacyDraft, []byte("não adotar"), 0600); err != nil {
		t.Fatal(err)
	}
	incompatible := []byte(`{"version":2,"userId":"outro","claimedAt":1}`)
	originalPublisher := publishEditorMigrationClaim
	publishEditorMigrationClaim = func(_, destination string) error {
		if err := os.WriteFile(destination, incompatible, 0600); err != nil {
			return err
		}
		return os.ErrExist
	}
	t.Cleanup(func() { publishEditorMigrationClaim = originalPublisher })

	api := attachEditorForUser("01991f7c-1000-7000-8000-000000000076")
	if err := api.EditorWriteDraft("novo", "storage funcional"); err != nil {
		t.Fatalf("claim incompatível vencedor bloqueou storage novo: %v", err)
	}
	if got, err := api.EditorReadDraft("novo"); err != nil || got != "storage funcional" {
		t.Fatalf("storage novo indisponível: %q, %v", got, err)
	}
	if _, err := api.EditorReadDraft("legado"); err == nil {
		t.Fatal("legado foi adotado após corrida com claim incompatível")
	}
	if data, err := os.ReadFile(editorMigrationClaimPath()); err != nil || string(data) != string(incompatible) {
		t.Fatalf("claim vencedor foi alterado: %q, %v", data, err)
	}
	if data, err := os.ReadFile(legacyDraft); err != nil || string(data) != "não adotar" {
		t.Fatalf("dado legado foi alterado: %q, %v", data, err)
	}
}

func TestEditorPrivateFilesUse0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permissões POSIX não se aplicam no Windows")
	}
	api := setupEditorAPITest(t)

	if err := api.EditorWriteDraft("draft-privado", "conteudo sensivel"); err != nil {
		t.Fatalf("EditorWriteDraft: %v", err)
	}
	draftPath, err := api.EditorGetDraftPath("draft-privado")
	if err != nil {
		t.Fatalf("EditorGetDraftPath: %v", err)
	}
	info, err := os.Stat(draftPath)
	if err != nil {
		t.Fatalf("stat draft: %v", err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Fatalf("draft perm = %04o, quer 0600", got)
	}
	draftDirInfo, err := os.Stat(filepath.Dir(draftPath))
	if err != nil {
		t.Fatalf("stat draft dir: %v", err)
	}
	if got := draftDirInfo.Mode().Perm(); got != 0700 {
		t.Fatalf("draft dir perm = %04o, quer 0700", got)
	}

	if err := api.EditorSaveState(apidto.EditorState{FileModeByPath: map[string]string{}}); err != nil {
		t.Fatalf("EditorSaveState: %v", err)
	}
	statePath := editorTestPaths(t).state
	stateInfo, err := os.Stat(statePath)
	if err != nil {
		t.Fatalf("stat state: %v", err)
	}
	if got := stateInfo.Mode().Perm(); got != 0600 {
		t.Fatalf("state.json perm = %04o, quer 0600", got)
	}
	stateDirInfo, err := os.Stat(filepath.Dir(statePath))
	if err != nil {
		t.Fatalf("stat editor dir: %v", err)
	}
	if got := stateDirInfo.Mode().Perm(); got != 0700 {
		t.Fatalf("editor dir perm = %04o, quer 0700", got)
	}
}

func TestEditorPrivateFilesTightenLegacyModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permissões POSIX não se aplicam no Windows")
	}
	api := setupEditorAPITest(t)

	draftPath, err := api.EditorGetDraftPath("legado")
	if err != nil {
		t.Fatalf("EditorGetDraftPath: %v", err)
	}
	draftDir := filepath.Dir(draftPath)
	editorDir := filepath.Dir(draftDir)
	if err := os.MkdirAll(draftDir, 0755); err != nil {
		t.Fatalf("mkdir legado: %v", err)
	}
	if err := os.Chmod(editorDir, 0755); err != nil {
		t.Fatalf("chmod editor legado: %v", err)
	}
	if err := os.Chmod(draftDir, 0755); err != nil {
		t.Fatalf("chmod drafts legado: %v", err)
	}
	if err := os.WriteFile(draftPath, []byte("antigo"), 0644); err != nil {
		t.Fatalf("seed draft: %v", err)
	}
	if err := api.EditorWriteDraft("legado", "novo"); err != nil {
		t.Fatalf("EditorWriteDraft: %v", err)
	}
	info, err := os.Stat(draftPath)
	if err != nil {
		t.Fatalf("stat draft: %v", err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Fatalf("draft legado perm = %04o, quer 0600 após rewrite", got)
	}
	dirInfo, err := os.Stat(draftDir)
	if err != nil {
		t.Fatalf("stat draft dir: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != 0700 {
		t.Fatalf("draft dir legado perm = %04o, quer 0700 após rewrite", got)
	}
	editorInfo, err := os.Stat(editorDir)
	if err != nil {
		t.Fatalf("stat editor dir: %v", err)
	}
	if got := editorInfo.Mode().Perm(); got != 0700 {
		t.Fatalf("editor dir legado perm = %04o, quer 0700 após rewrite de draft", got)
	}

	statePath := editorTestPaths(t).state
	if err := os.MkdirAll(filepath.Dir(statePath), 0755); err != nil {
		t.Fatalf("mkdir state legado: %v", err)
	}
	if err := os.WriteFile(statePath, []byte(`{}`), 0644); err != nil {
		t.Fatalf("seed state: %v", err)
	}
	if err := api.EditorSaveState(apidto.EditorState{}); err != nil {
		t.Fatalf("EditorSaveState: %v", err)
	}
	stateInfo, err := os.Stat(statePath)
	if err != nil {
		t.Fatalf("stat state: %v", err)
	}
	if got := stateInfo.Mode().Perm(); got != 0600 {
		t.Fatalf("state legado perm = %04o, quer 0600 após rewrite", got)
	}
	stateDirInfo, err := os.Stat(filepath.Dir(statePath))
	if err != nil {
		t.Fatalf("stat editor dir: %v", err)
	}
	if got := stateDirInfo.Mode().Perm(); got != 0700 {
		t.Fatalf("editor dir legado perm = %04o, quer 0700 após rewrite", got)
	}
}

func TestEditorWriteFilePreservesExistingMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permissões POSIX não se aplicam no Windows")
	}
	api := setupEditorAPITest(t)

	path := filepath.Join(t.TempDir(), "secreto.md")
	if err := os.WriteFile(path, []byte("antes"), 0600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := api.EditorWriteFile(path, "depois"); err != nil {
		t.Fatalf("EditorWriteFile: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Fatalf("perm = %04o, quer preservar 0600", got)
	}
}

func TestEditorReadFileProjectsDocumentForReadOnlyView(t *testing.T) {
	api := setupEditorAPITest(t)
	path := filepath.Join(t.TempDir(), "manual.docx")
	writeEditorTestDOCX(t, path, "Texto para leitura")

	result, err := api.EditorReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Projected || !result.ReadOnly || result.Format != "docx" {
		t.Fatalf("resultado documental inesperado: %+v", result)
	}
	if !strings.Contains(result.Content, "Texto para leitura") {
		t.Fatalf("projeção não contém texto: %q", result.Content)
	}
	if strings.Contains(result.Content, "projeção Markdown") || strings.Contains(result.Content, "Origem:") {
		t.Fatalf("metadados vazaram para o conteúdo: %q", result.Content)
	}
}

// Reabrir um documento grande não pode custar a leitura inteira de novo: o
// corpo do arquivo é corrompido preservando magic, tamanho e mtime, então uma
// reextração falharia e só o cache devolve a projeção original.
func TestEditorReadFileReusesProjectionWithoutRereadingDocument(t *testing.T) {
	api := setupEditorAPITest(t)
	path := filepath.Join(t.TempDir(), "manual.docx")
	writeEditorTestDOCX(t, path, "Texto para leitura")

	first, err := api.EditorReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	corrupted := append([]byte(nil), original...)
	for i := 4; i < len(corrupted); i++ {
		corrupted[i] = 0
	}
	if err := os.WriteFile(path, corrupted, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}

	second, err := api.EditorReadFile(path)
	if err != nil {
		t.Fatalf("releitura falhou em vez de usar o cache: %v", err)
	}
	if second.Content != first.Content {
		t.Fatalf("conteúdo divergiu do cache: %q", second.Content)
	}
}

func TestEditorWarningCodeDistinguishesPDFWithoutText(t *testing.T) {
	if got := editorWarningCode(&docextract.Result{
		Kind:     docextract.KindPDF,
		Warnings: []string{"sem texto"},
	}); got != "no_extractable_text" {
		t.Fatalf("code=%q", got)
	}
	if got := editorWarningCode(&docextract.Result{
		Kind:     docextract.KindEPUB,
		Markdown: "# Parcial",
		Warnings: []string{"item omitido"},
	}); got != "partial_extraction" {
		t.Fatalf("code=%q", got)
	}
}

func TestEditorWriteFileRejectsDocument(t *testing.T) {
	api := setupEditorAPITest(t)
	path := filepath.Join(t.TempDir(), "manual.docx")
	writeEditorTestDOCX(t, path, "Original")

	if err := api.EditorWriteFile(path, "# substituição"); err == nil {
		t.Fatal("EditorWriteFile deveria rejeitar documento opaco")
	}
}

// fakeDialog captura as opções passadas ao SystemDialogPort nos testes.
type fakeDialog struct {
	lastOpen ports.OpenFileOptions
	lastSave ports.SaveFileOptions
}

func (f *fakeDialog) OpenFileDialog(opts ports.OpenFileOptions) (string, error) {
	f.lastOpen = opts
	return "", nil
}

func (f *fakeDialog) SaveFileDialog(opts ports.SaveFileOptions) (string, error) {
	f.lastSave = opts
	return "", nil
}

func setupEditorAPIWithDialog(t *testing.T, dialog ports.SystemDialogPort) *Editor {
	t.Helper()
	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	api := NewEditor()
	AttachEditor(api, stubSession{ctx: database.WithUserID(context.Background(), editorTestUserID)}, EditorHooks{
		AppContext:           func() context.Context { return context.Background() },
		Dialog:               func() ports.SystemDialogPort { return dialog },
		CaptureDialogSession: func(context.Context) (func() error, error) { return func() error { return nil }, nil },
		MarkSelfWrite:        func(path string) func(bool) { return func(bool) {} },
		WatchFile:            func(path string) error { return nil },
		UnwatchFile:          func(path string) error { return nil },
	})
	return api
}

func TestEditorOpenFilePassesFrontendLabels(t *testing.T) {
	fake := &fakeDialog{}
	api := setupEditorAPIWithDialog(t, fake)

	labels := apidto.FileDialogLabels{
		Title:          "Open file",
		MarkdownFilter: "Markdown files",
		AllFilesFilter: "All files",
	}
	if _, err := api.EditorOpenFile(labels); err != nil {
		t.Fatalf("EditorOpenFile: %v", err)
	}
	if fake.lastOpen.Title != "Open file" {
		t.Fatalf("Title = %q, quer Open file", fake.lastOpen.Title)
	}
	if len(fake.lastOpen.Filters) != 2 {
		t.Fatalf("filters = %d, quer 2", len(fake.lastOpen.Filters))
	}
	if fake.lastOpen.Filters[0].DisplayName != "Markdown files" {
		t.Fatalf("markdown filter = %q", fake.lastOpen.Filters[0].DisplayName)
	}
	if !strings.Contains(fake.lastOpen.Filters[0].Pattern, "*.docx") ||
		!strings.Contains(fake.lastOpen.Filters[0].Pattern, "*.pdf") {
		t.Fatalf("filtro de abertura não inclui documentos: %q", fake.lastOpen.Filters[0].Pattern)
	}
	if fake.lastOpen.Filters[1].DisplayName != "All files" {
		t.Fatalf("all filter = %q", fake.lastOpen.Filters[1].DisplayName)
	}
}

func TestEditorOpenFileAppliesFallbackWhenLabelsEmpty(t *testing.T) {
	fake := &fakeDialog{}
	api := setupEditorAPIWithDialog(t, fake)

	if _, err := api.EditorOpenFile(apidto.FileDialogLabels{}); err != nil {
		t.Fatalf("EditorOpenFile: %v", err)
	}
	if fake.lastOpen.Title != "Abrir arquivo" {
		t.Fatalf("Title = %q, quer fallback pt-BR", fake.lastOpen.Title)
	}
	if len(fake.lastOpen.Filters) != 2 {
		t.Fatalf("filters = %d, quer 2", len(fake.lastOpen.Filters))
	}
	if fake.lastOpen.Filters[0].DisplayName != "Documentos e texto" {
		t.Fatalf("markdown filter = %q", fake.lastOpen.Filters[0].DisplayName)
	}
	if fake.lastOpen.Filters[1].DisplayName != "Todos os arquivos" {
		t.Fatalf("all filter = %q", fake.lastOpen.Filters[1].DisplayName)
	}
}

func TestEditorSaveFileDialogPassesFrontendLabels(t *testing.T) {
	fake := &fakeDialog{}
	api := setupEditorAPIWithDialog(t, fake)

	labels := apidto.FileDialogLabels{
		Title:           "Save file",
		MarkdownFilter:  "Markdown files",
		AllFilesFilter:  "All files",
		DefaultFilename: "notes.md",
	}
	if _, err := api.EditorSaveFileDialog("", labels); err != nil {
		t.Fatalf("EditorSaveFileDialog: %v", err)
	}
	if fake.lastSave.Title != "Save file" {
		t.Fatalf("Title = %q, quer Save file", fake.lastSave.Title)
	}
	if fake.lastSave.DefaultFilename != "notes.md" {
		t.Fatalf("DefaultFilename = %q, quer notes.md", fake.lastSave.DefaultFilename)
	}
	if len(fake.lastSave.Filters) != 2 {
		t.Fatalf("filters = %d, quer 2", len(fake.lastSave.Filters))
	}
	if fake.lastSave.Filters[0].DisplayName != "Markdown files" {
		t.Fatalf("markdown filter = %q", fake.lastSave.Filters[0].DisplayName)
	}
	if strings.Contains(fake.lastSave.Filters[0].Pattern, "*.docx") {
		t.Fatalf("filtro de salvamento não deve oferecer documentos: %q", fake.lastSave.Filters[0].Pattern)
	}
	if fake.lastSave.Filters[1].DisplayName != "All files" {
		t.Fatalf("all filter = %q", fake.lastSave.Filters[1].DisplayName)
	}
}

func TestEditorSaveFileDialogSuggestedFilenameTakesPrecedence(t *testing.T) {
	fake := &fakeDialog{}
	api := setupEditorAPIWithDialog(t, fake)

	labels := apidto.FileDialogLabels{DefaultFilename: "from-labels.md"}
	if _, err := api.EditorSaveFileDialog("suggested.md", labels); err != nil {
		t.Fatalf("EditorSaveFileDialog: %v", err)
	}
	if fake.lastSave.DefaultFilename != "suggested.md" {
		t.Fatalf("DefaultFilename = %q, quer suggested.md", fake.lastSave.DefaultFilename)
	}
}

func TestEditorSaveFileDialogAppliesFallbackWhenLabelsEmpty(t *testing.T) {
	fake := &fakeDialog{}
	api := setupEditorAPIWithDialog(t, fake)

	if _, err := api.EditorSaveFileDialog("", apidto.FileDialogLabels{}); err != nil {
		t.Fatalf("EditorSaveFileDialog: %v", err)
	}
	if fake.lastSave.Title != "Salvar arquivo" {
		t.Fatalf("Title = %q, quer fallback pt-BR", fake.lastSave.Title)
	}
	if fake.lastSave.DefaultFilename != "documento.md" {
		t.Fatalf("DefaultFilename = %q, quer documento.md", fake.lastSave.DefaultFilename)
	}
	if len(fake.lastSave.Filters) != 2 {
		t.Fatalf("filters = %d, quer 2", len(fake.lastSave.Filters))
	}
	if fake.lastSave.Filters[0].DisplayName != "Markdown" {
		t.Fatalf("markdown filter = %q", fake.lastSave.Filters[0].DisplayName)
	}
	if fake.lastSave.Filters[1].DisplayName != "Todos os arquivos" {
		t.Fatalf("all filter = %q", fake.lastSave.Filters[1].DisplayName)
	}
}

func TestEditorWatchNormalizaPathNaBorda(t *testing.T) {
	var observados []string
	watchPath := filepath.Join(t.TempDir(), "doc.md")
	api := NewEditor()
	AttachEditor(api, stubSession{ctx: database.WithUserID(context.Background(), editorTestUserID)}, EditorHooks{
		AppContext:    func() context.Context { return context.Background() },
		Dialog:        func() ports.SystemDialogPort { return nil },
		MarkSelfWrite: func(path string) func(bool) { return func(bool) {} },
		WatchFile: func(path string) error {
			observados = append(observados, path)
			return nil
		},
		UnwatchFile: func(path string) error {
			observados = append(observados, path)
			return nil
		},
	})

	if err := api.EditorWatchFile("  " + watchPath + "  "); err != nil {
		t.Fatalf("EditorWatchFile: %v", err)
	}
	if err := api.EditorUnwatchFile("  " + watchPath + "  "); err != nil {
		t.Fatalf("EditorUnwatchFile: %v", err)
	}
	expected, err := filesystem.ResolveForComparison(watchPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range observados {
		if got != expected {
			t.Fatalf("hook recebeu %q, quer path resolvido %q", got, expected)
		}
	}

	if err := api.EditorWatchFile("   "); err == nil {
		t.Fatal("EditorWatchFile com path vazio deveria falhar na borda")
	}
	if err := api.EditorUnwatchFile("   "); err == nil {
		t.Fatal("EditorUnwatchFile com path vazio deveria falhar na borda")
	}
	if len(observados) != 2 {
		t.Fatalf("hooks chamados %d vezes, quer 2 (path vazio não chega ao watcher)", len(observados))
	}
}

func (f *fakeDialog) OpenDirectoryDialog() (string, error) { return "", nil }
