// Package profileaccess centraliza descoberta e autorização de mudanças de
// profile iniciadas por tools (AEP-0101).
package profileaccess

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"assistente/internal/eventctx"
	"assistente/internal/jobprofilegrant"
	"assistente/internal/profiles"
	"assistente/internal/questionnaire"
)

const (
	ActionAllow = "allow"
	ActionDeny  = "deny"
)

var (
	ErrTargetNotFound          = errors.New("profile alvo não encontrado")
	ErrTargetUnavailable       = errors.New("provider do profile alvo indisponível")
	ErrAuthorizationNotGranted = jobprofilegrant.ErrAuthorizationNotGranted
	ErrGrantStoreUnavailable   = errors.New("store de grants temporariamente indisponível")
)

// ProfileStore é a leitura mínima do catálogo persistido de profiles.
type ProfileStore interface {
	ListForContext(context.Context) ([]profiles.ProfileInfo, error)
	Get(slug string) (*profiles.Profile, error)
	GetForContext(context.Context, string) (*profiles.Profile, error)
}

type profileRestorer interface {
	Update(slug string, profile *profiles.Profile) error
}

// Asker apresenta uma decisão na superfície de origem.
type Asker interface {
	Ask(context.Context, questionnaire.Surface, questionnaire.RequestPayload) (questionnaire.Response, error)
}

// SurfaceResolver descobre onde a decisão deve ser apresentada.
type SurfaceResolver func(context.Context, string, string) questionnaire.Surface

// Availability informa se o provider configurado para o profile está
// disponível sem fazer uma chamada de rede.
type Availability func(context.Context, *profiles.Profile) bool

type JobGrantStore interface {
	CurrentDelegation(context.Context, string) (jobprofilegrant.DelegationConfig, error)
	AuthorizationSnapshot(context.Context, string, string) (jobprofilegrant.AuthorizationSnapshot, error)
	HasValid(context.Context, string, string, string) (bool, error)
	ListValid(context.Context, string) ([]jobprofilegrant.Grant, jobprofilegrant.DelegationConfig, error)
	Grant(context.Context, string, string, string, string, uint64) error
	Revoke(context.Context, string, string, string) error
	BeginProfileRevocation(context.Context, string, string, string) error
	CancelProfileRevocation(context.Context, string) error
	RevokeProfileGlobal(context.Context, string, string) error
}

// coordinatedJobGrantStore é exigido somente pelo caminho novo de exclusão
// coordenada. A variante deferred executa a transação de grants sem publicar
// a reconciliação dos jobs enquanto o Manager de profiles ainda está sob lock.
// Stores legados continuam válidos para DeleteProfile.
type coordinatedJobGrantStore interface {
	JobGrantStore
	RevokeProfileGlobalDeferred(context.Context, string, string) (func(), error)
}

type Service struct {
	profiles        ProfileStore
	asker           Asker
	surface         SurfaceResolver
	availability    Availability
	grants          JobGrantStore
	validateSession func(context.Context) error
	profileMu       sync.Mutex
	profileEpoch    map[string]uint64
}

func NewService(store ProfileStore, asker Asker, surface SurfaceResolver, availability Availability) *Service {
	return &Service{
		profiles:     store,
		asker:        asker,
		surface:      surface,
		availability: availability,
	}
}

// WithJobGrants habilita o contrato persistente específico para origens job.
func (s *Service) WithJobGrants(store JobGrantStore) *Service {
	if s != nil {
		s.grants = store
	}
	return s
}

func (s *Service) WithSessionValidator(validate func(context.Context) error) *Service {
	if s != nil {
		s.validateSession = validate
	}
	return s
}

// MutateProfiles compartilha a mesma seção crítica das decisões de grants.
// Callers de escrita devem usá-la para impedir mudança do alvo entre a
// revalidação final e a persistência da autorização.
func (s *Service) MutateProfiles(mutate func() error) error {
	if s == nil || mutate == nil {
		return errors.New("mutação de profile indisponível")
	}
	s.profileMu.Lock()
	defer s.profileMu.Unlock()
	return mutate()
}

