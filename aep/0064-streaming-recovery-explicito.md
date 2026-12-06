# AEP-0064 — Recuperação explícita de resposta interrompida (continuação) e cancelamento de geração

Status: Done — recuperação automática de texto, continuação explícita e cancelamento implementados
Data: 2026-05-21
Autor: Leonardo Gleison (Inclunet) + GitHub Copilot

## Resumo

Este AEP define um fluxo **explícito** (não acidental) para recuperar uma resposta do assistente quando o streaming é interrompido por erro ou por cancelamento do usuário.

A proposta combina três pilares:

1. **Requests normais** de chat continuam terminando em `user` (nunca em `assistant` por acidente).
2. **Continuação de resposta** é uma ação explícita (UI + backend) que pode usar `assistant prefill` somente nesse modo.
3. O usuário ganha controle direto com **Cancelar geração** (botão durante streaming e item no menu, sempre disponíveis; e atalho `Esc` **apenas quando o foco está no campo de edição** — ver Decisão 4), além de **auto-recuperação padrão de 3 tentativas** antes de “falhar de vez”.

O termo “prefill” é um detalhe técnico. A UI usa termos amigáveis: “Continuar resposta”, “Cancelar geração”, “Tentar recuperar automaticamente”.

## Motivação

Durante ajustes anteriores, foi necessário remover mensagens `assistant` no fim do histórico antes de enviar requests OpenAI-compatíveis. Alguns modelos (especialmente Qwen/LocalAI quando “thinking” está ativo por padrão) podem interpretar um `assistant` trailing como **assistant prefill** e rejeitar o request, ou produzir comportamento inconsistente.

O bug imediato foi mitigado removendo `assistant` trailing. Porém, isso expôs uma oportunidade: se uma resposta foi gerada parcialmente antes de um erro de streaming, é útil conseguir **retomar** a partir do texto já produzido — desde que isso seja explícito e controlado.

Além disso, hoje uma falha de streaming tende a simplesmente “parar”, sem (a) tentativa automática de recuperação e sem (b) um mecanismo consistente de cancelamento acessível.

## Decisões

### 1) Invariante: requests normais terminam em `user`

- O payload normal enviado ao provider **não deve** carregar `assistant` trailing como “sobra” de histórico.
- A remoção de `assistant` trailing permanece como defesa padrão.

### 2) Continuação é um modo explícito (não ocorre por acidente)

- “Continuar resposta” é um modo explícito do pipeline (backend + UI).
- Apenas nesse modo é permitido incluir um `assistant` trailing intencional (prefill) para retomar geração.
- O fluxo explícito deve reutilizar o contrato existente de retry: **`RetryMessage`** (sem criar um fluxo alternativo de envio).

Quando uma tentativa interrompida por reinício deixou invocações no ledger,
a continuação consulta apenas a cadeia vinculada, na admissão transacional.
A resposta pode estar vazia. A retomada apresenta o estado registrado e usa
conteúdo salvo quando cabe, com consulta por leitura para detalhes. O executor
restringe essa tentativa a leitura de histórico e arquivo permitida pelo perfil.
A restrição também vale para retomada pós-reinício com texto parcial e sem
registro de ferramenta, pois um efeito externo pode ter ocorrido. Comandos de
skill e MCP nativo ficam fora dessa tentativa. Com um provedor ACP, o agente
continua pela própria sessão (AEP-0084). O app avisa que desconhece os efeitos
anteriores, sem alterar permissões ou exigir confirmação. O pedido enviado ao
agente solicita a continuação na sessão para evitar reenviar a ordem original.

A regressão `TestSendMessageContinuesToolOnlyRestartFromSavedResult` confere o
payload recebido pelo provedor HTTP após o fechamento sem resposta textual.
`TestRestartContinuationUsesSelectedLedgerAndRetryBreaksChain` cobre seleção
e isolamento após retry. `TestRestartMessagesAsksAgentToContinueWithoutResendingOrder`
confere o pedido ao agente sem abrir uma sessão ACP real.

