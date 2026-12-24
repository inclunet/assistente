package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"assistente/internal/oauthflow"
)

func TestCIMDCompletesBrowserGrantWithoutDCR(t *testing.T) {
	var exchanges atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/authorize":
			w.WriteHeader(http.StatusOK)
		case "/token":
			exchanges.Add(1)
			if err := req.ParseForm(); err != nil ||
				req.Form.Get("client_id") != cimdClientID || req.Form.Has("client_secret") ||
				req.Form.Get("code_verifier") == "" || req.Form.Get("code") != "test-code" {
				t.Error("a troca deve usar o cliente público, o código e o verificador PKCE")
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"test-token","token_type":"Bearer"}`))
		default:
			t.Error("CIMD não deve chamar os endpoints de DCR ou Device Flow")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	callback, err := oauthflow.ReserveCallback(oauthflow.CallbackConfig{Host: "127.0.0.1", Path: "/callback", PortPolicy: "ephemeral"})
	if err != nil {
		t.Fatal(err)
	}
	defer callback.Close()
	rt := &oauthProtocol{
		cfg: ServerConfig{
			URL: server.URL, AuthType: AuthOAuth2PKCE,
			OAuth2RegistrationURL: server.URL + "/register", OAuth2DeviceAuthURL: server.URL + "/device",
		},
		discovery: &OAuthDiscovery{
			Issuer: server.URL, AuthorizationEndpoint: server.URL + "/authorize",
			TokenEndpoint: server.URL + "/token", Resource: server.URL, SupportsCIMD: true,
		},
		callback: callback,
	}
	originalBrowser := browserOpen
	defer func() { browserOpen = originalBrowser }()
	browserOpen = func(rawURL string) error {
		auth, err := url.Parse(rawURL)
		if err != nil {
			return err
		}
		query := auth.Query()
		if query.Get("client_id") != cimdClientID || query.Get("code_challenge_method") != "S256" {
			t.Error("a abertura do navegador deve usar CIMD com PKCE S256")
		}
		reply := url.Values{"state": {query.Get("state")}, "code": {"test-code"}}
		client := &http.Client{Timeout: time.Second}
		for _, issuers := range [][]string{nil, {"https://other.example"}, {server.URL, server.URL}} {
			reply["iss"] = issuers
			response, err := client.Get(query.Get("redirect_uri") + "?" + reply.Encode())
			if err != nil {
				return err
			}
			_ = response.Body.Close()
			if response.StatusCode != http.StatusBadRequest || exchanges.Load() != 0 {
				t.Error("callback de emissor ausente, incorreto ou ambíguo não deve aceitar a resposta")
			}
		}
		reply.Set("iss", server.URL)
		response, err := client.Get(query.Get("redirect_uri") + "?" + reply.Encode())
		if err == nil {
			_ = response.Body.Close()
		}
		return err
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := rt.authorize(ctx); err != nil {
		t.Fatal(err)
	}
	if exchanges.Load() != 1 || rt.issuedToken == nil || rt.issuedToken.AccessToken != "test-token" {
		t.Fatalf("esperada uma troca e um token emitido, trocas=%d", exchanges.Load())
	}
}

func TestCIMDUsesPublicClientAndBindsIssuer(t *testing.T) {
	discovery := &OAuthDiscovery{
		Issuer: "https://issuer.example", AuthorizationEndpoint: "https://issuer.example/authorize",
		TokenEndpoint: "https://issuer.example/token", SupportsCIMD: true,
	}
	cfg := ServerConfig{
		AuthType: AuthOAuth2PKCE, OAuth2AuthURL: discovery.AuthorizationEndpoint,
		OAuth2TokenURL: discovery.TokenEndpoint, OAuth2RegistrationURL: "https://issuer.example/register",
	}
	callback, err := oauthflow.ReserveCallback(oauthflow.CallbackConfig{Path: "/callback", PortPolicy: "ephemeral"})
	if err != nil {
		t.Fatal(err)
	}
	rt := &oauthProtocol{cfg: cfg, discovery: discovery, resolvedClientSecret: "stale", callback: callback}
	defer rt.closeCallback()
	if err := rt.resolveClientID(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rt.effectiveClientID() != cimdClientID || rt.effectiveClientSecret() != "" ||
		rt.clientMethod != "cimd" || rt.clientAuthMethod != "none" || rt.cfg.OAuth2CallbackPort != cimdCallbackPort {
		t.Fatal("CIMD deve usar o cliente público e a porta publicada")
	}
	rt.discovery = nil
	if err := rt.resolveClientID(t.Context()); !errors.Is(err, oauthflow.ErrClientConfiguration) {
		t.Fatalf("reautorização CIMD sem metadados foi aceita: %v", err)
	}

	for name, alter := range map[string]func(*oauthProtocol){
		"manual":                    func(p *oauthProtocol) { p.cfg.OAuth2ClientID = "manual" },
		"already registered":        func(p *oauthProtocol) { p.resolvedClientID = "existing" },
		"unsupported":               func(p *oauthProtocol) { p.discovery = nil },
		"overridden token endpoint": func(p *oauthProtocol) { p.cfg.OAuth2TokenURL = "https://other.example/token" },
		"custom callback":           func(p *oauthProtocol) { p.cfg.OAuth2CallbackPort = 8888 },
	} {
		t.Run(name, func(t *testing.T) {
			p := &oauthProtocol{cfg: cfg, discovery: discovery}
			alter(p)
			if err := p.selectCIMD(); err != nil || p.clientMethod != "" {
				t.Fatalf("CIMD selecionado indevidamente: método=%q erro=%v", p.clientMethod, err)
			}
		})
	}
}

func TestCIMDPortCollisionFallsBackToNewDCRClient(t *testing.T) {
	listener, err := net.Listen("tcp4", net.JoinHostPort(cimdCallbackHost, strconv.Itoa(cimdCallbackPort)))
	if err == nil {
		defer func() { _ = listener.Close() }()
	} else if !isAddressInUse(err) {
		t.Fatal(err)
	}
	var registrations atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.URL.Path != "/register" {
			t.Errorf("requisição inesperada: %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var registration struct {
			RedirectURIs []string `json:"redirect_uris"`
		}
		if err := json.NewDecoder(req.Body).Decode(&registration); err != nil || len(registration.RedirectURIs) != 1 {
			t.Errorf("registro DCR deve enviar o callback reservado: %+v (%v)", registration, err)
		} else if redirect, err := url.Parse(registration.RedirectURIs[0]); err != nil || redirect.Port() == strconv.Itoa(cimdCallbackPort) {
			t.Error("DCR não deve registrar a porta CIMD ocupada")
		}
		registrations.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"client_id":"dcr-client"}`))
	}))
	defer server.Close()

	rt := &oauthProtocol{
		cfg: ServerConfig{
			URL: server.URL, AuthType: AuthOAuth2PKCE, OAuth2AuthURL: server.URL + "/authorize",
			OAuth2TokenURL: server.URL + "/token", OAuth2RegistrationURL: server.URL + "/register",
		},
		discovery: &OAuthDiscovery{
			Issuer: server.URL, AuthorizationEndpoint: server.URL + "/authorize", TokenEndpoint: server.URL + "/token",
			RegistrationEndpoint: server.URL + "/register", SupportsCIMD: true,
		},
	}
	defer rt.closeCallback()
	if err := rt.resolveClientID(t.Context()); err != nil {
		t.Fatal(err)
	}
	if registrations.Load() != 1 || rt.effectiveClientID() != "dcr-client" || rt.clientMethod != "dcr" || rt.cimdIssuer != "" {
		t.Fatal("o fallback deve usar apenas o novo cliente DCR e o callback reservado para ele")
	}
}

