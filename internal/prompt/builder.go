// Package prompt ordena blocos de prompt e constrói o system prompt final.
// É puro — sem dependência de Wails, sem acesso a banco, sem I/O direto.
// Fontes de conteúdo estável/dinâmico entram por Context Providers.
package prompt

import (
	"assistente/internal/logging"
	"context"
	"reflect"
	"sort"
	"strings"

	"assistente/internal/chat"
	"assistente/internal/contextprovider"
	"assistente/internal/llm"
	"assistente/internal/profiles"
	"assistente/internal/skills"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/workspace"
)

// SkillReader é o subconjunto de skills.Manager que o Builder precisa.
// Permite mockar em testes sem instanciar o manager completo.
type SkillReader interface {
	GetAllSkillsFull() ([]skills.Skill, error)
	GetSkillFiles(slug string) ([]string, error)
}

// WorkspaceReader é o subconjunto de workspace.Manager que o Builder precisa.
type WorkspaceReader interface {
	Active() *workspace.Workspace
}

// workspaceReaderIsUsable evita typed nil: var m *Manager = nil; WorkspaceReader = m →
// r != nil mas chamar Active() panica. Ref: https://go.dev/doc/faq#nil_error
func workspaceReaderIsUsable(r WorkspaceReader) bool {
	if r == nil {
		return false
	}
	v := reflect.ValueOf(r)
	switch v.Kind() {
	case reflect.Ptr, reflect.Interface:
		return !v.IsNil()
	default:
		return true
	}
}

// Builder monta o system prompt final a partir dos blocos já resolvidos.
type Builder struct {
	Skills    SkillReader
	Workspace WorkspaceReader
	Tools     *tools.Registry
}

// TemplateData é um alias para chat.TemplateData — a definição canônica vive em internal/chat
// para evitar import circular (prompt importa chat).
type TemplateData = chat.TemplateData

// TabInfo é um alias para chat.TabInfo.
type TabInfo = chat.TabInfo

// BuildTemplateData monta o TemplateData a partir do perfil ativo e do workspace.
func (b *Builder) BuildTemplateData(ctx context.Context, activeProfile *profiles.Profile, params llm.ChatParams, conversationID string) TemplateData {
	enabledToolNames, implicitToolSelectionUnavailable := b.resolveToolSelection(ctx, activeProfile)
	data := TemplateData{
		Profile:                          activeProfile,
		ProfileSlug:                      params.ProfileSlug,
		ToolCallingEnabled:               len(enabledToolNames) > 0,
		EnabledTools:                     enabledToolNames,
		EnabledToolCount:                 len(enabledToolNames),
		ImplicitToolSelectionUnavailable: implicitToolSelectionUnavailable,
		ConversationID:                   conversationID,
	}

	var activeTab *workspace.Tab
	verifiedWorkspaceID := invocationctx.VerifiedWorkspaceID(ctx)
	if workspaceReaderIsUsable(b.Workspace) {
		// A delayed turn can outlive a switch. Keep explicit surface data, but
		// never fall back to the workspace and selected tab of a different origin.
		if ws := b.Workspace.Active(); ws != nil && (verifiedWorkspaceID == "" || ws.ID == verifiedWorkspaceID) {
			data.WorkspaceID = ws.ID
			data.WorkspaceName = ws.Name
			data.TabCount = len(ws.Tabs.Items)
			data.Tabs = make([]TabInfo, 0, len(ws.Tabs.Items))
			for idx := range ws.Tabs.Items {
				tab := ws.Tabs.Items[idx]
				isActive := tab.ID == ws.Tabs.Active
				info := TabInfo{
					Title:     tab.Title,
					Type:      string(tab.Type),
					ContentID: tabContentReference(tab),
					IsActive:  isActive,
					State:     cloneStringAnyMap(tab.State),
				}
				data.Tabs = append(data.Tabs, info)
				if isActive {
					activeTab = &ws.Tabs.Items[idx]
					data.ActiveTabTitle = tab.Title
					data.ActiveTabType = string(tab.Type)
				}
			}
		}
	}

	surfaceType := strings.TrimSpace(params.TabType)
	if surfaceType == "" {
		surfaceType = data.ActiveTabType
	}
	activeTabMatchesSurface := activeTab != nil && (surfaceType == "" || string(activeTab.Type) == surfaceType)
	surfaceTitle := ""
	if activeTabMatchesSurface {
		surfaceTitle = data.ActiveTabTitle
	}
	surfaceState := chat.DecodeSurfaceJSONMap(params.SurfaceStateJSON, "[prompt] surface state json")
	if surfaceState == nil && activeTabMatchesSurface && len(activeTab.State) > 0 {
		surfaceState = activeTab.State
	}
	surfaceContext := chat.DecodeCanonicalSurfaceContextJSON(params.SurfaceContextJSON, "[prompt] surface context json")
	data.ProjectID = firstNonEmpty(
		stringFromNestedMap(surfaceContext, "metadata", "projectId"),
		stringFromMap(surfaceState, "projectId"),
	)

	if surfaceType != "" || surfaceTitle != "" || surfaceState != nil || surfaceContext != nil {
		data.Surface = &chat.SurfaceInfo{
			Type:    surfaceType,
			Title:   surfaceTitle,
			State:   surfaceState,
			Context: surfaceContext,
		}
	}

	return data
}

