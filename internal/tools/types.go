package tools

import (
	"context"
	"encoding/json"
)

// Tool define a interface que toda ferramenta deve implementar.
// Cada tool tem um nome, descrição, schema de parâmetros (JSON Schema)
// e um método Execute que recebe argumentos e retorna um resultado.
type Tool interface {
	// Name retorna o identificador único da ferramenta (ex: "read_file")
	Name() string

	// Description retorna uma descrição concisa para o LLM entender quando usar esta tool
	Description() string

	// Parameters retorna o JSON Schema dos parâmetros aceitos pela ferramenta.
	// Deve seguir o formato OpenAI: {"type":"object","properties":{...},"required":[...]}
	Parameters() json.RawMessage

	// Execute executa a ferramenta com os argumentos fornecidos.
	// O ctx permite cancelamento pelo usuário ou por timeout.
	// args é o JSON dos argumentos parseados pelo LLM.
	Execute(ctx context.Context, args json.RawMessage) (ToolResult, error)
}

// ToolResult representa o resultado da execução de uma ferramenta.
type ToolResult struct {
	// Conserva a política da execução se o contexto do modelo precisar criar uma janela depois.
	storePolicy *resultStorePolicy
	// ReadFilePath identifica o arquivo efetivamente lido pela ferramenta nativa durante este turno.
	ReadFilePath string `json:"-"`
	// SizeGuidance descreve somente parâmetros aceitos pela operação que produziu o resultado.
	SizeGuidance string `json:"-"`

	// Content é o conteúdo textual do resultado (enviado de volta ao LLM)
	Content string `json:"content"`

	// IsError indica se o resultado representa um erro de execução.
	// Quando true, o LLM recebe o conteúdo como mensagem de erro.
	IsError bool `json:"is_error,omitempty"`

	// Metadata contém informações extras sobre a execução (não enviadas ao LLM).
	// Exemplos: bytes lidos, tempo de execução, número de resultados.
	Metadata map[string]any `json:"metadata,omitempty"`

	// Annotations descreve proveniência/semântica do resultado sem misturá-las
	// ao conteúdo. Diferente de Metadata, estas anotações são enviadas ao LLM
	// num envelope próprio e podem ser exibidas pela UI fora do corpo textual.
	Annotations *ResultAnnotations `json:"annotations,omitempty"`

	// Structured sinaliza que Content é uma saída canônica/estruturada (ex.: JSON)
	// que NÃO pode ser truncada — truncar a corromperia e quebraria consumidores
	// que fazem json.Unmarshal (LLM e jobs). Quando true e o resultado excede o
	// limite do executor, este falha de forma explícita em vez de cortar o conteúdo.
	// Centraliza no executor a política antes duplicada em cada tool canônica.
	Structured bool `json:"structured,omitempty"`

	// RawExact sinaliza que Content foi solicitado como conteúdo textual exato.
	// O executor nunca pode truncá-lo: se ultrapassar o limite, converte o
	// resultado em uma falha explícita e estável.
	RawExact bool `json:"raw_exact,omitempty"`

	// Failure classifica uma falha retornada pela própria tool. O ponteiro
	// distingue uma decisão explícita de retryability do legado IsError, cuja
	// ausência de classificação deve preservar a política do chamador.
	Failure *ToolFailure `json:"failure,omitempty"`
}

// SearchResultPresentationMetadataKey é o único contrato de resultados de
// busca que a interface pode interpretar. Ele vive em Metadata para nunca ser
// reenviado ao modelo nem ser inferido do texto de saída de uma tool.
const SearchResultPresentationMetadataKey = "search_result_presentation"

// SearchResultPresentation descreve resultados acionáveis emitidos por tools
// nativas. Integrações MCP não preenchem este contrato por convenção: o
// consumidor não deve tentar deduzir resultados de JSON, Markdown ou texto de
// terceiros (AEP-0107).
type SearchResultPresentation struct {
	Version   int                `json:"version"`
	Total     int                `json:"total"`
	Truncated bool               `json:"truncated,omitempty"`
	Items     []SearchResultItem `json:"items"`
}

