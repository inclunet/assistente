package tools

import (
	"container/list"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"assistente/internal/tools/invocationctx"
	"assistente/internal/userctx"

	"github.com/google/uuid"
)

const (
	largeResultPageBytes  = 50 * 1024
	largeResultStoreBytes = 32 * 1024 * 1024
	largeResultStoreItems = 64
	mcpPreviewPrefix      = "--- INÍCIO DA PRÉVIA MCP; NÃO É O RESULTADO COMPLETO ---\n"
	mcpPreviewSuffix      = "\n--- FIM DA PRÉVIA MCP ---"
	envelopeFitSlackBytes = 16 // absorve mudanças de dígitos nos offsets do JSON
)

type storedLargeResult struct {
	id         string
	content    string
	owner      largeResultOwner
	provenance *ResultAnnotations
	source     *OutputWindowAnnotation
}

type largeResultOwner struct {
	userID         string
	conversationID string
}

type largeResultStore struct {
	mu    sync.Mutex
	items map[string]*list.Element
	order *list.List
	bytes int
}

var modelResultStore = &largeResultStore{
	items: make(map[string]*list.Element),
	order: list.New(),
}

func canReadToolResult(ctx context.Context) bool {
	if ValidateExecutionContextToolAccess(ctx, "read_tool_result") != nil {
		return false
	}
	if rt, ok := ToolCatalogRuntimeFromContext(ctx); ok {
		return containsString(rt.PreloadedNames, "read_tool_result") || containsString(rt.ControlPlane, "read_tool_result") || containsString(rt.VisibleNames, "read_tool_result")
	}
	return true
}

func storeModelResult(ctx context.Context, content string, annotations ...*ResultAnnotations) (string, bool) {
	owner, ok := largeResultOwnerFromContext(ctx)
	if !ok || !canReadToolResult(ctx) || len(content) > largeResultStoreBytes || !utf8.ValidString(content) {
		return "", false
	}
	s := modelResultStore
	s.mu.Lock()
	defer s.mu.Unlock()
	id := "tool-result-" + uuid.NewString()
	var provenance *ResultAnnotations
	var source *OutputWindowAnnotation
	if len(annotations) > 0 {
		provenance = resumableProvenance(annotations[0])
		if annotations[0] != nil {
			source = cloneOutputWindow(annotations[0].OutputWindow)
		}
	}
	elem := s.order.PushFront(storedLargeResult{
		id: id, content: content, owner: owner, provenance: provenance, source: source,
	})
	s.items[id] = elem
	s.bytes += len(content)
	for s.bytes > largeResultStoreBytes || s.order.Len() > largeResultStoreItems {
		last := s.order.Back()
		entry := last.Value.(storedLargeResult)
		delete(s.items, entry.id)
		s.bytes -= len(entry.content)
		s.order.Remove(last)
	}
	return id, true
}

func loadModelResult(ctx context.Context, id string) (string, bool) {
	entry, ok := loadModelResultEntry(ctx, id)
	return entry.content, ok
}

func loadModelResultEntry(ctx context.Context, id string) (storedLargeResult, bool) {
	owner, ownerOK := largeResultOwnerFromContext(ctx)
	if !ownerOK {
		return storedLargeResult{}, false
	}
	s := modelResultStore
	s.mu.Lock()
	defer s.mu.Unlock()
	elem, ok := s.items[id]
	if !ok {
		return storedLargeResult{}, false
	}
	entry := elem.Value.(storedLargeResult)
	if entry.owner != owner {
		return storedLargeResult{}, false
	}
	s.order.MoveToFront(elem)
	return entry, true
}

func largeResultOwnerFromContext(ctx context.Context) (largeResultOwner, bool) {
	userID, ok := userctx.UserIDFromContext(ctx)
	if !ok {
		return largeResultOwner{}, false
	}
	invocation, _ := invocationctx.Get(ctx)
	return largeResultOwner{userID: userID, conversationID: invocation.ConversationID}, true
}