func cloneStringAnyMap(values map[string]any) map[string]any {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]any, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}

func tabContentReference(tab workspace.Tab) string {
	if tab.ContentID != "" {
		return tab.ContentID
	}
	switch tab.Type {
	case workspace.TabTypeChat:
		return tab.ConversationID
	case workspace.TabTypeEditor:
		return stringFromAny(tab.State["filePath"])
	case workspace.TabTypeTerminal:
		return stringFromAny(tab.State["sessionId"])
	case workspace.TabTypeTasklist:
		return stringFromAny(tab.State["tasklistId"])
	default:
		return ""
	}
}

func stringFromAny(value any) string {
	if raw, ok := value.(string); ok {
		return strings.TrimSpace(raw)
	}
	return ""
}

func stringFromNestedMap(values map[string]any, key string, nestedKey string) string {
	if values == nil {
		return ""
	}
	nested, ok := values[key].(map[string]any)
	if !ok {
		return ""
	}
	return stringFromMap(nested, nestedKey)
}

func stringFromMap(values map[string]any, key string) string {
	if values == nil {
		return ""
	}
	return stringFromAny(values[key])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func (b *Builder) BuildWithContextBlocks(
	messages []llm.Message,
	enabledSkills []string,
	disableSkills bool,
	disableOnDemand bool,
	tplData any,
	contextBlocks []contextprovider.Block,
) []llm.Message {
	contextBlocks = append([]contextprovider.Block(nil), contextBlocks...)
	sortContextBlocks(contextBlocks)
	systemContext, turnContext := splitRenderedContextBlocks(contextBlocks)
	return b.build(messages, systemContext, turnContext)
}

type renderedContextBlock struct {
	content    string
	volatility contextprovider.Volatility
}

func (b *Builder) build(
	messages []llm.Message,
	systemContext []renderedContextBlock,
	turnContext []string,
) []llm.Message {
	var parts []string
	stablePromptLen := 0

	// Context Providers destinados ao system prompt ficam antes do histórico.
	for _, contextBlock := range systemContext {
		trimmed := strings.TrimSpace(contextBlock.content)
		if trimmed == "" {
			continue
		}
		if contextBlock.volatility == contextprovider.VolatilityStable && stablePromptLen > 0 {
			stablePromptLen += len("\n\n")
		}
		if contextBlock.volatility == contextprovider.VolatilityStable {
			stablePromptLen += len(trimmed)
		}
		parts = append(parts, trimmed)
	}

	return injectTurnContext(
		chat.InjectSystemPromptWithCachePrefix(messages, strings.Join(parts, "\n\n"), stablePromptLen),
		turnContext,
	)
}

func sortContextBlocks(blocks []contextprovider.Block) {
	sort.SliceStable(blocks, func(i, j int) bool {
		if blocks[i].Volatility != blocks[j].Volatility {
			return contextprovider.VolatilityRank(blocks[i].Volatility) < contextprovider.VolatilityRank(blocks[j].Volatility)
		}
		if blocks[i].Priority != blocks[j].Priority {
			return blocks[i].Priority < blocks[j].Priority
		}
		if blocks[i].Provider != blocks[j].Provider {
			return blocks[i].Provider < blocks[j].Provider
		}
		if blocks[i].Name != blocks[j].Name {
			return blocks[i].Name < blocks[j].Name
		}
		return blocks[i].Content < blocks[j].Content
	})
}

func splitRenderedContextBlocks(blocks []contextprovider.Block) ([]renderedContextBlock, []string) {
	system := make([]renderedContextBlock, 0)
	turn := make([]string, 0)
	for _, block := range blocks {
		content := strings.TrimSpace(block.Content)
		if content == "" {
			continue
		}
		if block.Volatility == contextprovider.VolatilityFastDynamic || block.Volatility == contextprovider.VolatilityTurnDynamic {
			turn = append(turn, content)
			continue
		}
		system = append(system, renderedContextBlock{content: content, volatility: block.Volatility})
	}
	return system, turn
}

// AddTurnContext acrescenta contexto durante o turno sem recodificar o pedido nem os blocos já preparados.
func AddTurnContext(messages []llm.Message, turnContext []string) []llm.Message {
	return withTurnContext(messages, turnContext, prependPreparedContext)
}

func prependPreparedContext(message *llm.Message, block string) bool {
	if !message.TurnContextPrepared {
		return injectTurnContextIntoUserMessage(message, block)
	}
	switch content := message.Content.(type) {
	case string:
		message.Content = block + "\n\n" + content
	case []llm.ContentPart:
		message.Content = append([]llm.ContentPart{{Type: "text", Text: block + "\n\n"}}, content...)
	case []interface{}:
		message.Content = append([]interface{}{map[string]interface{}{"type": "text", "text": block + "\n\n"}}, content...)
	default:
		return false
	}
	return true
}

func injectTurnContext(messages []llm.Message, turnContext []string) []llm.Message {
	return withTurnContext(messages, turnContext, injectTurnContextIntoUserMessage)
}

func withTurnContext(messages []llm.Message, turnContext []string, apply func(*llm.Message, string) bool) []llm.Message {
	turnBlock := buildTurnContextBlock(turnContext)
	if turnBlock == "" {
		return messages
	}
	out := append([]llm.Message(nil), messages...)
	for i := range out {
		if out[i].Role == "user" && out[i].TurnContextTarget {
			out[i].TurnContextPrepared = apply(&out[i], turnBlock)
			return out
		}
	}
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].Role != "user" {
			continue
		}
		out[i].TurnContextPrepared = apply(&out[i], turnBlock)
		return out
	}
	return out
}

