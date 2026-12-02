package providers

import (
	"assistente/internal/commandsecurity"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"io"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"assistente/internal/database"
	"assistente/internal/llm"
)

var ErrPackageDefinition = errors.New("configuração de provedor indisponível para o pacote")

// ErrReviewedProviderChanged indica que a configuração local precisa de nova conferência.
var ErrReviewedProviderChanged = errors.New("PLUGIN_PROVIDER_REVIEW_CHANGED")

// MarshalPackageDefinition parte da configuração nativa e retira o estado da conta.
func MarshalPackageDefinition(row *database.LLMProvider) ([]byte, error) {
	p, err := fromDBModel(row)
	if err != nil {
		return nil, err
	}
	if len(p.ACPEnv) > 0 || len(p.ACPCredentialEnv) > 0 {
		return nil, ErrPackageDefinition
	}
	p.AuthMode = p.EffectiveAuthMode()
	p.ID = ""
	p.IsDefault = false
	p.CredentialPattern = ""
	p.InsecureHTTPAuthorizedURL = ""
	p.Headers = nil
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return nil, err
	}
	decoded, err := ReadPackageDefinition(raw, p.Slug)
	if err != nil {
		return nil, err
	}
	if p.ErrorFamily != "" && decoded.ErrorFamily != p.ErrorFamily {
		return nil, ErrPackageDefinition
	}
	return raw, nil
}

// MatchesPackageDefinition compara as definições portáveis após aplicar os mesmos
// defaults de configuração usados ao ler o cadastro nativo.
func MatchesPackageDefinition(row *database.LLMProvider, raw []byte) bool {
	want, err := PackageDefinitionDigest(raw, row.Slug)
	if err != nil {
		return false
	}
	have, err := NativeDefinitionDigest(row)
	return err == nil && want == have
}

// NativeDefinitionDigest fingerprints the portable portion of a local provider.
func NativeDefinitionDigest(row *database.LLMProvider) (string, error) {
	raw, err := MarshalPackageDefinition(row)
	if err != nil {
		return "", err
	}
	return PackageDefinitionDigest(raw, row.Slug)
}

// PackageDefinitionDigest normalizes defaults before comparing definitions across installations.
func PackageDefinitionDigest(raw []byte, slug string) (string, error) {
	data, err := canonicalPackageDefinition(raw, slug)
	if err != nil {
		return "", err
	}
	return canonicalDigest(data), nil
}

func canonicalDigest(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func canonicalPackageDefinition(raw []byte, slug string) ([]byte, error) {
	p, err := ReadPackageDefinition(raw, slug)
	if err != nil {
		return nil, err
	}
	p.APIFormat = p.GetAPIFormat()
	p.ReasoningContentMode = p.EffectiveReasoningContentMode()
	return MarshalPackageDefinition(toDBModel(p))
}

// ComparePackageDefinition returns the canonical digests and the differing portable
// keys. A missing digest means that side cannot be compared safely.
func ComparePackageDefinition(local *database.LLMProvider, candidate []byte) (localDigest, candidateDigest string, changed []string) {
	raw, err := MarshalPackageDefinition(local)
	if err != nil {
		return
	}
	native, err := canonicalPackageDefinition(raw, local.Slug)
	if err != nil {
		return
	}
	localDigest = canonicalDigest(native)
	packaged, err := canonicalPackageDefinition(candidate, local.Slug)
	if err != nil {
		return
	}
	candidateDigest = canonicalDigest(packaged)
	if localDigest == candidateDigest {
		return
	}
	var before, after map[string]json.RawMessage
	if json.Unmarshal(native, &before) != nil || json.Unmarshal(packaged, &after) != nil {
		return
	}
	for key, value := range before {
		if !bytes.Equal(value, after[key]) {
			changed = append(changed, key)
		}
		delete(after, key)
	}
	for key := range after {
		changed = append(changed, key)
	}
	slices.Sort(changed)
	return localDigest, candidateDigest, changed
}

// ReadPackageDefinition valida o recurso sem contato com a rede ou com o processo.
func ReadPackageDefinition(raw []byte, slug string) (*llm.ProviderConfig, error) {
	if len(raw) > 64<<10 || slug == "" {
		return nil, ErrPackageDefinition
	}
	var p llm.ProviderConfig
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&p) != nil || decoder.Decode(new(any)) != io.EOF || p.Slug != slug || p.ID != "" || p.IsDefault || p.CredentialPattern != "" || p.InsecureHTTPAuthorizedURL != "" || len(p.Headers) > 0 || len(p.ACPEnv) > 0 || len(p.ACPCredentialEnv) > 0 {
		return nil, ErrPackageDefinition
	}
	if validateCredentialMode(&p, nil) != nil || !p.IsACP() && p.ACPAgentID != "" {
		return nil, ErrPackageDefinition
	}
	if p.Type == "" || p.Type == llm.ProviderChatGPT || (p.Type == llm.ProviderACP) != p.IsACP() {
		return nil, ErrPackageDefinition
	}
	if p.IsACP() {
		if p.Type != llm.ProviderACP || p.BaseURL != "" {
			return nil, ErrPackageDefinition
		}
	} else {
		if _, err := catalogAPIFormat(string(p.GetAPIFormat())); err != nil {
			return nil, ErrPackageDefinition
		}
		u, err := url.Parse(p.BaseURL)
		if err != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(p.BaseURL, "#") {
			return nil, ErrPackageDefinition
		}
	}
	p.ErrorFamily = llm.ExplicitProviderErrorFamilyFromType(p.Type)
	if p.ServerProfileID != "" {
		profile, ok := catalogRuntimeProfiles[p.ServerProfileID]
		origin, _, originErr := catalogCredentialOrigin(p.BaseURL)
		if !ok || originErr != nil || origin != profile.credentialOrigin || p.IsACP() || p.Type != profile.providerType || string(p.GetAPIFormat()) != profile.apiFormat {
			return nil, ErrPackageDefinition
		}
		p.ErrorFamily = catalogErrorFamily(profile.providerFamily)
	}
	// O validador local exige uma identidade. O destino atribui o ID definitivo.
	p.ID = slug
	err := p.Validate()
	p.ID = ""
	if err != nil && !errors.Is(err, llm.ErrInsecureHTTPAuthorizationRequired) {
		return nil, ErrPackageDefinition
	}
	return &p, nil
}

