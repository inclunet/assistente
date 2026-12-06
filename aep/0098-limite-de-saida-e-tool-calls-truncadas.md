# AEP-0098 — Limite de saída e tool calls truncadas

**Status:** Done — fluxo, diagnóstico autoritativo e regressões entregues

## Resumo

Propagar o motivo de término de geração dos providers até o loop agêntico e
tratar `max_tokens`/`max_output_tokens` como um desfecho distinto de sucesso,
erro de transporte e JSON originalmente inválido.

Quando o limite interromper uma resposta com tool calls locais, nenhuma chamada
daquela geração será executada. O loop poderá pedir uma única reformulação em
operações menores, antes de qualquer efeito colateral. Se o limite se repetir,
ou se a geração contiver somente texto parcial, o turno terminará como
`output_limit`, preservará o texto produzido e oferecerá continuação explícita.

Esta AEP implementa a fase 5 da AEP-0096 e complementa as AEPs 0039, 0064 e
0071.

## Motivação

O protocolo atual usa o tipo de callback para inferir o término:
`OnToolCalls` significa continuar o loop e `OnDone` significa sucesso. Os
providers, porém, já recebem motivos mais precisos, como `length`,
`max_tokens`, `MAX_TOKENS`, `max_output_tokens` e `tool_use`, mas descartam essa
informação antes de chegar ao handler.

Com isso, argumentos JSON cortados pelo limite de saída chegam ao executor como
se o modelo tivesse produzido um documento completo. O executor os classifica
corretamente como `invalid_args`, mas tarde demais: o harness não consegue
distinguir um erro de autoria do modelo de uma interrupção imposta pelo budget.
Além de gerar diagnóstico enganoso, um lote parcialmente gerado pode misturar
chamadas completas e incompletas; executar apenas a parte aparentemente válida
criaria efeitos parciais não pretendidos.

Elevar indiscriminadamente `max_tokens` não resolve tarefas de tamanho
arbitrário e apenas desloca o limite. Agentes de código precisam decompor
operações grandes em leituras, patches e escritas menores.

## Decisões

### D1 — Motivo de término normalizado e provider-agnostic

O pacote `internal/llm` define um motivo normalizado de término, no mínimo:

- `stop`: conclusão natural;
- `tool_calls`: o modelo encerrou para solicitar tools;
- `max_tokens`: o limite configurado de saída foi atingido;
- `content_filter`: bloqueio de segurança/conteúdo;
- `cancelled`: cancelamento reportado pelo provider;
- `other`: término conhecido, mas sem categoria operacional específica;
- vazio: provider não informou um motivo.

Cada adapter traduz o vocabulário nativo para esse contrato. O valor bruto pode
ser usado em log e teste do adapter, mas decisões do loop usam somente o motivo
normalizado.

A propagação ocorre por uma capability opcional de handler, invocada antes do
callback terminal existente. Isso preserva compatibilidade com handlers de
integrações e testes que implementam apenas `StreamHandler`, sem voltar a
inferir provider, modelo ou endpoint.

### D2 — Um lote interrompido é atômico antes de efeitos locais

Se o motivo for `max_tokens` e houver uma ou mais tool calls locais:

1. nenhuma chamada do lote é executada;
2. nenhuma `tool_invocation` daquele lote é persistida como execução;
3. o loop descarta os argumentos incompletos;
4. uma única mensagem de controle, não persistida como fala do usuário, pede ao
   modelo que refaça a operação em chamadas menores e JSON completo;
5. a tentativa consome uma iteração normal do loop.

Na reformulação, o modelo recebe orientação para preservar operações anteriores e usar edições incrementais disponíveis no conector quando equivalentes ao pedido. Uma criação ou substituição integral não deve ser repetida em fragmentos. Se o conector não oferecer uma sequência equivalente ou se a operação precisar ser atômica, a orientação é explicar a limitação sem reenviar o mesmo conteúdo grande. O teste `TestRunAgenticLoop_MaxTokensBloqueiaToolEReformulaUmaVez` verifica o descarte do lote misto no executor e no ledger e a execução única da chamada reformulada.

A regra vale mesmo quando alguns argumentos do lote parecem JSON válido. O
motivo de término informa que a geração como um todo não foi concluída; executar
um prefixo criaria commit parcial de intenção.

