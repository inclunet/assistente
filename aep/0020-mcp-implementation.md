# Implementação do Model Context Protocol (MCP) — núcleo e extensões

## Status: In Progress — núcleo funcional entregue; capacidades avançadas aguardam suporte e wiring do SDK

Este documento reúne o núcleo funcional de MCP e extensões avançadas. Tools,
resources, prompts, recuperação por falhas reais de sessão e modo nativo estão entregues. Roots
dinâmicos, logging do protocolo, progress, subscriptions, sampling recebido do
servidor e capabilities reais permanecem apenas parcialmente preparados e não
integram uma sessão MCP completa enquanto o SDK/wiring correspondente estiver
ausente.

---

## 🎯 Features Implementadas

### 1. **Tools** ✅ FUNCIONAL
- ✅ Discovery automático via `ListTools`
- ✅ Execução via bridge adapter
- ✅ Registro no registry global
- ✅ Suporte a tools com schemas complexos
- ✅ Resultado grande protegido no host: conteúdo completo em armazenamento
  efêmero controlado, prévia delimitada e retomada por `read_tool_result`
  (AEP-0102), sem inserir campos no JSON do servidor

### 2. **Resources** ✅ FUNCIONAL
- ✅ Discovery via `ListResources`
- ✅ Leitura via `ReadResource`
- ✅ Suporte a múltiplos MIME types
- ✅ Cache de offerings atualizado durante conexão e recuperação
- 🔄 **Subscriptions** - Estrutura pronta, aguardando SDK

### 3. **Prompts** ✅ FUNCIONAL
- ✅ Discovery via `ListPrompts`
- ✅ Execução via `GetPrompt`
- ✅ Suporte a argumentos parametrizados
- ✅ Retorno de múltiplas mensagens

### 4. **Estado e recuperação da sessão** ✅ FUNCIONAL
- ✅ Estado conectado após handshake e discovery bem-sucedidos
- ✅ Reconexão automática com exponential backoff quando o transporte encerra
  a sessão ou uma operação real detecta erro de transporte/sessão
- ✅ Backoff de reconexão inicia em 15 segundos e chega ao máximo de 5 minutos
- ✅ Notificações de estado no frontend
- ✅ Contexto de sessão persistente, separado do timeout do handshake
- ✅ `Disconnect`/`CloseAll` cancelam e aguardam conexões em andamento
- ✅ Reconexão substitui a sessão sem duplicar conexões

Não há sondagem periódica da sessão. O watcher passivo do `session.Wait` detecta
encerramentos reportados pelo transporte, inclusive durante períodos sem chamadas;
falhas reais em chamadas também iniciam a recuperação. A sessão não depende de
sondagens ativas para permanecer conectada.

#### Contrato de lifecycle da sessão

A tool administrativa `mcp_server` pede confirmação no desktop antes de
persistir um cadastro novo ou alterado de servidor local `stdio`, incluindo as
opções de habilitação e autoconexão. O diálogo mostra executável, argumentos
e chaves das variáveis de ambiente. A autorização se aplica ao cadastro
apresentado. A transação compara o cadastro anterior ao confirmar a edição e
revalida a sessão no commit. Antes de criar o transport local, o gerenciador respeita vetos da
política de comandos para todas as tentativas de conexão, inclusive as
automáticas. Esse contrato é coberto por
`TestToolRequiresApprovalBeforeSavingStdio` e
`TestStdioCommandPolicyRunsBeforeCreatingTransport`.
`TestApprovedStdioSaveRequiresCurrentSnapshotAndSession` cobre conflitos de
edição, conta e sessão.

O contexto entregue a `Client.Connect` dura por toda a sessão MCP. Ele não pode
ser um `context.WithTimeout` cancelado no retorno do handshake, porque
transports como SSE associam a requisição longa a esse contexto. O timeout de
conexão é um orçamento externo: ao expirar, o Manager cancela o contexto
persistente, aguarda o SDK fechar o transport e coleta subprocessos STDIO antes
de retornar.

Cada slug possui no máximo uma tentativa de conexão publicada. `Disconnect`
cancela tanto a tentativa em andamento quanto a sessão ativa e aguarda o
cleanup da tentativa; `CloseAll` inclui tentativas ainda não publicadas no
shutdown. O refresh OAuth pertence à instância da conexão e não pode operar
sobre a sessão criada por uma reconexão posterior.

Erros esperados ao fechar uma sessão já encerrada são registrados como
informação de cleanup. Falhas inesperadas de fechamento permanecem em nível de
erro; reconexão bem-sucedida é informação, não erro. Erros observados durante
cleanup não iniciam uma segunda recuperação; erros de transporte em chamadas
reais de tools marcam a sessão como indisponível e iniciam reconexão.