// ProtectModelResult aplica a barreira host-level sem inserir avisos no corpo.
// O conteúdo completo fica em armazenamento limitado e pode ser retomado pela
// tool read_tool_result.
func ProtectModelResult(ctx context.Context, result ToolResult, maxBytes int) (ToolResult, bool) {
	return ProtectModelResultWithRedactor(ctx, result, maxBytes, nil)
}

// ProtectModelResultWithRedactor é equivalente a ProtectModelResult, mas
// aplica redactor somente aos bytes colocados no store retomável.
func ProtectModelResultWithRedactor(ctx context.Context, result ToolResult, maxBytes int, redactor func(ToolResult) ToolResult) (ToolResult, bool) {
	return protectModelResult(ctx, result, maxBytes, true, redactor)
}

// ProtectToolResult aplica um limite próprio da tool ao corpo. O executor ainda
// aplicará depois o limite global à mensagem completa, incluindo o envelope.
func ProtectToolResult(ctx context.Context, result ToolResult, maxContentBytes int) (ToolResult, bool) {
	policy, _ := ctx.Value(storeRedactorKey{}).(*resultStorePolicy)
	protected, ok := protectModelResult(ctx, result, maxContentBytes, false, nil)
	protected.storePolicy = policy
	return protected, ok
}

// ContentForModelWithinLimit recompõe um resultado para um budget de contexto
// menor que o budget do executor. Resultados exatos nunca são cortados; textos
// retomáveis recebem uma nova janela coerente com os bytes realmente enviados.
// A segunda saída identifica a nova janela criada pela redução, quando houver.
func ContentForModelWithinLimit(ctx context.Context, result ToolResult, maxBytes int, mcpBridge bool) (string, *OutputWindowAnnotation) {
	content := ContentForModel(result)
	if len(content) <= maxBytes {
		return content, nil
	}
	if w := outputWindowOf(result); w != nil && w.ReadRedactedFromStart && canReadToolResult(ctx) {
		if entry, ok := loadModelResultEntry(ctx, w.ResultID); ok {
			// A única versão integral disponível é a protegida. Reaplique a quota
			// sobre essa versão, inclusive quando ela já couber inteira.
			annotations := resumableProvenance(entry.provenance)
			if annotations == nil {
				annotations = &ResultAnnotations{}
			}
			annotations.RedactedCopy = true
			result = ToolResult{Content: entry.content, IsError: result.IsError, Annotations: annotations}
			content = ContentForModel(result)
			if len(content) <= maxBytes {
				return content, nil
			}
			hint := fmt.Sprintf("[redacted_copy] Cópia protegida de %d bytes, budget de contexto %d bytes. read_tool_result: result_id=%s, next_offset=0 (use offset=0).", len(content), maxBytes, w.ResultID)
			if len(hint) <= maxBytes {
				return hint, nil
			}
			compact := fmt.Sprintf("read_tool_result: result_id=%s, offset=0", w.ResultID)
			if len(compact) <= maxBytes {
				return compact, nil
			}
			if marker := "[redacted_copy]"; len(marker) <= maxBytes {
				return marker, nil
			}
			return "", nil
		}
	}
	hasWindow := result.Annotations != nil && result.Annotations.OutputWindow != nil
	if !mcpBridge && (result.RawExact || result.Structured || (!hasWindow && IsCanonicalJSON(result.Content))) {
		code := "result_too_large"
		kind := "estruturado"
		if result.RawExact {
			code = "raw_result_too_large"
			kind = "raw"
		}
		failure := fmt.Sprintf("[%s] Resultado %s: %d bytes, budget de contexto %d bytes. Sem retomada deste resultado. %s", code, kind, len(content), maxBytes, result.SizeGuidance)
		if hasWindow && result.RawExact && result.Annotations.OutputWindow.ResultID != "" {
			w := result.Annotations.OutputWindow
			failure = fmt.Sprintf("[%s] Página de %d bytes, budget de contexto %d bytes. read_tool_result: result_id=%s, offset=%d; reduza limit.", code, len(content), maxBytes, w.ResultID, w.Offset)
		}
		if len(failure) <= maxBytes {
			return failure, nil
		}
		if marker := "[" + code + "]"; len(marker) <= maxBytes {
			return marker, nil
		}
		return "", nil
	}
	if maxBytes <= 0 {
		return "", nil
	}

	var (
		protected ToolResult
		ok        bool
	)
	if mcpBridge {
		protected, ok = ProtectExternalModelResult(ctx, result, maxBytes)
	} else {
		protected, ok = ProtectModelResult(ctx, result, maxBytes)
	}
	if ok {
		return ContentForModel(protected), protected.Annotations.OutputWindow
	}
	failure := fmt.Sprintf("[result_storage_limit] Resultado de %d bytes, budget de contexto %d bytes. Sem retomada disponível.", len(content), maxBytes)
	if len(failure) <= maxBytes {
		return failure, nil
	}
	if marker := "[result_storage_limit]"; len(marker) <= maxBytes {
		return marker, nil
	}
	return "", nil
}