type ProfileSummary struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Current     bool   `json:"current"`
	Available   bool   `json:"available"`
}

func (s *Service) List(ctx context.Context, currentSlug string) ([]ProfileSummary, error) {
	if s == nil || s.profiles == nil {
		return nil, errors.New("catálogo de profiles indisponível")
	}
	infos, err := s.profiles.ListForContext(ctx)
	if err != nil {
		return nil, err
	}
	currentSlug = strings.TrimSpace(currentSlug)
	result := make([]ProfileSummary, 0, len(infos))
	for _, info := range infos {
		choices := info.Origins
		if len(choices) == 0 {
			slug := info.Slug
			if info.Source == "plugin" && len(info.Aliases) > 0 {
				slug = info.Aliases[0]
				for _, alias := range info.Aliases {
					if alias == currentSlug {
						slug = alias
						break
					}
				}
			}
			choices = []profiles.ProfileOrigin{{Slug: slug}}
		}
		for _, choice := range choices {
			slug := strings.TrimSpace(choice.Slug)
			if slug == "" {
				continue
			}
			available := true
			if s.availability != nil {
				profile, getErr := s.profiles.GetForContext(ctx, slug)
				available = getErr == nil && profile != nil && s.availability(ctx, profile)
			}
			name := info.Name
			if choice.Name != "" {
				name += " · " + choice.Name
			}
			result = append(result, ProfileSummary{Slug: slug, Name: name, Description: info.Description,
				Current: slug == currentSlug, Available: available})
		}
	}
	return result, nil
}

func (s *Service) ValidateTarget(ctx context.Context, targetSlug string) error {
	_, err := s.availableTarget(ctx, targetSlug)
	return err
}
func (s *Service) availableTarget(ctx context.Context, targetSlug string) (*profiles.Profile, error) {
	if s == nil || s.profiles == nil {
		return nil, errors.New("serviço de profiles indisponível")
	}
	targetSlug = strings.TrimSpace(targetSlug)
	if targetSlug == "" {
		return nil, errors.New("profile alvo é obrigatório")
	}
	target, err := s.profiles.GetForContext(ctx, targetSlug)
	if err != nil || target == nil {
		return nil, fmt.Errorf("%w: %s", ErrTargetNotFound, targetSlug)
	}
	if s.availability != nil && !s.availability(ctx, target) {
		return nil, fmt.Errorf("%w: %s", ErrTargetUnavailable, targetSlug)
	}
	return target, nil
}

type AuthorizationRequest struct {
	Source           string
	ConversationID   string
	CurrentSlug      string
	TargetSlug       string
	TaskTitle        string
	Background       bool
	PersistentSwitch bool
}