Após `output_limit`, a continuação explícita usa a mesma seleção transacional de
execuções e recibos. Um trecho de progresso intermediário integra o contexto de
trabalho, separado do prefill. As ferramentas permitidas pelo perfil permanecem
disponíveis para verificar ações incertas e prosseguir. Em turnos de subagente
ou com escopo anterior de skill que não pode ser comprovado, o backend bloqueia
ferramentas e transporte externo incompatível com essa restrição. Um reinício na cadeia
mantém as restrições pós-reinício. Retry quebra a cadeia. Evidência:
`TestSendMessageContinuesAfterOutputLimit`.

No transporte Responses, blocos SSE sem campo `data` (por exemplo, um comentário
keep-alive) preservam a requisição em andamento. Um campo `data` com JSON
inválido continua sujeito ao tratamento de erro do stream. Evidência:
`TestChatGPTResponsesKeepAlive`.

### 3) Auto-recuperação padrão

- Quando uma tentativa falhar sem conteúdo ou efeitos observados, o app pode
  recuperar automaticamente até **3 tentativas**. Após texto visível, uma interrupção de leitura comprovada pelo transporte
  pode iniciar uma chamada de continuação. O backend confirma o texto no storage
  da execução vigente antes da nova chamada, usa o histórico da iteração com a
  instrução de continuar e oferece zero ferramentas. Os novos deltas continuam
  no mesmo item. Cada interrupção consome o orçamento compartilhado. Cancelamento,
  raciocínio ou atividade de ferramenta observados na chamada, MCP nativo e ACP
  impedem a retomada automática do parcial. Em Chat Completions, uma sequência de ferramentas que depende do replay de raciocínio também preserva o parcial para continuação manual (AEP-0097). A continuação manual permanece disponível
  conforme o perfil.
- O número de tentativas é **configurável por perfil**. A primeira tentativa, as repetições do transporte e as repetições iniciadas pelo agente compartilham um único limite por chamada ao modelo. Renovar uma credencial rejeitada ou negociar o modo MCP pode exigir uma requisição adicional. Desativar a recuperação permite uma tentativa. Uma nova iteração após ferramentas começa com o limite completo. A negociação única de MCP nativo para adapter preserva as tentativas já gastas (AEP-0021). Na Responses API, o mesmo prazo cobre a espera inicial pelos cabeçalhos, desde o início da tentativa. O watchdog mede inatividade por tentativa SSE e reinicia a contagem a cada evento. Resolve o prazo nesta ordem: `chat.response_timeout` do perfil, `stream_idle_timeout_seconds` da conexão e, por último, 60 segundos. Ausência ou zero herdam a próxima camada. Perfis já salvos com um prazo positivo preservam o valor.
- Cada tentativa de streaming da Responses API registra o identificador da conexão e o modelo solicitado no payload final, inclusive quando há override na aba. Quando a resposta HTTP fornece identificadores de correlação reconhecidos em `x-request-id` ou `x-litellm-call-id`, o log associa esses IDs à tentativa e ao turno.
- Na Responses API, timeout registra estágio, tipo do último evento completo (`none` antes do primeiro e `unknown` para tipos não reconhecidos), contagens e tempos de leitura e
  processamento sem incluir conteúdo, credenciais ou payload. O diagnóstico não
  comprova entrega fim a fim nem muda o limite de inatividade.
- Em falhas de transporte da Responses API, o diagnóstico registra a causa observável (transporte ou contexto) e o tempo decorrido. A espera por cabeçalhos só é identificada quando o transporte HTTP informa esse timeout específico. Uma resposta HTTP de erro registra seu status. Isso distingue um 504 recebido de um timeout local aguardando cabeçalhos.

### 4) Cancelamento explícito de geração

> Atualizado pela Issue #202 (escopo do `Esc` restrito ao campo de edição).

