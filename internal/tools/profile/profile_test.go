package profile

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"assistente/internal/profileaccess"
	"assistente/internal/questionnaire"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
)

type fakeAccess struct {
	profiles    []profileaccess.ProfileSummary
	allowed     bool
	authErr     error
	authCalls   int
	lastAuth    profileaccess.AuthorizationRequest
	validateErr error
}

func requirePermanentFailure(t *testing.T, result tools.ToolResult, code string, kind tools.ErrorKind) {
	t.Helper()
	if result.Failure == nil ||
		result.Failure.Code != code ||
		result.Failure.Kind != kind ||
		result.Failure.Retryable {
		t.Fatalf("falha permanente inesperada: %#v", result.Failure)
	}
}

func TestProfileFailureClassification(t *testing.T) {
	tests := []struct {
		code string
		kind tools.ErrorKind
	}{
		{code: "invalid_arguments", kind: tools.ErrorKindInvalidArgs},
		{code: "invalid_action", kind: tools.ErrorKindInvalidArgs},
		{code: "target_required", kind: tools.ErrorKindInvalidArgs},
		{code: "reason_required", kind: tools.ErrorKindInvalidArgs},
		{code: "reason_too_long", kind: tools.ErrorKindInvalidArgs},
		{code: "desktop_tab_required", kind: tools.ErrorKindConfiguration},
		{code: "invalid_tab_conversation", kind: tools.ErrorKindConfiguration},
		{code: "catalog_unavailable", kind: tools.ErrorKindUnavailable},
		{code: "switch_unavailable", kind: tools.ErrorKindUnavailable},
		{code: "target_unavailable", kind: tools.ErrorKindUnavailable},
		{code: "profile_not_found", kind: tools.ErrorKindNotFound},
		{code: "profile_unavailable", kind: tools.ErrorKindUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			failure := profileFailure(tt.code)
			if failure == nil || failure.Code != tt.code || failure.Kind != tt.kind || failure.Retryable {
				t.Fatalf("classificação = %#v, esperava code=%s kind=%s permanente", failure, tt.code, tt.kind)
			}
		})
	}
	for _, code := range []string{"authorization_failed", "list_failed", "persistence_failed", "serialization_failed"} {
		if failure := profileFailure(code); failure != nil {
			t.Fatalf("%s deveria permanecer não classificado, veio %#v", code, failure)
		}
	}
}

func TestProfileAuthorizationFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
		kind tools.ErrorKind
	}{
		{err: profileaccess.ErrTargetNotFound, code: "profile_not_found", kind: tools.ErrorKindNotFound},
		{err: profileaccess.ErrTargetUnavailable, code: "profile_unavailable", kind: tools.ErrorKindUnavailable},
		{err: questionnaire.ErrNoInterlocutor, code: "authorization_no_interlocutor", kind: tools.ErrorKindAuthorization},
	} {
		code := profileAuthorizationErrorCode(tc.err)
		failure := profileFailure(code)
		if code != tc.code || failure == nil || failure.Kind != tc.kind || failure.Retryable {
			t.Fatalf("classificação de autorização inesperada: code=%s failure=%#v", code, failure)
		}
	}
	if code := profileAuthorizationErrorCode(errors.New("transporte temporariamente indisponível")); code != "authorization_failed" {
		t.Fatalf("erro genérico deveria permanecer não classificado: %s", code)
	}
}

func (f *fakeAccess) List(context.Context, string) ([]profileaccess.ProfileSummary, error) {
	return f.profiles, nil
}

func (f *fakeAccess) Authorize(_ context.Context, request profileaccess.AuthorizationRequest) (bool, error) {
	f.authCalls++
	f.lastAuth = request
	return f.allowed, f.authErr
}

func (f *fakeAccess) ValidateTarget(context.Context, string) error {
	return f.validateErr
}

type fakeSwitcher struct {
	tabID          string
	conversationID string
	profileSlug    string
	resetID        string
	err            error
	validateErr    error
}

func (f *fakeSwitcher) ValidateTabConversation(_, _ string) error {
	return f.validateErr
}

func (f *fakeSwitcher) SwitchConversationProfile(ctx context.Context, tabID, conversationID, profileSlug string) error {
	f.tabID, f.conversationID, f.profileSlug = tabID, conversationID, profileSlug
	return f.err
}

func (f *fakeSwitcher) ResetConversationTools(conversationID string) {
	f.resetID = conversationID
}

func profileToolContext(source string) context.Context {
	return invocationctx.With(context.Background(), invocationctx.InvocationContext{
		ConversationID: "conversation-1",
		ProfileSlug:    "geral",
		Source:         source,
		SurfaceTabID:   "tab-1",
	})
}