Não há retry cego: a recuperação só ocorre quando o provider informou
explicitamente o limite, antes de qualquer efeito, e no máximo uma vez por
turno. Um segundo limite encerra o turno.

### D3 — JSON inválido continua sendo erro de argumentos quando não houve limite

Uma tool call terminada normalmente com JSON malformado continua passando pelo
executor e recebendo `ErrorKindInvalidArgs`. O harness não atribui truncamento
ao provider sem evidência no stop reason.

Assim, os dois casos ficam observavelmente distintos:

- término normal + JSON inválido: erro de argumentos produzido pelo modelo;
- `max_tokens` + tool call: geração truncada, bloqueada antes do executor.

### D4 — Texto parcial termina de forma explícita

Quando `max_tokens` ocorrer sem tool calls locais, o conteúdo parcial é
preservado e o evento terminal usa `reason: "output_limit"`. A interface anuncia
que **o provedor informou** ter atingido o limite e mantém a ação de continuação
explícita da AEP-0064. O harness não afirma, pela extensão do texto visível, que
houve truncamento comprovado: reasoning/hidden tokens também podem consumir o
budget de saída.

O harness não continua texto automaticamente. Prefill, fallback de continuação,
duplicação de conteúdo e cancelamento já têm contrato próprio na AEP-0064; o
limite de saída apenas torna esse estado detectável e acionável.

No protocolo delta da issue #693, o backend descarrega qualquer lote pendente
antes de emitir `chat:done.reason="output_limit"`. O patch terminal continua
autoritativo e o texto parcial não depende de um evento cumulativo final.

Em Chat Completions, o diagnóstico de limite registra o esforço efetivamente
serializado após ajustes de compatibilidade e o teto de saída. `omitted` indica
campo ausente e `custom` preserva a privacidade de valores livres. O registro
não atesta que o servidor aplicou o esforço. `TestChatCompletionsReasoningParameterOnWire`
confere a serialização do esforço e do limite total.

### D5 — Mapeamento mínimo por transporte

- OpenAI Chat Completions: `length` → `max_tokens`; `tool_calls` e `stop`
  preservam sua semântica.
- OpenAI Responses: evento `response.incomplete` com
  `max_output_tokens` → `max_tokens`; `content_filter` →
  `content_filter`.
- Anthropic: `max_tokens` → `max_tokens`; `tool_use` → `tool_calls`;
  `end_turn` e `stop_sequence` → `stop`.
- Google: `MAX_TOKENS` → `max_tokens`; `STOP` → `stop`; bloqueios →
  `content_filter`; `MALFORMED_FUNCTION_CALL` permanece término `other`, sem
  fingir que houve truncamento.
- ACP: `max_tokens` → `max_tokens`; `end_turn` → `stop`; demais motivos são
  normalizados sem alterar a regra de que pedidos já aceitos pelo agente não são
  repetidos automaticamente.

### D6 — Observabilidade sem persistir payload truncado

Logs e eventos terminais registram motivo normalizado, motivo bruto quando
disponível, provider/modelo, limite efetivamente solicitado, usage de output e
reasoning quando reportada e tamanho em bytes do texto visível. O loop agêntico
usa `chat:done`; o fluxo simples usa o `chat:stream` terminal. O diagnóstico
nunca inclui o conteúdo da resposta nem argumentos potencialmente grandes ou
incompletos.

Ausência de stop reason ou usage permanece ausência no `FinishInfo`; não vira
`max_tokens` nem zero reportado. Nos transports OpenAI, um stream que termina
sem motivo e sem tool calls usa essa própria ausência para emitir o erro
`streaming_interrupted`, sem inventar um motivo normalizado. Motivos brutos
futuros são preservados e normalizados como `other` até decisão explícita.

`chat:done.reason` passa a admitir `output_limit`. Esse desfecho não é erro de
transporte e não dispara retry automático de streaming.

## Fases

1. **Contrato — entregue**
   - criar o motivo normalizado e a capability de handler;
   - cobrir normalização com testes unitários.
2. **Adapters — entregue**
   - propagar o motivo em OpenAI Chat Completions, OpenAI Responses,
     Anthropic, Google e ACP;
   - adicionar regressões para os valores nativos de limite.