- O app oferece “Cancelar geração” enquanto houver streaming em andamento.
- UX obrigatória:
  - Botão substitui o botão de enviar durante streaming.
  - Item no menu de contexto da mensagem em streaming.
  - Atalho `Esc`, **escopado ao campo de edição** (input de mensagem):
    - O `Esc` **só cancela a geração quando o foco está no campo de edição**. Esse cancelamento é tratado pelo próprio `ChatInput`.
    - Com o foco em **qualquer outro elemento** do painel (lista de mensagens, nós de mensagem, etc.), o `Esc` **não cancela** — ele apenas **devolve o foco ao campo de edição**, respeitando o foco local por painel (ver AEP-0058).
    - A prioridade de **fechar menus de contexto** abertos e a **guarda de modal aberto** (o `Esc` pertence ao modal) são preservadas: um listener global só atua quando o evento não foi tratado localmente.
- Semântica:
  - Cancelar **para apenas a geração atual**.
  - Cancelar **não deve limpar a fila inteira** da conversa.
  - Se houver resposta parcial ao cancelar, o usuário pode “Continuar resposta” (se suportado).
  - O cancelamento continua **sempre disponível via botão e item de menu**, independentemente de onde está o foco.

### 5) Configuração no perfil (termos amigáveis)

As opções ficam no perfil (guia “Modelos”), com rótulos amigáveis e i18n:

- “Tentar recuperar respostas interrompidas automaticamente” (default: ligado)
- “Máximo de tentativas de recuperação” (default: 3)
- “Mostrar ação ‘Continuar resposta’ quando falhar” (default: ligado)

### 6) Compatibilidade por provider/modelo (matriz explícita de capacidades)

> Atualizado pela Issue #124 (continuação com fallback por mensagem de usuário).

- No fechamento de uma continuação, o texto final informado pelo provedor pertence à chamada atual. O backend acrescenta esse texto à base confirmada. Se o provedor fechar sem texto final, o backend usa a base com os deltas já acumulados.
- A continuação via `assistant prefill` depende de compatibilidade do provider/modelo. Modelamos **três casos explícitos** de capacidade (`internal/llm.AssistantPrefillCapability`):
  - **`PrefillWithThinking`**: aceita `assistant` trailing como prefill mesmo com thinking/reasoning ativo. Hoje, apenas OpenAI real via Responses API.
  - **`PrefillWithoutThinking`**: aceita prefill apenas com thinking desativado. É o caso de servidores locais (Qwen via LocalAI/Ollama/llama.cpp) que rejeitam prefill com `enable_thinking`.
  - **`PrefillUnsupported`**: não aceita prefill (demais providers OpenAI-compatible).
- **Fallback por mensagem de usuário**: quando o provider/modelo **não suporta** prefill incondicional (`PrefillWithoutThinking` ou `PrefillUnsupported`), a continuação **não falha mais** — em vez de injetar um `assistant` trailing, o backend monta uma mensagem de `user` do tipo “Continue a resposta a partir deste texto: …\<texto parcial\>” e prossegue o streaming normalmente. Assim o prompt volta a terminar em `user`, compatível com qualquer provider (inclusive Qwen/LocalAI com thinking).
- **Gating pelo perfil continua valendo**: se o perfil desabilita “Continuar resposta” (`StreamingRecoveryShowContinue=false`), o backend falha fechado independentemente da capacidade — não há prefill nem fallback.
- A UI passa a oferecer “Continuar resposta” sempre que o perfil permitir, pois o backend sempre consegue continuar (prefill quando suportado, fallback por mensagem de usuário caso contrário). O flag `supports_assistant_prefill` permanece exposto apenas como informação.
- A detecção começa conservadora: `SupportsAssistantPrefill` (atalho booleano) só é verdadeiro para `PrefillWithThinking`. A matriz pode evoluir para granularidade por modelo no futuro.

### 7) Backend-driven: sem mensagens “fantasma” persistentes no frontend

- O frontend não deve criar mensagens locais persistentes para simular streaming.
- O frontend também não cria placeholder visual local antes de receber
  `messageId`. O placeholder pertence ao backend: é persistido no banco e
  emitido por evento com ID canônico antes de qualquer renderização.
- Para suportar recuperação/continuação, o backend é a única fonte da verdade:
  a mensagem do assistant existe no banco e é atualizada conforme o conteúdo
  parcial evolui. Isso segue AEP-0040 e o contrato backend-driven do projeto.