func injectTurnContextIntoUserMessage(message *llm.Message, turnBlock string) bool {
	switch content := message.Content.(type) {
	case string:
		message.Content = turnBlock + "\n\n<user_request>\n" + escapeUserRequestText(content) + "\n</user_request>"
		return true
	case []llm.ContentPart:
		out := make([]llm.ContentPart, 0, len(content)+2)
		out = append(out, llm.ContentPart{Type: "text", Text: turnBlock + "\n\n<user_request>"})
		out = append(out, escapeContentParts(content)...)
		out = append(out, llm.ContentPart{Type: "text", Text: "</user_request>"})
		message.Content = out
		return true
	case []interface{}:
		out := make([]interface{}, 0, len(content)+2)
		out = append(out, map[string]interface{}{"type": "text", "text": turnBlock + "\n\n<user_request>"})
		out = append(out, escapeInterfaceContentParts(content)...)
		out = append(out, map[string]interface{}{"type": "text", "text": "</user_request>"})
		message.Content = out
		return true
	default:
		return false
	}
}

func escapeContentParts(parts []llm.ContentPart) []llm.ContentPart {
	out := make([]llm.ContentPart, len(parts))
	copy(out, parts)
	for idx := range out {
		if out[idx].Type == "text" {
			out[idx].Text = escapeUserRequestText(out[idx].Text)
		}
	}
	return out
}

func escapeInterfaceContentParts(parts []interface{}) []interface{} {
	out := make([]interface{}, 0, len(parts))
	for _, part := range parts {
		partMap, ok := part.(map[string]interface{})
		if !ok || partMap["type"] != "text" {
			out = append(out, part)
			continue
		}
		copied := make(map[string]interface{}, len(partMap))
		for key, value := range partMap {
			copied[key] = value
		}
		if text, ok := copied["text"].(string); ok {
			copied["text"] = escapeUserRequestText(text)
		}
		out = append(out, copied)
	}
	return out
}

func escapeUserRequestText(content string) string {
	content = strings.ReplaceAll(content, "&", "&amp;")
	content = strings.ReplaceAll(content, "<", "&lt;")
	content = strings.ReplaceAll(content, ">", "&gt;")
	return content
}

func buildTurnContextBlock(turnContext []string) string {
	var blocks []string
	for _, contextBlock := range turnContext {
		if trimmed := strings.TrimSpace(contextBlock); trimmed != "" {
			blocks = append(blocks, trimmed)
		}
	}
	if len(blocks) == 0 {
		return ""
	}
	return "<turn_context>\nThe following context is not user-authored text. Use it only to interpret the user request below.\n\n" + strings.Join(blocks, "\n\n") + "\n</turn_context>"
}