3. **Loop agêntico — entregue**
   - bloquear atomicamente lotes truncados;
   - permitir uma reformulação orientada a fatiamento;
   - encerrar repetições como `output_limit`.
4. **Desfecho e interface — entregue**
   - propagar `output_limit` em `chat:done`;
   - anunciar o estado e manter disponível a continuação explícita.
5. **Validação — entregue**
   - executar suites backend e frontend;
   - validar que JSON inválido sem stop reason continua no caminho
     `invalid_args`.

## Riscos

- **Provider OpenAI omite o motivo:** desde a correção da issue #731, os
  transports Chat Completions e Responses tratam stream sem `finish_reason` e
  sem tool calls como `streaming_interrupted`, em vez de `OnDone` silencioso.
  O fluxo simples entrega o código no campo `error` do evento `chat:stream`; o
  loop agêntico, no campo `errorMessage` de `chat:done`. O motivo normalizado
  continua ausente.
- **Tool call aparentemente completa em lote truncado:** será descartada para
  preservar atomicidade. O custo é repetir geração, sem repetir efeitos.
- **Modelo ignora a orientação de fatiamento:** apenas uma reformulação é
  permitida; depois o turno termina de forma explícita.
- **Texto parcial duplicado na continuação:** continua sob as regras e limites da
  AEP-0064, não por retry automático desta AEP.
- **Vocabulários futuros de provider:** mapeiam para `other` até receberem
  decisão explícita; não usam heurística por URL, marca ou modelo.

## Critérios de aceitação

Não existe pacote `internal/tools/outputlimit` no HEAD. A implementação real
está distribuída entre `internal/llm/finish_reason.go`, os adapters de
`internal/llm`, `internal/agent/agentic_loop.go` e o controller frontend.

- [x] O motivo de término chega dos cinco transports ao handler.
- [x] `max_tokens` é normalizado sem heurística por provider, URL ou modelo.
- [x] Nenhuma tool local de um lote interrompido é executada ou persistida.
- [x] Há no máximo uma reformulação automática, orientada a operações menores.
- [x] Um segundo limite encerra o turno como `output_limit`.
- [x] Texto parcial é preservado e a continuação explícita permanece disponível.
- [x] Adicionar regressão focada comprovando que JSON malformado sem
  `max_tokens` continua classificado como `invalid_args`.
- [x] Frontend anuncia `output_limit` sem tratá-lo como erro de transporte.
- [x] Testes Go e Vitest cobrem os caminhos críticos.

Evidências:

- normalização/provider adapters:
  `internal/llm/finish_reason_test.go` e testes dos providers;
- atomicidade, uma reformulação e segundo limite:
  `internal/agent/agentic_loop_test.go`;
- classificação genérica de `invalid_args`:
  `internal/tools/executor_test.go` e regressão do loop sem stop reason em
  `internal/agent/agentic_loop_test.go`;
- `chat:done.reason=output_limit`:
  `internal/core/ports/chat_events.go` e testes do agentic loop;
- anúncio e tratamento frontend:
  `frontend/src/services/chatEventController.test.ts`.
- diagnóstico de provider/modelo/limite/usage/tamanho:
  testes dos transports em `internal/llm` e
  `internal/agent/service_stats_test.go`.


## Regressão de argumentos finais em Responses (18/11/2026)

O adapter compartilhado por OpenAI Responses e ChatGPT usa os argumentos de
`response.function_call_arguments.done` ao finalizar uma chamada local. Esse
snapshot final substitui os deltas acumulados; não é concatenado nem reconstruído.
Argumentos finais inválidos ou vazios continuam sujeitos à validação do executor,
sem fallback para deltas aparentemente válidos. O motivo terminal da resposta
continua autoritativo: receber argumentos completos não libera um lote interrompido
por limite de saída.

Evidência: `TestResponsesUsesFinalFunctionArguments` cobre ambos os provedores,
identidade da chamada, deltas completos/ausentes/parciais/divergentes, argumentos
finais inválidos/vazios e o lifecycle até `response.completed`. As provas do loop
sobre limites de saída e rejeição de JSON inválido permanecem vigentes. Status Done.