type storeRedactorKey struct{}
type resultStorePolicy struct{ redact func(ToolResult) ToolResult }

func resultStoreRedactor(ctx context.Context, result ToolResult) func(ToolResult) ToolResult {
	if policy, _ := ctx.Value(storeRedactorKey{}).(*resultStorePolicy); policy != nil {
		return policy.redact
	}
	if result.storePolicy != nil {
		return result.storePolicy.redact
	}
	return nil
}

func redactedStoreCopy(result ToolResult, original string, redactor func(ToolResult) ToolResult) (string, *ResultAnnotations) {
	result.Content = original
	safe := redactor(result)
	if safe.Content == original {
		return safe.Content, safe.Annotations
	}
	var annotations ResultAnnotations
	if safe.Annotations != nil {
		annotations = *safe.Annotations
	}
	annotations.RedactedCopy = true
	return safe.Content, &annotations
}

func protectModelResult(ctx context.Context, result ToolResult, maxBytes int, includeEnvelope bool, redactor func(ToolResult) ToolResult) (ToolResult, bool) {
	if maxBytes <= 0 {
		return ToolResult{}, false
	}
	currentBytes := len(result.Content)
	if includeEnvelope {
		currentBytes = len(ContentForModel(result))
	}
	if currentBytes <= maxBytes {
		return result, true
	}
	// O produtor desta mesma execução já armazenou a cópia protegida.
	// O envelope pode tornar a prévia maior que o teto final. Encurte apenas
	// o texto visível, mantendo o cursor zero na cópia protegida original.
	if w := outputWindowOf(result); w != nil && w.ReadRedactedFromStart && result.storePolicy != nil && result.storePolicy == ctx.Value(storeRedactorKey{}) {
		if _, found := loadModelResult(ctx, w.ResultID); !found || !canReadToolResult(ctx) {
			return ToolResult{}, false
		}
		result = cloneMutableResultFields(result)
		result.Annotations.OutputWindow = cloneOutputWindow(w)
		return fitPreviewEnvelope(result, maxBytes)
	}
	original := result.Content
	id := ""
	var sourceWindow *OutputWindowAnnotation
	if result.Annotations != nil && result.Annotations.OutputWindow != nil {
		existing := result.Annotations.OutputWindow
		if existing.ResultID == "" {
			// Janela nativa (read_file, buscas/listagens): preserve a página
			// atual no store e mantenha seu cursor como origem da continuação.
			sourceWindow = cloneOutputWindow(existing)
		} else if stored, found := loadModelResult(ctx, existing.ResultID); found && canReadToolResult(ctx) {
			original = stored
			id = existing.ResultID
			sourceWindow = existing.SourceWindow
		} else {
			// A prévia não contém bytes suficientes para reconstruir o
			// resultado. Publicar outro ID aqui criaria uma continuação
			// aparentemente válida, porém incompleta.
			return ToolResult{}, false
		}
	}
	storedContent := original
	storedAnnotations := result.Annotations
	if redactor == nil {
		redactor = resultStoreRedactor(ctx, result)
	}
	if redactor != nil {
		storedContent, storedAnnotations = redactedStoreCopy(result, original, redactor)
		// Um ID pré-existente pode apontar para bytes gravados sem esta política.
		// Nunca o reutilize quando a delegação exige redação.
		id = ""
	}
	if id == "" {
		var ok bool
		id, ok = storeModelResult(ctx, storedContent, storedAnnotations)
		if !ok {
			return ToolResult{}, false
		}
	}
	originalBytes := len(original)
	preview := truncateUTF8(original, maxBytes)
	result = cloneMutableResultFields(result)
	result.Annotations.OutputWindow = &OutputWindowAnnotation{
		HasMore:    true,
		Unit:       "bytes",
		Offset:     0,
		Returned:   len(preview),
		Total:      originalBytes,
		NextOffset: len(preview),
		ResultID:   id, ContinuationTool: "read_tool_result",
		OriginalBytes: originalBytes,
		SourceWindow:  sourceWindow,
	}
	result.Content = preview
	if storedContent != original {
		result.Annotations.OutputWindow.ReadRedactedFromStart = true
		result.Annotations.OutputWindow.NextOffset = 0
	}
	result.Metadata["truncated"] = true
	result.Metadata["result_id"] = id
	if !includeEnvelope {
		return result, true
	}
	return fitPreviewEnvelope(result, maxBytes)
}