// Authorize valida o profile alvo e pede uma autorização por invocação.
// O caller é responsável por revalidar seu recurso mutável antes de executar.
func (s *Service) Authorize(ctx context.Context, req AuthorizationRequest) (bool, error) {
	if s == nil || s.profiles == nil {
		return false, errors.New("serviço de profiles indisponível")
	}
	currentSlug := strings.TrimSpace(req.CurrentSlug)
	targetSlug := strings.TrimSpace(req.TargetSlug)
	if targetSlug == "" {
		return false, errors.New("profile alvo é obrigatório")
	}
	if provenance, ok := eventctx.From(ctx); ok && provenance.Source == "job" {
		if s.grants == nil || strings.TrimSpace(provenance.SourceJobID) == "" {
			return false, ErrAuthorizationNotGranted
		}
		config, err := s.grants.CurrentDelegation(ctx, provenance.SourceJobID)
		if err != nil {
			return false, classifyCurrentGrantError(err)
		}
		if err := s.ValidateTarget(ctx, targetSlug); err != nil {
			return false, err
		}
		allowed, err := s.grants.HasValid(ctx, config.JobID, targetSlug, config.Fingerprint)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return false, err
			}
			return false, fmt.Errorf("%w: %w", ErrGrantStoreUnavailable, err)
		}
		if !allowed {
			return false, ErrAuthorizationNotGranted
		}
		return true, nil
	}
	if targetSlug == currentSlug && !req.PersistentSwitch {
		return true, nil
	}

	target, err := s.profiles.GetForContext(ctx, targetSlug)
	if err != nil || target == nil {
		return false, fmt.Errorf("%w: %s", ErrTargetNotFound, targetSlug)
	}
	if s.availability != nil && !s.availability(ctx, target) {
		return false, fmt.Errorf("%w: %s", ErrTargetUnavailable, targetSlug)
	}
	currentName := currentSlug
	if current, getErr := s.profiles.GetForContext(ctx, currentSlug); getErr == nil && current != nil && strings.TrimSpace(current.Name) != "" {
		currentName = strings.TrimSpace(current.Name)
	}
	targetName := strings.TrimSpace(target.Name)
	if targetName == "" {
		targetName = targetSlug
	}

	if s.asker == nil || s.surface == nil {
		return false, questionnaire.ErrAskerUnavailable
	}
	surface := s.surface(ctx, strings.TrimSpace(req.Source), strings.TrimSpace(req.ConversationID))
	if !surface.HasInterlocutor() {
		return false, questionnaire.ErrNoInterlocutor
	}
	payload := authorizationPayload(req, currentName, targetName)
	response, err := s.asker.Ask(ctx, surface, payload)
	if err != nil {
		return false, err
	}
	actionID, ok := questionnaire.DecisionActionID(response)
	if !ok || actionID != ActionAllow {
		return false, nil
	}
	// A pessoa pode manter o diálogo aberto enquanto o profile é editado ou
	// removido. Revalida imediatamente antes de liberar o caller.
	target, err = s.profiles.GetForContext(ctx, targetSlug)
	if err != nil || target == nil {
		return false, fmt.Errorf("%w após autorização: %s", ErrTargetNotFound, targetSlug)
	}
	if s.availability != nil && !s.availability(ctx, target) {
		return false, fmt.Errorf("%w após autorização: %s", ErrTargetUnavailable, targetSlug)
	}
	return true, nil
}

func classifyCurrentGrantError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, jobprofilegrant.ErrJobNotFound) ||
		errors.Is(err, jobprofilegrant.ErrNotSubagentJob) ||
		errors.Is(err, jobprofilegrant.ErrProfileExpressionRequired) {
		return fmt.Errorf("%w: %w", ErrAuthorizationNotGranted, err)
	}
	return fmt.Errorf("%w: %w", ErrGrantStoreUnavailable, err)
}

type JobGrantState struct {
	JobID             string                  `json:"jobId"`
	JobSlug           string                  `json:"jobSlug"`
	JobName           string                  `json:"jobName"`
	ProfileExpression string                  `json:"profileExpression"`
	Fingerprint       string                  `json:"fingerprint"`
	Dynamic           bool                    `json:"dynamic"`
	Grants            []jobprofilegrant.Grant `json:"grants"`
}

func (s *Service) JobGrantState(ctx context.Context, jobID string) (JobGrantState, error) {
	if s == nil || s.grants == nil {
		return JobGrantState{}, errors.New("store de grants indisponível")
	}
	grants, config, err := s.grants.ListValid(ctx, jobID)
	if err != nil {
		return JobGrantState{}, err
	}
	return JobGrantState{
		JobID:             config.JobSlug,
		JobSlug:           config.JobSlug,
		JobName:           config.JobName,
		ProfileExpression: config.ProfileExpression,
		Fingerprint:       config.Fingerprint,
		Dynamic:           strings.Contains(config.ProfileExpression, "{{"),
		Grants:            grants,
	}, nil
}

