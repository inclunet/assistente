# AEP-0104 — Tool invocations como ledger canônico

**Status:** In Progress — ledger concluído; isolamento por execução do chat em implementação (AEP-0116)

## Extensão de identidade por execução do chat (2026-10-31)

O mantenedor definiu no AEP-0116 que retry substitui a execução apresentada e
preserva a anterior no backend. `attempt` do ledger continua sendo tentativa
da ferramenta; não identifica uma nova resposta ao mesmo turno. A v44 prepara
`chat_execution_id` nullable, com vínculo imutável e validado ao turno/conversa/
usuário. Legado não recebe execução inferida. A seleção e os produtores foram ativados em recortes após o schema.
A deduplicação de novas chamadas respeita execução + call ID, e as
rodadas, execução + iteração. Argumentos/resultados continuam somente no ledger.

Evidências da v44: `internal/database/migration_chat_execution_content.go` e
`TestExecutionContentSchemaScopesInvocationsAndKeepsTerminalResults`, no
[PR #978](https://github.com/inclunet/assistente/pull/978).

Evidências da ativação: `TestInvocationWriterScopesAttemptsAndAllowsLateResult`
e `TestExecutionWriterNativeCallsRetryAndReferencedMedia`. Tentativa de ferramenta
reinicia em cada execução; vínculos de mensagem não alteram execuções anteriores.
Resultados tardios de registros existentes permanecem aceitos, sem nova admissão
da execução encerrada. A prova final de composição com origens mistas e o cutover
do consumidor permanecem no AEP-0116; o status continua In Progress.

Em 01/11/2026, o lifecycle de persistência do ledger passou a compartilhar o
coordenador de mutações do projetor de chat (AEP-0116). Apenas a gravação e sua
reconciliação ficam sob a barreira; a execução da ferramenta permanece fora dela.
`TestStoragePublicationLedgerUsesSharedProjection` comprova publicação do registro
concluído junto dos buffers vivos, inclusive com origem que informa apenas o ID.
O transporte público e o cutover continuam pendentes; o status permanece In Progress.

**Classificação de falhas (25/10/2026):** falha de validação da origem ou criação do registro
no ledger antes de executar uma tool de chat retorna `unavailable` com código
`invocation_ledger_unavailable`, mantendo `Persisted=false` e zero efeitos.
Não é cancelamento pelo usuário nem prova de indisponibilidade do MCP.
O registro continua obrigatório, sem repetir automaticamente efeitos externos.
A decisão confirmada no AEP-0116 em 05/11/2026 substituiu a apresentação
transitória desta falha: o turno encerra com `persistence_error`, preserva o
parcial e não fabrica uma chamada sem registro. `chat:tool_end` ainda pode
transportar o código para consumidores operacionais, mas o visual usa somente
resumos do ledger. Em 07/11 foram removidos o formato transitório dos componentes
e seu diálogo específico. `invocationId` é a identidade visual e de detalhes;
`callId` não é globalmente único entre execuções. Evidências: testes de falha do
writer e do controller referenciados no AEP-0116 e regressões de colisão em
`ChatMessage.toolDialogs.test.tsx`.
Regressão WAL: `TestServiceLedgerContentionDoesNotExecuteAndRecoversOnce`.

(endurecido para bancos legados grandes: `hash_mismatch` é aviso de auditoria
não bloqueante e o `foreign_key_check` do cutover é escopado às tabelas
reconstruídas — ver D5, D9 e "Endurecimento da migração v18/v19")

## Correção de vínculos remanescentes (26/10/2026)

A inspeção somente de leitura encontrou 1.594 invocações de chat preexistentes
sem vínculos canônicos completos, recuperáveis pelas mensagens existentes.
A v18 não alcançou todas as linhas já presentes no ledger. A decisão é completar
esses vínculos na migração v39, antes de usar leituras diretas por `turn_id`.

- A migração percorre lotes de 256 IDs dentro de uma transação e altera somente
  `conversation_id` e `turn_id`; preserva IDs, conteúdo e timestamps.
- Usa o turno explícito existente; quando ausente, usa `chat_messages.turn_id`
  ou o ID da mensagem de origem, respeitando a resolução histórica. Confere
  usuário e conversa. Vínculo irrecuperável aborta a inicialização e reverte
  a migração inteira, sem registrar sua conclusão nem descartar dados.
- Índices `(user_id, origin_type, conversation_id)` e
  `(user_id, origin_type, turn_id, queued_at, id)` delimitam as leituras de
  estatísticas, hidratação e projeção. Hidratação e projeção deixam de resolver
  vínculos antigos em cada leitura; exportação e limpeza não mudam neste ajuste.
- Regressões: `migration_chat_tool_links_test.go` cobre preservação, repetição,
  lotes, isolamento e rollback; `TestCanonicalHistoryReadsUseScopedIndex`
  verifica os planos das consultas realmente executadas pelos dois leitores.
- Validação local: `go build`, `go vet`, testes de database/toolinvocations e
  janela/cronologia do App aprovados; lint do diff sem novos achados. Revisão
  independente `review_history_links`: três rodadas, um achado de fixtures
  corrigido, zero pendências. A paginação é lexicográfica por turno, horário e
  ID; regressão com 2.202 chamadas preserva conteúdo e ordem entre páginas.
- Verificação após instalação: confirmar aplicação da v39 e latências nos logs.
  O banco pessoal foi inspecionado somente para leitura, sem aplicar migração.

## Resumo

`tool_invocations` é o ledger técnico único para execuções de tools originadas
por chat, jobs, dry-run, catálogo e MCP. `chat_messages` contém somente conteúdo
conversacional; `job_runs` contém somente estado operacional.

A transição é finita e termina com a remoção física de `tool_calls` e
`tool_call_id` de `chat_messages`, de `role=tool` persistida, e das cópias
`tool_name`, `inputs` e `output` de `job_runs`. O contexto enviado ao LLM pode
conter `role=tool` apenas em memória durante o loop corrente.

## Motivação

O contrato da AEP-0063 separou mensagens e execuções, mas o baseline anterior
à implementação mantinha três fontes parciais:

- `chat_messages.tool_calls`, `chat_messages.tool_call_id` e linhas
  `role=tool`;
- `tool_invocations`, já preferida no caminho feliz;
- `job_runs.tool_name`, `job_runs.inputs` e `job_runs.output`.

Timeline, eventos, sumarização, estatísticas, retenção e portabilidade ainda
reconstroem ou duplicam a mesma execução. Isso aumenta payload, permite
divergência e torna a retenção perigosa.

## Invariantes

1. Toda execução persistível possui exatamente uma identidade em
   `tool_invocations`.
2. Falha ao persistir no ledger fecha a execução de chat; nunca autoriza gravar
   resultado em mensagem.
3. `chat_messages.role` persistida admite somente `user`, `assistant` e
   `system`.
4. Mensagens assistant intermediárias podem guardar fala e reasoning, mas não
   chamadas ou resultados técnicos.
5. A UI recebe uma projeção leve por `invocationId`; detalhes integrais são
   carregados em lote e sob demanda.
6. `job_run_events` permanece como timeline operacional. Definições de `jobs`
   mantêm tool e inputs porque representam configuração, não uma execução.
7. Compatibilidade de banco/import é uma etapa finita; estado canônico não
   consulta nem interpreta legado.
8. Toda consulta e cache de detalhes é escopado por usuário e origem.

## Decisões

### D1 — Identidade, ownership e vínculo de chat

`tool_invocations` ganha `conversation_id` e `turn_id` opcionais e indexados.
Para origem `chat`, ambos são obrigatórios após o backfill e pertencem à mesma
conversa do usuário. `origin_id` continua disponível para origens genéricas e
para a transição, mas não é a única forma de retenção de chat.

Cada linha preserva `tool_call_id`, `tool_catalog_id`, status, tentativas,
timestamps, input/output técnico e snapshot exibível redigido. Catálogo
archival é determinístico, indisponível para execução e existe apenas para
preservar identidade histórica quando a entrada original não pode ser
resolvida.

A resolução `nome -> tool_catalog_id` roda a CADA invocação (chat e jobs) e,
sob carga de jobs, o `SELECT` correspondente vira o maior ofensor de contenção
do writer SQLite (observado até ~80s e `context deadline exceeded`). O
`toolinvocations.DBRepository` mantém um cache em memória desse mapeamento,
alinhado à invariante 8 (escopo por usuário):

- chave composta `(user_id, nome)` — nenhuma entrada de um usuário é servida a
  outro;
- só entradas **positivas e não-archival** são cacheadas — o mapeamento é
  estável (upsert reusa o mesmo ID; detach preserva a linha), enquanto archival
  é placeholder que a ordenação suplanta quando a tool real aparece;
- "não encontrado" nunca é cacheado (tool nova resolve na próxima chamada);
- TTL curto (60s) limita a janela de staleness em eventos raros de
  exclusão+recriação de linha do catálogo.

### D2 — Projeção leve

Janela e `turnPatch` retornam `ToolInvocationSummary` em
`turnSegments[].toolInvocations`, contendo:

- `invocationId`, `callId`, nome, origem e status;
- duração e ordem da iteração;
- previews limitados em bytes UTF-8;
- `hasDetails` e `resultAvailability`.

Output integral, input integral e metadata técnica não fazem parte desses
payloads. A representação escalar `message.toolCalls` é removida; não existe
duplicação entre `toolCalls` e `turnSegments`.

A consolidação ordena rodadas pelo número de iteração (incluindo zero), não
por chave textual ou ID de chamada. Invocações sem fala associada continuam
entre as rodadas e antes da conclusão; chamadas paralelas mantêm a ordem
`queued_at,id` da projeção. A fala vinculada a uma rodada precede suas tools.
O registro final pode ter sido criado antes do loop: sem usage, a seleção
considera sua atualização persistida, não somente `created_at`. Textos legados
sem vínculo preservam sua ordem relativa antes da próxima fala vinculada; não
se fabricam timestamps ou mensagens para preencher informação ausente.

Evidências: regressões de `internal/chat/timeline_test.go`, leitura real em
`internal/app/db_chronology_test.go` e ordem do patch terminal em
`internal/agent/service_stats_test.go`. O contrato permanece **Done**; não há
alteração de schema nem nova representação persistida.

Para ACP, a resposta integral permanece em uma única mensagem. O snapshot de
apresentação do ledger preserva `assistant_message_id` e `acp_text_offset`
(posição em bytes UTF-8 do texto acumulado quando a atividade começou). A
projeção usa essas posições para intercalar texto e ferramentas no terminal
e na reabertura, sem copiar texto para o ledger nem reordenar pela hora de
conclusão. Zero é uma posição válida; ausência não significa zero. Posições
inválidas, fora da mensagem ou cortando UTF-8 seguem a consolidação genérica,
sem fabricar cronologia para dados antigos. O marcador ACP aponta para a
mensagem integral, não a classifica como fala intermediária de tool local.
Evidências: `TestACPCronologiaNoTerminalEReabertura`,
`TestACPTextPositionsValidaLimitesEUTF8` e `TestHistoricoPropagaPosicaoACP`.

### D3 — Detalhes batch/lazy

Atividades ACP também usam este ledger, como observações externas (`acp_agent`),
nunca como pedidos de execução. O handler serializa a gravação e aguarda sua
conclusão antes de construir o patch. Chamadas duplicadas no mesmo turno são
deduplicadas por identificador. A ausência de argumentos/resultado é explícita
(`unavailable`), sem payload fictício. Evidência:
`TestACPAtividadePersisteNoPatchEHistorico`; status **Done** mantido.

Um binding batch recebe no máximo 100 IDs e executa uma consulta por lote. O
backend revalida ownership em cada chamada:

- chat: usuário é dono da conversa vinculada;
- job: usuário é dono do `job_run`;
- catálogo/system: `user_id` da invocação precisa coincidir.

O frontend usa LRU somente em memória, com chave `userId+invocationId`, TTL e
limite agregado de bytes. Logout/troca de usuário limpa o cache; eventos
terminais e deleções invalidam entradas. Nenhum payload técnico é persistido no
browser.

### D4 — Portabilidade

O export v2 usa o bloco `toolInvocations` dentro da conversa e nunca serializa
`toolCalls` ou `toolCallId` em mensagens. Importações com `role=tool`,
`toolCalls` ou `toolCallId` embutidos em mensagens são rejeitadas: a
compatibilidade existiu somente durante a janela de migração de bancos e não é
um contrato permanente de portabilidade. Rich export renderiza a projeção
canônica.

### D5 — Máquina de estados de migração

O banco mantém estado explícito por conversa/run:

- `pending`: legado pode existir e o backfill não provou cobertura;
- `backfilled`: histórico foi representado e contagens/hashes conferem; a
  escrita de compatibilidade só termina no deploy da fase 3;
- `canonical`: leitores legados estão proibidos e o schema físico foi
  reconstruído.

Estados avançam monotonicamente quando o conjunto legado não muda. Durante a
janela transitória entre as fases 2 e 3, uma nova escrita legada invalida a
prova anterior: o recurso volta de `backfilled` para `pending` até o backfill
incremental conferir o novo conjunto. Ambiguidade, owner vazio, JSON inválido
sem representação segura ou perda real de linhas (`count_mismatch`) bloqueiam o
avanço e produzem diagnóstico sem payload.

**Divergência apenas de hash (`hash_mismatch`) é aviso de auditoria não
bloqueante.** Quando os dados estão presentes (contagens conferem) e só o hash
diverge, a reconciliação conclui o recurso (`backfilled`) preservando
`last_error_code='hash_mismatch'` para auditoria e emitindo um `warn` sem
payload. O motivo é estrutural: para invocações já existentes, o ledger contém
o dado autoritativo de runtime (envelope canônico `{"content":…}` ou output já
gravado), que legitimamente não coincide, por hash, com o output legado bruto
do recurso. Comparar `digestValue` (legado bruto) com `digestCanonicalOutput`
(ledger) é comparar representações normalizadas de formas diferentes, então a
divergência é sistemática e benigna. Manter esses recursos `pending` para
sempre travava a inicialização em bancos grandes com histórico. `count_mismatch`
e ambiguidade continuam bloqueando por representarem perda ou associação
duvidosa.

### D6 — Backfill retomável e idempotente

O backfill processa lotes transacionais e registra checkpoint. Para chat, casa
dados por usuário, conversa, turno, marcador assistant, `tool_call_id` e
iteração. Resultado `role=tool` íntegro prevalece sobre cópia embutida.
Não existe associação global somente por `tool_call_id`; identidade ou turno
ausente bloqueia a prova. Invocações já existentes são adotadas, nunca
duplicadas. Para jobs, a origem é `job_run` e o `origin_id` é o ID do run.
Checkpoint cujo recurso foi excluído é removido transacionalmente.

Cada item registra proveniência de migração, tamanho e hashes normalizados de
input/output. Reiniciar retoma somente itens pendentes; executar novamente após
conclusão é no-op. Enquanto a fase 3 não encerra os escritores legados, o boot
também executa a varredura idempotente depois do registro da v18; assim, dados
criados no intervalo entre os deploys 2 e 3 entram no ledger antes do corte.

### D7 — Escrita exclusiva

O deploy da fase 3 é o ponto exato em que termina qualquer dual-write:

- `ToolInvocationService` é dependência obrigatória de todo executor de tool;
  wiring sem ledger falha durante a montagem/inicialização;
- uma defesa runtime adicional falha antes de qualquer efeito caso uma
  instância inválida seja construída fora dos construtores;
- `AddToolResultMessage` sai do runtime;
- não são persistidos `role=tool`, `tool_calls` ou `tool_call_id`;
- MCP nativo resolve entrada normal ou archival e falha fechado quando não
  puder registrar;
- retries atualizam a tentativa no ledger.

Representações `role=tool` necessárias ao protocolo LLM são montadas em memória
e descartadas ao concluir o loop.

### D8 — Retenção e exclusão

Invocações de chat acompanham a conversa por `conversation_id` explícito.
Invocações de jobs acompanham o run. Deleção, clear, import e retenção usam
transação e ownership; não inferem vínculo por JSON de mensagem. A varredura de
órfãos usa esses vínculos.

### D9 — Cutover e rollback

Antes do rebuild final, o app cria backup SQLite consistente, verifica checksum
e espaço livre. O gate exige:

- zero itens `pending`;
- zero ambiguidades;
- zero linhas ou payloads técnicos sem representação integral no ledger;
- igualdade de contagens (perda de linhas = `count_mismatch` = bloqueio);
  divergência apenas de hash é aviso de auditoria e não bloqueia (ver D5);
- `integrity_check=ok` e `foreign_key_check` **escopado às tabelas
  reconstruídas pelo cutover** (`chat_messages` e `job_runs`).

O `foreign_key_check` é escopado de propósito: o cutover só reconstrói
`chat_messages` e `job_runs`, então um check GLOBAL abortaria por órfãos
PRÉ-EXISTENTES em tabelas não tocadas (ex.: `chat_tabs`→`conversations`,
`http_endpoints`→`http_agents`), problemas alheios ao ledger que travariam a
migração. `integrity_check` permanece global.

O rebuild usa shadow tables e `INSERT` explícito em uma transação, recria
índices e FTS, e valida um segundo boot idempotente. Após o drop, rollback
suportado significa restaurar o backup; recriar colunas vazias é proibido.

Compatibilidade AEP-0103 (2026-09-15): o rebuild operacional preserva também
`queued_at`, `root_origin_type`, `root_origin_id` e `provenance`, mantendo
`started_at` nullable para runs ainda na fila. O backfill histórico usa apenas
o `started_at` existente, sem inventar raiz causal. A regressão cobre esses
fatos e a reabertura dos bancos publicados; os gates e o backup acima continuam
obrigatórios.

### D10 — Observabilidade sem conteúdo sensível

Logs configuráveis `info`, `debug` e `trace`, escopados aos componentes do
ledger, registram fase, IDs locais, quantidade de linhas, bytes, duração,
estado e códigos de erro. Elevar o ledger não eleva o nível de outros
componentes. Nunca registram input, output, argumentos, conteúdo, credenciais
ou paths devolvidos por tools.

Métricas locais:

- `legacy_rows_remaining`, `backfill_ambiguous_total`;
- `backfill_rows`, `backfill_bytes`, `backfill_duration`;
- `canonical_cutover_blocked`;
- `timeline_query_count`, `timeline_latency`, `timeline_bytes`;
- `details_batch_size`, `details_latency`;
- `details_cache_hit`, `details_cache_miss`, `details_cache_eviction_bytes`;
- `invocation_persistence_failures`;
- `message_tool_payload_bytes`, que deve ser zero após a fase 3.

## Fases

### Fase 1 — Contrato, medição e governança

- [x] Registrar contrato, inventário, critérios e ordem de entrega.
- [x] Reabrir AEPs 0063 e 0078 como `In Progress`.
- [x] Manter AEP-0059 `In Progress` e registrar conteúdo pesado pendente.
- [x] Criar baseline reproduzível para 100/500/1000 mensagens e resultados de
      1 KiB/100 KiB/10 MiB.
- [x] Introduzir nível `trace` configurável e métricas locais sem payload.

### Fase 2 — Schema aditivo e backfill

- [x] Adicionar vínculos, previews estruturais sem valores, snapshot, estado e
      checkpoints (`tool_ledger_migration_states`).
- [x] Implementar catálogo archival indisponível e backfill de chat/jobs.
- [x] Cobrir fresh DB, releases 0.1.9–0.5.0, dois usuários, crash/restart,
      lotes, idempotência e constraints.

Evidências: migração v18, fixtures publicadas com chamada/resultado técnico,
testes `TestToolLedgerBackfill*`, `TestPublishedDatabase019*`,
`TestPublishedReleaseDatabases*`, `foreign_key_check`, `integrity_check` e
segundo boot sem duplicação. A AEP permanece `In Progress`: a fase 3 ainda
precisa encerrar a escrita de compatibilidade.

### Fase 3 — Escrita ledger-only

- [x] Remover fallbacks persistidos e fechar falhas de auditoria antes da
      execução; falha posterior de `Complete` nunca cria cópia em mensagens.
- [x] Cobrir local, MCP bridge/nativo, retry, timeout, cancel, canais e
      subagentes.

Evidências: runtime não chama `AddToolResultMessage`; execução sem repositório
ou sem `Create` falha antes do efeito; catálogo ausente gera entrada archival
user-scoped; MCP nativo não cria marcador técnico/fallback; retries recebem
`attempt` crescente; inserts de chat derivam `conversation_id` e `turn_id`
transacionalmente do owner. Testes em `internal/toolinvocations` e
`internal/agent` cobrem os caminhos, garantem previews sem valores e exercitam
o contador `tool_invocation_persistence_failures_total`.

Token stats contam iterações técnicas por `(conversation_id, turn_id,
model_iteration)` no ledger. A migração v20 materializa `model_iteration` e
`external` a partir do metadata já migrado, e os escritores mantêm ambos no
ledger. A contagem usa índices parciais por conversa/turno, sem interpretar
JSON nem consultar `chat_messages`. Por isso, iterações locais sem texto não
precisam criar uma linha `assistant` vazia nem qualquer marcador técnico em
`chat_messages`.

### Fase 4 — Consumidores canônicos

- [x] Migrar timeline, `turnPatch`, sumarização, token stats, busca, deleção,
      retenção e portabilidade.
- [x] Manter parser legado apenas durante o estado `pending`; removê-lo no
      cutover final.

Evidência: o gate user-scoped é resolvido em lote por conversa; timeline,
`turnPatch`, sumarização, estatísticas e a tool de histórico ignoram L1/L3
quando o checkpoint está `backfilled`. Exclusão usa os vínculos explícitos do
ledger. O export v2 grava `toolInvocations`, o import converte arquivos legados
antes de persistir e o roundtrip preserva payloads, IDs, tentativas e
ownership; HTML/PDF/Markdown projetam as invocações apenas durante o render.

### Fase 5 — Timeline leve e detalhes lazy

- [x] Entregar projeção única, binding batch user-scoped e cache LRU.
- [x] Cobrir offline, limites, invalidação, E2E e acessibilidade NVDA/teclado.

Evidência: janela e `turnPatch` transportam somente
`turnSegments[].toolInvocations`; `EnrichedMessage.toolCalls` e a consolidação
persistida paralela do frontend foram removidos. `GetToolInvocationDetails`
aceita até 100 IDs, faz uma consulta por lote e revalida ownership da conversa
ou run. O cache em memória usa chave `userId+invocationId`, TTL de cinco
minutos, LRU limitado a 4 MiB, coalescing e limpeza em logout, troca de usuário,
patch terminal e exclusão. Testes de projeção provam ausência de payload
integral, quantidade constante de queries e filtro entre usuários;
`ToolCallsSection` cobre carregamento sob demanda, teclado e axe, e o cenário
Playwright cobre prévia seguida de detalhe integral. A leitura usa SQLite local,
sem dependência de rede.

### Fase 6 — JobRun operacional

- [x] Ler detalhes por join com invocações.
- [x] Remover cópia técnica do run preservando eventos e resultado em memória
      para output map/emissão.

Evidência: `NewJobExecutor` rejeita montagem sem registry ou ledger, e
`executeTool` mantém defesa fail-closed sem chamar a tool. `LogRun` grava apenas
estado operacional, trigger, eventos, duração e erro; tool, input redigido e
output são hidratados em lote a partir de `tool_invocations` para consulta e
replay. Testes garantem zero efeito sem ledger, ausência de cópia técnica em
`job_runs` e roundtrip de detalhes exclusivamente pelo vínculo do ledger.

### Fase 7 — Cutover e remoção física

- [x] Executar gate, backup e rebuild.
- [x] Remover tipos, parsers, métodos, fallbacks e testes exclusivamente
      legados.
- [x] Marcar AEPs 0063 e 0078 como `Done`.
- [ ] Marcar AEP-0104 como `Done` após a composição e o cutover previstos no AEP-0116.

Evidência: a migração v19 só avança depois da reconciliação integral da v18,
cria backup SQLite com manifesto e SHA-256, reconstrói `chat_messages` e
`job_runs` com o schema emitido pelo GORM, recria FTS/índices, executa
`integrity_check`/`foreign_key_check` e promove checkpoints para `canonical`
na mesma transação. Fixtures 0.1.9–0.5.0 provam upgrade direto, restauração do
backup e segundo boot sem alteração. Modelos, repositories, timeline,
sumarização, estatísticas, histórico e portabilidade não contêm dual-read ou
dual-write; `CreateMessageWithContext` rejeita `role=tool`.

## Endurecimento da migração v18/v19 (bancos legados grandes)

Em bancos grandes de produção com histórico (evidência real: ~2,8 GB, ~9.264
recursos), o cutover travava a inicialização e deixava o usuário preso em
"Autenticação indisponível" (o `InitDatabase` abortava de forma fatal antes de
subir os serviços de auth). Duas causas, ambas benignas quanto à integridade
dos dados:

1. **`hash_mismatch` sistemático em recursos já migrados.** 9.103 recursos
   (9.052 `job_run` + 49 `conversation`) ficaram `pending` com
   `hash_mismatch`, todos com `legacy_rows == ledger_rows` — os dados FORAM
   migrados; só o hash divergia. A causa é comparar o hash do output legado
   bruto (`digestValue`) com o hash do output canônico/runtime do ledger
   (`digestCanonicalOutput`), representações normalizadas de formas diferentes
   (ver D5). Correção: `hash_mismatch` passou a ser terminal (`backfilled`)
   preservando `last_error_code` para auditoria e emitindo `warn`; o gate da
   v18 e o gate da v19 deixaram de bloquear por hash/digest. `count_mismatch`
   e ambiguidade continuam bloqueando.
2. **`foreign_key_check` GLOBAL abortando por órfãos alheios.** A validação da
   v19 achava 32 órfãos PRÉ-EXISTENTES em tabelas fora do cutover
   (`chat_tabs`→`conversations`, `http_endpoints`→`http_agents`). Correção: o
   `foreign_key_check` foi escopado às tabelas efetivamente reconstruídas
   (`chat_messages` e `job_runs`); `integrity_check` permanece global (ver D9).

Evidência (testes em `internal/database`):

- `TestToolLedgerBackfillDivergenciaDeHashConcluiSemSobrescreverLedger`:
  recurso só com `hash_mismatch` conclui (`backfilled`), preserva o código,
  não sobrescreve o ledger e não bloqueia o gate da v19.
- `TestToolLedgerBackfillCountMismatchContinuaBloqueando`: `count_mismatch`
  segue pendente e bloqueia o gate.
- `TestValidateCutoverIgnoraOrfaoEmTabelaNaoLedger` e
  `TestValidateCutoverFalhaComOrfaoEmTabelaDoCutover`: órfão em tabela
  não-ledger não aborta o cutover; órfão em `chat_messages`/`job_runs` ainda
  aborta.
- Fixtures publicadas (`TestPublishedReleaseDatabasesUpgradeDirectlyAndIdempotently`,
  `TestPublishedReleaseCutoverCreatesRestorableBackup`) permanecem verdes: nelas
  os hashes conferem e o cutover conclui como antes.

## Entrega em PRs empilhados

1. `arquitetura/tool-invocations-canonicas` sobre `main`;
2. `db/backfill-tool-invocations` sobre a branch 1;
3. `refactor/tool-write-ledger-only` sobre a branch 2;
4. `refactor/tool-read-projections` sobre a branch 3;
5. `frontend/tool-details-lazy` sobre a branch 4;
6. `refactor/job-run-ledger` sobre a branch 5;
7. `db/drop-legacy-tool-message-fields` sobre a branch 6.

Merge deve ocorrer nessa ordem. Após cada merge, o próximo PR pode ser
retargetado para `main`.

## Riscos

- Associação errada no backfill: ambiguidades bloqueiam cutover.
- Catálogo ausente: entrada archival preserva identidade, sem reabilitar tool.
- Retenção apagar histórico: vínculo explícito e delete transacional.
- Payload continuar pesado: preview limitado e detalhe lazy.
- Cache cruzar usuários: chave composta e limpeza de sessão.
- Sumarização mudar semântica: golden tests de `ContentForModel` e tokens.
- NVDA perder cronologia: um item por turno, controles nomeados e foco
  restaurado.
- Rebuild impedir downgrade: backup verificado é o rollback suportado.

## Critérios de aceitação

### Núcleo único de persistência

`Execute` (execução local) e `Record` (resultado externo) compartilham
`beginInvocation`/`finishInvocation` em `internal/toolinvocations/lifecycle.go`:
identidade e catálogo, validação de origem, criação, transição, projeções,
limites, finalização, remoção de órfãos e métricas usam uma implementação.
As entradas apenas adaptam pedido/resultado. Falha ao marcar execução local
como iniciada impede efeitos externos; para resultado já observado, tenta-se
completar o registro, sem executar a ferramenta.

O adaptador ACP em `internal/agent/agent_activity.go` fornece
`ExternalObservation` com catálogo archival isolado e apresentação saneada.
O núcleo não interpreta campos do protocolo ACP nem inventa input/output.
Evidência: `TestLifecycleSharedPersistenceFailures`,
`TestLifecycleExternalPersistenceSurvivesCancellation` e
`TestLifecycleRejectsMissingOriginForEveryEntry`, além das regressões ACP de
cronologia e reabertura do histórico. O status permanece **Done**.

Endurecimento da revisão: a resolução canônica usa nome+usuário sem consultar
um ID sugerido que não será utilizado. Execuções locais fazem pré-validação
fail-closed; observações já ocorridas dependem da validação transacional de
`Create`. A revalidação terminal usa o mesmo repositório e contrato de origem
(ID de mensagem ou turno), sem banco global. Consultas de schema dessa
validação também respeitam o prazo da operação. Metadados de observação são
limitados antes do parse e de qualquer escrita; falhas de início e limpeza
têm diagnóstico separado. Evidências adicionais em `lifecycle_test.go`:
`TestLifecycleObservationValidationBeforeDatabase`,
`TestLifecycleUsesRepositoryOriginContractWithoutGlobalDatabase`,
`TestLifecycleObservedResultSurvivesTransientPreflightFailure`,
`TestLifecycleStartAndCleanupFailuresAreBothCounted` e
`TestRepositoryOriginValidationBoundsSchemaQueries`.
`TestACPAtividadePersisteNoPatchEHistorico` verifica diretamente os campos
JSON persistidos de origem, posição, mensagem, iteração e duração.
O diagnóstico operacional de validação, catálogo, criação e limpeza é
registrado com etapa e identificadores antes da conversão para erro genérico
da UI; `TestLifecycleKeepsOperationalCauseOutOfPublicResult` verifica a
preservação da causa sem copiar os argumentos da tool para o log.

A criação de um catálogo archival ausente é parte da mesma transação de
`Repository.Create`, após validar a origem. O serviço resolve identidades
existentes sem escrever; a opção `ArchivalToolName` delega o catálogo novo
ao mesmo caminho de criação da invocação. Falha na origem ou no INSERT não
deixa catálogo novo órfão e não apaga catálogos pré-existentes.
`TestLifecycleArchivalCatalogRollsBackWithInvocation` e
`TestLifecycleArchivalCatalogAndInvocationCommitTogether` cobrem execução
local, MCP e observação externa, inclusive origem de outro usuário e falha
de INSERT após a criação do catálogo.

- [x] 100% do legado representado no ledger; ambiguidades iguais a zero.
- [x] Contagens iguais antes/depois; divergência apenas de hash é registrada
      como aviso de auditoria (`hash_mismatch`), não bloqueia (ver D5).
- [x] `integrity_check=ok`, `foreign_key_check` das tabelas reconstruídas
      (`chat_messages`, `job_runs`) vazio e segundo boot no-op.
- [x] Todos os fluxos novos persistem somente no ledger.
- [x] Estado `canonical` executa zero consultas/parsers legados.
- [x] Janela usa quantidade constante de queries; detalhes usam uma query por
      lote de até 100 IDs e índice user+origem.
- [x] Janela/patch não incluem output integral e p95 de bytes não ultrapassa o
      baseline sem tools + 2 KiB por invocação.
- [x] p95 de janela não piora mais de 20% e respeita orçamento registrado pelo
      benchmark da fase 1.
- [x] Frontend mantém uma representação persistida por segmentos.
- [x] Axe sem violações; teclado, foco e roteiro NVDA validados.
- [x] Timeline e detalhes persistidos funcionam offline.
- [x] Logs e métricas não contêm payload ou segredo.
- [x] Não resta dual-read, dual-write, campo físico ou fallback legado.

## Relações

Evolui as AEPs 0047, 0059, 0063, 0074-B e 0078. Preserva os contratos das
AEPs 0040, 0068, 0071, 0076, 0098 e 0102.

## Evidência de desempenho da projeção (#776, 18/11/2026)

O benchmark `BenchmarkToolSummaryProjection` mede o repositório de produção
em SQLite em disco, com 1.000/100.000 invocações e janela fixa de 20 resumos.
O benchmark opcional `BenchmarkToolSummaryProjectionReadOnly` mede banco
existente sem migração ou escritas SQL (WAL/SHM e locks ainda podem ser usados
pelo SQLite para coordenar leitores). A amostra real retornou 180 resumos com
média de 7,000 ms e p95 de 8,817 ms; a sintética maior teve p95 de 2,708 ms.
Método, reprodução e limites: `docs/operations/tool-summary-performance.md`.
Os planos e o isolamento continuam cobertos pelos testes da correção v39.
Esta evidência conclui a medição pendente da projeção, não as fases restantes
do AEP; o status geral permanece In Progress.

Os padrões do ledger são independentes da entrega ao modelo. Input usa 64 KiB para os argumentos de auditoria, output usa 100 KiB para preservar o histórico de resultados, erros usam 8 KiB para diagnóstico e display usa 32 KiB para apresentação dos argumentos. Sinais de segurança e apresentação de busca são metadados separados. Para write_file acima de 64 KiB, a cópia registra a omissão e o tamanho dos argumentos. A saída registra o resultado da escrita.