func fitPreviewEnvelope(result ToolResult, maxBytes int) (ToolResult, bool) {
	modelContent := ContentForModel(result)
	for len(modelContent) > maxBytes && len(result.Content) > 0 {
		over := len(modelContent) - maxBytes
		nextSize := len(result.Content) - over - envelopeFitSlackBytes
		if nextSize < 0 {
			nextSize = 0
		}
		result.Content = truncateUTF8(result.Content, nextSize)
		result.Annotations.OutputWindow.Returned = len(result.Content)
		if !result.Annotations.OutputWindow.ReadRedactedFromStart {
			result.Annotations.OutputWindow.NextOffset = len(result.Content)
		}
		modelContent = ContentForModel(result)
	}
	if len(modelContent) > maxBytes {
		return ToolResult{}, false
	}
	return result, true
}

// ProtectExternalModelResult delimita explicitamente a prévia de um resultado
// externo (MCP). O payload do servidor permanece intacto no store; nenhum campo
// é injetado em JSON retornado pelo servidor.
func ProtectExternalModelResult(ctx context.Context, result ToolResult, maxBytes int) (ToolResult, bool) {
	return ProtectExternalModelResultWithRedactor(ctx, result, maxBytes, nil)
}

// ProtectExternalModelResultWithRedactor mantém a resposta externa intacta
// para o chamador e redige apenas a cópia durável/retomável.
func ProtectExternalModelResultWithRedactor(ctx context.Context, result ToolResult, maxBytes int, redactor func(ToolResult) ToolResult) (ToolResult, bool) {
	if maxBytes <= 0 {
		return ToolResult{}, false
	}
	if len(ContentForModel(result)) <= maxBytes {
		return result, true
	}
	original := result.Content
	id := ""
	var sourceWindow *OutputWindowAnnotation
	if result.Annotations != nil && result.Annotations.OutputWindow != nil {
		existing := result.Annotations.OutputWindow
		if existing.ResultID == "" {
			return ToolResult{}, false
		}
		if stored, found := loadModelResult(ctx, existing.ResultID); found && canReadToolResult(ctx) {
			original = stored
			id = existing.ResultID
			sourceWindow = existing.SourceWindow
		} else {
			return ToolResult{}, false
		}
	}
	storedContent := original
	storedAnnotations := result.Annotations
	if redactor == nil {
		redactor = resultStoreRedactor(ctx, result)
	}
	if redactor != nil {
		storedContent, storedAnnotations = redactedStoreCopy(result, original, redactor)
		id = ""
	}
	if id == "" {
		var ok bool
		id, ok = storeModelResult(ctx, storedContent, storedAnnotations)
		if !ok {
			return ToolResult{}, false
		}
	}
	budget := maxBytes - len(mcpPreviewPrefix) - len(mcpPreviewSuffix)
	if budget < 1 {
		return ToolResult{}, false
	}
	preview := truncateUTF8(original, budget)
	result.Content = mcpPreviewPrefix + preview + mcpPreviewSuffix
	result = cloneMutableResultFields(result)
	result.Annotations.OutputWindow = &OutputWindowAnnotation{
		HasMore: true, Unit: "bytes", Offset: 0, Returned: len(preview),
		Total: len(original), NextOffset: len(preview), ResultID: id, ContinuationTool: "read_tool_result",
		OriginalBytes: len(original), SourceWindow: sourceWindow,
	}
	if storedContent != original {
		result.Annotations.OutputWindow.ReadRedactedFromStart = true
		result.Annotations.OutputWindow.NextOffset = 0
	}
	result.Metadata["truncated"] = true
	result.Metadata["result_id"] = id
	modelContent := ContentForModel(result)
	for len(modelContent) > maxBytes && budget > 0 {
		over := len(modelContent) - maxBytes
		budget -= over + envelopeFitSlackBytes
		if budget < 1 {
			return ToolResult{}, false
		}
		preview = truncateUTF8(original, budget)
		result.Content = mcpPreviewPrefix + preview + mcpPreviewSuffix
		result.Annotations.OutputWindow.Returned = len(preview)
		if !result.Annotations.OutputWindow.ReadRedactedFromStart {
			result.Annotations.OutputWindow.NextOffset = len(preview)
		}
		modelContent = ContentForModel(result)
	}
	if len(modelContent) > maxBytes {
		return ToolResult{}, false
	}
	return result, true
}