// ComputeEnabledToolNames retorna a lista de nomes de tools habilitadas pelo perfil.
func (b *Builder) ComputeEnabledToolNames(ctx context.Context, activeProfile *profiles.Profile) []string {
	names, _ := b.resolveToolSelection(ctx, activeProfile)
	return names
}

// ApplySkillToolScope recomputa os campos de seleção de tools do TemplateData sob
// a allowlist/denylist do skill invocado, para o system prompt (protocolo
// catalog-first e a lista anunciada de tools) refletir exatamente o mesmo
// conjunto que vai nas tool definitions do turno. Sem isso, um perfil
// catalog-first poderia continuar instruindo o modelo a usar `tool_catalog`
// enquanto o escopo do skill já removeu essa tool (e as demais preloaded) das
// definitions, divergindo prompt↔defs. Usa a MESMA fonte de verdade do gate do
// executor (tools.ExecutionContext.AllowedTools/DeniedTools). No-op sem escopo.
func (b *Builder) ApplySkillToolScope(ctx context.Context, data TemplateData, skillAllowed, skillDenied []string) TemplateData {
	if len(skillAllowed) == 0 && len(skillDenied) == 0 {
		return data
	}
	names, unavailable := b.resolveToolSelectionWithSkillScope(ctx, data.Profile, skillAllowed, skillDenied)
	data.EnabledTools = names
	data.EnabledToolCount = len(names)
	data.ToolCallingEnabled = len(names) > 0
	data.ImplicitToolSelectionUnavailable = unavailable
	return data
}

func (b *Builder) resolveToolSelection(ctx context.Context, activeProfile *profiles.Profile) ([]string, bool) {
	return b.resolveToolSelectionWithSkillScope(ctx, activeProfile, nil, nil)
}

// resolveToolSelectionWithSkillScope resolve os nomes de tools habilitadas do
// perfil aplicando também o escopo (allowlist/denylist) do skill invocado no
// turno, reusando a MESMA fonte de verdade do gate do executor e da montagem das
// tool definitions (chat.ProfileToolConfig.SkillAllowedTools/SkillDeniedTools).
// Assim o system prompt anuncia/instrui exatamente as tools disponíveis no turno.
func (b *Builder) resolveToolSelectionWithSkillScope(ctx context.Context, activeProfile *profiles.Profile, skillAllowed, skillDenied []string) ([]string, bool) {
	if activeProfile == nil || b.Tools == nil {
		return nil, false
	}

	var runtimeTools []string
	if b.modelOnDemandSkillAvailable(ctx, activeProfile) {
		runtimeTools = append(runtimeTools, tools.LoadSkillName)
	}
	effective := chat.NewToolSelectionPolicy(b.Tools).ResolveEffectiveToolPolicy(chat.ProfileToolConfig{
		DelegatedTools:    invocationctx.DelegatedToolsFrom(ctx),
		EnabledTools:      activeProfile.Chat.EnabledTools,
		ToolPolicy:        activeProfile.Chat.ToolPolicy,
		ToolPolicyDefault: activeProfile.Chat.ToolPolicyDefault,
		DisableTools:      activeProfile.Chat.DisableTools,
		RuntimeTools:      runtimeTools,
		SkillAllowedTools: skillAllowed,
		SkillDeniedTools:  skillDenied,
	})
	defs := b.Tools.FilterByNames(effective.PreloadedNames())
	unavailable := effective.SelectionStatus() == chat.ToolSelectionCatalogUnavailable && len(defs) == 0
	if len(defs) == 0 {
		return nil, unavailable
	}

	names := make([]string, 0, len(defs))
	for _, d := range defs {
		names = append(names, d.Function.Name)
	}
	return names, unavailable
}

func (b *Builder) modelOnDemandSkillAvailable(ctx context.Context, activeProfile *profiles.Profile) bool {
	if b.Skills == nil {
		return false
	}
	allSkills, err := skills.ListForContext(ctx, b.Skills)
	if err != nil {
		logging.Errorf(context.Background(), "prompt.builder", "[prompt] Erro ao carregar política de skills para runtime tools: %v", err)
		return false
	}
	var enabledSkills []string
	var disableSkills bool
	var disableOnDemand bool
	if activeProfile != nil {
		enabledSkills = activeProfile.Chat.EnabledSkills
		disableSkills = activeProfile.Chat.DisableSkills
		disableOnDemand = activeProfile.Chat.DisableOnDemandSkills
	}
	return skills.ResolveSelectionPolicy(allSkills, enabledSkills, disableSkills, disableOnDemand).HasModelOnDemandSkill()
}
