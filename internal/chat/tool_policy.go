package chat

import (
	"sort"
	"strings"

	"assistente/internal/profiles"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
)

type ToolPolicyState string

const (
	ToolPolicyDisabled  ToolPolicyState = "disabled"
	ToolPolicyOnDemand  ToolPolicyState = "on_demand"
	ToolPolicyPreloaded ToolPolicyState = "preloaded"
)

type ToolSelectionStatus string

const (
	ToolSelectionReady               ToolSelectionStatus = "ready"
	ToolSelectionDisabled            ToolSelectionStatus = "disabled"
	ToolSelectionExplicitEmpty       ToolSelectionStatus = "explicit_empty"
	ToolSelectionCatalogUnavailable  ToolSelectionStatus = "catalog_unavailable"
	ToolSelectionRegistryUnavailable ToolSelectionStatus = "registry_unavailable"
)

type EffectiveToolPolicy struct {
	delegatedTools invocationctx.DelegatedTools
	targets        map[string]ToolPolicyTarget
	states         map[string]ToolPolicyState
	registry       *tools.Registry
	matcher        ToolPolicyMatcher

	structured  bool
	status      ToolSelectionStatus
	disabled    bool
	unavailable bool
}

// ResolveEffectiveToolPolicy resolve a política efetiva de tools do perfil e, por
// cima dela, aplica o escopo do skill invocado no turno (allowlist/denylist), que é
// a mesma fonte de verdade do gate do executor. Assim, tools bloqueadas pelo skill
// não são anunciadas ao modelo em NENHUM dos pontos que consultam esta política
// (defs iniciais, expansão dinâmica, catálogo e control-plane).
func (p *ToolSelectionPolicy) ResolveEffectiveToolPolicy(cfg ProfileToolConfig) EffectiveToolPolicy {
	policy := p.resolveProfileToolPolicy(cfg)
	policy.applySkillScope(cfg.SkillAllowedTools, cfg.SkillDeniedTools)
	if cfg.DelegatedTools.Restricted() && !cfg.DelegatedTools.Allows(tools.ToolCatalogName) {
		// Without the catalog, expose permitted on-demand tools directly.
		for name := range policy.states {
			if cfg.DelegatedTools.Allows(name) && policy.AllowsRuntimeLoad(name) {
				policy.states[name] = ToolPolicyPreloaded
			}
		}
	}
	policy.delegatedTools = cfg.DelegatedTools
	return policy
}

func (p *ToolSelectionPolicy) resolveProfileToolPolicy(cfg ProfileToolConfig) EffectiveToolPolicy {
	policy := EffectiveToolPolicy{
		states:   map[string]ToolPolicyState{},
		registry: p.registry,
		status:   ToolSelectionReady,
		disabled: cfg.DisableTools,
	}
	if p.registry == nil {
		policy.unavailable = true
		policy.status = ToolSelectionRegistryUnavailable
		return policy
	}
	if cfg.DisableTools {
		policy.status = ToolSelectionDisabled
		return policy
	}

	names := p.registry.Names()
	policy.targets = make(map[string]ToolPolicyTarget, len(names)+len(cfg.CatalogTools))
	for _, name := range names {
		policy.targets[name] = p.toolPolicyTarget(name)
	}
	for _, entry := range cfg.CatalogTools {
		if _, exists := policy.targets[entry.Name]; exists {
			continue
		}
		policy.targets[entry.Name] = ToolPolicyTarget{Name: entry.Name, MCPServerSlug: strings.TrimPrefix(entry.Package, "mcp:")}
		names = append(names, entry.Name)
	}
	// Uma chave com espaços é aceita ao aplicar o mapa, mas some em qualquer
	// consulta direta. Normalizar antes de decidir mantém uma negação explícita
	// valendo em toda a resolução.
	configured := normalizeToolPolicyMap(cfg.ToolPolicy)
	if len(configured) > 0 || strings.TrimSpace(cfg.ToolPolicyDefault) != "" {
		// Sozinho, o default não vale para perfil que ainda descreve as tools
		// pela allowlist legada: ele diria "on_demand" para nomes que a
		// allowlist bloqueia, abrindo capability que ninguém escolheu. Enquanto
		// a allowlist não virar tool_policy explícita, ela continua soberana.
		if len(configured) == 0 && cfg.EnabledTools != nil {
			p.applyLegacyAllowlist(&policy, names, cfg)
			return policy
		}
		policy.structured = true
		policy.matcher = NewToolPolicyMatcher(configured, cfg.ToolPolicyDefault)
		for _, name := range names {
			policy.states[name] = policy.matcher.Resolve(policy.target(name)).State
		}
		policy.ensureCatalogForOnDemandTools(configured)
		policy.applyRuntimeTools(cfg.RuntimeTools, p.registry.Has(tools.ToolCatalogName))
		policy.markCatalogUnavailable(configured)
		return policy
	}

	if cfg.EnabledTools == nil {
		if !p.registry.Has(tools.ToolCatalogName) {
			for _, name := range names {
				policy.states[name] = ToolPolicyDisabled
			}
			policy.status = ToolSelectionCatalogUnavailable
			return policy
		}
		for _, name := range names {
			if p.registry.IsOptIn(name) {
				policy.states[name] = ToolPolicyDisabled
				continue
			}
			policy.states[name] = ToolPolicyOnDemand
		}
		policy.states[tools.ToolCatalogName] = ToolPolicyPreloaded
		policy.applyRuntimeTools(cfg.RuntimeTools, true)
		return policy
	}

	if len(cfg.EnabledTools) == 0 {
		policy.status = ToolSelectionExplicitEmpty
	}
	p.applyLegacyAllowlist(&policy, names, cfg)
	return policy
}