func cloneMutableResultFields(result ToolResult) ToolResult {
	if result.Annotations == nil {
		result.Annotations = &ResultAnnotations{}
	} else {
		annotations := *result.Annotations
		result.Annotations = &annotations
	}
	metadata := make(map[string]any, len(result.Metadata)+2)
	for key, value := range result.Metadata {
		metadata[key] = value
	}
	result.Metadata = metadata
	return result
}

func cloneOutputWindow(window *OutputWindowAnnotation) *OutputWindowAnnotation {
	if window == nil {
		return nil
	}
	cloned := *window
	cloned.SourceWindow = cloneOutputWindow(window.SourceWindow)
	return &cloned
}

func resumableProvenance(annotations *ResultAnnotations) *ResultAnnotations {
	if annotations == nil {
		return nil
	}
	cloned := *annotations
	cloned.OutputWindow = nil
	if annotations.HTTPResponse != nil {
		httpResponse := *annotations.HTTPResponse
		cloned.HTTPResponse = &httpResponse
	}
	if annotations.DocumentProjection != nil {
		projection := *annotations.DocumentProjection
		projection.Warnings = append([]string(nil), annotations.DocumentProjection.Warnings...)
		cloned.DocumentProjection = &projection
	}
	if !cloned.RedactedCopy && cloned.HTTPResponse == nil && cloned.DocumentProjection == nil {
		return nil
	}
	return &cloned
}

// ReadToolResult relê, por bytes, um resultado grande preservado pelo host.
type ReadToolResult struct{}

func NewReadToolResult() *ReadToolResult { return &ReadToolResult{} }

func (t *ReadToolResult) Name() string { return "read_tool_result" }

