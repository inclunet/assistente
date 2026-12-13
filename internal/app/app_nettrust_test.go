package app

import (
	"assistente/internal/commandsecurity"
	"assistente/internal/credentials"
	"assistente/internal/plugins"
	httpclient "assistente/internal/tools/http"
	"context"
	"errors"
	"gorm.io/gorm"
	"net"
	"net/http"

	"testing"
	"time"

	"assistente/internal/nettrust"
	"assistente/internal/questionnaire"
)

func TestNetworkDecisionActionsDeclaramAtalhosSemanticosSemColisao(t *testing.T) {
	actions := networkConfirmationPayload(nettrust.PromptRequest{AvailableScopes: allAuthorizationScopesForTest()}).Actions
	byID := make(map[string]questionnaire.DecisionAction, len(actions))
	for _, action := range actions {
		byID[action.ID] = action
	}

	cases := []struct {
		id       string
		polarity questionnaire.DecisionPolarity
		scope    questionnaire.DecisionScope
	}{
		{"once", questionnaire.DecisionPolarityAffirmative, questionnaire.DecisionScopeCurrent},
		{"session", questionnaire.DecisionPolarityAffirmative, questionnaire.DecisionScopeConversation},
		{"global", questionnaire.DecisionPolarityAffirmative, questionnaire.DecisionScopeGlobal},
		{decisionDeny, questionnaire.DecisionPolarityNegative, questionnaire.DecisionScopeCurrent},
	}
	for _, tc := range cases {
		action := byID[tc.id]
		if action.Polarity != tc.polarity || action.Scope != tc.scope {
			t.Errorf("%s = polarity %q scope %q, quer %q/%q", tc.id, action.Polarity, action.Scope, tc.polarity, tc.scope)
		}
	}
	for _, id := range []string{"workspace", "profile"} {
		if action := byID[id]; action.Scope != "" {
			t.Errorf("%s não deve disputar o chord persistente: %+v", id, action)
		}
	}
}

func TestRepositoryNetworkDecisionUsesDesktopWithoutConversation(t *testing.T) {
	for _, action := range []string{"once", "deny", "logout"} {
		t.Run(action, func(t *testing.T) {
			a := readyCommandProduct(t)
			ctx, err := a.requireAuthenticatedContext()
			if err != nil {
				t.Fatal(err)
			}
			parent, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			watched, release, err := a.watchRepositorySession(parent)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			asked := false
			a.questionnaireMgr = questionnaire.NewManager(func(event string, payload any) {
				if event != questionnaire.EventQuestionnaire {
					return
				}
				asked = true
				if action == "logout" {
					if err := a.commandEpochs.InvalidateSession(ctx, a.currentUserID, a.currentAuthUser.SessionID); err != nil {
						t.Error(err)
					}
					return
				}
				id := payload.(map[string]any)["id"].(string)
				if err := a.questionnaireMgr.Respond(id, map[string]any{questionnaire.AnswerActionID: action}, false); err != nil {
					t.Error(err)
				}
			})
			_, allowed, err := a.repositoryNetworkAuthorizer().Authorize(watched, httpclient.BlockedDestination{
				Host: "store.example", Port: "443", PortExplicit: true, IPs: []net.IP{net.IPv4(10, 0, 0, 1)},
			})
			if !asked || allowed != (action == "once") || (err != nil) != (action == "logout") || parent.Err() != nil {
				t.Fatalf("asked=%v allowed=%v err=%v", asked, allowed, err)
			}
		})
	}
}

func TestNetworkDecisionIdentifiesRememberedPorts(t *testing.T) {
	req := nettrust.PromptRequest{Port: "443", AvailableScopes: allAuthorizationScopesForTest()}
	if networkConfirmationPayload(req).Description.Params["ports"] != "80, 443" {
		t.Fatal("missing remembered port scope")
	}
	req.PortExplicit = true
	if networkConfirmationPayload(req).Description.Params["ports"] != "443" {
		t.Fatal("explicit port widened in presentation")
	}
}

type repositoryProbeTransport struct{ calls int }

func (p *repositoryProbeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	p.calls++
	return &http.Response{StatusCode: 200, Request: req, Body: http.NoBody}, nil
}
func TestChannelRepositoryChecksBeforeEveryDispatch(t *testing.T) {
	probe := &repositoryProbeTransport{}
	client := &http.Client{Transport: repositoryInvocationTransport{probe}}
	allowed := true
	revoked := errors.New("pairing revoked")
	admit := commandsecurity.Admission(func(_ *gorm.DB, fn func() error) error {
		if !allowed {
			return revoked
		}
		return fn()
	})
	ctx := context.WithValue(t.Context(), channelRepositoryAdmissionKey{}, admit)
	for _, path := range []string{"/info/refs", "/git-upload-pack"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.test"+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if allowed {
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
		} else if !errors.Is(err, revoked) {
			t.Fatal(err)
		}
		allowed = false
	}
	if probe.calls != 1 {
		t.Fatal(probe.calls)
	}
}

func TestRepositoryCredentialRetryUsesGuardedWire(t *testing.T) {
	client := plugins.RepositoryHTTPClient(nil, "reference", nil, withRepositoryInvocationGuard)
	outer, ok := client.GetBaseClient().Transport.(repositoryInvocationTransport)
	if !ok {
		t.Fatal("acesso ao cofre sem guarda")
	}
	credential, ok := outer.base.(*credentials.CredentialTransport)
	if !ok {
		t.Fatal("transporte autenticado ausente")
	}
	if _, ok := credential.Base.(repositoryInvocationTransport); !ok {
		t.Fatal("reenvio e primeiro despacho fora da guarda")
	}
}