// InsertPackageDefinition grava a configuração já revisada na transação da instalação.
func InsertPackageDefinition(ctx context.Context, tx *gorm.DB, p llm.ProviderConfig, id string) error {
	p.ID = id
	p.RequiresExplicitDefault = true
	if !p.IsACP() && p.EffectiveAuthMode() != llm.AuthModeNone {
		p.CredentialPattern = "provider:" + id
	}
	return saveNativeProviderTx(ctx, tx, toDBModel(&p))
}

// ErrInheritedModelEndpoint indica que uma conversa delegada ainda usa o destino atual.
var ErrInheritedModelEndpoint = errors.New("PLUGIN_PROVIDER_INHERITED_MODEL_ENDPOINT")

// InheritedModelConversation identifica a dependência persistida de uma delegação.
type InheritedModelConversation struct{ ProviderID, ID, Title, Model string }

func inheritedModelQuery(tx *gorm.DB, owner string, ids []string) *gorm.DB {
	return tx.Model(&database.Conversation{}).Where("user_id=? AND plugin_agent_generation<>'' AND plugin_agent_provider IN ? AND plugin_agent_model<>''", owner, ids)
}

func InheritedModelConsumers(tx *gorm.DB, owner string, ids []string) (map[string][]InheritedModelConversation, error) {
	result := make(map[string][]InheritedModelConversation)
	if len(ids) == 0 {
		return result, nil
	}
	var rows []InheritedModelConversation
	err := inheritedModelQuery(tx, owner, ids).Select("plugin_agent_provider AS provider_id,id,title,plugin_agent_model AS model").Order("plugin_agent_provider,title,id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ProviderID] = append(result[row.ProviderID], row)
	}
	return result, nil
}

// CheckPackageEndpoint usa a identidade armazenada pelo turno delegado. O
// vínculo sobrevive à desativação do agente. Histórico comum não tem modelo herdado.
func CheckPackageEndpoint(tx *gorm.DB, local *database.LLMProvider, nextURL string) error {
	if local.BaseURL == nextURL {
		return nil
	}
	var exists bool
	err := tx.Raw("SELECT EXISTS(?)", inheritedModelQuery(tx, local.UserID, []string{local.ID}).Select("1")).Scan(&exists).Error
	if err != nil {
		return err
	}
	if exists {
		return ErrInheritedModelEndpoint
	}
	return nil
}

// preparePackageReplacement aplica à definição completa os dados de identidade
// da conta e a mesma seleção de credenciais usada pelo editor nativo.
func (s *Service) preparePackageReplacement(ctx context.Context, current *database.LLMProvider, raw []byte) (*database.LLMProvider, error) {
	if _, err := NativeDefinitionDigest(current); err != nil {
		return nil, err
	}
	existing, err := fromDBModel(current)
	if err != nil {
		return nil, err
	}
	next, err := ReadPackageDefinition(raw, existing.Slug)
	if err != nil {
		return nil, err
	}
	// A referência local à credencial não altera o modo de autenticação
	// que a pessoa conferiu na definição portável.
	next.AuthMode = next.EffectiveAuthMode()
	next.ID = existing.ID
	next.IsDefault = existing.IsDefault
	next.RequiresExplicitDefault = existing.RequiresExplicitDefault
	if next.BaseURL == existing.BaseURL {
		next.InsecureHTTPAuthorizedURL = existing.InsecureHTTPAuthorizedURL
	}
	if err := s.prepareCredential(ctx, next, existing, nil, false); err != nil {
		return nil, err
	}
	if err := s.validateModelAliasChanges(next.ModelAliases, existing.ModelAliases); err != nil {
		return nil, err
	}
	if err := next.Validate(); err != nil && !errors.Is(err, llm.ErrInsecureHTTPAuthorizationRequired) {
		return nil, err
	}
	return toDBModel(next), nil
}

