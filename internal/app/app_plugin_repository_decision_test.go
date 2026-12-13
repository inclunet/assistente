package app

import (
	"assistente/internal/questionnaire"
	plugintool "assistente/internal/tools/plugin"
	"strings"
	"testing"
)

func TestRepositoryDecisionIdentifiesFormatAndAuthentication(t *testing.T) {
	for _, kind := range []string{"git", "https"} {
		for _, authenticated := range []bool{true, false} {
			change := plugintool.RepositoryChange{Action: "add", Kind: kind, Origin: "https://example.test/store", Authenticated: authenticated}
			q := repositoryDecision(change, questionnaire.AuthorizationActions{})
			if q.Body != change.Origin || q.Description.Params["format"] != strings.ToUpper(kind) || !strings.Contains(q.Description.String(), strings.ToUpper(kind)) || strings.Contains(q.Description.String(), "credencial") != authenticated {
				t.Fatal(q)
			}
		}
	}
}
