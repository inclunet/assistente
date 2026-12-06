package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"assistente/internal/database"
	"assistente/internal/eventctx"
	"assistente/internal/subagent"
	"assistente/internal/testutil/dbfixture"
)

func TestRecoverSubagentBatchesOnlyPendingForSession(t *testing.T) {
	dbfixture.Open(t)
	db := database.DB()
	for _, id := range []string{"user-a", "user-b"} {
		if err := db.Create(&database.User{UUIDModel: database.UUIDModel{ID: id}, Username: id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	cutoff := time.Now().UTC()
	past := cutoff.Add(-time.Hour)
	record := func(id, parent, user string, tracked bool, at time.Time) {
		r := database.SubAgentRun{UUIDModel: database.UUIDModel{ID: id, CreatedAt: at}, ParentConversationID: parent, ChildConversationID: "child", UserID: user, Background: true, DeliveryTracked: tracked, DeliverySource: "job", DeliverySourceJobID: "job-7", ChainID: "chain", ChainHistory: `["parent-run"]`, Status: subagent.StatusSucceeded}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	record("a", "conversa-a", "user-a", true, past)
	record("b", "conversa-b", "user-a", true, past)
	record("c", "conversa-c", "user-b", true, past)
	record("d", "conversa-d", "user-a", false, past)
	record("e", "conversa-e", "user-a", true, cutoff.Add(time.Hour))
	seen := []string{}
	recoverSubagentBatches(database.WithUserID(t.Context(), "user-a"), db, cutoff, func(ctx context.Context, n subagent.ParentNotice) error {
		seen = append(seen, n.RunID)
		prov, ok := eventctx.From(ctx)
		if !ok || prov.Source != "job" || prov.SourceJobID != "job-7" || prov.ChainID != "chain" || len(prov.ChainHistory) != 2 || prov.ChainHistory[1] != n.RunID {
			t.Fatalf("proveniência incorreta: %+v", prov)
		}
		if n.RunID == "a" {
			return errors.New("provedor indisponível")
		}
		return db.Model(&database.SubAgentRun{}).Where("id=?", n.RunID).Update("delivered_at", cutoff).Error
	})
	if len(seen) != 2 || seen[0] != "a" || seen[1] != "b" {
		t.Fatalf("entregas: %v", seen)
	}
}