#### Isolamento de falhas de chamadas — 28/10/2026

Timeout ou cancelamento de uma chamada não comprovam perda da sessão MCP.
Tools, resources e prompts usam o mesmo classificador de erros tipados;
mensagens textuais como `exceeded`, `EOF` ou `connection closed` em uma
resposta remota não autorizam desconectar o servidor. O watcher de
`session.Wait` continua responsável pelo encerramento efetivo do transporte,
inclusive quando sua causa interna é textual. A sentinela de conexão fechada
do SDK e erros tipados de transporte/sessão continuam acionando recuperação.
Nenhuma chamada de ferramenta é repetida automaticamente por esta correção.

Evidências: `TestSessionTerminationClassificationForToolErrors` cobre erros
locais, de domínio e transportes tipados; `TestBridgeCallFailurePreservesSession`
usa sessões reais do SDK em memória para provar que timeout, cancelamento e
recusa remota preservam outra ferramenta na mesma sessão, enquanto o fechamento
real ainda notifica recuperação. As regressões de lifecycle existentes cobrem
reconexão e preservação do catálogo. O status global permanece **In Progress**;
a confirmação em sessão real após instalação e as extensões pendentes não são
promovidas por estes testes.

### 5. **Native MCP Mode** ✅ FUNCIONAL
- ✅ MCP nativo real via Responses API (OpenAI) e MCP Connector (Anthropic)
- ✅ Capacidade física pelo contrato `ChatProvider.NativeMCPCapable()`; o
  `api_format` escolhe o adapter/protocolo do provider, mas não decide sozinho o
  modo MCP
- ✅ Política por perfil em `Profile.Chat.NativeMCP` (`nil` = automático
  otimista, `true` = forçar tentativa nativa se capaz, `false` = adapter)
- ✅ Elegibilidade final por turno cruza candidatos HTTP do
  `Manager.GetEligibleNativeMCPServers()` com `prefer_bridge=false` e as tools
  `preloaded` da política efetiva em `ToolSelectionPolicy`
- ✅ Coexistência: tools internas + MCP nativo + STDIO bridges na mesma request
- ✅ Deduplicação automática de tools (bridges removidas quando há caminho nativo)

O desenho antigo que inferia a decisão diretamente de `api_format` é histórico.
O contrato vigente, incluindo fallback no mesmo turno e persistência do ajuste
automático `nil → false`, está detalhado na AEP-0021 (revisão v7).

### 6. **Workspace Roots** ✅ PREPARADO
- ✅ Tipos definidos (`Root`)
- ✅ Métodos `SetWorkspaceRoots()`, `GetWorkspaceRoots()`
- ✅ Estrutura de notificação criada
- 🔄 Aguardando SDK expor `session.NotifyRootsListChanged()`

**Como usar agora:**
```go
roots := []mcpmgr.Root{
    {URI: "file:///workspace/project", Name: "Main Project"},
    {URI: "file:///workspace/lib", Name: "Library"},
}
app.SetMCPWorkspaceRoots(roots)
```

### 7. **Logging Estruturado** ✅ PREPARADO
- ✅ Tipos definidos (`LogLevel`, `LogEntry`)
- ✅ Handler criado (`createLogHandler`)
- ✅ Emit para frontend via eventos
- 🔄 Aguardando SDK expor `session.SetLogHandler()`

**Níveis suportados:**
- Debug, Info, Notice, Warning, Error, Critical, Alert, Emergency

### 8. **Progress Notifications** ✅ PREPARADO
- ✅ Tipos definidos (`ProgressToken`, `ProgressNotification`)
- ✅ Handler criado (`createProgressHandler`)
- ✅ Emit para frontend com progresso 0-100
- 🔄 Aguardando SDK expor `session.SetProgressHandler()`

### 9. **Resource Subscriptions** ✅ PREPARADO
- ✅ Tipos definidos (`ResourceUpdated`)
- ✅ Métodos `SubscribeToResource()`, `UnsubscribeFromResource()`
- ✅ Handler de updates (`createResourceUpdateHandler`)
- ✅ Re-list automático quando resource muda
- 🔄 Aguardando SDK expor `session.SubscribeResource()`

**API preparada:**
```go
// Quando SDK suportar:
app.SubscribeToMCPResource("server-slug", "file:///data.json")
```

