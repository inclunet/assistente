AEP-0116 (15/11/2026): sincronização na toolbar e decisão acessível para conteúdo protegido; testes em `ChatTimelineRecovery.test.tsx`, validação real com NVDA pendente. Status **Done** mantido.

AEP-0118: índice no banco, criação/importação em pasta explícita e gestão
acessível da lista entregues nos PRs #1090/#1091; CI completo aprovado. **Done**.
AEP-0103: navegação entre guias de Configurações via mapa contextual; F2/Delete da lista usam catálogo v46 e modal proprietário; **In Progress**.


AEP-0116 (14/11/2026): cadeia recolhida ao fim do streaming sem interromper leitura ou foco; indicador decorativo oculto de leitores de tela. Testes em `ChatMessage.test.tsx`; validação real com NVDA pendente. Status **Done** mantido.

AEP-0103 (09/11/2026): menus de opções e lista do workspace preservam foco na renomeação e na navegação posterior; retorno único e Escape cobertos por regressões (#1062). Status **In Progress**. Evidências em `docs/operations/intermittent-polling-focus-1062.md`.

AEP-0103 (09/11/2026): Menu, MenuButton e Modal compartilham retorno adiado que preserva nova navegação e o modal ativo, permitindo retorno ao seu compositor sem atravessar a stack; eliminados a restauração dupla do MenuButton e o timer de fechamento do hook, com contraprovas (#1062). Status **In Progress**. Evidências em `docs/operations/intermittent-polling-focus-1062.md`; incidentes históricos continuam em investigação.

AEP-0103 (09/11/2026): 14 provas de lifecycle usam a montagem produtiva; retiradas duas entradas intermediárias e helper exclusivo dos testes. Garantias de autenticação, concorrência e shutdown preservadas (#1008). Status **In Progress**. Evidências em `docs/operations/ci-test-cost.md`.

AEP-0040 / AEP-0116 (08/11/2026): provas de envio e áudio reutilizam schema vazio em bancos privados, sem alterar dados/assertions ou migrações; medições em `docs/operations/ci-test-cost.md` (#1008). Status **Accepted** / **Done** preservados.

AEP-0114 (08/11/2026): prova da borda Wails observa orçamento real de prévia sem repetir a espera de 16 s, preservada no serviço; contraprova detecta teto indevido. Status **Done** (#1008).

AEP-0103 (08/11/2026): sete provas de catálogo usam produto real com preparo menor; worker, jobs e restart mantêm provas próprias. Medições e mapa de garantias em `docs/operations/ci-test-cost.md` (#1008). Status **In Progress**.

AEP-0103 (08/11/2026): provas frontend de lógica/DTO sem DOM usam Node; interface, foco, teclado e axe preservam jsdom. Mesmo inventário e assertions, medições em `docs/operations/ci-test-cost.md` (#1008). Status **In Progress**.

AEP-0103 (08/11/2026): a prova de revisão ABA adota a aquisição central do writer, preservando duas escritas concorrentes e todas as assertions. Corrige falha comprovada de contenção da fixture (#1008); status **In Progress**. Evidências em `docs/operations/ci-test-cost.md`.

AEP-0074-B (13/11/2026): compactação incremental em lotes cooperativos, checkpoint passivo e retomada no coordenador; validação real pendente. Status **In Progress**.

AEP-0074-B (08/11/2026): compactação restaura a política de espera da conexão antes de devolvê-la ao pool; regressões reais de sucesso, limiar, erro, cancelamento e falha de cleanup. Status **In Progress**, sem promover aceites das extensões.

AEP-0047 / AEP-0116 (08/11/2026): provas de portabilidade reutilizam apenas o schema produtivo, preservando isolamento, importação e rollback reais; medições em `docs/operations/ci-test-cost.md` (#1008). Status permanecem **In Progress** / **Done**, respectivamente.

AEP-0103 (08/11/2026): retorno adiado do Modal preserva nova aquisição de foco, mantendo o retorno padrão. Regressão determinística; causa da intermitência E2E continua sob investigação (#1008). Status **In Progress**.

AEP-0103 (08/11/2026): preparo das fixtures manuais do Deck compartilhado; ativação real e provas de edição preservadas (issue #1008). Status **In Progress**. Medições em `docs/operations/ci-test-cost.md`.

AEP-0103 (08/11/2026): cadastro externo usa aquisição cancelável do writer pela política SQLite central, preservando auditoria atômica e bootstrap único; regressão de contenção real. Status **In Progress**.

AEP-0103 (08/11/2026): fixtures de execução contextual usam banco isolado e projeção real sem repetir edições confirmadas na preparação (issue #1008); garantias de execução e testes de edição preservados. Status global **In Progress**. Medições em `docs/operations/ci-test-cost.md`.

AEP-0103 (08/11/2026): comparação de datas persistidas corrige falso conflito de configuração, preservando CAS e status global In Progress.

AEP-0116 (08/11/2026): **Done — escopo implementado e critérios locais verificados; entrega sujeita aos gates do PR #1040**. Limites históricos preservados; custo adicional da primeira abertura documentado. CI e review sem pendências continuam obrigatórios antes de entregar o PR como pronto.

AEP-0116 (07/11/2026): leitura limitada unifica seleção, orçamento e payload;
contagem de filhos projeta apenas identidade/escopo. Critérios funcionais,
payload e alocações atendidos; tempo da abertura ainda pendente. **In Progress**.
As notas anteriores abaixo preservam o histórico dos recortes.

AEP-0084 (07/11/2026): fixture de serialização encerra o turno antes da resposta
terminal, com regressão determinística e controle de sobreposição real. Status
permanece In Progress; testes ACP são executados apenas no CI remoto.

AEP-0116: retirada da reconstrução visual legada implementada e validada localmente. Controlador e
store ficam operacionais; editor consulta conclusão canônica. Transferência de
intermediárias é atômica; continuação exige conteúdo salvo; exclusão invalida
apresentações montadas. Falha no ledger encerra o turno com erro de persistência, conforme decisão
do mantenedor; revisão local aprovada, CI e review remotos pendentes. **In Progress**.

PR #1023: primeira rodada Copilot corrigida com provas de cronologia após falha
do ledger, seleção durante Begin/Take e tradução do erro no editor. Inventário
de logs atualizado pela remoção de três formatos; revisão local revalidada.

AEP-0116: identidade preservada também no fim do raciocínio e em snapshots
com múltiplas respostas; orçamento e rollback mantêm descritores em uso.
Regressões pelo handler e por Open/coleta/Refresh. Status: **In Progress**.

AEP-0116: revisão do consumidor canônico mantém cópia de respostas terminais
não persistidas no protocolo de comandos, com autorização da janela e revisão
exata; contagem de filhos limitada aos pais selecionados. Acesso a threads de
fontes intermediárias consolidadas continua pendente, assim como retirada dos
reducers legados e gates finais. Status: **In Progress**.

**AEP-0112 — diagnóstico OAuth (28/10/2026 e 21/12/2026): In Progress.**
Contrato base aceito em 05/10 preservado. As extensões registram etapa, causa segura,
status HTTP, código OAuth controlado e escopos PKCE ausentes sem copiar dados
remotos; testes cobrem sigilo e política de rotação.
Identificação da causa em uma nova ocorrência real permanece pendente.

**AEP-0020 — isolamento de falhas de chamadas MCP (28/10/2026): In Progress.**
Bridge reutiliza a classificação tipada de sessão: timeout/cancelamento de uma
chamada e erros textuais de domínio não desconectam o servidor. Testes com SDK
em memória preservam ferramentas e comprovam sinalização de fechamento real.
Aceite em sessão real e extensões pendentes do AEP permanecem em aberto.

**AEP-0103 / extensão AEP-0074 — teclado e shutdown (26/10/2026): In Progress.**
Leituras do mapa são serializadas e agrupadas sem adiar invalidações; cancelamento
explícito da manutenção não gera falso erro nem recuo. Deadlines e erros reais
continuam visíveis. Regressões no controller e coordinator/adapters/pass;
aceite em sessão real e demais critérios existentes permanecem pendentes.

**AEP-0104 — correção dos vínculos remanescentes (26/10/2026): Done.**
Migração v39 preserva registros e completa vínculos recuperáveis; hidratação e
projeção passam a consultar diretamente turnos com índices por usuário/origem.
Build/vet, testes focados e revisão independente aprovados. Verificação de
latências após instalação pendente; o banco pessoal não foi alterado.

# AEP — Assistente Enhancement Proposals

AEP-0116 (14/11/2026): reabertura após fechar última janela aceita nova época sem perder conteúdo protegido; testes de cliente e remontagem cobrem o ciclo e as corridas. Status **Done** mantido.

AEP-0116 (14/11/2026): histórico abre com cadeia recolhida, inclusive na leitura; expansão explícita é preservada. Evidências em `ChatMessage.test.tsx` e `chat-chronology.spec.ts`; validação com NVDA pendente. Status **Done** mantido.

**AEP-0074 — varredura de órfãos por páginas (26/10/2026): In Progress.**
Índice v38 por usuário/origem/ID e cursor em memória limitam os registros
examinados por passagem, mesmo sem órfãos; avanço só após commit, retorno ao
início ao concluir o ciclo, detach limitado e FKs preservados. Regressões em
`TestOrphanScanBoundsHealthyPagesAndRevisitsEarlierIDs` e
`TestOrphanScanIndexMigrationAndKeysetPlan` e
`TestOrphanScanActualBatchPlansAndRollback`. Qualificação no banco instalado
após deploy permanece pendente.

**AEP-0074-B — exclusão por lote (25/10/2026): In Progress.** Migração v37
indexa `(user_id, id)` em `job_runs` para evitar varredura do histórico no DELETE.
Plano SQL, FKs e recuperação sob writer WAL têm regressões; falta qualificação
após deploy. O escopo original do AEP-0104 foi concluído: falha ao validar a origem/criar o registro é
`unavailable`, não cancelamento; o registro obrigatório é preservado.


**AEP-0074 — acesso ao histórico de jobs (24/10/2026): In Progress.**
Seleção por idade sem ordenação global antes do lote e migração aditiva v36
para localizar filhos de invocações por pai e usuário. Regressões verificam
os planos SQL produtivos, continuidade da limpeza, isolamento, upgrade e FKs.
Sem novo coordenador ou política; qualificação no banco carregado pendente.
O escopo legado está concluído; o status global do AEP-0074-B é In Progress.

**AEP-0103 — recuperação após atualização de catálogo (18/10/2026): In Progress.**
Correção da retomada de hot-swap incompleto, sem reutilizar catálogo revogado
nem dispensar autenticação/preflight. Diagnóstico diferencia o estado do runtime
e preserva causa tipada de storage. Aceite em sessão longa permanece pendente.
O bootstrap reconcilia confirmações expiradas/obsoletas da própria sessão pelo
contrato existente, sem reaplicar alterações nem ignorar pendências de terceiros.
Revisão de 19/10 cobre troca de workspace durante desmontagem temporária:
o callback reconstrói a sessão atual sob a barreira, sem reutilizar ticket antigo
nem montar comandos após logout. Aceites manuais permanecem pendentes.

**AEP-0103 / extensão AEP-0074 — recuo sob contenção (16/10/2026): In Progress.**
Falhas na limpeza/compactação adiam somente a retenção por 30s até 5min,
preservando heartbeat, outbox e recuperação. Regressões determinísticas em
`retention_backoff_test.go` e `command_maintenance_backoff_test.go`; aceite
no banco real pendente. AEP-0074 legado permanece Done.

**AEP-0103 / AEP-0104 / extensão AEP-0074 — limpeza limitada do ledger
(24/10/2026): In Progress.** Retenção de invocações órfãs agora usa lotes por
usuário para pais e filhos, e adquire o writer antes de ler/excluir; mantém
atomicidade do detach final, isolamento e fail-closed do ledger. Testes cobrem
progresso e isolamento; validação da contenção no banco carregado após deploy
permanece pendente.

**Proposta de migração experimental do driver, associada à AEP-0074
(16/10/2026): Deprecated.** O AEP de retenção não foi abandonado.
Abandonada por decisão do mantenedor após falha de integridade no adaptador
GORM candidato. Glebarez permanece, sem fork nem emendas em dependências.
Otimizações de contenção continuam separadamente.

**AEP-0103 / extensão AEP-0074 — retenção sob carga (16/10/2026): In Progress.**
Seleção por idade/count-cap usa conjuntos protegidos por usuário, sem
subqueries correlacionadas por run; mantém replay, leases e atomicidade.
Plano SQL e isolamento cobertos, com aceite de sessão longa ainda pendente.
Cancelamento no driver permanece investigação separada, sem garantia rígida
de prazo. O Done do AEP-0074 continua restrito ao escopo legado.

**AEP-0103 — apresentação de destinos de aba (16/10/2026): In Progress.**
Nome e ícone automáticos no Stream Deck para destinos de aba; prévia no
editor substitui a personalização desses comandos. A seleção específica
continua por ID, sem busca por título. Ausência/ambiguidade não preserva
ícone ou imagem antiga. Aceite físico/NVDA pendente, sem promoção de critérios.

**AEP-0103 — resultado e foco após criação (07/10/2026): In Progress.**
Consulta de resultado retido independe da projeção do mapa (I04.5), preservando
identidade, runtime, cofre e sessão do SO. Begin/Take/Commit não mudam.
Regressão de resultado inacessível após criação/retirada do mapa e E2E de
Ctrl+N por letra/setas; causa exclusiva no ambiente real e aceite NVDA ainda
não confirmados. Sem promoção de critérios ou gates.

**AEP-0103 / AEP-0106 — renovação e contenção (07/10/2026): In Progress.**
Renovação de ownership prepara o mapa substituto sem retirar o vigente;
invalidações autoritativas e expiração continuam bloqueando imediatamente.
Persistência incremental dos jobs adquire o writer antes da leitura do run.
Reteste sob carga e foco default após criar abas permanecem pendentes; sem
promoção de critérios ou gates.

**AEP-0103 — reteste de leitura ao vivo (30/09/2026): In Progress.** Enter na
última mensagem concluída foi confirmado pelo mantenedor após atualização.
Leitura durante streaming reconhece o alvo transitório da superfície ativa e
libera a exposição acessível dos trechos durante leitura explícita; reteste
com NVDA pendente. Comandos/teclado em observação. Sem promoção dos critérios
ou gates integrais.

**AEP-0103 — menu Nova aba sem prazo motor (30/09/2026): In Progress.**
Ctrl+N mantém o menu e a escolha por letra abertos até seleção ou cancelamento,
sem exigir rapidez. Guardas de contexto/mapa permanecem; outras sequências
sem menu conservam o prazo existente. Sem novo aceite manual.

**AEP-0103 — foco após criação de abas (30/09/2026): In Progress.** Após sucesso
da criação, o registro de foco do painel recebe a nova aba do tipo solicitado.
Mudança de contexto ou foco impede apresentação tardia. Regressões integradas
dos quatro tipos de aba; sem novo aceite manual.

**AEP-0103 — contenção cancelável (30/09/2026): In Progress.** Gate de segurança
e aquisição de reconstrução canceláveis; leitura do mapa/configurações e refresh
com orçamento cooperativo total de cinco segundos, sem cancelar o mapa retido.
Consumo de recibos não repete aplicação/commit, apenas aquisição do writer.
Regressões de contenção e recuperação; sem novo aceite manual.

**AEP-0103 — estabilidade sob concorrência (29/09/2026): In Progress.**
Leitura do mapa limitada a três tentativas para projeção obsoleta, mantendo
a prova de segurança e a revisão de reset originais. Recibos reutilizam a
política SQLite de contenção limitada sem repetir a pergunta nem ações;
cancelamento e expiração permanecem obrigatórios. Sem novo aceite manual.

**AEP-0103 — aceite incremental (29/09/2026): In Progress.** Confirmados pelo
mantenedor: Enter para editar, lista aberta após salvar, toolbar/paridade
contextual e ativação por página. Checklist manual registra as variantes;
leitura durante/após streaming corrigida com regressões automatizadas,
com reteste manual pendente e sem aceite antecipado.

**AEP-0103 — recuperação de publicação (29/09/2026): In Progress.** Mapa
ausente é reconstruído com autenticação nova; restauração/expiração pendente
termina antes de republicar. Manutenção coordenada usa deadline cooperativo
`min(TTL/3, 5s)` e lotes de registros de jobs por operação/usuário, mantendo
proteções de outbox/leases. Diagnóstico distingue sentinelas de host/projeção.
AEP-0074-B segue Done no legado, com extensão coordenada In Progress.
Validação do incidente no ambiente afetado permanece pendente.
Resets deliberados invalidam a prova antes de retirar o mapa e cancelam
recuperações em andamento; uma publicação anterior que termina tarde não a reativa.
A revisão é mantida desde a leitura até o commit/retries de projeções comuns e de
jobs; transições pendentes anteriores ao reset não bloqueiam o novo bootstrap.

**AEP-0103 — menus dos gerenciadores: In Progress.** Nova camada → Configurações
da camada e Novo → Ações nos modais, compartilhando opções e restrições com
os menus de contexto. Voltar à última ativação passa para a toolbar com descrição
do escopo. Aceite incremental dos gerenciadores registrado em 29/09;
variantes não relatadas de navegação/NVDA seguem pendentes.

**AEP-0103 — contrato de leitura frontend/backend: In Progress.** Configurações
aceitam o enum `app.page`; ramos vazios por página/perfil não descartam o mapa
inteiro. Fixture compartilhada entre endpoint Go e consumidor frontend cobre
o mapa padrão e despacho de navegação. Validação manual do incidente pendente.

**AEP-0103 — diagnóstico de carregamento: In Progress.** Leituras de camadas e
mapa de teclado registram resultado, etapa, duração e causa tipada automaticamente antes
da sanitização pública, sem capturar teclas/conteúdo ou alterar os gates.
Validação do incidente real permanece pendente.

**Manutenção e contenção WAL (28/09/2026):** AEP-0074 permanece Done no escopo
legado; limpeza inicial sai do reload síncrono apenas no caminho com coordenador
de comandos. O Start legado preserva a passagem síncrona. AEP-0103 permanece
In Progress. Outbox recebe retry transacional limitado, sem repetir efeitos
externos nem alterar heartbeat; claim/requeue recalculam o relógio em cada
tentativa. Validação manual no banco real pendente.
Falhas de retenção inicial de chat no modo legado preservam o diagnóstico
`runtime:partial-init`/`tool_invocations`, sem falhar jobs; a próxima partida
efetiva limpa o erro anterior. O caminho coordenado não aguarda essa limpeza.

- [AEP-0111 — Inicialização desktop exclusiva por banco](0111-inicializacao-desktop-exclusiva.md) — In Progress.

Reserva fixa o caminho canônico também no reset do banco; o worker de ativação
é cancelado e aguardado antes do shutdown. Aceite físico/NVDA permanece pendente.
Reset preserva a identidade física dos hardlinks existentes e recusa links
simbólicos/não regulares antes do fechamento, truncando apenas o handle validado.
O preflight antecede a drenagem dos comandos e a identidade é revalidada depois
do callback; alvos inválidos não derrubam um runtime que ainda estava utilizável.
Falhas na limpeza de journals impedem truncamento/reabertura; SHM é removido
antes do WAL para preservar este último quando a limpeza do SHM é recusada.

**AEP-0103 — concorrência de startup (28/09/2026): In Progress.** A barreira
cancelável cobre preparação → bootstrap → Start da mesma sessão sem manter
authSessionMu durante as portas de bootstrap. Regressões cobrem retries
concorrentes, cancelamento do worker em espera e unlock tardio sem retirar
uma publicação válida. Aceite manual inalterado.
Troca de workspace agora compartilha a proteção bootstrap/publicação com Start,
sem adquirir o lock exterior de startup; regressão concorrente cobre a região.

**AEP-0103 — ordem de startup (28/09/2026): In Progress.** Com armazenamento
de comandos disponível, jobs são preparados
no reload e iniciados somente após a publicação dos comandos, com vínculo à
sessão e retry pelo mesmo fluxo. `EnsureScope` evita escrita para contadores
já válidos. Testes `TestCommandJobs*` e `TestEnsureScope*` cobrem a barreira,
cancelamento, sessão obsoleta e writer WAL concorrente. Validação manual não
foi promovida. A manutenção já montada não cai em retenção legada após falha
de storage; teste de regressão cobre a recusa e a retomada após recuperação.
Teste concorrente também verifica que unlock libera bootstrap antes de aguardar
autenticação, sem bloquear a ordem usada por mutações de perfil.

**AEP-0103 — recuperação de teclado (28/09/2026): In Progress.** Hot-swap MCP
notifica o mapa após readiness; falhas transitórias de carregamento recebem
retry com backoff, mantendo os gates de segurança. Regressão de publicação
comprovada por teste e isolamento do Deck coberto com driver sintético.
Confirmação física/NVDA permanece pendente; nenhuma alteração no aceite manual.

**Qualificação de CI (26/09/2026):** o grupo de contexto do Deck foi separado
em páginas, Mermaid, camadas e base residual, preservando descoberta automática,
flags e seleção exata de cada teste. Validações/compilações backend e testes com
cobertura executam em paralelo; o check obrigatório backend agrega ambos e só
aprova se os dois passam. Evidência: testar-go-race.teste.sh verifica famílias,
fallback, matriz e flags. AEP-0103 permanece **In Progress**, sem novo aceite manual.

**Feedback de conversa indisponível (26/09/2026):** antes da reserva de envio/retry,
a consulta com escopo de usuário distingue registro indisponível de outros erros.
Um código público sem IDs alimenta aviso visual e anúncio global, preservando o
rascunho; ausência e falta de acesso produzem o mesmo diagnóstico. Não cria conversa
nem altera o ledger/estado de execução. Evidências: TestCommandChatActionsMissingConversationFeedback,
commandChatMessaging.protocol, ChatSessionView.messaging e Topbar.editorMode.integration.
AEP-0103 permanece **In Progress**; aceite físico/NVDA permanece pendente.

Propostas de melhoria para o Assistente, inspiradas nos PEPs (Python) e RFCs.

Este diretório é o **repositório único** de decisões arquiteturais do projeto
(ver `CLAUDE.md`). Não criar outro diretório para AEPs — tudo fica em `aep/`.

> **Inventário (2026-11-09):** este índice contém **115 documentos principais
> para 114 números ocupados**. A diferença é a colisão histórica 0074, representada
> temporariamente como 0074-A e 0074-B até sua renumeração. Séries multi-arquivo
> têm o principal listado na tabela e os demais em
> [Apêndices por AEP](#apêndices-por-aep). Convenção em
> [Convenção de numeração e anexos](#convenção-de-numeração-e-anexos).
>
> Verificação reproduzível: `python .github/scripts/verificar-status-aeps.py`.

## Índice

**ACP (16/10/2026):** AEP-0084 passa a **In Progress** para ampliar a cobertura
ACP v1; o escopo original segue entregue. O AEP registra a matriz de cobertura,
incluindo reconciliação de respostas atrasadas com snapshots (opções removidas
e boolean `false` omitido pelo DTO), anúncio do resultado booleano confirmado e
preservação de áudio original junto da transcrição para ACP, proteção contra
resposta de opção obsoleta, além de recursos não apresentados e capacidades
intencionalmente desativadas. AEP-0086 permanece **Done** para
descoberta/instalação, com limite explícito entre instalar um agente e integrar
todos os recursos dele. AEP-0108 permanece **In Progress**: fila visível e
cancelamento de envios pendentes, inclusive do segundo comando que aguarda a
serialização externa (`registerMessagingAdmission`), estão cobertos pelo
executor real e pela fila cancelável;
continua pendente uma sondagem ociosa segura.

AEP-0103, seção168 (26/09/2026): toolbar de Novo/Editar/Apagar nos gerenciadores,
menus de contexto equivalentes, Enter para editar e continuidade da lista após salvar,
e Ctrl+N pelo catálogo/resolvedor, com apresentação restrita ao contexto e ao
modal proprietário. **In Progress; 83 I / 1 P / 0 N**; sem promoção de aceite
manual. Regra de contribuição centralizada no AGENTS e teste arquitetural
focado nesses gerenciadores, não garantia de bloqueio global de código arbitrário.

**AEP-0103 — reconciliação vigente, seção167 (26/09/2026): In Progress.**
Baseline `main` em `116eda53b`; PRs #833/#834/#836/#838/#839 mergeados.
**83 I / 1 P / 0 N** (C38 parcial); **11 A / 21 I / 16 P / 0 N** nas saídas R;
**1/12 gates aceito**. R12.4 N→I registra CI/review da entrega, não aceite
global. Seis aprovações relatadas e correção física da continuidade do Deck
preservadas; UI04 e variantes faltantes continuam pendentes. Não houve novo
aceite manual nesta reconciliação. Detalhes na seção167 da
[tasklist de conclusão](0103-tasklist-conclusao.md) e no
[checklist manual](../docs/content/guias/VALIDACAO_MANUAL_COMANDOS.md).
As atualizações abaixo são registros datados, não substituem este resumo.

AEP-0103, seção165 (26/09/2026): aviso explícito de destino indisponível ou
ambíguo preservado em títulos personalizados, sem confundir substrings com
sufixo completo. In Progress; aceite físico/NVDA permanece pendente.

AEP-0103, seção164 (26/09/2026): paridade objeto JSON dos argumentos projetados
nos bindings Wails e regressão de destino condicional na paleta. In Progress;
aceite físico/NVDA permanece pendente.

AEP-0103, isolamento de jobs (26/09/2026): fingerprint de definições persistidas
com limite próprio de 1 MiB, protocolo mantido em 64 KiB (ambos também após expansão canônica, coberta por TestCanonicalizationEnforcesExpandedOutputLimit) e falha de definição
restrita às hotkeys do job afetado. Regressões de tamanho/identidade/isolamento
registradas no documento principal. **In Progress**; sem novo aceite manual.

AEP-0103, pós-merge #833: separação dos gerenciadores de comandos/acionadores
e regras de ativação conforme seção159, com edição/configuração e consentimento
externo na toolbar, sem alteração do motor de execução ou da autorização.
O mantenedor confirmou a correção física do bloqueio do Deck antes do merge.
**In Progress; 83 I / 1 P / 0 N**; os demais aceites não são inferidos desse relato.

AEP-0103, integração164–166 (26/09/2026): destinos parametrizados e seus
argumentos permanecem isolados por página/perfil na paleta e nos mapas Wails;
o título automático do Deck considera a página viva, sem agregar rotas.
**In Progress; 83 I / 1 P / 0 N**, com aceite físico/NVDA pendente.

AEP-0103, seção166 (25/09/2026): a apresentação física do Deck é efêmera,
isolada por geração e neutra para bindings `app.page` quando falta snapshot;
bindings independentes de página permanecem. Clear/expiração deixam os títulos
de página neutros e não alteram autorização. **In Progress; 83 I / 1 P / 0 N**.
Revisão independente final Beauvoir: zero blockers. Aceite físico/NVDA segue
pendente. O decoder persistido valida o enum fechado e a projeção Deck preserva
pares de página/superfície e comandos independentes; bateria Go ampliada PASS
173,909 s, regressões finais focadas PASS e integração frontend 80/80. E2E
editor corrigido para o DTO atual: após uma tentativa inconclusiva por timeout
em `page.goto`, os dois casos passaram em servidor isolado (18,7 s), sem
aumentar limites. Conferência Go final e lint aprovados; CI deve confirmar.
Lease de refoco Alt+3 preserva a página sem execução adicional; regressão
`byPage.workspace` no arquivo de modo do editor 103/103, TypeScript e ESLint
aprovados, com revisão independente. O estado de aceite manual não muda.
A ponte de ações de camada do Deck preserva a página capturada; varredura das
demais pontes e 51 testes de contrato aprovados, mantendo os guards existentes.
O editor também oferece `app.page` para as três ações de camada do Stream
Deck.

AEP-0103, seção165 (25/09/2026): título e ícone automáticos para destinos de
aba no Stream Deck, com personalizações preservadas e destino ausente explícito.
Títulos longos são abreviados somente na tecla; o anúncio mantém o texto
completo. Personalizações exigem consenso dos bindings após herança de estado.
Testes Go focados e `golangci-lint` passaram; o aceite físico/NVDA segue
pendente. O histórico da falha de fixture App e sua correção estão registrados
na tasklist.
**In Progress; 83 I / 1 P / 0 N**; nenhum aceite manual foi promovido.

AEP-0103, seção162 (25/09/2026): diagnóstico nativo reproduziu o bloqueio do
Deck após navegar; correção do refresh de projeção e preservação do mapa
idêntico validada em 18 trocas Wails com HID simulado. **In Progress;
83 I / 1 P / 0 N**. Hardware físico e NVDA continuam sem novo aceite.

AEP-0103, seção161 (25/09/2026): subdivisão autorizada de `comandos-contexto`
no CI em Deck, paleta, workspace e base, sem retirar testes nem ampliar limites.
**In Progress; 83 I / 1 P / 0 N**; aceite humano continua pendente.

Correções AEP-0103, seção160 (25/09/2026): continuidade de navegação após
transição de foco e Seta para cima sem destino no chat/terminal, com regressões
automatizadas. Latência medida no App fixture não certifica USB/UI real.
**In Progress; 83 I / 1 P / 0 N**; revalidação humana permanece pendente.

Integração AEP-0103 para PR, seção158: incorpora `origin/main` em `147274d15`,
preservando autosave e concorrência de tasklists e lifecycle compartilhado de tools com os
guards de comandos. **In Progress; 83 I / 1 P / 0 N**; validação humana em outro
computador e gates de qualificação/aceite continuam pendentes.

Histórico AEP-0103, seção157: C51 passa a I com prova autorizada de
queda abrupta de processo filho, recuperação real e replay sem repetir o efeito.
**In Progress; 83 I / 1 P / 0 N (98,8%); 11 A / 20 I / 16 P / 1 N;
1/12 gate aceito**. C38 recebeu correções de foco e instruções acessíveis;
permanece parcial até aceite humano com NVDA. Qualificação agregada e CI/aceites
continuam abertos. Evidências: seção157 da tasklist de conclusão; roteiro em
`docs/content/guias/VALIDACAO_COMANDOS_NVDA.md`.

Histórico AEP-0103, seção156: conexão externa explícita entre JWT e
interface (commit `0548492ab`) e preservação seletiva de execuções diante de
claims de jobs (`79f06ab6b`), com retenção de fontes pendentes (`6d0411dbb`).
**In Progress; 82 I / 2 P / 0 N (97,6%); 11 A / 20 I / 16 P / 1 N;
1/12 gate aceito**. Frontend: **474 arquivos/5.895 testes PASS**. Pacotes
command, HTTP, jobs e testes App focados passaram; a única falha da rodada
App ampla foi um golden intermediário, corrigido e revalidado. C38/C51,
qualificação agregada e CI/aceites continuam abertos. Evidências e limites na
[seção156 da tasklist](0103-tasklist-conclusao.md#156-vínculo-externo-de-interface-e-preservação-seletiva-de-execução-24092026).

As atualizações abaixo preservam o histórico das rodadas anteriores.

Atualização AEP-0103, seção155: ferramentas ad hoc na paleta com argumentos,
confirmação e redação; favoritos/recentes, atalhos efetivos, configuração
progressiva e diagnóstico do Deck. Frontend: **469 arquivos/5.862 testes PASS**.
**In Progress; 80 I / 4 P / 0 N; 11 A / 18 I / 18 P / 1 N; 1/12 gate aceito**.
Ciclo reativo de jobs e composição externa ainda têm decisões pendentes;
nenhum aceite manual foi presumido. Evidências e limites na
[seção155 da tasklist](0103-tasklist-conclusao.md#155-ferramentas-na-paleta-e-fechamento-da-interface-de-configuração-24092026).

Atualização AEP-0103, seção154: transporte HTTP de comandos externos com
execução, consulta e revogação; composição por origem validada e issuer
administrativo obrigatório. Montagem produtiva ainda pendente, contagens
inalteradas. Migração de workspaces permanece iniciativa separada.

Atualização AEP-0103, seção153: ingresso externo da biblioteca conectado ao
executor integral, com token por solicitação e revogação compartilhada. Falta
a montagem HTTP/App por usuário; **In Progress, 80 I / 4 P / 0 N**.

Atualização AEP-0103, seção152: autorização de comandos externos usa roles
do JWT revalidado, sem fallback para role local, preservando exigência de scopes
e política local. **In Progress, 80 I / 4 P / 0 N**; ingresso externo pendente.

Atualização AEP-0103, seção151 e D6 da AEP-0052: middleware HTTP externo usa
vínculo administrativo explícito, bootstrap do issuer e usuário ativo, sem
fallback para `sub`. Executor externo permanece bloqueado. AEP-0103 continua
**In Progress, 80 I / 4 P / 0 N**.

Atualização AEP-0103, seção150: identidade individual por fingerprint de token,
revogação conjunta pelo vínculo e revalidação em captura no gate compartilhado.
Permanece **In Progress, 80 I / 4 P / 0 N**; ingresso externo e cutover do
middleware não estão habilitados por esta mudança.

AEP-0103, seção149 após reconciliação129 (23/09/2026): **In Progress**.
**80/84 critérios com implementação identificada (95,2%); 4 parciais e
0 ausentes**, sem novo aceite final. Saídas R: **11 A / 14 I / 22 P / 1 N**,
25/48 implementadas incluindo aceitas (52,1%); **1/12 gates aceito**.
Seção149: cadastro administrativo externo montado na API HTTP do App, com
bootstrap único, vínculo explícito e auditoria transacional v31. AEP-0052 D6
e middleware permanecem vigentes; não há readiness ou executor externo
habilitado. C65/C70 continuam parciais, sem promoção de contagens ou gates.
Seção148, C83 P→I: diálogo e job conflitante compartilham o Manager produtivo, com
captura do SO controlada e cópia defensiva dos modificadores do registro.
Matriz de regressão atravessa defaults/camadas, inputs, abas/foco, reconexão
e replay. Aceite físico/NVDA, integração externa e gate agregado R12 continuam
separados; testes comuns não substituem detector de corrida (CGO indisponível).
C43 passa a I na seção147: configuração confirmada de camada por programa,
captura por ocorrência e executor real até claim/mapa Deck. Resumo de auditoria
D14 corrigido com allowlist estrita. A fronteira do SO é controlada; não há
novo aceite físico, promoção de gate ou execução não-Windows nesta rodada.
Prova global inclui supressão contextual e execução real de job fora da
condição. Autoridade de settings alinhada aos defaults globais do runtime,
com consulta e supressão/restauração sem editar registros nativos pela tela.
C34/C35/C36 e R11.1/R11.3: tools registradas, CRUD/restore/import com decisão,
export não sensível e execução como agente no serviço comum; sessão fixada
no ingresso GUI e recusa de autoridade emprestada para headless. C71/C73 e
R11.2 implementados: CLI list/describe/execute/retry/status, IDs de solicitação,
consulta autorizada e executor comum, sem presenter nem serviços autônomos.
Nenhum comando produtivo foi promovido a CLI: catálogo atual informa todos
como indisponíveis para execução, preservando D14. C02 passa a I na seção140:
as três ligações restantes do inventário atravessam o dispatcher produtivo
até `/about`, TipTap e DOM do chat. São provas distribuídas de backend e UI,
não E2E físico/Wails; sem nova origem/default ou aceite agregado de gates.
C09 passa a I na seção141: recusa de autoridade antes/depois de decisões,
grants/regrant e ligação do registry/tool subagent ao Manager/SQLite reais.
Profile autorizado observado no Send controlado, run/subconversa persistidos;
job por contexto canônico não é E2E scheduler/LLM. Fronteira externa e
consumidor genérico command→tool continuam pendentes em R05.1/R05.2.
Seção142: títulos personalizados do Deck por idioma, edição textual acessível,
persistência confirmada e aplicação ao dispositivo com fallback localizado.
Diff passa a incluir apresentação. C38 continua parcial por imagem/ícone,
variantes de estado e aceite NVDA; contagem e gates não mudam.
Seção143: sete ícones locais selecionáveis por nome, renderização com título,
remoção e fallback textual para tokens desconhecidos/seleções divergentes.
C38 permanece parcial por imagens próprias, variantes e aceite NVDA.
Seção144: imagens PNG/JPEG escolhidas localmente, normalizadas e armazenadas
por usuário fora dos documentos de configuração. Gravação confirmada atômica,
limites e limpeza transacional; aplicação em frames alterados, fora do key-down.
Arquivos de imagem não acompanham exportações de configuração. C38 segue
parcial por variantes e aceite NVDA; contagem e gates permanecem inalterados.
Seção145: feedback transitório do executor real nas teclas e anúncio acessível,
isolados por sessão, geração e conexão; não acrescenta auditoria à navegação.
Estados persistentes ligado/desligado, personalização por estado e aceite físico
seguem pendentes. C38, contagens e gates não são promovidos por esse recorte.
Seção146: títulos, ícones e imagens por estado com herança e confirmação
atômica; ligado/desligado das ações de camada usa a projeção publicada,
sem misturar regras recém-gravadas com um mapa anterior. Estado desconhecido
é omitido e mudanças conhecidas usam o anúncio acessível compartilhado.
Aceite físico/NVDA permanece pendente; C38, contagens e gates não mudam.
Seção136: corrigida disputa SQLite no consumo de receipts, com CAS completo,
sem retry de efeitos; qualificação integrada ampliada sem novos aceites.
Seção137: provas adicionais de camadas por origem e callbacks diálogo/job;
inventário reconciliado com v40. App completo passou com ordem aleatória e
log integral; a intermitência anterior não foi reproduzida nem encerrada.
Seção138: integração da main `714a47c4e`, com checkpoint local recuperável.
Falha preexistente de revisão ABA ao fixar/desafixar mensagem identificada
no merge e tratada na seção139: revisão durável por mensagem, triggers
transacionais e migração v30, sem depender de timestamps ou alterar atalhos.
Catálogo v41: 150 comandos / 61 locais / 67 defaults; 81 IDs do Deck são
outro denominador. Δ18 corrigido: matriz estática preparada antes da entrada
física, com recusa de snapshot stale e fatos nativos atuais por tecla.
C62 implementado: LRU de seleção integrado, isolado e invalidado, sem cache
de autorização. C04/C06 implementados por recusa explícita de hotkeys globais
fora do Windows, sem fallback sem ownership/no-repeat. C77 qualificado com
lock/unlock global, perfil persistido e bootstrap produtivo. C78/C79 agora têm
reserva nativa temporária de Ctrl+Shift+R, stack real de diálogos, precedência
sobre configuração e teardown, sem confirmar decisões. R07.3 tem implementação
identificada; seu gate agregado permanece aberto. Latência integrada,
aceite físico/NVDA e demais gates continuam pendentes;
[estados, evidências e próximos passos](0103-tasklist-conclusao.md#144-imagens-personalizadas-do-stream-deck--23092026).

AEP-0103, seção128 (22/09/2026): 81 IDs no Deck contextual (79 anteriores +
aplicar/remover Mermaid), quatro fatos visuais restritos ao editor, inclusive
com condição somente de perfil; caminho incondicional e paleta preservados.
Integração e regressões amplas PASS: App 464,744 s; frontend 450 arquivos /
5.617 testes; build/vet, TypeScript/Vite e lint focado. Manuais pendentes.
**In Progress**, sem nova contagem dos 84 critérios ou aceite BASE-PRONTA;
[evidências](0103-tasklist-conclusao.md#128-mermaid-no-stream-deck-contextual).

AEP-0103, seção127 (22/09/2026): Stream Deck contextual ampliado para 79 IDs,
incluindo seis mutações de páginas de listas/perfis. Três campos para páginas
(foco/tipo/perfil), sem ID de aba; superfícies restritas pelo helper comum
ao ingresso. Oferta física única, alvo preparado e barreira da fonte até a
admissão. Integração automatizada PASS: App 273,020 s; frontend 448 arquivos /
5.578 testes; build/vet, TypeScript/Vite e lint focado. Aceites físicos/NVDA
pendentes. **In Progress**, sem encerrar BASE-PRONTA;
[evidências e limites](0103-tasklist-conclusao.md#127-páginas-de-listas-e-perfis-no-stream-deck-contextual).

AEP-0103, seção126 (22/09/2026): Stream Deck contextual ampliado para 73 IDs
(70 workspace + ativar/alternar/voltar camada), com quatro campos visuais,
oferta física única e API backend sem reserva UI. Argumentos/regra/escopo
persistidos, pilha por dispositivo e predicado em memória dentro de
`GenerationTx`, com versões publicadas/snapshot protegidos até a claim.
Checks focados PASS, incluindo backend Deck (59,409 s) e claim A-B-A da
paleta (23,835 s); `go vet` PASS e bindings Wails gerados. Backend amplo PASS
(358,565 s), antes das últimas correções de claim do teclado/condições nativas.
Build frontend com TypeScript PASS (Vite 1 min 3 s); suíte frontend
5529 testes/447 arquivos PASS (87,59 s), após correção do relógio do teste.
Regressão backend final PASS (249,874 s), com guardas finais integradas;
aceites manuais pendentes.
Páginas/Mermaid continuam fora da ampliação. **In Progress**, sem encerrar
os 84 itens históricos ou BASE-PRONTA; evidências na
[tasklist de conclusão](0103-tasklist-conclusao.md#126-camadas-no-stream-deck-contextual).

AEP-0103, seção125: Stream Deck contextual para 70 comandos de workspace
(72 menos duas mutações Mermaid), com quatro campos visuais e seleção única
entre ramos locais e duráveis no mesmo evento físico. Ramo local sem roundtrip
de execução/ledger; durável com oferta opaca vinculada ao host e snapshot,
uso único e TTL de 10 segundos. Frontend completo: 445 arquivos/5480 testes
PASS; build com TypeScript, build/vet de `internal/app` e diff check PASS.
**In Progress**; regressão backend ampla PASS (194,531 s), aceites manuais e demais
gates pendentes. Evidências na
[tasklist de conclusão](0103-tasklist-conclusao.md#125-stream-deck-contextual-para-comandos-do-workspace).

AEP-0103, seção124: ativar/alternar/voltar camada na paleta contextual das
abas do workspace, preservando executor, argumentos persistidos e conclusão
após renovação do mapa. **In Progress**; outras origens, páginas sem aba e
aceites manuais permanecem separados. Evidências na tasklist de conclusão.

AEP-0103, seção123: seis mutações de listas/perfis na paleta contextual,
com origem visual de página e alvo validado separadamente. Foco, tipo de tela
e perfil; sem condição de ID de aba para este grupo. **In Progress**;
formulários modais, ações de camada, Deck durável e aceites permanecem separados.
Evidências na [tasklist de conclusão](0103-tasklist-conclusao.md).

AEP-0103, seções121–122: paleta contextual ampliada de ações de abas/workspace
para mensagens, terminal e editor, preservando os protocolos próprios e a
validação do alvo. Arquivos suportam a continuação controlada após diálogo
nativo. **In Progress**; mutações de páginas, demais origens e aceites manuais
continuam separados. Evidências na [tasklist de conclusão](0103-tasklist-conclusao.md).

AEP-0103, seção120: condições visuais para comandos locais no Stream Deck,
com projeção pelo resolvedor comum, revalidação na UI e editor por origem.
**In Progress**; não estende o suporte visual a ações duráveis nem substitui
o aceite físico/NVDA. Evidências na tasklist de conclusão.

AEP-0103, seção119: condições visuais na paleta de apresentação local
implementadas, com aceite manual pendente. **In Progress**; não amplia a autoridade visual do backend nem
o suporte de outras origens. Evidências na tasklist de conclusão.

AEP-0103, seção118: condições físicas e ações de camada no teclado, paleta e
Stream Deck; editor por origem e seleção por nome. Regressões backend/frontend
e defaults por API passaram. **In Progress**; condições visuais nas demais
origens e aceites manuais continuam abertos na tasklist de conclusão.

AEP-0103, seção117: perfil no teclado local das abas do workspace, combinado
com tipo/aba específica, seleção por nome e ajuda contextual. **In Progress**;
evidências e aceites pendentes na tasklist de conclusão.

AEP-0103, seção116: condições por aba específica no teclado e proteção da
versão de contexto na resolução por perfil. Configuração usa títulos de abas,
preserva referências ausentes e diagnostica fatos indisponíveis por origem.
Stream Deck confere perfil por pressionamento e atualiza a apresentação sem reconectar.
**In Progress**; resultados e limites na tasklist de conclusão.

AEP-0103, seção115: ciclo manual de camadas com pin/toggle/back,
sessão/temporárias, expiração automática e proteção do mapa local no prazo.
Troca de workspace preserva sessão válida; restart encerra ativações efêmeras.
**In Progress**: aceites manuais e fatos/origens restantes continuam separados.

AEP-0103, seção114: gravação de sequências de duas etapas na configuração
de teclado local, em ambos os escopos; captura atômica, anúncios, cancelamento
e preservação de v2 durante edição. **In Progress**: aceite manual/NVDA e
demais gates permanecem abertos. Evidências na tasklist de conclusão.
Frontend completo **431 arquivos/5.181 testes**, tipos, lint e build frontend PASS.

AEP-0103, seção113: teclado contextual para ações backend/auditadas em abas
canônicas e sequências v2 com origem revalidada. App e cinco domínios PASS;
frontend 431 arquivos/5.165 testes PASS. Gravador entregue depois na seção114;
aceite manual e demais gates permanecem abertos. Evidências e
limites na [tasklist de conclusão](0103-tasklist-conclusao.md).

AEP-0103, seção112: bindings oficiais da configuração gerados e testados,
incluindo integração de ChatParams. Frontend 431 arquivos/5.154 testes,
TypeScript e contratos backend PASS. **In Progress**: aceite no aplicativo
e NVDA permanece pendente; catálogo inalterado.

AEP-0103, seção111: configuração global/workspace, edição e restauração de
camadas/bindings/regras, revisão de defaults e confirmação vinculada ao
snapshot. Publicação preserva voz/jobs; regras síncronas ficam no resolvedor
em memória. **In Progress**: limites de adapters, ciclos avançados, apresentação
do Deck e aceite físico/NVDA continuam separados. Catálogo v38 **146/61/67**;
qualificação e pendências na tasklist.

AEP-0103, seção110: perfil dinâmico de job preparado e vinculado ao grant exato,
sem redirecionamento entre confirmação e efeito. Prazo de admissão separado
do runtime somente para jobs, preservando cancelamento e deadline do chamador.
Catálogo v38 **146/61/67**, sem novos atalhos. **In Progress**: aceites físicos
e demais gates do AEP continuam separados; evidências na tasklist.

AEP-0103, seção108: reserva Windows sincronizada com a interface antes do
registro nativo, compartilhada entre raiz do app e teclado local. **In Progress**:
bindings autoritativos e executor comum de voz/jobs ainda pendentes; aceite
físico não realizado. Catálogo v36 **144/61/67** inalterado.

AEP-0103, seção107: gramática/projeção global, reserva exclusiva de combinações
e preservação do trigger no handler de jobs. **In Progress**; ingresso físico,
ownership com DOM e migração efetiva de voz/jobs ainda pendentes. Catálogo
v36 **144/61/67** inalterado; detalhes na tasklist de conclusão.

AEP-0103, seção106: backend Win32 com no-repeat e encerramento cancelável,
sem aguardar release. **In Progress**: migração `keyboard.global` e aceite
físico ainda pendentes; catálogo v36 **144/61/67** inalterado.

AEP-0103, seção105: preparação e correções de lifecycle dos ingressos de
voz/jobs. **In Progress**; migração integral para `keyboard.global` ainda
pendente, catálogo v36 **144/61/67** inalterado. Gates na
[tasklist vigente](0103-tasklist-conclusao.md).

AEP-0103, seção104: Histórico e lista no workspace integrados; Ctrl+N contextual,
abertura de tarefa, duplicação e limpeza backend com decisão/CAS. **In Progress**,
catálogo v36 **144/61/67**, aceite manual acumulado na
[tasklist vigente](0103-tasklist-conclusao.md). N/D/Ctrl+L da lista são gestos
fixos dos controles, não novos defaults remapeáveis. Sem nova porcentagem global.

AEP-0103, seção103: reconciliação documental dos ingressos residuais e das
pendências históricas. Próximo lote: Histórico e lista no workspace; depois,
hotkeys de voz/perfil e jobs. **In Progress**, catálogo v35 **142/60/66**;
percentual dos 84 critérios não recontado. Gates na
[tasklist vigente](0103-tasklist-conclusao.md#103-reconciliação-de-migração-e-ingressos-residuais--20092026).

AEP-0103, seção102: cinco mutações de perfis integradas ao executor e aos
ingressos nativos/paleta/teclado/Deck, com ownership de commit e reconstrução
do mapa após ledger terminal. **In Progress**, catálogo v35 **142/60/66**;
baseline **58 I / 24 P / 2 N** não recontada. Evidências e gates manuais na
[tasklist vigente](0103-tasklist-conclusao.md). Entradas anteriores são histórico.

AEP-0103, seção101: coordenação de arquivos/grants/epochs nos writers nativos
de perfis; migração das cinco mutações para catálogo/handoff ainda pendente.
**In Progress**, catálogo 137/60/66 e baseline 58 I / 24 P / 2 N mantidos.
Gates e evidências na [tasklist](0103-tasklist-conclusao.md).

AEP-0103, seção100, listas e sessões integradas: catálogo v34, 137 comandos/60 locais/66
defaults; mutações transacionais de listas e lifecycle de sessões terminal.
Perfis ganharam base de journal/fingerprint, mas aguardam commit coordenado
com grants/epochs antes de migrar CRUD/ativação. **In Progress**, baseline
58 I / 24 P / 2 N preservada; gates na [tasklist](0103-tasklist-conclusao.md).

AEP-0103, seção99: interrupção contextual do terminal, com snapshot de sessão
e geração gerenciada, validação do alvo visível e efeito único no backend.
Produto v33: 131 comandos/60 locais/66 defaults. Corrigido salvar edição de
lista; demais mutações ainda exigem contratos de domínio. **In Progress**,
baseline 58 I / 24 P / 2 N preservada; detalhes e gates na
[tasklist](0103-tasklist-conclusao.md#99-interrupção-do-terminal-e-salvamento-real-de-listas--19092026).

AEP-0103, seção98: nove apresentações de tarefas, perfis e terminal;
Ctrl+N contextual nas páginas, sem executar também a sequência do workspace.
Produto v32: 130 comandos/60 locais/66 defaults. CRUD e processos continuam
fora desse recorte. **In Progress**, baseline 58 I / 24 P / 2 N preservada;
gates na [tasklist de conclusão](0103-tasklist-conclusao.md#98-apresentação-de-tarefas-perfis-e-terminal--19092026).

AEP-0103, seção97: ajuda e rótulos de menus/controles do workspace, chat e
editor derivados da projeção efetiva, com remapeamento/supressão e prefixos
de sequência. Sem ampliar catálogo/defaults. AEP **In Progress**, baseline
58 I / 24 P / 2 N; validação manual acumulada pendente. Gates na
[tasklist de conclusão](0103-tasklist-conclusao.md#97-ajuda-e-rótulos-do-mapa-efetivo--19092026).

AEP-0103, seção96: sete apresentações do chat implementadas — foco,
leitura, menu, raciocínio e threads — com mensagem capturada e sem ledger.
Produto v31: catálogo121/locais51/defaults64. Automação concluída; bindings
oficiais e aceite manual pendentes. AEP **In Progress**; gates na
[tasklist de conclusão](0103-tasklist-conclusao.md#96-apresentação-e-navegação-contextual-do-chat--19092026).

AEP-0103, seção95: navegação entre regiões implementada, com ações
locais de foco, F6/Shift+F6 no mapa central e Escape contextual preservado.
Produto v30: catálogo114/locais44/defaults64. Validação automatizada concluída;
bindings oficiais e aceite manual pendentes. AEP **In Progress**; gates na
[tasklist de conclusão](0103-tasklist-conclusao.md#95-navegação-entre-regiões-da-interface--19092026).

Atualização AEP-0103, seção94: edição Mermaid implementada no fluxo de comandos,
com alvo capturado, escopo próprio do modal e execução auditada após seu
fechamento. Bindings oficiais e aceite manual pendentes. O AEP permanece
**In Progress**; evidências e gates na
[tasklist de conclusão](0103-tasklist-conclusao.md#94-edição-de-diagramas-mermaid--19092026).

AEP-0103, seção93: `chat.message.send_to_editor` envia por padrão a mensagem
inteira em Markdown a um novo documento; menus preservam recortes, formatos
e destino capturados. Sucesso aguarda aplicação real no editor. Transição
protegida, sem retry automático; resultado desconhecido pode deixar aba criada
e exige conferência. Autosave de rascunhos sem arquivo é restaurado sem texto
padrão em rascunho vazio/inexistente. Produto v28: catálogo108/locais40/bindings
padrão62. Consolidada frontend final: 1.621 testes/96 arquivos PASS (27,62 s),
TypeScript e lint PASS; caminho legado de inserção enfileirada removido.
Evidências na tasklist; bindings oficiais e aceite manual pendentes; baseline
**58 I / 24 P / 2 N** inalterada, AEP In Progress.

AEP-0103, seção92: salvar edição de mensagem usa preparação da base original
e commit atômico pelo fluxo de comandos, preservando metadados e rascunho.
Catálogo107/locais40/defaults62. Regeneração oficial e aceite manual pendentes;
evidências na tasklist. A transferência chat → editor é tratada posteriormente
na seção93, com confirmação da inserção no destino. In Progress.

AEP-0103, seção91: ações sobre mensagem selecionada implementadas e validadas,
incluindo exclusão confirmada e fixação. Abrir edição é apresentação local,
não salvamento de conteúdo. Catálogo106/locais40/defaults62; 1.257 testes
frontend PASS e App consolidado PASS. Bindings oficiais e aceite manual
pendentes. Status In Progress, sem promoção automática de critérios.

AEP-0103, seção90: implementada e validada automaticamente a migração de envio, cancelamento e
nova tentativa do chat, preservando o pipeline único da AEP-0040. Gates
na tasklist de conclusão, sem promoção automática de critérios globais.
Status In Progress; regeneração oficial dos bindings aguarda autorização
e aceite manual permanece pendente. Regressão frontend: 1.103 testes em 52 arquivos.

AEP-0103, seção89: Mensagens fixadas e Estatísticas de tokens passam pela
apresentação local contextual, compartilhada por botão, paleta, teclado
configurável e Deck. Catálogo 97, locais 39, defaults 62; sem nova tecla
padrão ou auditoria por acionamento. Aceite manual acumulado e baseline
58 I / 24 P / 2 N preservada; AEP In Progress.

AEP-0103, seção88: Limpar conversa migra para comando destrutivo confirmado
no backend, com Ctrl+L configurável, botão, paleta e Stream Deck. Captura do
alvo e comparação/limpeza atômica impedem apagar conteúdo novo durante a
confirmação. Catálogo 95, locais 37, defaults 62. Aceite manual pendente;
baseline 58 I / 24 P / 2 N preservada; AEP In Progress.

AEP-0103, seção87: seis inserções Markdown usam captura Monaco e o executor
existente; onze templates de slides migram junto com a criação pela toolbar.
Catálogo 94, locais 37, defaults 61; nenhuma nova tecla padrão. Aceite manual
acumulado, baseline 58 I / 24 P / 2 N preservada; AEP In Progress.

AEP-0103, seção86: links, tabelas com dimensões, inserção de código e Mermaid
no fluxo auditado; próxima/anterior célula em apresentação local sem escrita.
Formulários compartilhados e seleção capturada; Ctrl+K exclusivo da paleta.
Catálogo 83, locais 37, defaults 61. Aceite manual acumulado; AEP
**In Progress**, baseline global sem promoção automática.

AEP-0103, seção85: 25 ações adicionais de blocos, links e tabelas entram
no executor comum; 11 defaults migram do TipTap, com Ctrl+Alt explícito
distinto de AltGr. Catálogo 77, locais 35, defaults 61. Aceite manual
acumulado; AEP **In Progress**, sem fechamento presumido dos critérios globais.

AEP-0103, seção84: negrito, itálico e tachado no executor UI auditado,
por teclado, paleta, menu e Deck, preservando a seleção capturada.
Catálogo 52, locais 35, defaults 50. Aceite manual pendente;
AEP **In Progress**, sem promoção da baseline global.

AEP-0103, seção83: integração de `editor.file.open`, `editor.file.save` e
`editor.file.save_copy`, com Ctrl+O/S/Shift+S, paleta, menu e Deck no broker.
Catálogo 49, locais 35, defaults 47. Validação e limitações na tasklist;
aceite manual pendente, AEP **In Progress**, sem promoção da baseline global.

AEP-0103, seção81: modos Markdown, rico e visualização migrados para
`editor.mode.*`, com Alt+1/2/3, paleta, menu e Deck pelo commit durável.
Catálogo 46, locais 35, defaults 44 (40 v1 + quatro v2), 43 combinações.
Estado global preservado: 58 I / 24 P / 2 N, R07 parcial; aceite manual
pendente. Salvar/abrir arquivos continuam fora deste lote.

AEP-0103, seção80: seis comandos de apresentação do editor, incluindo
`editor.menu.insert.open`. Alt+I resolve Inserir no editor apto e Importar
fora dele, sem fallback legado; ações persistentes permanecem fora da migração.
43 comandos, 35 locais, 41 defaults (37 v1 + quatro v2) e 40 combinações.
Frontend 456/11 PASS + `tsc` e ESLint PASS; resolvedor, regressão ampliada App
(104,529 s) e `go vet` PASS; aceite manual do editor pendente;
**In Progress**, sem promoção automática dos critérios globais.

AEP-0103, seção79: cinco comandos de apresentação do editor (menus
Arquivo/Formatar/Modo, slides e fullscreen), com Alt+S/F5 configuráveis.
Registro histórico preservado; a lacuna de Alt+I foi tratada na seção80.

AEP-0103, seção78: Ctrl+M/H/P migram para os comandos de abrir seletor de
modelo, histórico e perfil do chat, por teclado/paleta/Deck. Escopo fechado
de apresentação no chat modal topmost, sem ampliar decisões ou gravar ledger.
37 comandos, 29 locais, 38 bindings. Aceite manual pendente; **In Progress**,
sem promoção dos critérios globais reconciliados abaixo.

Reconciliação AEP-0103 após seção75, registrada na seção76: **58/84 critérios
finais com implementação identificada (69,0% por critério, não por esforço nem
aceite)**; 24 parciais e 2 sem a funcionalidade prevista. **11/48 saídas R
aceitas + 5 implementadas sem aceite**, 29 parciais, 3 não implementadas;
**1/12 gates aceito (R04)**. C84 identifica a cláusula local já aprovada na
seção68, sem renumerar C01–C83. Não confundir com os 84 itens I históricos.
Estado **In Progress**; fonte única: [tasklist reconciliada](0103-tasklist-conclusao.md).

Atualização AEP-0103, seção 75 **implementada e validada automaticamente**: chat contextual por
Ctrl+Shift+I/paleta/Deck/botões no executor comum, preparação local e
criação/vínculo autenticados com compensação. Reutiliza conversa; abrir não
envia mensagens. 34 comandos, 26 locais e 35 bindings. 690 testes frontend,
tipos, lint, App ampliado, workspace e vet PASS. Evidências na tasklist;
aceite manual agrupado pendente. Status In Progress.

Atualização AEP-0103, seção 74 **implementada e validada automaticamente**: criação de workspace pelo
executor contextual, Ctrl+Shift+N/paleta/Deck/menu, persistência validada sem
trocar workspace ativo. 33 comandos, 26 locais e 34 bindings; 589 testes frontend,
tipos, lint, App amplo, workspace e vet PASS. Aceite manual em lote e
Ctrl+Shift+I permaneciam pendentes ao fechar esse lote; migração na seção 75. Status In Progress.

Atualização AEP-0103, seção 73 **implementada e validada automaticamente**: F1 no mapa efetivo, com
exceção modal exclusiva de ajuda pelo teclado local; sem bypass para Deck,
paleta ou mutações. Naquela seção: 32 comandos, 26 locais, 33 bindings; Ctrl+Shift+N/I
aguardavam os contratos duráveis identificados na tasklist. Corrigida abertura
atrasada do chat após troca de contexto. 516 testes frontend, tipos, lint,
testes App focados/amplos e vet PASS. Aceite manual pendente; In Progress.

Atualização AEP-0103, seção 72 **implementada e validada automaticamente**: Ctrl+K, Alt+E e Alt+I
pelo mapa efetivo; comandos locais de paleta e abertura dos fluxos de Dados.
Aceite manual conjunto com a seção 71 adiado pelo mantenedor para testar um
lote maior. F1 e demais atalhos contextuais não migrados neste recorte.
32 comandos, 26 locais e 32 bindings; 474 testes frontend, tipos, lint,
regressões backend focadas e vet PASS. AEP completo **In Progress**.

Atualização AEP-0103, seção 71 **implementada e validada automaticamente**: sequência Ctrl+N →
C/E/R/T pelo mapa resolvido e menu de criação como paleta especializada.
Prefixo local sem ledger, conclusão no executor contextual; v1 preservado.
29 bindings (25 v1 + quatro v2). 449 testes frontend em 14 arquivos, tipos,
lint, regressão App/commandconfig e vet PASS. Aceite manual com NVDA pendente;
sem Wails, ACP, PTY real ou banco real. AEP completo **In Progress**.

Atualização AEP-0103, seção 69 implementada e aceita manualmente: fluidez e Stream Deck
confirmados pelo mantenedor. Correção de Ctrl+K em campos nativos e substituição
da paleta por Combobox compartilhado com o picker de modelos. 314 testes
frontend, tipos e lint focado PASS. Aceite do usuário: “pode continuar.
validamos. se aparecer algo errado arrumamos.”
AEP completo **In Progress**.

Atualização AEP-0103, seção 70: `workspace.tab.terminal.create` implementado
nas três origens previstas, com admissão contextual e invalidação de owner,
sessão e workspace obsoletos. Na seção 70, o catálogo tinha 29 comandos, 23 de
apresentação local e 25 bindings (29 bindings após a seção 71).
`session_created` é deduplicado, o histórico é preservado e uma surface
existente recarrega a sessão perdida sem recriá-la. Ctrl+N continua legado:
não há migração nem novo default nesta entrega; a sequência fica para a
próxima etapa. O backend usa manager real, preserva cwd, guards de
snapshot/auth, CAS e compensação; testes fake cobrem lifecycle e erros de join.
Frontend: 317 testes em 10 arquivos, TypeScript e lint PASS; pacote `workspace`
completo PASS (1,716 s), `go vet` de App/workspace PASS e regressão App PASS
(53,621 s). Fixture de readiness com manager ausente foi corrigido. Wails, ACP,
PTY real e banco real não foram executados; só o aceite manual do novo terminal
permanece pendente.

Atualização AEP-0103, seção 68 implementada e validada automaticamente:
23 comandos de apresentação local sem invocação/auditoria por acionamento;
catálogo de 28 comandos e 25 atalhos padrão. Navegação migrada com repetição
seletiva; última seleção persistida separadamente, com proteção das mutações
dependentes. 541 testes frontend, regressões backend focadas, tipos, lint e vet
PASS. Aceite manual NVDA/Deck e fluidez pendente; AEP completo **In Progress**.

Registro histórico AEP-0103, seção 67 substituída pela seção 68: permanece a
aprovação de repetição seletiva na navegação; a tentativa de fila auditada por
acionamento foi abandonada. Os gates atuais são os da seção 68.

Atualização AEP-0103, seção 66 validada no recorte: 11 comandos de navegação de abas,
destino explícito validado no backend e ordenação dos snapshots de transporte.
28 comandos, 12 atalhos padrão; os atalhos rápidos legados permanecem enquanto
os gates de ocorrências consecutivas e latência integrada estiverem abertos.
604 testes frontend, regressões backend e checks estáticos PASS. Medição backend
p95 27,74 ms, sem IPC/renderização. AEP In Progress.

Atualização AEP-0103, seção 65: fechar aba ativa nas três origens, com
Ctrl+W/Ctrl+F4 padrão, substituição da última aba na mesma gravação e foco
guardado. 17 comandos, 12 atalhos; regressões backend e 354 testes frontend
distintos PASS. Aceite manual pendente; AEP In Progress.

Atualização AEP-0103, seção 64: editor e lista de tarefas no mesmo commit
contextual de criação de chat. 16 comandos, dez atalhos padrão; frontend
312 testes PASS, regressões backend App/workspace e verificações estáticas PASS. Terminal e sequências
não migrados; aceite manual dos novos tipos pendente. AEP In Progress.

Atualização AEP-0103, seção 63: navegação por teclado e Stream Deck em campos
nativos de texto, sem ampliar o contexto autorizado. Composição ativa e modais
permanecem bloqueantes; comandos contextuais mantêm a política estrita.
218 testes frontend, TypeScript e ESLint PASS. Aceite manual da correção
pendente; AEP In Progress.

Atualização AEP-0103, seção 62: criação de aba de chat com alvo versionado e
commit backend de uso único; Ctrl+T padrão, paleta e Stream Deck. Frontend
263 testes PASS; regressão final backend PASS (App, 45,221s), aceite manual pendente.
Demais mutações/atalhos não migrados; AEP In Progress, sem promover gates.

Atualização AEP-0103, seção 61: comando contextual de foco no painel ativo,
com preparação e revalidação local nas três origens. Sem novos atalhos padrão
nem migração de mutações assíncronas. Matriz frontend 354 PASS e validações
backend/estáticas PASS; aceite manual pendente. In Progress.

Atualização AEP-0103, seção 60: clareza dos nomes Comandos padrão e Mapa de
teclado padrão. Migração de abas pausada nas lacunas de execução assíncrona
e teclado contextual, por pedido do usuário; sem novos comandos migrados.
Status permanece In Progress; detalhes na tasklist de conclusão.

Atualização AEP-0103, seção 58: captura física substitui seleção de dispositivo
e serial manual, conforme decisão do usuário. Tecla identifica o aparelho;
captura temporária é autenticada e não executa comandos. Aceite manual dessa
nova UX pendente. AEP permanece In Progress.

Atualização AEP-0103, seção 57: aceite físico básico confirmado pelo usuário.
Descoberta somente leitura de dispositivos alimenta a seleção por modelo e
serial, preservando entrada manual; não abre HID nem ativa bindings. A seleção
nova e os cenários manuais específicos continuam pendentes. In Progress.

Atualização AEP-0103, seção 56: usuário confirmou o funcionamento da paleta,
Alt+C e configurações. Alt+M entra no catálogo e inicia-se o ingresso Stream
Deck de navegação/ajuda com bindings pessoais; aceite físico básico posterior
na seção 57. O AEP permanece In Progress, sem fechar R10 integralmente.

Atualização AEP-0103, seção 55: log de 18/09 identifica contenção SQLite nas
duas tentativas de bootstrap. Retry transacional limitado para preparar
escopo/restaurar claims, fora do gate de segurança e com revalidação da
sessão; não repete comandos. Aceite manual ainda pendente; In Progress.

Atualização AEP-0103, seção 54: teste manual ainda falhou após a seção 53.
Corrigido o bootstrap anterior à primeira observação do SO e a reconstrução
após unlock, com cancelamento e aviso à UI somente após prontidão final.
Não se presume aceite manual nem encerramento integral do AEP.

Atualização AEP-0103, seção 53: corrigida indisponibilidade dos 11 comandos
causada por projeção contextual obsoleta, sem enfraquecer os gates.
Oito combinações de navegação passam à camada padrão de teclado local;
sem fallback legado para combinações suprimidas. Aceite manual pendente.

Atualização AEP-0103, seção 52: corrigida propagação das teclas de busca
para o menu pai na paleta/pickers; seta entra no primeiro resultado, Enter
executa uma vez e espaço não aciona comandos. Abertura anuncia quantidade
total/disponível. Teste com menu e hook reais cobre os 11 comandos. Aceite
NVDA no ambiente do usuário pendente; **In Progress**, sem novo gate.

Atualização AEP-0103, seção 51: teclado local ampliado aos nove destinos de
navegação, com mapa tipado e handoff compartilhado com a paleta. Origem
continua `keyboard.local`, sem chamada de paleta nem navegação direta antes
da autorização. O usuário confirmou o primeiro atalho com camada ativa;
aceite manual dos novos destinos pendente. **In Progress**, sem novo gate.

Atualização AEP-0103, seção 50: corrigida recusa no bootstrap de fingerprints
canônicos persistidos pelas confirmações. Preservados dados/chaves e checks
de integridade; diagnóstico de storage e erro de carga da UI explicitados.
**In Progress**, sem novo aceite integral; reinício real ainda a conferir.

Atualização AEP-0103, seção 49: teclado personalizado conectado ao mapa ativo
para `workspace.list`, com picker compartilhado, deduplicação down/up e
invalidação por geração. Sem migração dos atalhos antigos; modificador
Control/Alt/Meta obrigatório, campos editáveis e modais preservados.
Bindings Wails e aceite manual pendentes. **In Progress**, sem aceite integral
de teclado global, Stream Deck ou D15. Notas anteriores são históricas.

Atualização AEP-0103, seção 48: tela passa a preparar regras e ativar/desativar
camadas globais pela origem UI autenticada. Claims persistidas alimentam a
resolução da paleta e a reconstrução do mapa. Geração Wails, validação visual
e ingresso personalizado de teclado permanecem pendentes. **In Progress**.

Atualização AEP-0103, seção 47: editor inicial de camadas globais e acionadores,
com captura, confirmação de persistência e supressão/restauração da paleta.
Bindings Wails e aceite visual ainda pendentes; teclado personalizado e
ativação de camadas pessoais não se tornam operacionais por este recorte.
Status **In Progress**, sem novo aceite integral de D15 ou BASE-PRONTA.

Atualização AEP-0103, seção 46: prioridade aprovada passa ao uso cotidiano,
adiando extensões de importação/exportação. Paleta com nove novas ações reais
de navegação, busca por metadados e confirmação preservada após mudança de tela.
Editor de atalhos e ligação produtiva física continuam pendentes.
**In Progress — 11/48 saídas R, 1/12 gates**; sem novos aceites integrais.

Atualização AEP-0103, seções 44–45: importação e exportação comum de camadas
conectadas à sessão desktop e à tela de Dados. Roundtrip público como cópia
qualificado; exportação sensível e aceite integral R05 seguem pendentes.
**In Progress — 11/48 saídas R, 1/12 gates**. Notas abaixo são históricas.

Atualização AEP-0103, seção 43: relatório redigido do lote chega ao App com
IDs reais de cópias e avisos agregados; preservado após falha de rebuild.
Corrigida substituição de camada cujo timestamp era alterado pelo ORM após
confirmação. **R05.3/R05.4 parciais; 11/48 saídas R, 1/12 gates**.
Entrada desktop autenticada e API/UX pública ainda pendentes.

Atualização AEP-0103, seção 42: lote ligado ao applier interno do App,
com reconstrução única da união ativa e conferência pós-commit de todos
os escopos alterados. Falhas de reconstrução não repetem o commit.
**R05.3/R05.4 parciais; 11/48 saídas R, 1/12 gates**. Restam transporte/UX,
relatório público e export sensível; entradas anteriores são históricas.

Atualização AEP-0103, seção 41: lote interno global+workspaces com consumo
atômico de receipts, CAS, dados e auditoria; todas as decisões antecedem
o commit. Validação da união final e recusa de efeitos tardios de hooks.
**R05.3/R05.4 parciais; 11/48 saídas R, 1/12 gates**. Falta montar o lote
no App/UI e habilitar export sensível; o applier existente continua unitário.

Atualização AEP-0103, seção 40: importação de envelope pelo applier do App,
com portas reais de posse, nomes por usuário/escopo e credenciais por pattern
exato. Compartilha confirmação, auditoria e reconstrução; sem ler segredos.
**R05.3/R05.4 parciais; 11/48 saídas R, 1/12 gates**. Transporte público,
atomicidade multi-escopo e export sensível ainda não habilitados.

Atualização AEP-0103, seção 39: adapter `job_service` do Manager real com
contexto privado por run, lifetime, definição e geração de grant vinculados.
Wiring do store de grants no App; recorte inicial de profile literal.
**R05.1/R05.2 parciais; 11/48 saídas R, 1/12 gates**. Sem novo catálogo.
Evidências na [tasklist de conclusão](0103-tasklist-conclusao.md#39-identidade-de-automação-ligada-ao-run-real--17092026).

Atualização AEP-0103, seção 38: delegação a tools preserva a origem privada
de eventos, inclusive quando selecionada por camada reativa. O runtime
revalida a origem antes do efeito, sem transformar a tool em um job fictício.
**R05.2/R03.4 parciais; 11/48 saídas R, 1/12 gates**. Evidências e limites
na [tasklist de conclusão](0103-tasklist-conclusao.md#38-origem-de-comandos-nas-tools-e-eventos-descendentes--17092026).
As notas seguintes são históricas.

Atualização AEP-0103, seção 37: montagem interna local de tools usa o executor
comum, fixando catálogo/schema/geração e revalidando autorização antes do efeito.
Confirmação, replay, redação e recusas durante o diálogo têm prova integrada.
**R05.2 parcial; 11/48 saídas R, 1/12 gates**, sem publicação no catálogo.
Evidências na [tasklist de conclusão](0103-tasklist-conclusao.md#37-delegação-local-de-tools-pelo-executor-comum--17092026).
As notas seguintes são históricas.

Atualização AEP-0103, seção 36: origem reativa verificada chega ao novo job,
sem transformar eventos em clique manual nem transmitir autorização aos
descendentes. **11/48 saídas R, 1/12 gates**, sem novos aceites.
Catálogo produtivo e ciclo automático completo permanecem pendentes;
evidências e limites na
[tasklist de conclusão](0103-tasklist-conclusao.md#36-delegação-reativa-preserva-a-raiz-verificada--17092026).
As notas abaixo são históricas.

Atualização AEP-0103, seção 35: decisões desktop reais e montagem interna de
`App.newCommandJobHandler`, com autorização por owner, sessão, profile alvo,
fingerprint e geração fixa do grant. **R05.2 parcial; 11/48 saídas R,
1/12 gates, 0/83 C, 53/84 históricos I**. A decisão do comando não concede
nem substitui grant. Sem publicação de `job.run`; catálogo R07, raiz reativa e
origens ainda não compostas permanecem pendentes. Evidências e limites na
[tasklist de conclusão](0103-tasklist-conclusao.md#35-decisão-desktop-e-autorização-de-job-pelo-app--17092026).

Atualização AEP-0103, seção 34: delegação ao runtime de jobs e preservação
da identidade nas tools. **R05.2 parcial; 11/48 saídas R, 1/12 gates**.
Sem publicação de `job.run`; composição App, raiz reativa e catálogo R07
permanecem pendentes. Evidências e limites na
[tasklist de conclusão](0103-tasklist-conclusao.md#34-ponte-de-delegação-para-jobs-e-identidade-de-tools--17092026).
As notas abaixo são históricas.

Atualização AEP-0103, seção 33: **R03.2 aceito; 11/48 saídas R, 1/12 gates**,
In Progress. Ingressos autenticados e múltiplas fontes simultâneas no App
qualificados; validação de cadeia compartilhada. R03.4 depende da delegação
R05.2 e do catálogo R07 para o ciclo completo comando → novo job → evento →
comando. Evidências, limites e ocorrência de cleanup em
[tasklist de conclusão](0103-tasklist-conclusao.md#33-ingressos-autenticados-cadeias-e-fontes-simultâneas--17092026).
As notas abaixo são históricas.

Atualização AEP-0103, seção 32: ponte job → camada → envelope implementada,
revalidação de proveniência e limite anti-loop antes da reserva; auditoria
estrutural sem payload privado. **10/48 saídas R, 1/12 gates**, In Progress.
R03.4 mantém composição completa e multiorigem no App; R03.2 mantém ingressos
pendentes. As notas abaixo são históricas.

Atualização AEP-0103, seção 31: origem privada preservada em jobs encadeados;
retenção de runs com lease corrigida e recuperação transacional qualificada.
**10/48 saídas R, 1/12 gates**, In Progress. R03.4 ainda requer proveniência
claim → envelope do comando; R03.2 mantém ingressos pendentes. Notas abaixo
são históricas.

Atualização AEP-0103, seção 30: claims de jobs integradas ao resolvedor real
com validade/condições/runtime revalidados e refresh equivalente sem cancelar
comandos. **10/48 saídas R, 1/12 gates**, In Progress; R03 permanece aberto.
As notas seguintes são históricas.

Atualização AEP-0103, seção 29: **10/48 saídas R, 1/12 gates**, In Progress.
R03.1/R03.3 aceitos: autoridade viva separada da publicação de configuração,
condições reais e isolamento de ciclos. Projeção no resolvedor e fechamento
de R03 ainda pendentes. As contagens das atualizações abaixo são históricas.

A seção 28 da [tasklist AEP-0103](0103-tasklist-conclusao.md) aceita o **Gate
R04**: restart e recuperação multiusuário/system com manutenção real, limpeza
legada, compactação e job vivo preservado até conclusão. Corrigida a fronteira
UTC/local da outbox. **Contagem vigente: 8/48 saídas R, 1/12 gates**, In Progress.
Limites e testes estão na tasklist; as notas seguintes são históricas.

A seção 27 da [tasklist AEP-0103](0103-tasklist-conclusao.md) aceita R04.3 e
R04.4: recuperação multiusuário paginada e política dinâmica por passagem,
com rollback/retomada e diagnóstico. **Contagem atual: 8/48 saídas R, 0/12
gates**, In Progress. O gate R04 ainda exige teste conjunto de restart com
todos os domínios reais e trabalho vivo; as notas seguintes são históricas.

A seção 26 da [tasklist AEP-0103](0103-tasklist-conclusao.md) aceita R04.1:
montagem produtiva do Consumer e da manutenção antes de jobs.Start, sem segundo
timer, com prova viva dos runs e join no encerramento. Contagem atual:
**6/48 saídas R, 0/12 gates**, status In Progress. As notas abaixo são históricas.

A seção 25 da [tasklist AEP-0103](0103-tasklist-conclusao.md) corrige
inicialização/cancelamento da cadência, retomada de heartbeat e propagação de
falhas de manutenção. A montagem completa no App permanece pendente;
**5/48 saídas R e 0/12 gates**, status In Progress.

A seção 24 da [tasklist AEP-0103](0103-tasklist-conclusao.md) implementa
exclusão nativa, ownership persistido v29 e recovery de gerações registradas
no bootstrap, além do encerramento antes de reset do banco. Mantém gerações
desconhecidas intactas e não repete efeitos. AEP-0103 segue In Progress;
R04 completo e BASE-PRONTA não estão certificados. Contagem vigente: **5/48
saídas R**, com R01.4/R04.2 aceitos; **0/12 gates**, pois a qualificação global
permanece pendente pelas falhas ACP/acpregistry (`0xffffffff`).

A seção 23 da [tasklist AEP-0103](0103-tasklist-conclusao.md) conecta a troca
real de workspace à reconstrução do runtime e qualifica a composição visual.
O catálogo anterior é retirado antes da reconstrução; falhas não reaproveitam
seu mapa. R01.1 foi aceito pela composição das provas reais UI/backend;
Naquela rodada R01.4 permanecia aberto: eram 3/48 saídas R, ainda 0/12 gates.

A seção 22 da [tasklist AEP-0103](0103-tasklist-conclusao.md) registra o aceite
de R01.3: ingresso autenticado, correlação, isolamento de callbacks e handoff
após ledger/CAS, com prova real de rejected_stale e replay. São 2/48 saídas R;
R01 e BASE-PRONTA permanecem abertos, e o AEP continua In Progress.

A seção 21 da [tasklist AEP-0103](0103-tasklist-conclusao.md) conecta os
providers mínimos de editor/terminal/tasklist/chat ao escopo React e à
captura contextual de Ctrl+K. R01.1 e o AEP permanecem In Progress.

A seção 20 da [tasklist AEP-0103](0103-tasklist-conclusao.md) registra a
superfície produtiva da barra e a sessão compartilhada entre seus executores.
R01.1 permanece parcial; não representa registro de todas as telas.

A seção 19 da [tasklist AEP-0103](0103-tasklist-conclusao.md) registra o aceite
de R01.2 (montagem produtiva), proteção contextual contra ABA e IME/foco.
AEP-0103 permanece In Progress; R01 e BASE-PRONTA continuam abertos.

A seção 18 da [tasklist AEP-0103](0103-tasklist-conclusao.md) registra a
resolução persistida do handoff UI e sua revalidação antes da entrega;
R01 e BASE-PRONTA ainda não têm aceite integral.

A rodada de isolamento de sequências e invalidação de callbacks da AEP-0103
está registrada na seção 16 da sua [tasklist de conclusão](0103-tasklist-conclusao.md).
É qualificação dos adapters, não aceite da montagem física no App.
A seção 17 registra as correções de lifecycle do Stream Deck e o bloqueio
de cancelamento de release na dependência; o AEP permanece **In Progress**.

| AEP | Título | Status |
|-----|--------|--------|
| [0001](0001-jobs-event-driven-automation.md) | Jobs — Event-Driven Automation | 🚧 In Progress |
| [0002](0002-tool-calling.md) | Plano de Implementação — Tool Calling | ✅ Done |
| [0003](0003-chat-tabs.md) | Sistema de Abas de Chat | 🗄️ Superseded |
| [0004](0004-chat-refactor.md) | Refatoração do Chat (Svelte) | 🗄️ Superseded |
| [0005](0005-chat-refactor-v2.md) | Refatoração do Chat v2 | 🗄️ Superseded |
| [0006](0006-chat-architecture-fix.md) | Fix Arquitetura de Chat | 🗄️ Superseded |
| [0007](0007-chat-tabs-isolation.md) | Isolamento de Abas e Conversas | 🗄️ Superseded |
| [0008](0008-tab-management-backend.md) | Gerenciamento de Abas no Backend | 🗄️ Superseded |
| [0009](0009-chat-component-refactoring.md) | Componentização do Chat | 🗄️ Superseded |
| [0010](0010-streaming-architecture.md) | Arquitetura de Streaming | 🗄️ Superseded |
| [0011](0011-thread-hierarchy.md) | Thread Hierarchy v2 | ✅ Done |
| [0012](0012-llm-provider-manager.md) | Multi-Provider LLM Architecture | 🚧 In Progress |
| [0013](0013-llm-refactor.md) | LLM Client Refactor | 🗄️ Superseded |
| [0014](0014-credential-persistence.md) | Persistência de Credenciais | ✅ Done |
| [0015](0015-provider-auto-credential.md) | Auto-extração de Credenciais | 🚧 In Progress |
| [0016](0016-http-request-tool.md) | HTTP Request Tool | 🚧 In Progress |
| [0017](0017-http-request-security.md) | HTTP Request Security | 🚧 In Progress |
| [0018](0018-http-unified-client.md) | Cliente HTTP Unificado | 🚧 In Progress |
| [0019](0019-http-client-centralization.md) | Centralização do Cliente HTTP | 🚧 In Progress |
| [0020](0020-mcp-implementation.md) | Implementação do Model Context Protocol (MCP) — núcleo, extensões e política de execução local | 🚧 In Progress |
| [0021](0021-mcp-native-mode.md) | MCP Modo Nativo (v9; plano estável, identidade MCP e diagnóstico sem ruído de rotina entregues; qualificação real pendente) | 🚧 In Progress |
| [0022](0022-welcome-wizard.md) | Welcome Wizard — provas de conexão no serviço de provedores, com falha de transporte local (issue #1008) | ✅ Done |
| [0023](0023-deep-links.md) | Deep Links Internos (`assistente://`) | ✅ Done — roteamento compartilhado na leitura e no menu de mensagens |
| [0024](0024-speech-architecture.md) | Arquitetura de Voz (TTS/STT) | 🚧 In Progress |
| [0025](0025-interaction-profiles.md) | Arquitetura de Perfis de Interação por Voz (v2) | 🗄️ Superseded |
| [0026](0026-credential-fixes.md) | Correções no Sistema de Credenciais | ✅ Done |
| [0027](0027-profiles-refactor.md) | Refatoração ProfilesPage | 🚧 In Progress |
| [0028](0028-componentization.md) | Componentização Frontend | 🚧 In Progress |
| [0029](0029-auto-update.md) | Sistema de Auto-Update | 🚧 In Progress — download com prazos próprios e cancelamento; instalador inclui CLI e PATH por usuário; teste manual de UAC com outra conta pendente |
| [0030](0030-email-system.md) | Sistema de Email | 📋 Open |
| [0031](0031-email-refinements-security.md) | Email + Chat Security | 📋 Open |
| [0032](0032-editor-rico.md) | Editor Rico + Inline Chat | 🚧 In Progress |
| [0033](0033-mcp-oauth-autodiscovery.md) | MCP OAuth Auto-Discovery; dados descobertos visíveis sem DCR; scopes limitados ao recurso | ✅ Done |
| [0034](0034-unified-workspace.md) | Unified Workspace — perfil do chat por conversa, modelo por aba e ações na toolbar do workspace | ✅ Done |
| [0035](0035-split-view.md) | Split View | 📝 Draft |
| [0036](0036-plan-tasklistmanager.md) | Task List Manager Feature | 🚧 In Progress (leitura por atividade local entregue) |
| [0037](0037-sdk-migration-chat-provider.md) | SDK Migration + ChatProvider Interface | 🚧 In Progress |
| [0038](0038-voice-model-refactor.md) | Refatoração do Modelo de Voz (por Role) | ✅ Done |
| [0039](0039-tool-calling-revamp.md) | Tool Calling — Revamp & Enhancements; orçamento de buscas locais | 🚧 In Progress |
| [0040](0040-backend-driven-messaging.md) | Backend-Driven Messaging — Desacoplamento Frontend↔Mensagens; isolamento, progresso cronológico e anúncios arbitrados | ✔️ Accepted |
| [0041](0041-proactive-tts.md) | TTS Proativo (Backend-Driven) | 🚧 In Progress |
| [0042](0042-chat-surface-context.md) | Chat Surface Context | 🚧 In Progress |
| [0043](0043-tts-stt-voices.md) | Evolução TTS/STT: Vozes (Assistant + User) | 🗄️ Superseded |
| [0044](0044-profile-settings-revamp.md) | Profile Settings Revamp (Tabbed Panels) | 🚧 In Progress |
| [0045](0045-cli-interface.md) | Interface CLI como alternativa ao Wails, com listagem autenticada de modelos | 🚧 In Progress — CLI Linux/macOS validada sem CGO no CI; validação manual de `wails dev` pendente |
| [0046](0046-uuid-migration.md) | Migração de IDs Sequenciais para UUIDv7 | ✅ Done |
| [0047](0047-import-export.md) | Importação e Exportação de Conteúdo | 🚧 In Progress |
| [0048](0048-jobs-database-migration.md) | Migração de Jobs para Banco de Dados | ✅ Done |
| [0049](0049-mcp-database-migration.md) | Migração de MCP Servers para Banco de Dados | 🚧 In Progress |
| [0050](0050-profiles-database-migration.md) | Migração de Profiles para Banco de Dados (adiada) | 📝 Draft |
| [0051](0051-skills-database-migration.md) | Migração de Skills para Banco de Dados | 📝 Draft |
| [0052](0052-multi-user-accounts.md) | Sistema de Contas de Usuário — autenticação aguarda startup no desktop | 🚧 In Progress |
| [0053](0053-mcp-graceful-degradation.md) | Degradação de MCP nativo substituída pelo plano estável da AEP-0021 v9 | 🗄️ Superseded |
| [0056](0056-workspace-self-contained-tabs.md) | Workspace com Abas Autocontidas | ✅ Done |
| [0057](0057-chat-session-identity.md) | Sessões de Superfície e Timeline de Chat — fan-out e rascunho PR3 | ✅ Done |
| [0058](0058-global-accessibility-voice-arbitration.md) | Arbitragem Global de Acessibilidade e Voz | ✅ Done |
| [0059](0059-long-conversation-performance.md) | Performance de Conversas Longas | 🚧 In Progress — janela, timeline, detalhes lazy, contagem indexada e memoização da lista entregues; demais conteúdos pesados seguem pendentes |
| [0060](0060-command-policy-parser.md) | Parser e Política de Comandos | ✅ Done |
| [0061](0061-credential-loss-incident-and-defenses.md) | Incidente de Perda de Credenciais e Defesas | ✔️ Accepted |
| [0062](0062-profile-application-and-local-provider-auth.md) | Aplicação de Perfil por conversa/aba, padrão do app e Auth de Provider Local | ✅ Done |
| [0063](0063-tool-invocations-and-common-executor.md) | Tool Invocations e Executor Comum | ✅ Done |
| [0064](0064-streaming-recovery-explicito.md) | Recuperação explícita de resposta interrompida (continuação) e cancelamento de geração | ✅ Done — recuperação automática de texto, retomada explícita por limite de saída e cancelamento implementados; comentários SSE preservam a requisição Responses |
| [0065](0065-llm-rate-limiting.md) | Rate Limiting nas Chamadas ao Provedor LLM | ✅ Done |
| [0066](0066-connection-status-indicator.md) | Indicador de Status de Conexão com a API LLM | ✅ Done |
| [0067](0067-tasklist-domain-events-and-custom-actions.md) | Eventos de Domínio de Tasklists e Custom Actions | 🚧 In Progress (contexto de coluna entregue, cobertura no JobBuilder pendente) |
| [0068](0068-subagentes-segundo-plano.md) | Sub-agentes em segundo plano (tool de sub-conversas) | ✅ Done |
| [0069](0069-feed-read-tool.md) | Tool `feed_read` (RSS/Atom/JSON Feed/Podcast → JSON canônico) | ✅ Done |
| [0070](0070-web-search-tool.md) | Tool `web_search` (busca web → JSON canônico paginável) | ✅ Done |
| [0071](0071-structured-tool-output-size-policy.md) | Política canônica de tamanho para saídas estruturadas | ✅ Done |
| [0072](0072-skill-catalog-and-loading.md) | Skill Loading Runtime | ✅ Done |
| [0073](0073-tasklist-conversation-linking.md) | Vínculo de Tasks e Tasklists a Conversas | ✅ Done |
| [0074-A](0074-prompt-cache-e-contexto-dinamico.md) | Prompt Cache, Custo de LLM e Layout da Request ⚠️ | 🚧 In Progress |
| [0074-B](0074-database-compaction-and-retention.md) | Compactação e Retenção do Banco de Dados ⚠️ — legado concluído; qualificação das extensões pendente; índices da outbox v49 | 🚧 In Progress |
| [0075](0075-context-providers.md) | Context Providers | ✅ Done |
| [0076](0076-schema-versioning-migrations.md) | Versionamento de Schema do Banco (schema_migrations) | ✅ Done |
| [0077](0077-tool-planner-and-tools-subsystem-evolution.md) | ToolPlanner e Evolução do Subsistema de Tools | ✅ Done |
| [0078](0078-deprecacao-toolcalls-em-mensagens.md) | Deprecação de `tool_calls` em Mensagens | ✅ Done |
| [0079](0079-editor-modo-apresentacao-reveal.md) | Modo Apresentação Reveal.js no Editor | ✅ Done |
| [0080](0080-surface-context-unificado.md) | SurfaceContext Unificado | 🚧 In Progress |
| [0081](0081-politica-tools-por-perfil-e-carregamento-sob-demanda.md) | Política de Tools por Perfil e Carregamento sob Demanda | ✔️ Accepted |
| [0082](0082-network-trust-allowlist.md) | Network Trust Allowlist | ✅ Done |
| [0083](0083-channels-database-migration.md) | Migração de Canais e Contatos para Banco de Dados | ✅ Done |
| [0084](0084-agentes-acp-como-providers.md) | Agentes de código ACP como providers LLM | 🚧 In Progress |
| [0085](0085-i18n-de-dialogos-do-questionnaire.md) | i18n dos diálogos que o backend manda para a tela (questionnaire) | ✅ Done |
| [0086](0086-registro-acp-descoberta-e-instalacao-de-agentes.md) | Descoberta e instalação de agentes pelo registro ACP | ✅ Done |
| [0087](0087-tela-de-erro-acessivel-e-diagnosticavel.md) | Tela de erro acessível e diagnosticável | 🚧 In Progress |
| [0088](0088-strangler-fig-borda-wails-app.md) | Concluir migração Strangler Fig da borda Wails (`App`) | ✅ Done |
| [0089](0089-terminais-como-recursos-efemeros.md) | Terminais como recursos efêmeros | 🚧 In Progress |
| [0090](0090-ordem-botoes-dialogos.md) | Ordem de botões em diálogos (confirmação antes de cancelar) | ✅ Done |
| [0091](0091-dialogos-de-decisao-unificados.md) | Diálogos de decisão unificados e ilhas documentais (Windows + NVDA) | ✅ Done |
| [0092](0092-filesystem-path-trust-allowlist.md) | Allowlist escopável de paths fora do sandbox (filesystem trust) | ✅ Done |
| [0093](0093-leitura-documentos-como-markdown.md) | Leitura unificada de documentos como Markdown (`read_file` / busca) | ✅ Done |
| [0094](0094-navegacao-em-conteudo-renderizado.md) | Navegação em conteúdo renderizado | ✅ Done — isolamento da leitura vinculado ao painel ativo e ao modal do topo |
| [0095](0095-mermaid-acessivel-e-resiliente.md) | Mermaid acessível e resiliente | ✅ Done |
| [0096](0096-baseline-operacional-de-tools-por-perfil.md) | Baseline operacional de tools por perfil, incluindo administração sob demanda | ✅ Done |
| [0097](0097-capabilities-de-protocolo-por-provedor.md) | Capabilities de protocolo configuráveis por provedor | 🚧 In Progress — leitura de raciocínio público no streaming de Chat Completions |
| [0098](0098-limite-de-saida-e-tool-calls-truncadas.md) | Limite de saída e tool calls truncadas (inclui diagnóstico do esforço enviado em Chat Completions) | ✅ Done |
| [0099](0099-patch-canonico-multi-hunk.md) | Patch canônico multi-hunk | ✅ Done |
| [0100](0100-progresso-unificado-por-conversa.md) | Progresso unificado por conversa | ✅ Done |
| [0101](0101-profiles-descobríveis-e-delegacao-autorizada.md) | Profiles descobríveis, delegação autorizada e grants específicos de jobs com o catálogo da conta | ✅ Done |
| [0102](0102-resultados-grandes-de-tools.md) | Resultados grandes de tools | ✅ Done |
| [0103](0103-comandos-acionadores-e-camadas-contextuais.md) | Comandos, acionadores e camadas contextuais (exclusão confirmada aguarda fechamento do diálogo; diagnóstico redigido cobre admissão e preparação visual, inclusive catálogo indisponível; paleta Ctrl+Shift+P sem anúncio duplicado; picker aguarda troca assíncrona e recupera foco na falha; transição de rota comprovada; mapa de teclado notificado após prontidão na troca de workspace; aceites pendentes preservados) | 🚧 In Progress |
| [0104](0104-tool-invocations-como-ledger-canonico.md) | Tool invocations como ledger canônico; vínculos, índices de histórico e medição reproduzível da projeção (#776) | In Progress — ledger concluído; isolamento por execução do chat em implementação (AEP-0116) |
| [0105](0105-reautorizacao-oauth-mcp-nativo.md) | Reautorização OAuth interativa para MCP nativo | 🚧 In Progress — recuperação interativa implementada; confirmação com servidor real e NVDA pendente; legado exige migração explícita |
| [0106](0106-contencao-do-pipeline-de-jobs.md) | Contenção do pipeline de jobs (limite de concorrência + cache por slug) | 🚧 In Progress |
| [0107](0107-tool-execution-ux.md) | Experiência de execução de tools: estado, contexto e resultados acionáveis | ✅ Done — chamada expansível e rótulos localizados das ferramentas nativas |
| [0108](0108-sessao-acp-presa-diagnostico-e-recuperacao.md) | Sessão ACP presa: diagnóstico e recuperação | 🚧 In Progress |
| [0109](0109-concorrencia-na-configuracao-da-tasklist.md) | Controle de concorrência na configuração da tasklist (workflow e custom actions) | ✅ Done |
| [0110](0110-fontes-explicitas-de-credenciais.md) | Fontes explícitas de credenciais | ✅ Done |
| [0111](0111-inicializacao-desktop-exclusiva.md) | Inicialização desktop exclusiva | 🚧 In Progress |
| [0112](0112-oauth-compartilhado-e-autorizacoes-unificadas.md) | OAuth compartilhado e autorizações unificadas — ChatGPT, MCP, recuperação/migração, Slack por conexão e CredManager; aceites funcionais confirmados em 05/10/2026; diagnósticos de refresh e escopos PKCE | 🚧 In Progress — diagnóstico e recuperação interativa implementados; confirmação em ocorrência real e NVDA pendentes |
| [0113](0113-capabilities-parametros-e-custos-de-modelos.md) | Compatibilidade de parâmetros por modelo e provedor — fases 1–3 concluídas nos PRs #889, #909 e #919; fase 4 de vozes TTS concluída com a fase 5 da AEP-0115 | ✅ Done |
| [0114](0114-criacao-de-provedores-e-credenciais-unificadas.md) | Criação de provedores e credenciais unificadas | ✅ Done — preferências ChatGPT, menu API/ACP, comandos e CredManager compartilhado; rota padrão e menu Ações corrigidos |
| [0115](0115-catalogo-publico-provedores-modelos.md) | Catálogo público de provedores e modelos | ✅ Done — fases 1 e 2 implementadas; fase 3 concluída com persistência explícita, formulário por perfis e fábrica backend allowlisted; onboarding desktop compartilha o formulário; CLI consolidada com autenticação e cadastro compartilhados; fase 4 concluída com resolução exata, vínculos privados por conexão e contratos compartilhados entre editor e envio, com recuperação de falhas no editor, inclusive para seleções herdadas e esforço por modelo do login ChatGPT; fase 5 de vozes concluída; Cohere e Ollama usam OpenAI-compatible; fase 6 concluída com manutenção editorial, auditoria mensal das rotas e da cobertura de chat e síntese OpenRouter e validação antes da publicação |
| [0116](0116-timeline-canonica-backend.md) | Timeline canônica de chat do backend à apresentação | Done — escopo implementado e critérios locais verificados; entrega sujeita aos gates do PR #1040; retorno ao chat, controle terminal e retomada autenticada com retenção de leitura documentados em 20/11/2026; leitura local de itens persistidos durante erro de sincronização e elegibilidade de retomada por limite de saída; reuso do resumo anterior ao turno na retomada e leitura Markdown contínua de raciocínio longo na ordem das etapas e prévia acessível na navegação; páginas saudáveis da limpeza de órfãos dispensam transação de escrita |
| [0117](0117-autorizacoes-unificadas-em-banco.md) | Autorizações unificadas em banco para rede, shell, filesystem e ACP | Done |
| [0118](0118-workspaces-em-pastas-e-indice-no-banco.md) | Workspaces em pastas e índice no banco | Done |
| [0119](0119-plugins-e-repositorios.md) | Plugins, repositórios e distribuição de recursos. O Builder exporta agentes e hooks das revisões instaladas para os clientes de origem compatíveis, com os arquivos de apoio. Inclui retomada de atualização e entrega de evento a jobs de plugins homônimos. Inclui continuidade de vínculos de provedores equivalentes, substituição revisada na prévia de atualização e nos detalhes, consumidores ACP e conversas com modelo herdado, critérios de interoperabilidade e leitura dos detalhes do catálogo por plataforma e exportação compartilhada de skills e MCP remotos com aferição do manifesto e descoberta de componentes no CI e amostra do pacote para aferição no Cursor e recursos nativos em seleções mistas. O CI verifica também a descoberta do MCP stdio pelo Codex. A importação inclui agentes declarados por arquivo no manifesto Claude Code e agentes das pastas convencionais ou dos caminhos declarados pelo Cursor. O leitor também reconhece manifestos legados de Copilot CLI e extensões Gemini CLI com skills e MCP remotos. A prévia identifica diferenças e plugins vinculados ao MCP. A mesma URL também é verificada entre servidores com nomes distintos. Os detalhes permitem revisar a troca de transporte no mesmo cadastro. O vínculo com skills locais inclui os arquivos de apoio na revisão. A recuperação também confere o comando, os argumentos e o ambiente de conexões stdio nativas. A troca de configuração OAuth preserva a conexão vigente durante a autenticação no destino. O vínculo de modelos de lista inclui workflow e tarefas iniciais. O chat distingue as origens de perfis compartilhados quando os acessos diferem. A entrega de regras por arquivo inclui o provedor nativo e a guia de gerenciamento em Configurações. Regras permanentes do repositório respeitam o projeto do turno. Skills Claude com comandos inline também podem incluir documentação. O Builder inclui regras pessoais e do projeto no ZIP. A conversa já permite criar e editar projetos por revisão, descobrir recursos e conferir a prévia. O contrato inclui gestão e entrega do ZIP por link ou caminho autorizado. | In Progress |
| [0120](0120-migracao-desktop-wails3.md) | Migração do desktop para Wails 3 — integração paralela à main, piloto de acessibilidade, paridade, distribuição e reversão | Draft |
| [0121](0121-monitores-de-execucao-e-eventos.md) | Monitores nativos de conversa, subagentes, jobs e plugins com shell e WebSocket | Draft |

Correções paralelas posteriores à revisão da AEP-0103 estão registradas nas seções 10 e 11 da tasklist de conclusão: bridge, importação, restore, outbox, lifecycle e a primeira rodada real de produto. O executor desktop usa `newCommandDesktopExecutor` e `commandconfig.ProjectComplete`; autenticação é por sessão local sem JWT, a bridge é assíncrona com shutdown/join, e recovery é preflight somente leitura fail-closed sem reconciliação interprocesso. A limitação inicial de entrega somente de resumo/status foi resolvida na seção 14: `workspace.list` entrega resultado efêmero no picker compartilhado. A seção 15 liga a seleção da paleta à resolução de configuração persistida, supressão e recusa sem fallback, inclusive na bridge. A falha histórica de `internal/acpregistry` não reapareceu nas suítes completas das seções 12–14, mas sua causa não foi certificada. Providers/transporte de UI, origens físicas, recovery R04 e o aceite BASE-PRONTA permanecem pendentes.

Acompanhamento vigente da AEP-0103 (16/09/2026): [tasklist de conclusão integral](0103-tasklist-conclusao.md) e [revisão técnica](0103-revisao-integral-2026-09-16.md). A [tasklist de infraestrutura](0103-tasklist-infraestrutura.md) permanece como histórico. Os 84 itens de infraestrutura (53 marcados/31 abertos no documento histórico) são distintos dos 83 critérios finais; a contagem 81/84 foi invalidada por misturar os dois conjuntos. A revisão preserva a base testada e explicita defeitos, montagem produtiva incompleta e interfaces/migração pendentes em 12 gates rastreáveis. O AEP continua **In Progress**, sem aceite de BASE-PRONTA ou alegação de que restam apenas testes manuais; a extensão de manutenção não altera o aceite da retenção legada da AEP-0074-B.

A seção 12 registra a divisão contextual aprovada: foco/modal/IME/surface são
revalidados na UI antes do efeito visual; providers locais de backend mantêm
sessão, versões e alvos autoritativos. Não existe reader de DOM por Wails sob
DispatchGate. A seção 13 registra o handoff produtivo para `help.shortcuts.show`,
com entrega única, confirmação correlacionada e desfecho no ledger. O picker
reutiliza o painel de ajuda existente por esse percurso; não houve migração
geral dos atalhos. R01 e o aceite BASE-PRONTA permanecem abertos.

A seção 14 atualiza a limitação histórica da listagem: `workspace.list` agora
entrega DTO efêmero ao picker pelo mesmo executor, somente após sucesso
persistido e reautenticação. Histórico/replay permanecem redigidos; resposta
obsoleta não abre UI. Isso não migra a operação de troca de workspace nem
fecha o gate completo de catálogo, configuração ou BASE-PRONTA.

> **Números livres:** 0054 e 0055 estão vagos (lacunas). Novos AEPs devem ser
> numerados sequencialmente a partir do **maior número existente** (0109 → próximo
> 0110), salvo decisão explícita de reaproveitar uma lacuna.

## Status Legend

- 📝 **Draft** — em discussão/design (inclui status "Proposto" e "Rascunho")
- 📋 **Open** — aprovada, aguardando implementação
- 🚧 **In Progress** — sendo implementada
- ✅ **Done** — implementada (inclui "Concluído"/"Implementado")
- ✔️ **Accepted** — aceita como contrato/decisão vigente, mesmo sem 100%
  implementada. `Accepted` é o status canônico; `Aceito` é apenas alias
  histórico de leitura e não deve ser usado no topo de documentos novos.
- 🗄️ **Superseded** — substituída/obsoleta (mantida como registro histórico)
- ❌ **Deprecated** — desprezada/cancelada

O status descreve o estado do **escopo aceito**, não a idade do documento.
Fases explicitamente adiadas para outra issue ou outro AEP não impedem `Done`
quando os critérios de aceitação do escopo entregue estão completos. Toda
mudança de status precisa estar apoiada por evidências no documento, como
checklists, caminhos de código, testes ou PRs.

Documento principal e índice são atualizados juntos no PR que implementa,
abandona ou substitui o trabalho. Entrega parcial permanece `In Progress` e
deve declarar o que ainda falta; uma decisão vigente que funciona como contrato,
sem exigir implementação integral, usa `Accepted`.

## Convenção de numeração e anexos

Para evitar ambiguidades como as resolvidas pela issue #263:

1. **Um número, um tema.** Cada número de AEP corresponde a **um único tema**. Dois
   documentos que se autodenominam "AEP-NNNN" para temas diferentes é uma colisão
   e deve ser resolvido (renumerar o intruso ou rebaixá-lo a apêndice do tema dono
   do número). A única exceção conhecida é a colisão 0074, ainda pendente e
   explicitamente contabilizada como dois documentos principais sob um número.
2. **Documento principal vs. apêndices.** Uma série multi-arquivo tem **um documento
   principal** (`NNNN-tema.md`, listado no índice) e **apêndices** nomeados
   `NNNN-tema-<subtópico>.md` (executive-summary, metrics, fases, quick-start,
   token-management, etc.). Apêndices **não** ganham linha própria no índice; ficam
   em [Apêndices por AEP](#apêndices-por-aep).
3. **Sem espaços nem extensões fora de `.md`.** Nomes de arquivo usam apenas
   `kebab-case` minúsculo (`0036-plan-tasklistmanager.md`). Nada de espaços ou `.txt`.
4. **Numeração sequencial.** Novos AEPs seguem o maior número existente. Lacunas
   (0054, 0055) ficam reservadas/documentadas.
5. **Status no topo do documento.** Todo AEP declara o `Status` logo após o título,
   alinhado com a legenda acima e com este índice.
6. **Status faz parte da entrega.** O PR que alterar o estado de implementação
   atualiza os checklists ou evidências do AEP, o status no topo e esta tabela.

## Apêndices por AEP

Documentos secundários que **pertencem** ao mesmo tema do AEP principal:

- **0012 — Multi-Provider LLM Architecture** (principal: `0012-llm-provider-manager.md`)
  - `0012-llm-provider-token-management.md`
  - `0012-llm-provider-token-ui.md`
  - `0012-llm-provider-test-coverage.md`
  - `0012-llm-provider-phase8-validation.md`
- **0016 — HTTP Request Tool** (principal: `0016-http-request-tool.md`)
  - `0016-http-request-examples.md`
- **0020 — Implementação do Model Context Protocol (MCP) — núcleo e extensões** (principal: `0020-mcp-implementation.md`)
  - `0020-mcp-improvements-summary.md` (histórico/superseded)
- **0024 — Arquitetura de Voz (TTS/STT)** (principal: `0024-speech-architecture.md`)
  - `0024-speech-system-status.md`
  - `0024-speech-tts-refactor.md` *(ex-"AEP-0028: Speech/TTS Refactor"; renumerado para
    cá pela issue #263 — ver [colisões resolvidas](#colisões-de-numeração))*
- **0028 — Componentização Frontend** (principal: `0028-componentization.md`)
  - `0028-component-architecture.md`
  - `0028-componentization-index.md`
  - `0028-componentization-overview.md` *(ex-`.txt`; convertido pela issue #263)*
  - `0028-componentization-executive-summary.md`
  - `0028-componentization-summary.md`
  - `0028-componentization-fases.md`
  - `0028-componentization-metrics.md`
  - `0028-componentization-quick-reference.md`
  - `0028-componentization-quick-start.md`
- **0029 — Sistema de Auto-Update** (principal: `0029-auto-update.md`)
  - `0029-auto-update-github-actions.md`
  - `0029-auto-update-portable-vs-installed.md`
  - `0029-auto-update-quickstart.md`

## Colisões de numeração

### ✅ Resolvida — "AEP-0028"
Existiam dois temas sob o número 0028: a **série de Componentização Frontend** (dona
do número) e um documento de **Speech/TTS Refactor** que se autodenominava
"AEP-0028". A issue #263 rebaixou o segundo a **apêndice do AEP-0024** (tema de voz
ao qual pertence), renomeando `0028-speech-tts-refactor.md` →
`0024-speech-tts-refactor.md` e atualizando as referências textuais (ex.: AEP-0041).

### ⚠️ Pendente — "AEP-0074"
Existem **dois temas distintos** sob o número 0074:

- `0074-prompt-cache-e-contexto-dinamico.md` (**Prompt Cache** — referenciado como
  "AEP-0074" pelas AEPs 0072 e 0075);
- `0074-database-compaction-and-retention.md` (**Compactação/Retenção do Banco** —
  referenciado como "AEP-0074" por código em `internal/` e por comentários, ex.:
  `internal/database/maintenance.go`).

A renumeração de um deles exige alterar **referências em código fora de `aep/`**, o
que está fora do escopo da issue #263 (apenas governança/docs). A colisão fica
**registrada aqui** e deve ser resolvida em uma issue/PR dedicada que também atualize
as referências no código. Até lá, o índice usa os rótulos 0074-A e 0074-B e conta
ambos como documentos principais: por isso há 102 documentos para 101 números
ocupados.

- [AEP-0110 — Fontes explícitas de credenciais](0110-fontes-explicitas-de-credenciais.md) — Done — cache command sob demanda, renovação HTTP 401 e diagnóstico de execuções


Recuperação de ferramentas MCP desconectadas (28/10/2026): AEPs 0049, 0105 e
0112 permanecem **In Progress**; AEP-0081 permanece **Accepted**. Extensão de
carregamento sob demanda implementada e coberta por regressões, com confirmação real/NVDA pendente.

AEP-0115 / PR #933: fábrica catalogada sem presets locais duplicados; criação
com chave usa a transação cofre/consumidor e referência por conexão. IDs
existentes são preservados por recusa de duplicata. O onboarding desktop agora
reutiliza o formulário de provedores; a CLI usa autenticação e cadastro compartilhados, sem listas legadas
de provedores e modelos. Modelos e vozes continuam pendentes; status **In Progress**.

AEP-0113 — **Done**: retry transitório prioriza status HTTP estruturado;
regressões `TestRetryHTTPStatusOverridesErrorText` e
`TestHTTPRejectionDoesNotRetryNumbersInURL` impedem retry causado por números na URL (#1008).

AEP-0112 — **In Progress**: prova de reconexão silenciosa usa relógio virtual
com manager/SQLite reais, preservando três cenários e verificando o backoff;
mediana local 45,07 → 0,05 s. Validação real/NVDA do diagnóstico segue pendente.