// AuthorizeJobTarget cria um grant somente após decisão explícita no desktop.
// Job, fingerprint e profile são revalidados depois da resposta.
func (s *Service) AuthorizeJobTarget(ctx context.Context, surface questionnaire.Surface, jobID, targetSlug string) (bool, error) {
	if s == nil || s.grants == nil || s.asker == nil {
		return false, questionnaire.ErrAskerUnavailable
	}
	if !surface.AllowsPersistentAuthorization() {
		return false, questionnaire.ErrNoInterlocutor
	}
	targetSlug = strings.TrimSpace(targetSlug)
	before, err := s.grants.CurrentDelegation(ctx, jobID)
	if err != nil {
		return false, err
	}
	if !strings.Contains(before.ProfileExpression, "{{") && targetSlug != before.ProfileExpression {
		return false, fmt.Errorf("profile alvo não corresponde à configuração literal do job")
	}
	s.profileMu.Lock()
	target, err := s.availableTarget(ctx, targetSlug)
	if err != nil {
		s.profileMu.Unlock()
		return false, err
	}
	targetIdentity := profileIdentity(target)
	targetEpoch := s.profileEpoch[targetSlug]
	snapshot, err := s.grants.AuthorizationSnapshot(ctx, jobID, targetSlug)
	if err != nil {
		s.profileMu.Unlock()
		return false, err
	}
	if snapshot.Config.JobID != before.JobID || snapshot.Config.Fingerprint != before.Fingerprint {
		s.profileMu.Unlock()
		return false, errors.New("job ou configuração mudou durante a autorização")
	}
	s.profileMu.Unlock()
	targetName := targetSlug
	if target != nil && strings.TrimSpace(target.Name) != "" {
		targetName = strings.TrimSpace(target.Name)
	}
	response, err := s.asker.Ask(ctx, surface, jobAuthorizationPayload(before.JobName, targetName))
	if err != nil {
		return false, err
	}
	actionID, ok := questionnaire.DecisionActionID(response)
	if !ok || actionID != ActionAllow {
		return false, nil
	}
	s.profileMu.Lock()
	defer s.profileMu.Unlock()
	if s.profileEpoch[targetSlug] != targetEpoch {
		return false, errors.New("profile foi removido durante a autorização")
	}
	after, err := s.grants.CurrentDelegation(ctx, jobID)
	if err != nil {
		return false, err
	}
	if after.JobID != before.JobID || after.Fingerprint != before.Fingerprint {
		return false, errors.New("job ou configuração mudou durante a autorização")
	}
	currentTarget, err := s.availableTarget(ctx, targetSlug)
	if err != nil {
		return false, err
	}
	if profileIdentity(currentTarget) != targetIdentity {
		return false, errors.New("profile mudou durante a autorização")
	}
	if s.validateSession != nil {
		if err := s.validateSession(ctx); err != nil {
			return false, err
		}
	}
	if err := s.grants.Grant(ctx, after.JobID, targetSlug, after.Fingerprint, "desktop", snapshot.Generation); err != nil {
		return false, err
	}
	return true, nil
}

