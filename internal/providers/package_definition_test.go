package providers

import (
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"slices"
	"testing"

	"assistente/internal/database"
	"assistente/internal/llm"
)

func TestPackageProviderUsesNativeConfigurationValidation(t *testing.T) {
	for _, fields := range []map[string]string{
		{"auth_mode": "typo"},
		{"auth_mode": "none", "api_format": "google"},
		{"acp_agent_id": "agent"},
		{"credential_pattern": "privado"},
		{"insecure_http_authorized_url": "http://remote.invalid"},
		{"base_url": "https://example.org/v1?token=private"},
	} {
		fields["name"], fields["slug"], fields["type"] = "Equipe", "equipe", "openai"
		if fields["base_url"] == "" {
			fields["base_url"] = "https://example.org/v1"
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ReadPackageDefinition(raw, "equipe"); err == nil {
			t.Fatalf("aceitou configuração com %v", fields)
		}
	}
	row := &database.LLMProvider{ID: "local", Slug: "equipe", Name: "Equipe", Type: "openai", APIFormat: "openai_responses", ErrorFamily: "openai", ServerProfileID: "openai", BaseURL: "https://api.openai.com/v1"}
	raw, err := MarshalPackageDefinition(row)
	if err != nil {
		t.Fatal(err)
	}
	p, err := ReadPackageDefinition(raw, "equipe")
	if err != nil || p.ErrorFamily != llm.ProviderErrorFamilyOpenAI {
		t.Fatalf("família do catálogo: %v %v", p, err)
	}
	for _, endpoint := range []string{"https://other.example/v1", "https://api.openai.com:9443/v1", "http://api.openai.com/v1"} {
		row.BaseURL = endpoint
		if _, err := MarshalPackageDefinition(row); err == nil {
			t.Fatalf("associação de catálogo fora da origem: %s", endpoint)
		}
	}

}

func TestComparePortableProviderDefaults(t *testing.T) {
	row := &database.LLMProvider{ID: "local", Slug: "team", Name: "Team", BaseURL: "https://team.example/v1", Type: "openai", AuthMode: "none"}
	raw := []byte(`{"slug":"team","name":"Team","base_url":"https://team.example/v1","type":"openai","model_aliases":{}}`)
	if !MatchesPackageDefinition(row, raw) {
		t.Fatal("defaults implícitos e coleção vazia impediram reconhecer o provedor")
	}
	row.APIFormat = string((&llm.ProviderConfig{Type: "openai", BaseURL: row.BaseURL}).GetAPIFormat())
	row.ReasoningContentMode = string(llm.ReasoningContentDisabled)
	if !MatchesPackageDefinition(row, raw) {
		t.Fatal("defaults de API e raciocínio deveriam coincidir")
	}
	row.APIFormat = string(llm.APIFormatAnthropic)
	if MatchesPackageDefinition(row, raw) {
		t.Fatal("formatos de API diferentes foram unificados")
	}
	row.APIFormat = ""
	row.AuthMode = "required"
	if MatchesPackageDefinition(row, raw) {
		t.Fatal("ignorou o modo de autenticação")
	}
}

func TestComparePackageFields(t *testing.T) {
	row := &database.LLMProvider{ID: "local", Slug: "team", Name: "Team", BaseURL: "https://team.example/v1", Type: "openai", DefaultModel: "anterior", CredentialPattern: "privado", AuthMode: "required"}
	raw := []byte(`{"slug":"team","name":"Team","base_url":"https://other.example/v1","type":"openai","auth_mode":"required","timeout":120}`)
	local, candidate, fields := ComparePackageDefinition(row, raw)
	wantLocal, err := NativeDefinitionDigest(row)
	if err != nil {
		t.Fatal(err)
	}
	wantCandidate, err := PackageDefinitionDigest(raw, row.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if local != wantLocal || candidate != wantCandidate || !slices.Equal(fields, []string{"base_url", "default_model", "timeout"}) {
		t.Fatalf("comparação: %q, %q, %v", local, candidate, fields)
	}
}

func TestPackageReplacementKeepsAccountIdentityAndScopesCredentials(t *testing.T) {
	svc := NewService(ServiceConfig{Store: NewMemoryStore(), Registry: llm.NewProviderRegistry()})
	current := &database.LLMProvider{ID: "id-local", Slug: "equipe", Name: "Original", Type: "openai", BaseURL: "https://original.example/v1", CredentialPattern: "provider:id-local", IsDefault: true, RequiresExplicitDefault: true}
	for _, tc := range []struct{ url, credential string }{
		{"https://original.example/v2", current.CredentialPattern},
		{"https://destino.example/v1", "destino.example"},
	} {
		t.Run(tc.url, func(t *testing.T) {
			raw, err := json.Marshal(map[string]string{"name": "Nova", "slug": "equipe", "type": "openai", "base_url": tc.url})
			if err != nil {
				t.Fatal(err)
			}
			next, err := svc.preparePackageReplacement(t.Context(), current, raw)
			if err != nil {
				t.Fatal(err)
			}
			if !MatchesPackageDefinition(next, raw) || next.AuthMode != string(llm.AuthModeNone) {
				t.Fatalf("credencial da conta alterou a definição aceita: modo %q", next.AuthMode)
			}
			if next.ID != current.ID || next.Slug != current.Slug || !next.IsDefault || !next.RequiresExplicitDefault || next.Name != "Nova" || next.BaseURL != tc.url || next.CredentialPattern != tc.credential {
				t.Fatalf("cadastro preparado incorreto: %+v", next)
			}
		})
	}
}

func TestPackageReplacementValidatesBeforePublication(t *testing.T) {
	db := acpTestDB(t)
	ctx := database.WithUserID(t.Context(), "owner")
	svc := NewService(ServiceConfig{Store: NewDBStore(), Registry: llm.NewProviderRegistry()})
	repo := database.NewProviderRepository(db)
	p := database.LLMProvider{ID: "local", Slug: "equipe", Name: "Antes", Type: "openai", BaseURL: "https://example.test/v1", CredentialPattern: "provider:local"}
	if err := repo.SaveLLMProvider(ctx, &p); err != nil {
		t.Fatal(err)
	}
	before, err := repo.GetLLMProvider(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	allow := func(_ *gorm.DB, f func() error) error { return f() }
	denied := errors.New("sessão encerrada")
	deny := func(_ *gorm.DB, _ func() error) error { return denied }
	accept := func(*gorm.DB) error { return nil }
	raw := []byte(`{"name":"Depois","slug":"equipe","type":"openai","base_url":"https://example.test/v1"}`)
	if committed, err := svc.ReplacePackagedProvider(ctx, db, before, raw, deny, accept); committed || !errors.Is(err, denied) {
		t.Fatalf("recusa: %t %v", committed, err)
	}
	persisted, err := repo.GetLLMProvider(ctx, p.ID)
	if err != nil || persisted.Name != "Antes" || svc.registry.Get(p.ID) != nil {
		t.Fatal(persisted, err)
	}
	if committed, err := svc.ReplacePackagedProvider(ctx, db, before, raw, allow, accept); !committed || err != nil {
		t.Fatal(committed, err)
	}
	if got := svc.registry.Get(p.ID); got == nil || got.Name != "Depois" || got.CredentialPattern != p.CredentialPattern {
		t.Fatal(got)
	}
	if err := db.AutoMigrate(&database.Conversation{}); err != nil {
		t.Fatal(err)
	}
	acceptedRow, err := repo.GetLLMProvider(ctx, p.ID)
	if err != nil || before.CreatedAt.IsZero() || !acceptedRow.CreatedAt.Equal(before.CreatedAt) || !MatchesPackageDefinition(acceptedRow, raw) {
		t.Fatalf("cadastro não corresponde à revisão: %v", err)
	}
	if committed, err := svc.ReplacePackagedProvider(ctx, db, before, raw, allow, accept); committed || !errors.Is(err, ErrReviewedProviderChanged) {
		t.Fatalf("prévia antiga: %t %v", committed, err)
	}
	// Uma conversa criada depois da prévia ainda protege o endereço no commit.
	conv := database.Conversation{UserID: "owner", PluginAgentGeneration: "revogada", PluginAgentProvider: p.ID, PluginAgentModel: "modelo"}
	if err := db.Create(&conv).Error; err != nil {
		t.Fatal(err)
	}
	endpoint := []byte(`{"name":"Outro destino","slug":"equipe","type":"openai","base_url":"https://outro.example/v1"}`)
	if committed, err := svc.ReplacePackagedProvider(ctx, db, acceptedRow, endpoint, allow, accept); committed || !errors.Is(err, ErrInheritedModelEndpoint) {
		t.Fatal(committed, err)
	}
	if got := svc.registry.Get(p.ID); got.BaseURL != p.BaseURL {
		t.Fatal(got)
	}
	// Se a sessão terminar depois do commit, a chamada distingue a edição
	// salva da publicação pendente, para que o chamador repita só a publicação.
	changed := []byte(`{"name":"Outra revisão","slug":"equipe","type":"openai","base_url":"https://example.test/v1"}`)
	admitCommit := func(tx *gorm.DB, f func() error) error {
		if tx == nil {
			return denied
		}
		return f()
	}
	if committed, err := svc.ReplacePackagedProvider(ctx, db, acceptedRow, changed, admitCommit, accept); !committed || !errors.Is(err, denied) {
		t.Fatal(committed, err)
	}
	persisted, err = repo.GetLLMProvider(ctx, p.ID)
	if err != nil || !MatchesPackageDefinition(persisted, changed) || svc.registry.Get(p.ID) != nil {
		t.Fatal(persisted, err)
	}
	if _, err := svc.Update(ctx, p.ID, UpdateRequest{Name: "Edição atrasada"}); err == nil {
		t.Fatal("edição restaurou a configuração antiga")
	}
	if _, err := svc.Create(ctx, CreateRequest{ID: p.ID, Name: "Duplicado", Type: "openai", BaseURL: p.BaseURL}); err == nil {
		t.Fatal("criação sobrescreveu a revisão pendente de sincronização")
	}
	if err := svc.RefreshPackagedProvider(ctx, p.ID, allow); err != nil || svc.registry.Get(p.ID).Name != "Outra revisão" {
		t.Fatal(err)
	}
}

func TestPackagedProviderStaysExplicitAfterReload(t *testing.T) {
	store := NewMemoryStore()
	p := &llm.ProviderConfig{ID: "instancia", Name: "Equipe", BaseURL: "https://equipe.example/v1", Type: "openai", RequiresExplicitDefault: true}
	if err := store.Save(t.Context(), []*llm.ProviderConfig{p}); err != nil {
		t.Fatal(err)
	}
	svc := NewService(ServiceConfig{Store: store, Registry: llm.NewProviderRegistry()})
	if err := svc.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Update(t.Context(), p.ID, UpdateRequest{Name: "Equipe nova"}); err != nil {
		t.Fatal(err)
	}
	updated := svc.registry.Get(p.ID)
	if updated == nil || !updated.RequiresExplicitDefault {
		t.Fatal("edição tornou provedor elegível a padrão automático")
	}
	for _, skip := range []bool{false, true} {
		svc.skipBootRepairs = skip
		def, err := svc.profileDefaultProvider(t.Context())
		if err != nil || def != nil {
			t.Fatalf("padrão implícito: %+v %v", def, err)
		}
	}
	if err := store.SetDefault(t.Context(), p.ID); err != nil {
		t.Fatal(err)
	}
	def, err := svc.profileDefaultProvider(t.Context())
	if err != nil || def == nil || def.ID != p.ID {
		t.Fatalf("escolha explícita: %+v %v", def, err)
	}
}

func TestRemovePackagedProviderSerializesConcurrentEdit(t *testing.T) {
	ctx := t.Context()
	store := NewMemoryStore()
	p := &llm.ProviderConfig{ID: "local-id", Name: "Original", Type: "openai", BaseURL: "https://example.test/v1", RequiresExplicitDefault: true}
	if err := store.Save(ctx, []*llm.ProviderConfig{p}); err != nil {
		t.Fatal(err)
	}
	svc := NewService(ServiceConfig{Store: store, Registry: llm.NewProviderRegistry()})
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	edited := make(chan error, 1)
	err := svc.RemovePackagedProviders(func() ([]string, error) {
		if err := store.Delete(ctx, p.ID); err != nil {
			return nil, err
		}
		go func() {
			close(started)
			_, err := svc.Update(ctx, p.ID, UpdateRequest{Name: "Edição concorrente"})
			edited <- err
		}()
		<-started
		return []string{p.ID}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-edited; err == nil {
		t.Fatal("edição recriou o cadastro removido")
	}
	if svc.registry.Get(p.ID) != nil {
		t.Fatal("provedor removido ficou no registro")
	}
	if err := svc.Save(ctx); err != nil {
		t.Fatal(err)
	}
	if rows, err := store.Load(ctx); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}