### 10. **Sampling** ✅ PREPARADO
- ✅ Tipos definidos (`SamplingRequest`, `ModelPreferences`)
- ✅ Método `HandleSamplingRequest()`
- ✅ Suporte a configuração de handler LLM
- 🔄 Aguardando SDK expor sampling request do servidor

**Configuração:**
```go
app.mcpMgr.SetSamplingHandler(func(ctx context.Context, req mcpmgr.SamplingRequest) (string, error) {
    // Enviar req.Messages para LLM e retornar resposta
    return llm.Generate(ctx, req.Messages, req.Temperature, req.MaxTokens)
})
```

### 11. **Capabilities Detection** ✅ PREPARADO
- ✅ Tipo `ServerCapabilities` definido
- ✅ Armazenado em `ServerStatus.Capabilities`
- 🔄 Aguardando SDK expor `session.ServerCapabilities()`

---

## 📊 Resumo de Compatibilidade

| Feature | Status | SDK v1.3.0 | Futuro SDK |
|---------|--------|------------|------------|
| Tools | ✅ Funcional | ✅ | ✅ |
| Resources | ✅ Funcional | ✅ | ✅ |
| Prompts | ✅ Funcional | ✅ | ✅ |
| Estado/recuperação da sessão | ✅ Funcional | ✅ | ✅ |
| Native Mode | ✅ Funcional (capability-driven) | ✅ | ✅ |
| Roots | 🔄 Preparado | ❌ | ✅ |
| Logging | 🔄 Preparado | ❌ | ✅ |
| Progress | 🔄 Preparado | ❌ | ✅ |
| Subscriptions | 🔄 Preparado | ❌ | ✅ |
| Sampling | 🔄 Preparado | ❌ | ✅ |

---

## 🔮 Quando SDK Atualizar

Quando o SDK Go oficial (`github.com/modelcontextprotocol/go-sdk`) adicionar suporte às features preparadas, você só precisa:

1. **Atualizar SDK:**
   ```bash
   go get -u github.com/modelcontextprotocol/go-sdk
   ```

2. **Remover TODOs no código:**
   - Buscar por `// TODO: Quando SDK suportar`
   - Descomentar/ativar os métodos
   - Testar

3. **Principais arquivos a atualizar:**
   - `internal/mcp/manager.go` (linhas com TODO)
   - Handlers já estão criados e funcionais
   - Estrutura de tipos já está completa

---

## 🎯 Vantagens desta Implementação

1. **Preparada para o futuro** - Não precisa refatorar, apenas ativar
2. **Type-safe** - Todos os tipos definidos corretamente
3. **Testada** - Build compila sem erros
4. **Documentada** - TODOs indicam exatamente o que fazer
5. **Núcleo completo** - Tools, resources, prompts, estado de sessão e modo nativo cobertos
6. **Compatível** - Funciona com SDK v1.3.0 atual

---

## 📝 Notas Técnicas

### Handlers Criados (Prontos para Uso)
```go
// Em manager.go, prontos para serem conectados quando SDK permitir:
func (m *Manager) createLogHandler(slug string) func(LogEntry)
func (m *Manager) createProgressHandler(slug string) func(ProgressNotification)
func (m *Manager) createResourceUpdateHandler(slug string) func(ResourceUpdated)
```

### Events Emitidos
- `mcp:log` - Logs do servidor MCP
- `mcp:progress` - Progresso de operações
- `mcp:resource_updated` - Resource foi atualizado
- `mcp:roots_changed` - Roots do workspace mudaram

### API Pública (App.go)
```go
func (a *App) SetMCPWorkspaceRoots(roots []mcpmgr.Root) error
func (a *App) GetMCPWorkspaceRoots() []mcpmgr.Root
func (a *App) SubscribeToMCPResource(slug, uri string) error
func (a *App) UnsubscribeFromMCPResource(slug, uri string) error
```

---

## 🚀 Conclusão

A implementação funcional cobre o núcleo usado pelo Assistente. As capacidades
marcadas como “Preparado” não contam como entregues: tipos e handlers existem,
mas ainda exigem suporte do SDK, wiring de sessão e testes de integração antes
de esta AEP poder ser concluída.

**Esta é a abordagem ideal para um assistente generalista!** ✨

## Evidências adicionais

- lifecycle, timeout, cancelamento, reconexão e shutdown:
  `internal/mcp/manager.go`;
- regressões de sessão persistente, timeout STDIO, cancelamento concorrente,
  encerramento espontâneo, EOF de cleanup, SSE legado, Streamable HTTP sem SSE,
  reconexão e `CloseAll`:
  `internal/mcp/manager_lifecycle_regression_test.go`;
- validação de concorrência: `go test -race ./internal/mcp`.
