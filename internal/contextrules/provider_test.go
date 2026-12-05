package contextrules

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"assistente/internal/contextprovider"
	"assistente/internal/tools/invocationctx"
)

func TestProjectFileRulesThroughRegistry(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{".cursor/rules", "frontend/src"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		".cursor/rules/a11y.mdc":  "---\nglobs: frontend/**/*.tsx\n---\nUse componentes acessíveis.",
		"frontend/src/Editor.tsx": "", "README.md": "",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	registry := contextprovider.NewRegistry(Provider{})
	ctx := invocationctx.WithWorkspace(context.Background(), root)
	for _, tc := range []struct {
		name string
		ctx  context.Context
		req  contextprovider.BuildRequest
		want int
	}{
		{"referência sem editor", ctx, contextprovider.BuildRequest{CurrentUserText: "Revise `frontend/src/Editor.tsx`."}, 1},
		{"referência após uma lista", ctx, contextprovider.BuildRequest{CurrentUserText: strings.Repeat("ausente.txt ", 132) + "frontend/src/Editor.tsx"}, 1},
		{"deeplink", ctx, contextprovider.BuildRequest{CurrentUserText: "assistente://editor/open?file=frontend%2Fsrc%2FEditor.tsx"}, 1},
		{"arquivo diferente", ctx, contextprovider.BuildRequest{CurrentUserText: "Leia README.md"}, 0},
		{"arquivo inexistente", ctx, contextprovider.BuildRequest{CurrentUserText: "frontend/src/Outro.tsx"}, 0},
		{"sem arquivo", ctx, contextprovider.BuildRequest{CurrentUserText: "Olá"}, 0},
		{"sem origem", context.Background(), contextprovider.BuildRequest{CurrentUserText: "frontend/src/Editor.tsx"}, 0},
		{"desligado no perfil", ctx, contextprovider.BuildRequest{CurrentUserText: "frontend/src/Editor.tsx", ProviderEnabled: map[string]bool{providerName: false}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := registry.Build(tc.ctx, tc.req)
			if err != nil || len(got) != tc.want {
				t.Fatalf("blocos = %+v, erro = %v", got, err)
			}
		})
	}
}

func TestAlwaysApplyUsesOnlyCapturedProject(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".cursor", "rules")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw := []byte("---\nalwaysApply: true\n---\nConvenção do projeto.")
	if err := os.WriteFile(filepath.Join(dir, "default.mdc"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseCursor("default.mdc", raw); err != ErrUnsupported {
		t.Fatalf("regra de pacote permanente aceita: %v", err)
	}
	registry := contextprovider.NewRegistry(Provider{})
	ctx := invocationctx.WithWorkspace(t.Context(), root)
	for _, tc := range []struct {
		name string
		ctx  context.Context
		req  contextprovider.BuildRequest
		want int
	}{
		{"sem arquivo", ctx, contextprovider.BuildRequest{}, 1},
		{"anexo", ctx, contextprovider.BuildRequest{AttachmentNames: []string{"guia.md"}}, 1},
		{"outro projeto", invocationctx.WithWorkspace(t.Context(), t.TempDir()), contextprovider.BuildRequest{}, 0},
		{"sem projeto", t.Context(), contextprovider.BuildRequest{}, 0},
		{"desligado", ctx, contextprovider.BuildRequest{ProviderEnabled: map[string]bool{providerName: false}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blocks, err := registry.Build(tc.ctx, tc.req)
			if err != nil || len(blocks) != tc.want || len(blocks) > 0 && !strings.Contains(blocks[0].Content, "Convenção do projeto.") {
				t.Fatalf("blocos=%+v erro=%v", blocks, err)
			}
		})
	}
}