func (p *ToolSelectionPolicy) applyLegacyAllowlist(policy *EffectiveToolPolicy, names []string, cfg ProfileToolConfig) {
	for _, name := range names {
		policy.states[name] = ToolPolicyDisabled
	}
	hasExplicitAuthorization := false
	for _, name := range cfg.EnabledTools {
		name = strings.TrimSpace(name)
		if _, exists := policy.targets[name]; name == "" || !exists {
			continue
		}
		policy.states[name] = ToolPolicyPreloaded
		hasExplicitAuthorization = true
	}
	allowRuntime := hasExplicitAuthorization && p.registry.Has(tools.ToolCatalogName)
	policy.applyRuntimeTools(cfg.RuntimeTools, allowRuntime)
}

// applySkillScope rebaixa para disabled toda tool que o skill invocado bloqueia:
// presente na denylist, ou — quando a allowlist é não-vazia — ausente dela. É a
// contraparte, na seleção de tools anunciadas, do gate de execução
// (tools.validateExecutionContextToolAccess), usando exatamente as mesmas listas.
// Sem allowlist nem denylist o método é no-op, preservando o comportamento legado.
func (p *EffectiveToolPolicy) applySkillScope(allowed, denied []string) {
	if len(allowed) == 0 && len(denied) == 0 {
		return
	}
	if p.disabled || p.unavailable {
		return
	}
	var allowSet map[string]struct{}
	if len(allowed) > 0 {
		allowSet = make(map[string]struct{}, len(allowed))
		for _, name := range allowed {
			if name = strings.TrimSpace(name); name != "" {
				allowSet[name] = struct{}{}
			}
		}
	}
	deniedSet := make(map[string]struct{}, len(denied))
	for _, name := range denied {
		if name = strings.TrimSpace(name); name != "" {
			deniedSet[name] = struct{}{}
		}
	}
	for name := range p.states {
		// Deny explícito da skill vence tudo, inclusive o conjunto base
		// protegido: se o dono da skill negou a tool por nome, ela sai.
		if _, isDenied := deniedSet[name]; isDenied {
			p.states[name] = ToolPolicyDisabled
			continue
		}
		// O conjunto base protegido (mesma fonte de verdade do gate de execução,
		// tools.IsProtectedBaseTool) é isento do narrowing IMPLÍCITO da
		// allowlist da skill. Assim, control-plane (tool_catalog, load_skill) e
		// base de runtime seguem anunciados/carregáveis mesmo quando a skill
		// declara uma allowlist focada no seu domínio, mantendo prompt↔defs
		// coerentes (inclusive no caminho catalog-first). Só não elevamos nada:
		// o estado disabled do perfil (AEP-0081 D2) permanece intocado.
		if tools.IsProtectedBaseTool(name) {
			continue
		}
		if allowSet != nil {
			if _, ok := allowSet[name]; !ok {
				p.states[name] = ToolPolicyDisabled
			}
		}
	}
}

func (p EffectiveToolPolicy) State(name string) ToolPolicyState {
	if !p.delegatedTools.Allows(name) {
		return ToolPolicyDisabled
	}
	if p.disabled {
		return ToolPolicyDisabled
	}
	if state, ok := p.states[name]; ok {
		return state
	}
	if p.structured {
		return p.matcher.Resolve(p.target(name)).State
	}
	return ToolPolicyDisabled
}

func (p EffectiveToolPolicy) SelectionStatus() ToolSelectionStatus {
	return p.status
}