// DeleteProfile serializa a remoção do arquivo com a concessão de grants.
// A revogação global só é confirmada após a exclusão bem-sucedida; o mutex
// impede que uma autorização pendente seja persistida entre as duas etapas.
func (s *Service) DeleteProfile(ctx context.Context, targetSlug string, deleteProfile func() error) error {
	if s == nil || s.grants == nil {
		return errors.New("store de grants indisponível")
	}
	if deleteProfile == nil {
		return errors.New("operação de exclusão de profile indisponível")
	}
	s.profileMu.Lock()
	defer s.profileMu.Unlock()
	targetSlug = strings.TrimSpace(targetSlug)
	original, err := s.profiles.Get(targetSlug)
	if err != nil || original == nil {
		return fmt.Errorf("%w: %s", ErrTargetNotFound, targetSlug)
	}
	if err := s.grants.BeginProfileRevocation(ctx, targetSlug, profileIdentity(original), "profile excluído"); err != nil {
		return err
	}
	if err := deleteProfile(); err != nil {
		if errors.Is(err, profiles.ErrCommandMutationOutcomeUnknown) {
			// A exclusão pode ter deixado o journal pronto para roll-forward.
			// Cancelar a intenção aqui reabriria grants para um profile que o
			// reconciliador ainda pode remover.
			return err
		}
		if cancelErr := s.grants.CancelProfileRevocation(ctx, targetSlug); cancelErr != nil {
			return errors.Join(err, cancelErr)
		}
		return err
	}
	if s.profileEpoch == nil {
		s.profileEpoch = make(map[string]uint64)
	}
	s.profileEpoch[targetSlug]++
	if err := s.grants.RevokeProfileGlobal(ctx, targetSlug, "profile excluído"); err != nil {
		restorer, ok := s.profiles.(profileRestorer)
		if !ok {
			return fmt.Errorf("revogar grants após excluir profile: %w", err)
		}
		if restoreErr := restorer.Update(targetSlug, original); restoreErr != nil {
			return errors.Join(
				fmt.Errorf("revogar grants após excluir profile: %w", err),
				fmt.Errorf("restaurar profile após falha de revogação: %w", restoreErr),
			)
		}
		if cancelErr := s.grants.CancelProfileRevocation(ctx, targetSlug); cancelErr != nil {
			return errors.Join(err, cancelErr)
		}
		return fmt.Errorf("revogar grants após excluir profile; arquivo restaurado: %w", err)
	}
	return nil
}

// CommitProfileMutation coordena uma mutação já preparada do Manager de
// profiles com os grants persistidos. O callback de grants devolvido pela
// variante deferred só é publicado depois que CommitCoordinated liberou o
// lock do Manager e este serviço liberou profileMu.
func (s *Service) CommitProfileMutation(ctx context.Context, mutation *profiles.CommandMutation) (string, error) {
	if s == nil || s.profiles == nil {
		return "", errors.New("serviço de profiles indisponível")
	}
	if ctx == nil {
		return "", errors.New("contexto de mutação de profile indisponível")
	}
	if mutation == nil {
		return "", fmt.Errorf("%w: nil mutation", profiles.ErrInvalidCommandMutation)
	}

	s.profileMu.Lock()
	result, notify, err := func() (string, func(), error) {
		defer s.profileMu.Unlock()
		return s.commitProfileMutationLocked(ctx, mutation)
	}()
	if err != nil {
		return "", err
	}
	if notify != nil {
		notify()
	}
	return result, nil
}