type SearchResultItem struct {
	Kind    string              `json:"kind"`
	Title   string              `json:"title"`
	Snippet string              `json:"snippet,omitempty"`
	Target  *SearchResultTarget `json:"target,omitempty"`
}

type SearchResultTarget struct {
	Kind string `json:"kind"`
	Path string `json:"path,omitempty"`
	URL  string `json:"url,omitempty"`
}

// ToolFailure é o contrato estruturado de falha entre a tool, o executor
// comum e seus chamadores (chat, jobs e dry-run).
type ToolFailure struct {
	Code      string    `json:"code"`
	Kind      ErrorKind `json:"kind"`
	Retryable bool      `json:"retryable"`
	// NotDispatched atesta que a operação ainda não foi enviada ao destino.
	// Após aprovação por política, retry exige este atestado e falha transitória.
	// Vale só para a chamada local. Uma resposta recebida via JSON não pode fornecê-lo.
	NotDispatched bool `json:"-"`
}

// ResultAnnotations carrega informações que alteram a interpretação do
// conteúdo, mas não fazem parte dele.
type ResultAnnotations struct {
	RedactedCopy       bool                          `json:"redacted_copy,omitempty"`
	DocumentProjection *DocumentProjectionAnnotation `json:"document_projection,omitempty"`
	OutputWindow       *OutputWindowAnnotation       `json:"output_window,omitempty"`
	HTTPResponse       *HTTPResponseAnnotation       `json:"http_response,omitempty"`
}

// HTTPResponseAnnotation preserva a semântica da resposta quando o corpo deve
// permanecer JSON/raw exato ou quando uma janela paginável não inclui headers.
type HTTPResponseAnnotation struct {
	Method      string `json:"method"`
	URL         string `json:"url"`
	Status      int    `json:"status"`
	StatusText  string `json:"status_text"`
	ContentType string `json:"content_type,omitempty"`
}

// OutputWindowAnnotation descreve um recorte model-facing sem contaminar o
// conteúdo original com avisos textuais. ResultID permite reler resultados que
// só existem após a execução; NextOffset é usado por fontes naturalmente
// pagináveis, como read_file.
type OutputWindowAnnotation struct {
	HasMore               bool                    `json:"has_more"`
	Unit                  string                  `json:"unit"`
	Offset                int                     `json:"offset"`
	Returned              int                     `json:"returned"`
	Total                 int                     `json:"total,omitempty"`
	NextOffset            int                     `json:"next_offset,omitempty"`
	ReadRedactedFromStart bool                    `json:"read_redacted_copy_from_start,omitempty"`
	ResultID              string                  `json:"result_id,omitempty"`
	ContinuationTool      string                  `json:"continuation_tool,omitempty"`
	OriginalBytes         int                     `json:"original_bytes,omitempty"`
	SourceWindow          *OutputWindowAnnotation `json:"source_window,omitempty"`
}

// O zero é um cursor real quando a releitura deve começar na cópia redigida.
// Nas janelas nativas sem cursor, preserve a ausência de next_offset.
func (w OutputWindowAnnotation) MarshalJSON() ([]byte, error) {
	type window OutputWindowAnnotation
	if w.ReadRedactedFromStart {
		return json.Marshal(struct {
			window
			NextOffset int `json:"next_offset"`
		}{window(w), 0})
	}
	return json.Marshal(window(w))
}