func TestListProfilesDefaultsAction(t *testing.T) {
	access := &fakeAccess{profiles: []profileaccess.ProfileSummary{{
		Slug: "custom", Name: "Custom", Description: "Especializado", Available: true,
	}}}
	tool := New(access, &fakeSwitcher{})

	result, err := tool.Execute(profileToolContext("wails"), json.RawMessage(`{}`))
	if err != nil || result.IsError {
		t.Fatalf("resultado inesperado: %#v err=%v", result, err)
	}
	var payload response
	if err := json.Unmarshal([]byte(result.Content), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Action != ActionList || payload.CurrentSlug != "geral" || len(payload.Profiles) != 1 {
		t.Fatalf("payload inesperado: %#v", payload)
	}
}

func TestDescriptionOrientsProfileRoutingWithoutFreezingProse(t *testing.T) {
	tool := New(nil, nil)
	description := strings.ToLower(tool.Description())
	for _, concept := range []string{"action='list'", "action='switch'", "user authorization", "next turn", "subagent", "tools or privileges"} {
		if !strings.Contains(description, concept) {
			t.Errorf("description should explain %q", concept)
		}
	}

	var schema struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(tool.Parameters(), &schema); err != nil {
		t.Fatalf("invalid parameter schema: %v", err)
	}
	if !strings.Contains(strings.ToLower(schema.Properties["slug"].Description), "action=list") {
		t.Error("slug should direct callers to the installed profile list")
	}
	if !strings.Contains(strings.ToLower(schema.Properties["reason"].Description), "authorization") {
		t.Error("reason should explain that it is shown for authorization")
	}
}

func TestSwitchApprovedPersistsAndResetsTools(t *testing.T) {
	access := &fakeAccess{allowed: true}
	switcher := &fakeSwitcher{}
	tool := New(access, switcher)

	result, err := tool.Execute(profileToolContext("wails"), json.RawMessage(
		`{"action":"switch","slug":"custom","reason":"preciso deste especialista"}`,
	))
	if err != nil || result.IsError {
		t.Fatalf("resultado inesperado: %#v err=%v", result, err)
	}
	var payload response
	if err := json.Unmarshal([]byte(result.Content), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.Changed || payload.AppliesFrom != "next_turn" || switcher.profileSlug != "custom" ||
		switcher.tabID != "tab-1" || switcher.resetID != "conversation-1" {
		t.Fatalf("troca inesperada: payload=%#v switcher=%#v", payload, switcher)
	}
	if access.lastAuth.CurrentSlug != "geral" || !access.lastAuth.PersistentSwitch {
		t.Fatalf("autorização inesperada: %#v", access.lastAuth)
	}
}

func TestSwitchDeniedDoesNotMutate(t *testing.T) {
	access := &fakeAccess{allowed: false}
	switcher := &fakeSwitcher{}
	tool := New(access, switcher)

	result, err := tool.Execute(profileToolContext("wails"), json.RawMessage(
		`{"action":"switch","slug":"custom","reason":"motivo"}`,
	))
	if err != nil || result.IsError {
		t.Fatalf("recusa é resultado normal: %#v err=%v", result, err)
	}
	var payload response
	if err := json.Unmarshal([]byte(result.Content), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Changed || payload.Authorized == nil || *payload.Authorized || switcher.profileSlug != "" {
		t.Fatalf("recusa mutou estado: payload=%#v switcher=%#v", payload, switcher)
	}
}

func TestSwitchRejectsNonDesktopSource(t *testing.T) {
	access := &fakeAccess{allowed: true}
	switcher := &fakeSwitcher{}
	result, err := New(access, switcher).Execute(profileToolContext("telegram"), json.RawMessage(
		`{"action":"switch","slug":"custom","reason":"motivo"}`,
	))
	if err != nil || !result.IsError || access.authCalls != 0 || switcher.profileSlug != "" {
		t.Fatalf("origem remota não deveria trocar: %#v err=%v", result, err)
	}
}

func TestSwitchValidatesTabBeforeAuthorization(t *testing.T) {
	access := &fakeAccess{allowed: true}
	switcher := &fakeSwitcher{validateErr: context.Canceled}
	result, err := New(access, switcher).Execute(profileToolContext("wails"), json.RawMessage(
		`{"action":"switch","slug":"custom","reason":"motivo"}`,
	))
	if err != nil || !result.IsError || access.authCalls != 0 {
		t.Fatalf("vínculo inválido não deveria abrir decisão: %#v access=%#v err=%v", result, access, err)
	}
	if result.Metadata["error_code"] != "invalid_tab_conversation" {
		t.Fatalf("código estruturado inesperado: %#v", result)
	}
}

func TestSwitchRevalidatesTargetAfterAuthorization(t *testing.T) {
	access := &fakeAccess{allowed: true, validateErr: errors.New("profile removido")}
	switcher := &fakeSwitcher{}
	result, err := New(access, switcher).Execute(profileToolContext("wails"), json.RawMessage(
		`{"action":"switch","slug":"custom","reason":"motivo"}`,
	))
	if err != nil || !result.IsError || switcher.profileSlug != "" {
		t.Fatalf("alvo removido não deveria ser persistido: %#v switcher=%#v err=%v", result, switcher, err)
	}
	if result.Metadata["error_code"] != "target_unavailable" {
		t.Fatalf("código inesperado: %#v", result.Metadata)
	}
}

func TestSwitchPropagatesTargetValidationCancellation(t *testing.T) {
	access := &fakeAccess{allowed: true, validateErr: context.Canceled}
	result, err := New(access, &fakeSwitcher{}).Execute(profileToolContext("wails"), json.RawMessage(
		`{"action":"switch","slug":"custom","reason":"motivo"}`,
	))
	if !errors.Is(err, context.Canceled) || result.IsError {
		t.Fatalf("cancelamento deveria ser propagado ao executor: result=%#v err=%v", result, err)
	}
}

func TestSwitchPreservesTargetSentinelClassification(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
		kind tools.ErrorKind
	}{
		{err: profileaccess.ErrTargetNotFound, code: "profile_not_found", kind: tools.ErrorKindNotFound},
		{err: profileaccess.ErrTargetUnavailable, code: "profile_unavailable", kind: tools.ErrorKindUnavailable},
	} {
		access := &fakeAccess{allowed: true, validateErr: tc.err}
		result, err := New(access, &fakeSwitcher{}).Execute(profileToolContext("wails"), json.RawMessage(
			`{"action":"switch","slug":"custom","reason":"motivo"}`,
		))
		if err != nil || result.Metadata["error_code"] != tc.code {
			t.Fatalf("%s não preservado: result=%#v err=%v", tc.code, result, err)
		}
		requirePermanentFailure(t, result, tc.code, tc.kind)
	}
}