func (s *Service) commitProfileMutationLocked(ctx context.Context, mutation *profiles.CommandMutation) (string, func(), error) {
	var intentSlug string
	var intentStarted bool
	var notify func()
	var coordinatedStore coordinatedJobGrantStore

	result, err := mutation.CommitCoordinated(
		func(impact profiles.MutationImpact) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			epochSlugs, err := s.profileEpochTargetsLocked(impact)
			if err != nil {
				return err
			}
			if strings.TrimSpace(impact.DeletedSlug) != "" {
				if s.grants == nil {
					return errors.New("store de grants indisponível")
				}
				var ok bool
				coordinatedStore, ok = s.grants.(coordinatedJobGrantStore)
				if !ok {
					return fmt.Errorf("%w: revogação coordenada de profile indisponível", ErrGrantStoreUnavailable)
				}
				intentSlug = strings.TrimSpace(impact.DeletedSlug)
				if err := s.grants.BeginProfileRevocation(ctx, intentSlug, impact.OriginalTargetIdentity, "profile excluído"); err != nil {
					// Um erro na escrita inicial pode ter ocorrido depois do
					// commit no SQLite. Não há evidência suficiente para cancelar
					// a intenção.
					return err
				}
				intentStarted = true
			}
			for _, slug := range epochSlugs {
				s.bumpProfileEpochLocked(slug)
			}
			return nil
		},
		func(impact profiles.MutationImpact) error {
			if strings.TrimSpace(impact.DeletedSlug) == "" {
				return nil
			}
			if s.grants == nil {
				return errors.New("store de grants indisponível")
			}
			if coordinatedStore == nil {
				return fmt.Errorf("%w: revogação coordenada de profile indisponível", ErrGrantStoreUnavailable)
			}
			var err error
			notify, err = coordinatedStore.RevokeProfileGlobalDeferred(context.WithoutCancel(ctx), strings.TrimSpace(impact.DeletedSlug), "profile excluído")
			return err
		},
	)
	if err == nil {
		return result, notify, nil
	}

	// CommitCoordinated só autoriza a limpeza da intenção quando confirma que
	// o journal foi revertido. Falha de rollback, journal ou callback mantém a
	// intenção para o reconciliador e deve permanecer fail-closed.
	if intentStarted && errors.Is(err, profiles.ErrCommandMutationRolledBack) {
		cancelErr := s.grants.CancelProfileRevocation(context.WithoutCancel(ctx), intentSlug)
		if cancelErr != nil {
			return "", nil, errors.Join(err, cancelErr, profiles.ErrCommandMutationOutcomeUnknown)
		}
		return "", nil, err
	}
	return "", nil, err
}

func (s *Service) bumpProfileEpochLocked(slug string) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return
	}
	if s.profileEpoch == nil {
		s.profileEpoch = make(map[string]uint64)
	}
	s.profileEpoch[slug]++
}

func (s *Service) profileEpochTargetsLocked(impact profiles.MutationImpact) ([]string, error) {
	targets := make([]string, 0, len(impact.AffectedSlugs)+1)
	seen := make(map[string]struct{}, len(impact.AffectedSlugs)+1)
	appendTarget := func(slug string) {
		slug = strings.TrimSpace(slug)
		if slug == "" {
			return
		}
		if _, ok := seen[slug]; ok {
			return
		}
		seen[slug] = struct{}{}
		targets = append(targets, slug)
	}
	for _, slug := range impact.AffectedSlugs {
		appendTarget(slug)
	}
	appendTarget(impact.DeletedSlug)
	for _, slug := range targets {
		if s.profileEpoch[slug] == ^uint64(0) {
			return nil, fmt.Errorf("epoch do profile esgotado: %s", slug)
		}
	}
	return targets, nil
}

func (s *Service) RevokeJobTarget(ctx context.Context, jobID, targetSlug string) error {
	if s == nil || s.grants == nil {
		return errors.New("store de grants indisponível")
	}
	return s.grants.Revoke(ctx, jobID, targetSlug, "revogação no desktop")
}

func jobAuthorizationPayload(jobName, targetName string) questionnaire.RequestPayload {
	params := map[string]any{"jobName": jobName, "targetProfile": targetName}
	return questionnaire.RequestPayload{
		Kind:  questionnaire.KindDecision,
		Title: questionnaire.Keyed("app.questionnaire.jobProfileGrant.title", "Autorizar profile para este job?"),
		Description: questionnaire.KeyedWith(
			"app.questionnaire.jobProfileGrant.description",
			params,
			fmt.Sprintf("O job %s poderá executar sozinho usando somente o profile %s enquanto essa configuração não mudar.", jobName, targetName),
		),
		Actions: []questionnaire.DecisionAction{
			{
				ID: ActionAllow, Label: questionnaire.KeyedWith("app.questionnaire.jobProfileGrant.allow", params, "Autorizar "+targetName),
				Variant: "primary", Primary: true, Polarity: questionnaire.DecisionPolarityAffirmative, Scope: questionnaire.DecisionScopePersistent,
			},
			{
				ID: ActionDeny, Label: questionnaire.Keyed("app.questionnaire.jobProfileGrant.deny", "Não autorizar"),
				Variant: "secondary", Polarity: questionnaire.DecisionPolarityNegative, Scope: questionnaire.DecisionScopePersistent,
			},
		},
		AllowCancel: true,
	}
}

