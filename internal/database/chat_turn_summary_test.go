package database

import "testing"

func TestContinuePreservesEarlierSummary(t *testing.T) {
	for _, tc := range []struct {
		name       string
		boundary   string
		legacyDate string
		preserve   bool
	}{
		{"prefixo anterior", "anterior", "", true},
		{"marco na pergunta", "turn", "", false},
		{"marco inexistente", "ausente", "", false},
		{"sem data importada", "anterior", "null", false},
		{"resposta importada no prefixo", "anterior", "2000-01-01", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newChatTurnTestDB(t, false)
			seedChatTurnTestMessages(t, db, "conv", "anterior", "")
			seedChatTurnTestMessages(t, db, "conv", "turn", "resposta")
			// Datas legadas sem hora e empate resolvido pelo ID.
			if err := db.Exec("UPDATE chat_messages SET created_at='2001-01-01' WHERE id IN ('anterior', 'turn')").Error; err != nil {
				t.Fatal(err)
			}
			if tc.legacyDate != "" {
				if err := db.Exec("UPDATE chat_messages SET created_at=NULLIF(?, 'null') WHERE id='resposta'", tc.legacyDate).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := MigrateChatTurns(db); err != nil {
				t.Fatal(err)
			}
			if err := MigrateChatExecutionContent(db); err != nil {
				t.Fatal(err)
			}
			if err := MigrateChatAudioAttachments(db); err != nil {
				t.Fatal(err)
			}
			if err := MigrateChatMediaAttachments(db); err != nil {
				t.Fatal(err)
			}
			ctx := WithUserID(t.Context(), "user")
			summaries := NewSummarizationRepository(db)
			if err := summaries.UpdateConversationSummaryWithContext(ctx, "conv", "resumo", tc.boundary); err != nil {
				t.Fatal(err)
			}
			if _, err := NewChatTurnRepository(db).Begin(ctx, "conv", "turn", "resposta", TurnModeContinue); err != nil {
				t.Fatal(err)
			}
			text, boundary, err := summaries.GetConversationSummaryWithContext(ctx, "conv")
			if err != nil {
				t.Fatal(err)
			}
			if tc.preserve {
				window, err := NewMessageRepository(db).LoadHistoryWindowThroughMessageWithContext(ctx, "conv", "turn", 10)
				if err != nil {
					t.Fatal(err)
				}
				if window.Summary != "resumo" {
					t.Fatalf("resumo perdido na leitura: %q", window.Summary)
				}
				assertRetryWindowIDs(t, window.Messages, "turn")
				if text != "resumo" || boundary != tc.boundary {
					t.Fatalf("prefixo perdido: %q %q", text, boundary)
				}
			} else if text != "" || boundary != "" {
				t.Fatalf("prefixo inseguro preservado: %q %q", text, boundary)
			}
		})
	}
}
