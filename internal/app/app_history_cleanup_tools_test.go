package app

import (
	"assistente/internal/database"
	"assistente/internal/questionnaire"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/workspace"
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"strings"
	"testing"
)

func TestCleanupToolRequiresDecisionAndRechecksWorkspace(t *testing.T) {
	a, cid, ctx := chatActionFixture(t)
	a.userRuntimeCtx = t.Context()
	metadata, _ := chatActionMetadata(t, a, commandChatSendID)
	var turn context.Context
	_, err := a.commitChatSubmission(ctx, metadata, cid, "", func(c context.Context) (string, error) {
		turn = invocationctx.With(c, invocationctx.InvocationContext{Source: "wails", ConversationID: cid, TurnID: "test-turn"})
		return cid, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	target, err := database.CreateConversationWithContext(ctx, "Conversation for cleanup", "")
	if err != nil {
		t.Fatal(err)
	}
	page, err := (listConversationsTool{}).Execute(turn, json.RawMessage(`{}`))
	if err != nil || page.IsError {
		t.Fatal(page, err)
	}
	var rows database.CleanupPage
	if err = json.Unmarshal([]byte(page.Content), &rows); err != nil {
		t.Fatal(err)
	}
	var args []byte
	for _, row := range rows.Conversations {
		if row.ID == target.ID {
			args, err = json.Marshal(map[string]any{"selection": []database.CleanupSelection{{ID: row.ID, LastActivity: row.LastActivity}}})
			break
		}
	}
	if err != nil || len(args) == 0 {
		t.Fatal(rows, err)
	}
	tool := deleteConversationsTool{a}
	for _, scenario := range []string{"logout", "cancel", "reopen", "delete"} {
		runtimeCtx, endSession := context.WithCancel(t.Context())
		t.Cleanup(endSession)
		a.userRuntimeCtx = runtimeCtx
		var opened string
		var displays int
		a.questionnaireMgr = questionnaire.NewManager(func(event string, value any) {
			if event != questionnaire.EventQuestionnaire {
				return
			}
			data := value.(map[string]any)
			displays++
			if scenario == "logout" {
				endSession()
				return
			}
			if !strings.Contains(data["body"].(string), target.Title) || data["sessionId"] != a.currentAuthUser.SessionID {
				t.Fatal(data)
			}
			if scenario == "reopen" {
				opened = uuid.NewString()
				if err := a.workspaceMgr.AddTab(workspace.Tab{ID: opened, Type: workspace.TabTypeChat, ConversationID: target.ID}); err != nil {
					t.Fatal(err)
				}
			}
			action := "delete"
			if scenario == "cancel" {
				action = "cancel"
			}
			if err := a.questionnaireMgr.Respond(data["id"].(string), map[string]any{questionnaire.AnswerActionID: action}, false); err != nil {
				t.Fatal(err)
			}
		})
		result, err := tool.Execute(turn, args)
		if err != nil || displays != 1 || result.IsError != (scenario != "delete") {
			t.Fatalf("%s: %+v, %v, dialogs=%d", scenario, result, err, displays)
		}
		_, err = database.GetConversationInfoWithContext(ctx, target.ID)
		if (err != nil) != (scenario == "delete") {
			t.Fatal(scenario, err)
		}
		if opened != "" {
			if err := a.workspaceMgr.RemoveTab(opened); err != nil {
				t.Fatal(err)
			}
		}
	}
}