// DocumentProjectionAnnotation identifica conteúdo derivado de um documento
// opaco. O corpo continua sendo Markdown puro; origem/formato/avisos ficam aqui.
type DocumentProjectionAnnotation struct {
	Source   string   `json:"source"`
	Format   string   `json:"format"`
	ReadOnly bool     `json:"read_only"`
	Pages    int      `json:"pages,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// ToolCall representa uma chamada de ferramenta solicitada pelo LLM.
// Corresponde ao formato tool_calls da API OpenAI-compatible.
type ToolCall struct {
	// ID é o identificador único da chamada (gerado pelo LLM, ex: "call_abc123")
	ID string `json:"id"`

	// Type é sempre "function" no protocolo atual
	Type string `json:"type"`

	// Function contém o nome e os argumentos da função chamada
	Function FunctionCall `json:"function"`
}

// FunctionCall contém os detalhes de uma chamada de função.
type FunctionCall struct {
	// Name é o nome da ferramenta (ex: "read_file")
	Name string `json:"name"`

	// Arguments é o JSON dos argumentos (ex: '{"path":"main.go"}')
	Arguments string `json:"arguments"`
}

// ToolDefinition representa a definição de uma ferramenta no formato OpenAI.
// É enviada no campo "tools" do ChatRequest para informar o LLM quais ferramentas estão disponíveis.
type ToolDefinition struct {
	// Type é sempre "function"
	Type string `json:"type"`

	// Function contém nome, descrição e schema de parâmetros
	Function FunctionDefinition `json:"function"`
}

// FunctionDefinition contém a especificação completa de uma função para o LLM.
type FunctionDefinition struct {
	// Name é o identificador da ferramenta
	Name string `json:"name"`

	// Description explica ao LLM quando e como usar a ferramenta
	Description string `json:"description"`

	// Parameters é o JSON Schema dos parâmetros aceitos
	Parameters json.RawMessage `json:"parameters"`
}

// ErrorKind classifica o tipo de erro de execução de uma tool (AEP-0039 Fase 3).
type ErrorKind string

const (
	ErrorKindNone          ErrorKind = ""              // Sem erro
	ErrorKindTimeout       ErrorKind = "timeout"       // Timeout de execução (retryable)
	ErrorKindInvalidArgs   ErrorKind = "invalid_args"  // JSON malformado nos argumentos (não retryable)
	ErrorKindNotFound      ErrorKind = "not_found"     // Ferramenta não encontrada no registry (não retryable)
	ErrorKindPanic         ErrorKind = "panic"         // Panic capturado durante execução (não retryable)
	ErrorKindCancelled     ErrorKind = "cancelled"     // Cancelamento pelo usuário (não retryable)
	ErrorKindUnknown       ErrorKind = "unknown"       // Erro genérico; retryability depende da classificação explícita
	ErrorKindAuthorization ErrorKind = "authorization" // Autorização indisponível/negada de forma permanente
	ErrorKindUnavailable   ErrorKind = "unavailable"   // Dependência/configuração indisponível
	ErrorKindConfiguration ErrorKind = "configuration" // Configuração inválida (não retryable)
)

// ToolExecutionResult agrupa o resultado de uma execução com metadados do call original.
// Usado pelo executor para devolver resultados ao agentic loop.
type ToolExecutionResult struct {
	// ReadPageRetry permite dimensionar uma releitura sem persistir o cursor.
	ReadPageRetry      *ReadPageRetry `json:"-"`
	PostToolHookFailed bool           `json:"post_tool_hook_failed,omitempty"`
	// MCPIdentity preserva a identidade da implementação capturada pelo executor.
	MCPIdentity *MCPToolIdentity `json:"-"`

	// CallID é o ID do ToolCall que originou esta execução
	CallID string `json:"call_id"`

	// ToolName é o nome da ferramenta executada
	ToolName string `json:"tool_name"`

	// Result é o resultado da execução
	Result ToolResult `json:"result"`

	// Error é o erro de execução (nil se sucesso)
	Error error `json:"-"`

	// ErrorKind classifica o tipo de erro (AEP-0039 Fase 3)
	ErrorKind ErrorKind `json:"error_kind,omitempty"`

	// Retryable indica se o erro permite retry automático (AEP-0039 Fase 3)
	Retryable bool `json:"retryable,omitempty"`

	// RetryabilityKnown indica que Retryable foi definido explicitamente pela
	// tool/executor. Sem este marcador, jobs mantêm a política histórica para
	// falhas IsError legadas.
	RetryabilityKnown bool `json:"retryability_known,omitempty"`

	// ErrorCode preserva o código estável da falha retornado pela tool.
	ErrorCode string `json:"error_code,omitempty"`

	// DurationMs é a duração da execução em milissegundos (AEP-0039 Fase 3)
	DurationMs int64 `json:"duration_ms,omitempty"`
}