func (t *ReadToolResult) Description() string {
	return "Reads a later byte range from a large tool result preserved by the host. Use it with result_id and next_offset from output_window annotations; pages are at most 50 KiB and never alter the stored content. Do not use it for ordinary files or to repeat the original operation. Results are scoped to their user and conversation, are ephemeral, and may expire after restart or storage pressure. Risk: read-only access requires an opaque result identifier."
}

func (t *ReadToolResult) CatalogMetadata() CatalogMetadata {
	return CatalogMetadata{Category: "system", Class: "read_context", Package: "coding_readonly", Risk: "read"}
}

// ReadPageRetry guarda somente as medidas de uma página que a ferramenta já
// autorizou e leu. Não transporta o corpo nem substitui a validação do LRU.
type ReadPageRetry struct {
	id                                                                       string
	offset, firstRune, returned, envelopeBytes, executorBytes, observedBytes int
}

func newReadPageRetry(page ToolResult, executorBytes int) *ReadPageRetry {
	w := outputWindowOf(page)
	if page.IsError || !page.RawExact || w == nil || w.ResultID == "" || len(page.Content) == 0 {
		return nil
	}
	_, first := utf8.DecodeRuneInString(page.Content)
	annotations, window := *page.Annotations, *w
	// Uma releitura menor é intermediária. O tamanho dos dois inteiros
	// variáveis do JSON será somado para o limite efetivamente sugerido.
	window.ContinuationTool = "read_tool_result"
	window.HasMore, window.Returned, window.NextOffset = true, 1, 1
	annotations.OutputWindow = &window
	return &ReadPageRetry{id: w.ResultID, offset: w.Offset, observedBytes: len(ContentForModel(page)), firstRune: first, returned: w.Returned,
		envelopeBytes: ContentForModelSize(0, &annotations, true) - 2, executorBytes: executorBytes}
}

// Guidance sugere uma única releitura no mesmo offset. O executor limita os
// bytes model-facing; o agente também verifica o espaço da próxima iteração.
func (p *ReadPageRetry) Guidance(contextBytes int, fits func(hint, args string, pageBytes int) bool) string {
	detail := fmt.Sprintf(" Página %d bytes, teto do executor %d bytes.", p.observedBytes, p.executorBytes)
	if contextBytes > 0 && p.observedBytes <= p.executorBytes {
		detail = fmt.Sprintf(" Página %d bytes, budget de contexto %d bytes.", p.observedBytes, contextBytes)
	}
	hint := func(limit int) string {
		return fmt.Sprintf("[raw_result_too_large] read_tool_result: mesmo result_id, offset=%d, limit=%d.", p.offset, limit) + detail
	}
	// Acima do limite escolhido, corpo, envelope e instrução só crescem.
	// No meio de um caractere, a ferramenta recua até o UTF-8 completo.
	firstTooLarge := sort.Search(max(0, p.returned-p.firstRune), func(i int) bool {
		n := p.firstRune + i
		size := p.envelopeBytes + n + len(strconv.Itoa(n)) + len(strconv.Itoa(p.offset+n))
		if size > p.executorBytes {
			return true
		}
		if fits == nil {
			return false
		}
		// Inclui a formatação indentada dos argumentos no orçamento de replay.
		args := fmt.Sprintf("{\n    \"result_id\": %q,\n    \"offset\": %d,\n    \"limit\": %d\n}", p.id, p.offset, n)
		return !fits(hint(n), args, size)
	})
	if firstTooLarge == 0 {
		return "[raw_result_too_large] Sem espaço para reler agora."
	}
	return hint(p.firstRune + firstTooLarge - 1)
}

func (t *ReadToolResult) Parameters() json.RawMessage {
	return json.RawMessage(`{
		"type":"object",
		"properties":{
			"result_id":{"type":"string","description":"Opaque result_id from output_window annotations."},
			"offset":{"type":"integer","minimum":0,"description":"Byte offset to resume from."},
			"limit":{"type":"integer","minimum":1,"maximum":51200,"description":"Maximum bytes to return; default 51200."}
		},
		"required":["result_id","offset"],
		"additionalProperties":false
	}`)
}