func profileIdentity(profile *profiles.Profile) string {
	if profile == nil {
		return ""
	}
	data, err := json.Marshal(profile)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func authorizationPayload(req AuthorizationRequest, currentName, targetName string) questionnaire.RequestPayload {
	params := map[string]any{
		"currentProfile": currentName,
		"targetProfile":  targetName,
	}
	if req.PersistentSwitch {
		return questionnaire.RequestPayload{
			Kind: questionnaire.KindDecision,
			Title: questionnaire.Keyed(
				"app.questionnaire.profileSwitch.title",
				"Trocar o profile desta conversa?",
			),
			Description: questionnaire.KeyedWith(
				"app.questionnaire.profileSwitch.description",
				params,
				fmt.Sprintf("O profile mudará de %s para %s a partir do próximo turno.", currentName, targetName),
			),
			Body: strings.TrimSpace(req.TaskTitle),
			BodyLabel: questionnaire.Keyed(
				"app.questionnaire.profileSwitch.bodyLabel",
				"Tarefa solicitada",
			),
			Actions: []questionnaire.DecisionAction{
				{
					ID:       ActionAllow,
					Label:    questionnaire.KeyedWith("app.questionnaire.profileSwitch.allow", params, "Trocar para "+targetName),
					Variant:  "primary",
					Primary:  true,
					Polarity: questionnaire.DecisionPolarityAffirmative,
					Scope:    questionnaire.DecisionScopeConversation,
				},
				{
					ID:       ActionDeny,
					Label:    questionnaire.KeyedWith("app.questionnaire.profileSwitch.deny", params, "Manter "+currentName),
					Variant:  "secondary",
					Polarity: questionnaire.DecisionPolarityNegative,
					Scope:    questionnaire.DecisionScopeConversation,
				},
			},
			AllowCancel: true,
		}
	}

	descriptionKey := "app.questionnaire.subagentProfile.descriptionInline"
	descriptionFallback := fmt.Sprintf(
		"O subagente usará %s em vez de %s somente nesta execução, e o turno aguardará o resultado.",
		targetName,
		currentName,
	)
	if req.Background {
		descriptionKey = "app.questionnaire.subagentProfile.descriptionBackground"
		descriptionFallback = fmt.Sprintf(
			"O subagente usará %s em vez de %s somente nesta execução em segundo plano; o resultado chegará depois nesta conversa.",
			targetName,
			currentName,
		)
	}
	return questionnaire.RequestPayload{
		Kind: questionnaire.KindDecision,
		Title: questionnaire.Keyed(
			"app.questionnaire.subagentProfile.title",
			"Executar a tarefa com outro profile?",
		),
		Description: questionnaire.KeyedWith(
			descriptionKey,
			params,
			descriptionFallback,
		),
		Body: strings.TrimSpace(req.TaskTitle),
		BodyLabel: questionnaire.Keyed(
			"app.questionnaire.subagentProfile.bodyLabel",
			"Tarefa solicitada",
		),
		Actions: []questionnaire.DecisionAction{
			{
				ID:       ActionAllow,
				Label:    questionnaire.KeyedWith("app.questionnaire.subagentProfile.allow", params, "Executar com "+targetName),
				Variant:  "primary",
				Primary:  true,
				Polarity: questionnaire.DecisionPolarityAffirmative,
				Scope:    questionnaire.DecisionScopeCurrent,
			},
			{
				ID:       ActionDeny,
				Label:    questionnaire.Keyed("app.questionnaire.subagentProfile.deny", "Não executar"),
				Variant:  "secondary",
				Polarity: questionnaire.DecisionPolarityNegative,
				Scope:    questionnaire.DecisionScopeCurrent,
			},
		},
		AllowCancel: true,
	}
}