// ReplacePackagedProvider serializa a edição com o gerenciador nativo. O
// inventário revalida os consumidores e grava o recibo na mesma transação
// da edição. A configuração só chega ao runtime após o commit admitido.
func (s *Service) ReplacePackagedProvider(ctx context.Context, db *gorm.DB, current *database.LLMProvider, raw []byte, admit commandsecurity.Admission, accept func(*gorm.DB) error) (committed bool, err error) {
	if db == nil || accept == nil {
		return false, database.ErrUserScopeRequired
	}
	return s.WithPackageReplacements(ctx, []PackageReplacement{{Current: current, Definition: raw}}, admit, func(save func(*gorm.DB) error) error {
		return database.WithSQLiteAdmittedCommit(ctx, db, "plugins.provider.replace", func(tx *gorm.DB) error {
			if err := accept(tx); err != nil {
				return err
			}
			return save(tx)
		}, admit)
	})
}

type PackageReplacement struct {
	Current    *database.LLMProvider
	Definition []byte
}

// WithPackageReplacements mantém a publicação serializada com as edições nativas.
// A instalação usa save dentro da mesma transação admitida que grava sua revisão.
func (s *Service) WithPackageReplacements(ctx context.Context, items []PackageReplacement, admit commandsecurity.Admission, commit func(save func(*gorm.DB) error) error) (bool, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return false, err
	}
	if admit == nil || commit == nil || len(items) == 0 {
		return false, database.ErrUserScopeRequired
	}
	generation := s.registry.Generation()
	s.publicationMu.Lock()
	defer s.publicationMu.Unlock()
	next := make([]*database.LLMProvider, len(items))
	for index, item := range items {
		if item.Current == nil || item.Current.UserID != owner {
			return false, database.ErrUserScopeRequired
		}
		next[index], err = s.preparePackageReplacement(ctx, item.Current, item.Definition)
		if err != nil {
			return false, err
		}
	}
	err = commit(func(tx *gorm.DB) error {
		for index, item := range items {
			stored, err := database.NewProviderRepository(tx).GetLLMProvider(ctx, item.Current.ID)
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(stored, item.Current) {
				return ErrReviewedProviderChanged
			}
			if err := CheckPackageEndpoint(tx, stored, next[index].BaseURL); err != nil {
				return err
			}
			if err := saveNativeProviderTx(ctx, tx, next[index]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	var refreshErr error
	for _, item := range items {
		if err := s.refreshPackagedProviderLocked(ctx, item.Current.ID, generation, admit); err != nil {
			s.registry.ForgetGeneration([]string{item.Current.ID}, generation)
			refreshErr = errors.Join(refreshErr, fmt.Errorf("PLUGIN_PROVIDER_RELOAD[%s]: %w", item.Current.Slug, err))
		}
	}
	return true, refreshErr
}

// RefreshPackagedProvider publica o cadastro no registro da sessão que o instalou.
func (s *Service) RefreshPackagedProvider(ctx context.Context, id string, admit commandsecurity.Admission) error {
	if admit == nil {
		return database.ErrUserScopeRequired
	}
	generation := s.registry.Generation()
	s.publicationMu.Lock()
	defer s.publicationMu.Unlock()
	return s.refreshPackagedProviderLocked(ctx, id, generation, admit)
}

func (s *Service) refreshPackagedProviderLocked(ctx context.Context, id string, generation uint64, admit commandsecurity.Admission) error {
	p, err := s.store.Get(ctx, id)
	if err != nil {
		return err
	}
	if p == nil {
		return gorm.ErrRecordNotFound
	}
	return admit(nil, func() error {
		return s.registry.WithGeneration(generation, func() error {
			err := s.registry.RegisterGeneration(p, generation)
			if errors.Is(err, llm.ErrInsecureHTTPAuthorizationRequired) {
				return s.registry.RegisterPendingAuthorization(p)
			}
			return err
		})
	})
}

// RemovePackagedProviders serializa a gravação e a publicação com as edições
// nativas. Depois do commit basta remover as instâncias da geração capturada.
func (s *Service) RemovePackagedProviders(commit func() ([]string, error)) error {
	s.publicationMu.Lock()
	defer s.publicationMu.Unlock()
	generation := s.registry.Generation()
	ids, err := commit()
	if err != nil {
		return err
	}
	s.registry.ForgetGeneration(ids, generation)
	return nil
}