func (p EffectiveToolPolicy) AllowsRuntimeLoad(name string) bool {
	state := p.State(name)
	if state == ToolPolicyPreloaded {
		return true
	}
	return state == ToolPolicyOnDemand && p.State(tools.ToolCatalogName) == ToolPolicyPreloaded
}

func (p EffectiveToolPolicy) IsVisibleInCatalog(name string) bool {
	return p.State(tools.ToolCatalogName) == ToolPolicyPreloaded && p.AllowsRuntimeLoad(name)
}

func (p EffectiveToolPolicy) PreloadedNames() []string {
	if p.unavailable {
		return nil
	}
	if p.disabled {
		return []string{}
	}
	names := make([]string, 0, len(p.states))
	for _, name := range p.knownNames() {
		if p.State(name) == ToolPolicyPreloaded {
			names = append(names, name)
		}
	}
	sortToolPolicyNames(names)
	return names
}

func (p EffectiveToolPolicy) CatalogVisibleNames() []string {
	if p.unavailable {
		return nil
	}
	if p.disabled {
		return []string{}
	}
	if p.State(tools.ToolCatalogName) != ToolPolicyPreloaded {
		return []string{}
	}
	names := make([]string, 0, len(p.states))
	for _, name := range p.knownNames() {
		state := p.State(name)
		if state == ToolPolicyOnDemand || state == ToolPolicyPreloaded {
			names = append(names, name)
		}
	}
	sortToolPolicyNames(names)
	return names
}

func (p EffectiveToolPolicy) knownNames() []string {
	names := p.registry.Names()
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		seen[name] = true
	}
	for name := range p.targets {
		if !seen[name] {
			names = append(names, name)
		}
	}
	return names
}

func (p *EffectiveToolPolicy) applyRuntimeTools(runtimeTools []string, allow bool) {
	if !allow {
		return
	}
	for _, name := range runtimeTools {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if p.structured {
			match := p.matcher.Resolve(p.target(name))
			// RuntimeTools é uma autorização explícita do control-plane (D8 da
			// AEP-0081), não uma elevação causada pelo default/wildcard do
			// perfil. Bloqueios configurados continuam soberanos; DeniedOptIn
			// apenas registra que o matcher, isoladamente, não autorizou a tool.
			if match.Explicit && match.State == ToolPolicyDisabled && !match.DeniedOptIn {
				continue
			}
		}
		if _, ok := p.states[name]; ok {
			p.states[name] = ToolPolicyPreloaded
		}
	}
}

func (p *ToolSelectionPolicy) toolPolicyTarget(name string) ToolPolicyTarget {
	return toolPolicyTargetFromRegistry(p.registry, name)
}

func (p EffectiveToolPolicy) target(name string) ToolPolicyTarget {
	if p.registry != nil && p.registry.Has(name) {
		return toolPolicyTargetFromRegistry(p.registry, name)
	}
	if target, ok := p.targets[name]; ok {
		return target
	}
	return toolPolicyTargetFromRegistry(p.registry, name)
}

func toolPolicyTargetFromRegistry(registry *tools.Registry, name string) ToolPolicyTarget {
	if registry == nil {
		return ToolPolicyTarget{Name: name}
	}
	target := ToolPolicyTarget{Name: name, OptIn: registry.IsOptIn(name)}
	tool, ok := registry.Get(name)
	if !ok {
		return target
	}
	if identity, ok := tools.MCPIdentityOf(tool); ok {
		target.MCPServerSlug = identity.ServerSlug
	} else {
		target.Package = tools.CatalogMetadataForTool(tool).Package
	}
	return target
}

// normalizeToolPolicyMap apara os nomes e descarta os vazios, para que o mapa
// consultado durante a resolução tenha as mesmas chaves que a aplicação usa.
func normalizeToolPolicyMap(configured map[string]string) map[string]string {
	if len(configured) == 0 {
		return nil
	}
	normalized := make(map[string]string, len(configured))
	for name, state := range configured {
		selector, ok := ParseToolPolicySelector(name)
		if !ok {
			continue
		}
		// Duas chaves cruas podem virar o mesmo nome ("read_file" e
		// " read_file "). A ordem de iteração do map em Go não é estável, então
		// sem desempate o estado aplicado sairia no sorteio. Vence o mais
		// restritivo, que é a escolha segura e reproduzível.
		name = selector.Canonical
		if existing, ok := normalized[name]; ok {
			if toolPolicyStateRank(normalizeToolPolicyState(state)) >= toolPolicyStateRank(normalizeToolPolicyState(existing)) {
				continue
			}
		}
		normalized[name] = state
	}
	if len(normalized) == 0 {
		return nil
	}
	return normalized
}