- Cada tentativa começa com `chat:stream.reset=true` e `sequence=0`. Retry
  sem texto usa base vazia. A continuação automática mantém a projeção e o texto
  confirmado da mesma execução; continuação explícita envia o parcial persistido uma
  única vez em `baseContent` e depois somente deltas. O frontend não compara
  prefixos para adivinhar qual tentativa está ativa.

### 8) Retry ancorado e finalização persistente (adendo PR2)

- `RetryMessage` só aceita uma pergunta raiz persistida. O backend carrega o
  histórico até a pergunta selecionada e descarta mensagens e resumo posteriores;
  portanto, ao repetir U1 em `U1/A1/U2/A2`, o payload não reutiliza U2/A2 nem um
  resumo que os contenha.
- A mídia da pergunta e as políticas de contexto continuam sendo aplicadas pela
  mesma janela/loader. A resposta do turno selecionado pode ser anexada somente
  como candidato de continuação explícita; requests normais continuam removendo
  `assistant` trailing antes do provider.
- Persistir a resposta final é um gate terminal. Se a finalização falhar, o
  backend tenta preservar o parcial no placeholder existente e emite apenas um
  `chat:done` com `reason=error`, `errorMessage=persistence_error` e o ID da
  mensagem. O terminal não inclui snapshot antigo do banco, preservando na
  superfície de origem o texto e os segmentos de ferramentas já recebidos por streaming. A UI informa que a
  gravação falhou e orienta copiar o texto antes de fechar/recarregar; não
  afirma que o conteúdo está durável. Não emite sucesso para canais, `chat:stream` concluído,
  TTS ou sumarização; o ledger de MCP nativo continua sendo persistido antes
  da finalização como evidência de ações já executadas. Nenhuma tool é repetida
  automaticamente. O caminho simple usa o mesmo gate compartilhado.

### Persistência sob contenção (25/10/2026)

As atualizações de texto, parcial, resposta final e métricas usam o
`WithSQLiteBusyRetry` já existente no repositório SQLite. Cada tentativa
reconstrói a consulta com ownership e repete somente o UPDATE atômico e
idempotente. Não há repetição de geração, execução de tools, novo armazenamento
ou fila em paralelo ao banco. Erros permanentes não são repetidos e o contexto
continua controlando o cancelamento.

A política central mantém espera limitada. Se a indisponibilidade persistir,
o gate terminal continua falhando explicitamente, sem efeitos de sucesso. A
preservação visual não equivale a persistência em disco e não sobrevive ao
fechamento do aplicativo quando todas as gravações falham.

- [x] Writer lock real seguido de liberação preserva conteúdo, reasoning e usage
  sem duplicar mensagens: `TestMessageUpdatesSurviveWriterContention`.
- [x] Cancelamento e erro permanente encerram as tentativas:
  `TestMessageUpdateRetryStopsOnCancellationAndPermanentError`.
- [x] Falha terminal não publica snapshot obsoleto nem efeitos de sucesso:
  `TestSaveAndFinish_FinalizeFailureIsTerminalAndRecoverable`.
- [x] UI preserva o último delta ainda não renderizado, a cronologia de ferramentas e mostra diagnóstico
  específico: teste de falha de salvamento em `chatEventController.test.ts`.
- [x] Continuação explícita (`baseContent`) preserva o prefixo conhecido do turno
  e substitui apenas o último segmento textual pelo texto retomado; nova tentativa
  sem base não reutiliza essa cronologia. A base original relida pelo backend
  nas iterações seguintes é descontada quando já integra o texto consolidado.
  Regressões no mesmo controlador cobrem base original e base estendida.
  A consolidação usa o buffer ao vivo quando houve deltas, pois o fechamento
  do provedor pode conter somente o sufixo; iterações sem delta descontam o
  prefill já representado somente em continuação explícita. O segmento final
  também atualiza o buffer quando sua conclusão chega sem novos deltas.
  Antes do primeiro delta/segmento, o modo explícito de continuação recebido
  do pipeline preserva a cadeia anterior se o turno encerrar após uma ferramenta
  sem patch; retry normal preserva somente a tentativa atual.
  A cadeia canônica é preservada literalmente: a conclusão completa não é
  confundida com seu último fragmento. A edição explícita atualiza a projeção
  visual; a continuação conserva a cadeia anterior e acrescenta texto novo.
  A conclusão retomável completa é mantida separadamente dos avisos. Avisos terminais são
  segmentos de diagnóstico explícitos, inclusive quando há patch, e não
  entram no conteúdo retomável. A visualização expandida só omite a conclusão
  separada quando os fragmentos efetivamente a representam; prefill sem delta
  reconhece também a conclusão retomável integral da tentativa anterior.