func TestCIMDSaveConfigPreservesOrInvalidatesAuthorization(t *testing.T) {
	edits := []struct {
		name       string
		edit       func(*ServerConfig)
		invalidate bool
	}{
		{name: "rename", edit: func(c *ServerConfig) { c.Name = "Renamed" }},
		{name: "resource", edit: func(c *ServerConfig) { c.URL += "/new" }, invalidate: true},
		{name: "authorization endpoint", edit: func(c *ServerConfig) { c.OAuth2AuthURL += "/new" }, invalidate: true},
		{name: "token endpoint", edit: func(c *ServerConfig) { c.OAuth2TokenURL += "/new" }, invalidate: true},
		{name: "callback", edit: func(c *ServerConfig) { c.OAuth2CallbackPort = cimdCallbackPort + 1 }, invalidate: true},
	}
	for _, tc := range edits {
		t.Run(tc.name, func(t *testing.T) {
			m, repo, ctx := managedFixture(t)
			cfg := managedConfig("https://resource.example")
			cfg.OAuth2ClientID = ""
			if err := m.SaveConfig("cimd", cfg); err != nil {
				t.Fatal(err)
			}
			_, store, record := loadManaged(t, m, ctx, "cimd")
			record.Issuer = "https://issuer.example"
			record.Client.ID = cimdClientID
			record.Client.Method = "cimd"
			record.Client.AuthMethod = "none"
			record.Client.GrantType = "authorization_code"
			record.Callback.Host = cimdCallbackHost
			record.Callback.Port = cimdCallbackPort
			record.Callback.PortPolicy = "fixed"
			record.State = "connected"
			record.Tokens = oauthflow.Tokens{Access: "access", Refresh: "refresh", Type: "Bearer"}
			record.Revision++
			if err := store.CompareAndSwap(ctx, record, record.Revision-1); err != nil {
				t.Fatal(err)
			}
			cfg, _, _ = loadManaged(t, m, ctx, "cimd")
			tc.edit(&cfg)
			if err := m.SaveConfig("cimd", cfg); err != nil {
				t.Fatal(err)
			}
			saved, err := repo.GetServer(ctx, "cimd")
			if err != nil {
				t.Fatal(err)
			}
			_, _, got := loadManaged(t, m, ctx, "cimd")
			if saved.Name != cfg.Name || saved.URL != cfg.URL || got.Endpoints.Authorization != cfg.OAuth2AuthURL ||
				got.Endpoints.Token != cfg.OAuth2TokenURL || got.Callback.Port != cfg.OAuth2CallbackPort {
				t.Fatal("SaveConfig não persistiu a configuração editada")
			}
			if tc.invalidate {
				if got.Client.ID != "" || got.Client.Method == "cimd" || got.Issuer != "" ||
					got.State != "pending" || got.Tokens != (oauthflow.Tokens{}) {
					t.Fatal("a mudança preservou uma autorização CIMD obsoleta")
				}
			} else if got.Client != record.Client || got.Issuer != record.Issuer ||
				got.State != record.State || got.Tokens != record.Tokens {
				t.Fatal("a renomeação alterou a autorização CIMD")
			}
		})
	}
}

func TestCIMDPublishedDocumentMatchesDesktopCallback(t *testing.T) {
	data, err := os.ReadFile("../../docs/static/json/mcp-client.json")
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		ID           string   `json:"client_id"`
		RedirectURIs []string `json:"redirect_uris"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	wantRedirect := "http://" + net.JoinHostPort(cimdCallbackHost, strconv.Itoa(cimdCallbackPort)) + "/callback"
	if document.ID != cimdClientID || len(document.RedirectURIs) != 1 ||
		document.RedirectURIs[0] != wantRedirect || document.AuthMethod != "none" {
		t.Fatalf("documento CIMD diverge do cliente: %+v", document)
	}
}