func (p *EffectiveToolPolicy) ensureCatalogForOnDemandTools(configured map[string]string) {
	if p.State(tools.ToolCatalogName) == ToolPolicyPreloaded {
		return
	}
	if normalizeToolPolicyState(configured[tools.ToolCatalogName]) == ToolPolicyDisabled {
		if _, ok := configured[tools.ToolCatalogName]; ok {
			return
		}
	}
	if p.State(tools.ToolCatalogName) == ToolPolicyOnDemand {
		p.states[tools.ToolCatalogName] = ToolPolicyPreloaded
		return
	}
	// Uma entrada configurada pode estar temporariamente fora do registry (por
	// exemplo, uma tool MCP indisponível). Manter o catálogo carregado não
	// concede essa capability ausente e permite que ela volte a ser descoberta
	// quando reaparecer. Também mantém a resolução alinhada com o editor, que
	// preserva políticas de tools fora do grid.
	for name, state := range configured {
		if name != tools.ToolCatalogName && normalizeToolPolicyState(state) == ToolPolicyOnDemand {
			if _, ok := p.states[tools.ToolCatalogName]; ok {
				p.states[tools.ToolCatalogName] = ToolPolicyPreloaded
				return
			}
		}
	}
	if _, ok := p.states[tools.ToolCatalogName]; !ok {
		return
	}
	for name, state := range p.states {
		if name == tools.ToolCatalogName {
			continue
		}
		if state == ToolPolicyOnDemand {
			p.states[tools.ToolCatalogName] = ToolPolicyPreloaded
			return
		}
	}
}

func (p *EffectiveToolPolicy) markCatalogUnavailable(configured map[string]string) {
	if p.registry.Has(tools.ToolCatalogName) {
		return
	}
	if state, explicitlyConfigured := configured[tools.ToolCatalogName]; explicitlyConfigured &&
		normalizeToolPolicyState(state) == ToolPolicyDisabled {
		return
	}
	for _, state := range p.states {
		if state == ToolPolicyOnDemand {
			p.status = ToolSelectionCatalogUnavailable
			return
		}
	}
}

func normalizeToolPolicyState(state string) ToolPolicyState {
	switch ToolPolicyState(strings.TrimSpace(state)) {
	case ToolPolicyOnDemand:
		return ToolPolicyOnDemand
	case ToolPolicyPreloaded:
		return ToolPolicyPreloaded
	default:
		return ToolPolicyDisabled
	}
}

// toolPolicyStateRank ordena do mais restritivo ao mais permissivo.
func toolPolicyStateRank(state ToolPolicyState) int {
	switch state {
	case ToolPolicyDisabled:
		return 0
	case ToolPolicyOnDemand:
		return 1
	default:
		return 2
	}
}

func normalizeToolPolicyDefault(state string) ToolPolicyState {
	if ToolPolicyState(strings.TrimSpace(state)) == ToolPolicyOnDemand {
		return ToolPolicyOnDemand
	}
	return ToolPolicyDisabled
}

func sortToolPolicyNames(names []string) {
	sort.SliceStable(names, func(i, j int) bool {
		left, right := names[i], names[j]
		if toolPolicyNameRank(left) != toolPolicyNameRank(right) {
			return toolPolicyNameRank(left) < toolPolicyNameRank(right)
		}
		return left < right
	})
}

func toolPolicyNameRank(name string) int {
	switch name {
	case tools.ToolCatalogName:
		return 0
	case tools.LoadSkillName:
		return 1
	default:
		return 10
	}
}

// IndexProfileToolConsumers records explicit selections using the same normalized
// rules and legacy allowlist precedence as the turn's effective policy.
func IndexProfileToolConsumers(p profiles.Profile, refs map[string][]string, name string) {
	if p.Chat.DisableTools {
		return
	}
	configured := normalizeToolPolicyMap(p.Chat.ToolPolicy)
	if len(configured) > 0 {
		for key, state := range configured {
			if normalizeToolPolicyState(state) == ToolPolicyDisabled {
				continue
			}
			s, _ := ParseToolPolicySelector(key)
			if s.Kind == ToolPolicySelectorLiteral || s.Kind == ToolPolicySelectorMCPServer {
				refs[key] = append(refs[key], name)
			}
		}
		return
	}
	seen := map[string]bool{}
	for _, raw := range p.Chat.EnabledTools {
		key := strings.TrimSpace(raw)
		if !strings.Contains(key, "/") && key != "" && !seen[key] {
			refs[key] = append(refs[key], name)
			seen[key] = true
		}
	}
}