- [x] Diagnósticos terminais são marcados separadamente do conteúdo retomável.
  A inicialização do prefixo acontece uma vez por tentativa, preservando as
  iterações seguintes. Sucesso sem patch também materializa a cronologia atual,
  sem reexibir aviso ou resposta de tentativa anterior. Regressões encadeiam
  falha, retry/continuação e novo terminal em `chatEventController.test.ts`.
- [x] Cancelamento e outros terminais sem patch preservam a mesma cadeia recebida,
  inclusive prefill sem delta e ferramentas anteriores ao primeiro texto. Edição
  autoritativa substitui textos/diagnósticos e preserva ferramentas recebidas,
  sem apagar a fonte canônica. Override vazio suprime temporariamente essa
  fonte durante retry, sem destruí-la: regressões no controlador e em
  `ChatSessionView.messageEdit.test.tsx`.
- [x] O buffer vazio entre segmentos é autoritativo, sem recuperar texto antigo
  da árvore. Placeholders e avisos continuam visíveis com a cadeia expandida;
  regressões usam conteúdo ao vivo separado da árvore e renderização real.

### Leitura limitada do contexto de retry

O repositório SQLite implementa `LoadHistoryWindowThroughMessageWithContext`:
valida a conversa no escopo do usuário e a pergunta raiz, e lê somente as duas
primeiras mensagens elegíveis e as últimas `maxMessages` até o alvo, inclusive.
O `HistoryLoader` continua aplicando a mesma política de truncamento e limpeza;
não há nova política de contexto nem redução silenciosa do histórico útil.

As consultas usam a ordenação composta `(created_at, id)` e o índice de janela
já existente. Resumo só participa quando sua fronteira raiz existe na mesma
conversa e é estritamente anterior ao alvo. Autorização, fronteiras e mensagens
são lidas em uma transação de snapshot. Repositórios sem a capacidade opcional
continuam usando o caminho legado, que também serve como referência de paridade.

O ganho esperado é na preparação local de **retry**, sobretudo em conversas
longas. Essa mudança não altera tempo de geração do provedor, orçamento de
recuperação, envio normal, mídia ou protocolos de eventos.

## Fases

