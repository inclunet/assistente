package oauthflow

import (
	"context"
	"errors"
	"testing"
)

func TestCandidateAuthorizationPublishesOnlyCompletedGrant(t *testing.T) {
	initial := configuredRecord("https://new.example/mcp")
	initial.State, initial.Tokens = "pending", Tokens{}
	service, err := NewConfigured(initial, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, cancel := range []bool{true, false} {
		result, err := service.AuthorizeCandidate(context.Background(), initial, func(_ context.Context, r Record, checkpoint func(Record) (Record, error)) (Record, error) {
			if r.Tokens.Access != "" {
				t.Fatal("autorização candidata começou com token")
			}
			r.Client.Method, r.Client.ID = "dcr", "registered"
			r, err := checkpoint(r)
			if err != nil {
				return Record{}, err
			}
			if cancel {
				return Record{}, context.Canceled
			}
			r.Tokens = Tokens{Access: "new", Type: "Bearer"}
			return r, nil
		})
		if cancel {
			if !errors.Is(err, context.Canceled) || result.ID != "" {
				t.Fatalf("cancelamento publicou a candidata: %v", err)
			}
		} else if err != nil || result.State != "connected" || result.Revision != 1 || result.Client.ID != "registered" || result.Tokens.Access != "new" {
			t.Fatalf("autorização concluída incorretamente: estado=%q revisão=%d erro=%v", result.State, result.Revision, err)
		}
	}
}
