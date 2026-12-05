package contextrules_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"assistente/internal/chat"
	"assistente/internal/contextprovider"
	"assistente/internal/contextrules"
	"assistente/internal/llm"
	"assistente/internal/prompt"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/tools/filesystem"
)

func TestModelMessagesFollowFileOrigin(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"src", ".cursor/rules"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"src/index.ts":          "",
		".cursor/rules/any.mdc": "---\nglobs: '**/*.ts'\n---\nUSE_ANY",
		".cursor/rules/src.mdc": "---\nglobs: 'src/**/*.ts'\n---\nUSE_SRC",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := invocationctx.WithWorkspace(context.Background(), dir)
	p := contextrules.Provider{}
	reg := contextprovider.NewRegistry(p)
	messages := []llm.Message{{Role: "user", Content: "Revise <isto>.", MessageID: "turn", TurnContextTarget: true}}
	interactor := chat.NewInteractor(chat.InteractorConfig{PromptBuilder: &prompt.Builder{}, ContextProviders: reg})
	prepared := interactor.PrepareMessages(ctx, chat.PrepareMessagesRequest{
		Messages: messages, TurnID: "turn", UserContent: "Revise <isto>.", UserMedia: `[{"name":"index.ts"}]`,
	})
	if prepared.Err != nil || prepared.FileRules == nil {
		t.Fatalf("preparação: %+v", prepared)
	}
	model := prepared.Messages
	last := model[len(model)-1].Content.(string)
	if !strings.Contains(last, "USE_ANY") || strings.Contains(last, "USE_SRC") {
		t.Fatalf("primeira chamada: %s", last)
	}
	read, err := filesystem.NewReadFile(dir).Execute(ctx, []byte(`{"path":"src/index.ts"}`))
	if err != nil || read.IsError || read.ReadFilePath == "" {
		t.Fatalf("leitura: %+v, erro=%v", read, err)
	}
	added, err := prepared.FileRules.FilesRead(ctx, []string{read.ReadFilePath})
	if err != nil {
		t.Fatal(err)
	}
	next := prompt.AddTurnContext(model, contextprovider.RenderBlocks(added))
	last = next[len(next)-1].Content.(string)
	if strings.Count(last, "USE_ANY") != 1 || strings.Count(last, "USE_SRC") != 1 || !strings.Contains(last, "src/**/*.ts") {
		t.Fatalf("segunda chamada: %s", last)
	}
	late := prompt.AddTurnContext(messages, contextprovider.RenderBlocks(added))
	if !strings.Contains(late[0].Content.(string), "<user_request>\nRevise &lt;isto&gt;.") {
		t.Fatal(late)
	}
}