- [x] **Docs**: escrever este AEP e aplicar adendos mínimos em AEPs antigas com exemplos/contratos desatualizados.
- [x] **Cancelamento**: expor `CancelStreamingForConversation` ao frontend (binding Wails) e implementar botão/menu/atalho `Esc` (este último escopado ao campo de edição — ver Decisão 4 / Issue #202).
- [x] **Profile settings**: persistir as opções de recuperação no perfil e aplicar defaults no envio.
- [x] **Persistência do assistant no início do turno**: criar/reusar placeholder do assistant no backend e garantir `messageId` consistente no `chat:stream`.
- [x] **Auto-recuperação**: implementar retry interno até N tentativas (default 3).
- [x] **Continuação explícita**: implementar “Continuar resposta” via `RetryMessage` em modo de continuação, criando uma tentativa vinculada à execução e à resposta que serviram de base. O histórico apresenta uma única resposta para o turno (AEP-0116). Quando o provider/modelo não suporta prefill, usar fallback por mensagem de usuário (Issue #124).
- [x] **Testes**: Go + Vitest cobrindo cancelamento, auto-recuperação, ausência de prefill acidental, retry ancorado e falha terminal de persistência.

### Evidências

- Recuperação e continuação: `internal/agent/streaming_recovery_test.go` e
  `internal/agent/continuation_test.go`.
- Retry ancorado e persistência terminal: `internal/chat/interactor_test.go` e
  `internal/agent/service_stats_test.go`.
- Leitura limitada: `internal/chat/history_retry_parity_test.go` compara o
  loader real ao legado em 100, 500 e 1000 mensagens, com limites 2/3/10/50,
  resumos anteriores/posteriores e empate de timestamp. As regressões em
  `internal/database/message_retry_window_test.go` e
  `message_retry_boundary_test.go` cobrem isolamento, raiz, cancelamento,
  limites e plano indexado. `history_retry_window_test.go` cobre mídia e
  mensagens com papéis irregulares.
- Benchmark reproduzível da leitura SQLite, sem rede/provedor:
  `go test ./internal/database -run '^$' -bench '^BenchmarkLoadHistoryWindowThroughMessageAgainstFullHistory$' -benchmem -count=3`.
  A comparação é entre leitura integral seguida de corte e leitura ancorada;
  não mede o pipeline completo nem o primeiro token do provedor.
- Cancelamento e UX: `frontend/src/components/chat/ChatInput.test.tsx`,
  `ChatSessionView.test.tsx` e `frontend/src/lib/messageMenuItems.test.ts`.
- Configuração de perfil: `frontend/src/components/profiles/ProfileChatSection.test.tsx`.

### Avisos transitórios de limite

O aviso de `finishLimitReached` mantém o evento `chat:stream` para os consumidores
existentes, com `diagnostic: true`. Esse delta é apresentação, não conteúdo da
resposta: o controller não executa seu reset no buffer retomável e aguarda
`chat:done` para anexá-lo como segmento diagnóstico. A conclusão integral do
último segmento é preservada mesmo após o encerramento de uma iteração com tools.
Retry sem atividade e continuação posteriores nunca reutilizam esse aviso como
prefill. Evidências: `TestAgenticLoopRunner_FinishLimitReached` e a regressão
limite → retry sem atividade → continuação em `chatEventController.test.ts`.

Ao retomar uma conclusão que diverge da cronologia carregada, o frontend preserva
os segmentos literalmente. Só desconta a base do texto visual quando essa base
estiver representada por texto integral ou concatenação desde uma fronteira de
segmentos não diagnósticos; caso contrário, exibe a base e o novo delta.

## Riscos

- **Duplicação de conteúdo**: retomar pode duplicar trechos se o prefill não for tratado de forma idempotente.
- **Ordem e concorrência**: múltiplas superfícies por conversa (AEP-0057) exigem correlação correta por `conversationId`/`turnId`.
- **Providers divergentes**: “OpenAI-compatible” varia muito; algumas implementações não suportam prefill com thinking.
- **UX de `Esc`**: precisa respeitar prioridade e escopo. O `Esc` só cancela a geração com o foco no campo de edição; em outros focos, devolve o foco ao input sem cancelar, preservando o fechamento de menus de contexto e a guarda de modal aberto (Issue #202).

## Critérios de aceitação

- [x] Requests normais nunca enviam `assistant prefill` acidental.
- [x] Falhas sem conteúdo ou efeitos podem ser recuperadas automaticamente;
  parcial observado é preservado sem repetição automática insegura.
- [x] Recuperação de texto parcial com checkpoint antes da chamada seguinte,
  orçamento por chamada e recusa de ferramentas na retomada. Evidências em
  `internal/agent/text_recovery_test.go` e `internal/llm/text_recovery_test.go`.
  O fechamento com sufixo real da continuação manual é coberto por
  `TestExecutionWriterContinuationPreservesReasoningThroughRuntime`.
- [x] Após falha/cancelamento, “Continuar resposta” usa prefill quando
  suportado ou fallback por mensagem de usuário (Issue #124).
- [x] “Cancelar geração” funciona por botão/menu e por `Esc` somente com foco
  no campo de edição, preservando menus e modais (Issue #202).
- [x] Cancelamento interrompe somente a geração atual, sem limpar a fila.
- [x] Perfis expõem opções com i18n em pt-BR, en e es.
- [x] O frontend renderiza somente mensagem/placeholder persistido e emitido
  pelo backend com `messageId` canônico.
- [x] A suíte cobre recuperação, continuação, cancelamento e configuração.