func (t *ReadToolResult) Execute(ctx context.Context, raw json.RawMessage) (ToolResult, error) {
	var args struct {
		ResultID string `json:"result_id"`
		Offset   *int   `json:"offset"`
		Limit    int    `json:"limit"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return ToolResult{
			Content: "Parâmetros inválidos: " + err.Error(), IsError: true,
			Failure: &ToolFailure{Code: "invalid_args", Kind: ErrorKindInvalidArgs, Retryable: false},
		}, nil
	}
	args.ResultID = strings.TrimSpace(args.ResultID)
	if args.ResultID == "" || args.Offset == nil || *args.Offset < 0 {
		return ToolResult{
			Content: "result_id e offset não negativo são obrigatórios", IsError: true,
			Failure: &ToolFailure{Code: "invalid_args", Kind: ErrorKindInvalidArgs, Retryable: false},
		}, nil
	}
	offset := *args.Offset
	entry, ok := loadModelResultEntry(ctx, args.ResultID)
	if !ok {
		return ToolResult{
			Content: "Resultado indisponível para esta chamada. Não é possível retomar por este identificador.",
			IsError: true,
			Failure: &ToolFailure{Code: "large_result_not_found", Kind: ErrorKindNotFound, Retryable: false},
		}, nil
	}
	content := entry.content
	if offset > len(content) {
		return ToolResult{
			Content: fmt.Sprintf("offset %d excede o resultado de %d bytes", offset, len(content)),
			IsError: true,
			Failure: &ToolFailure{Code: "result_offset_out_of_range", Kind: ErrorKindInvalidArgs, Retryable: false},
		}, nil
	}
	if offset < len(content) && !isUTF8Start(content[offset]) {
		return ToolResult{
			Content: "offset aponta para o meio de um caractere UTF-8; use exatamente next_offset da página anterior",
			IsError: true,
			Failure: &ToolFailure{Code: "invalid_result_offset", Kind: ErrorKindInvalidArgs, Retryable: false},
		}, nil
	}
	limit := args.Limit
	if limit <= 0 || limit > largeResultPageBytes {
		limit = largeResultPageBytes
	}
	end := offset + limit
	if end > len(content) {
		end = len(content)
	}
	end = utf8BoundaryBefore(content, end)
	if end == offset && end < len(content) {
		return ToolResult{
			Content: "limit é pequeno demais para conter o próximo caractere UTF-8 completo; aumente o limit",
			IsError: true,
			Failure: &ToolFailure{Code: "result_page_limit_too_small", Kind: ErrorKindInvalidArgs, Retryable: false},
		}, nil
	}
	page := content[offset:end]
	hasMore := end < len(content)
	annotations := resumableProvenance(entry.provenance)
	if annotations == nil {
		annotations = &ResultAnnotations{}
	}
	annotations.OutputWindow = &OutputWindowAnnotation{
		HasMore:  hasMore,
		Unit:     "bytes",
		Offset:   offset,
		Returned: len(page),
		Total:    len(content),
		NextOffset: func() int {
			if hasMore {
				return end
			}
			return 0
		}(),
		ResultID:      args.ResultID,
		OriginalBytes: len(content),
		SourceWindow:  cloneOutputWindow(entry.source),
	}
	if hasMore {
		annotations.OutputWindow.ContinuationTool = "read_tool_result"
	}
	return ToolResult{
		Content:     page,
		RawExact:    true,
		Annotations: annotations,
		Metadata:    map[string]any{"result_id": args.ResultID, "offset": offset, "returned": len(page)},
	}, nil
}

func utf8BoundaryBefore(s string, end int) int {
	if end >= len(s) {
		return len(s)
	}
	for end > 0 && !isUTF8Start(s[end]) {
		end--
	}
	return end
}

func isUTF8Start(b byte) bool { return b&0xC0 != 0x80 }

var _ Tool = (*ReadToolResult)(nil)
