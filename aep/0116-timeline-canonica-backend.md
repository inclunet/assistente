# AEP-0116 — Timeline canônica de chat do backend à apresentação

## Status: Done — escopo implementado e critérios locais verificados; entrega sujeita aos gates do PR #1040

Data: 2026-10-30

### Estado de execução ao retornar ao chat (20/11/2026)

A apresentação consulta o estado de execução compartilhado pela conversa,
mantido pelo pipeline existente, em vez do flag inicial da superfície remontada.
Sair para configurações e voltar não deve apagar o indicador de recebimento nem
o controle de cancelamento; superfícies da mesma conversa observam a mesma
execução, preservando rascunhos e navegação próprios. Não há inferência de
atividade pela página de mensagens nem novo fluxo de envio.

`ChatSessionContext.window.test.tsx` cobre remontagem durante streaming,
novos deltas, conclusão e isolamento entre conversas. A regressão em
`e2e/chat/chat-streaming.spec.ts` verifica o texto no DOM e o cancelamento após
visitar configurações. `TestChatTimelineReopenDuringStreaming` verifica a
reabertura com banco/projetor e a entrega posterior no transporte Wails.
O encerramento inesperado da assinatura também deixa de ser silencioso:
`chat:timeline_closed` carrega somente `conversationId`, `surfaceId` e `windowId`,
após liberar a capability. Essa exceção de controle foi aprovada pelo mantenedor
em 20/11/2026; não transporta conteúdo, motivo interno nem autorização renovada.
Close voluntário não sinaliza falha; troca local de sessão bloqueia o controle
da geração anterior. O limite de 1 segundo continua valendo para conteúdo.

O cliente conserva o snapshot e tenta recuperar automaticamente, uma vez por
interrupção e de forma compartilhada entre superfícies da conversa. Uma nova
entrega válida reabilita a tentativa automática; não há polling de recuperação.
Uma assinatura encerrada exige nova inscrição via Open autenticado, restaurando
modo e posição. Uma assinatura vigente usa Refresh. O candidato só é promovido
quando comprova continuidade do conteúdo protegido; ausência na página não
significa perda de dados no backend. A UI de recuperação aparece apenas se a
tentativa falhar ou não puder reconciliar o conteúdo. Esta automação foi solicitada
pelo mantenedor em 20/11/2026, substituindo o clique como primeira resposta.
Reservas e leitores antigos não migram entre capabilities: sua existência
impede essa reconexão até liberação explícita. Candidato recusado é fechado;
falha de cleanup permanece rastreável para nova tentativa. Controle atrasado
da inscrição anterior e respostas RPC após encerramento não restauram atividade.

Fechar a inscrição não encerra a execução nem descarta turnos ativos/voláteis do
projetor; o banco conserva o conteúdo persistido.

Revisão ReviewPlease: a retomada de uma janela com foco/leitura retidos usa
`Open.resume` opcional (`storageIncarnation`, `mode`, `beforeCursor`, `afterCursor`,
`retainedItemIds`). O snapshot fornece `storageIncarnation`; a retomada retida
exige a mesma encarnação e não transporta interações através de importação.
O backend revalida versão, escopo, identidade e fronteiras, reutiliza a seleção
de retenção e devolve atomicamente modo, janela e retenções. Não há sequência
frontend Open → SetRetention → Navigate. IDs comprovadamente removidos deixam
a retenção; consulta/cursor inválido recusa a retomada sem abandonar o visual.
A intenção atual de foco pode ser liberada com a inscrição encerrada, sem RPC
no handle morto; o próximo Open continua autorizando/reconciliando esses IDs.
A recuperação nas mensagens recentes consulta essa mesma intenção atual, sem
alterar o snapshot canônico: após liberar a interação, retenções do snapshot
antigo não bloqueiam a tentativa. Regressão em `chatTimelinePresentation.test.ts`
cobre recusa enquanto retido e recuperação após liberação com cursor inválido.
Provas: `TestTimelineResumePreservesRetainedWindowOutsideTail`,
`TestTimelineResumeRevalidatesRetentionAndBounds` e regressões de cliente.

Provas: `TestTimelineEventStreamTerminalControl`, testes de reconexão e corridas
em `chatTimelineClient.test.ts` e integração em `chatTimelineWails.test.ts`.
O caminho silencioso foi identificado no código e reproduzido com cancelamento;
não há evidência para atribuir a ocorrência relatada a uma falha específica do
log local. Status **Done** mantido para o contrato com esta correção.

### Apresentação da recuperação do histórico (15/11/2026)

Falhas de sincronização sem conteúdo protegido disponibilizam a ação de
sincronização na toolbar, anunciada sem deslocar o foco. Conteúdo protegido ou
recuperado que exige atenção abre um diálogo de decisão na superfície ativa;
uma leitura e liberação explícita preservam as capabilities e exigem confirmação.
Se o fechamento da superfície foi recusado, a recuperação permanece acessível
no host global; seu adiamento mantém a inscrição e oferece retomada na toolbar
principal. A fila conserva a origem de foco entre decisões consecutivas. Falha da sincronização oferece recuperar nas mensagens recentes,
mantendo as guardas de retenção. Testes de `ChatTimelineRecovery.test.tsx`
cobrem navegação, aviso, decisões, adiamento, liberação e falhas. A confirmação
com NVDA no aplicativo instalado permanece pendente. Status **Done** mantido.

### Retorno ao chat após fechar a última janela (14/11/2026)

Se a última janela fechar e não houver conteúdo protegido, o coordenador de
época e seu cache dispensável são liberados; uma reabertura aceita o snapshot
da nova instância sem comparar épocas ou sequências distintas. Quando o
fechamento ainda está em curso, uma nova superfície aguarda sua conclusão,
inclusive se o Open anterior ainda não retornou. Falha de cleanup continua
exigindo retry explícito; itens ativos ou voláteis não são descartados.
Ao desmontar durante essa espera, a abertura pendente é cancelada antes de
registrar uma nova capability. Exclusão e reset também invalidam essas aberturas,
mesmo após a coleta do coordenador. `chatTimelineClient.test.ts`,
`chatTimelinePresentation.test.ts`, `chatCompletion.test.ts` e `ChatSessionContext.window.test.tsx`
cobrem época nova, remontagem, corridas e conteúdo protegido. Status **Done** mantido.

### Recolhimento acessível ao concluir (14/11/2026)

A cadeia de comentários, ferramentas e segmentos de raciocínio de mensagens salvas inicia recolhida. Seus controles de raciocínio ficam acessíveis ao expandir a cadeia. Quando só há raciocínio, seu próprio botão continua disponível sem um segundo controle de cadeia. A regra vale inclusive
no modo de leitura; sua expansão é uma escolha explícita e é mantida ao sair da
leitura. Ela também é recolhida ao fim do streaming, exceto durante
leitura da mensagem, foco em elemento da cadeia ou interação retida por diálogo,
preservando a posição e o retorno do foco mesmo após uma nova tentativa.
O indicador do botão é decorativo e não integra seu nome acessível. Os testes de
`ChatMessage.test.tsx` e `chat-chronology.spec.ts` cobrem histórico, conclusão,
expansão e preservação de leitura/foco;
a confirmação com NVDA no aplicativo continua necessária. Status **Done** mantido.

### Foco em links durante atualização (13/11/2026)

Quando o HTML Markdown muda, um link focado é recuperado somente se o mesmo
destino e texto forem inequívocos e nenhum outro controle tiver assumido o foco.
`MarkdownRenderer.test.tsx` cobre atualização, foco externo e destinos iguais
com textos distintos, inclusive links em tabelas, verificando `preventScroll`.
A navegação real com NVDA ainda precisa de validação;
isso não demonstra preservação do cursor virtual em todos os conteúdos.

O escopo aceito das fases 1–5 está implementado, com os critérios abaixo
verificados. Este status não afirma CI verde antecipadamente: o PR #1040 só
pode ser entregue como pronto após CI e review remota sem pendências, conforme
AGENTS.md. Não depende de outro recorte de implementação.

### Preparo das provas de envio e áudio (08/11/2026)

Os testes de envio/retry e persistência de áudio usam `dbfixture.Open` para
copiar o schema produtivo em bancos privados. Mantêm dados, sessões, eventos,
transcrições, revisão da timeline e assertions de cada cenário. A prova que
remove uma versão de migração continua verificando recusa antes da escrita;
bootstrap e migrações não passam pela fixture de comportamento. Medições e
limites em `docs/operations/ci-test-cost.md` (#1008). Status **Done** preservado.

### Manutenção das provas de portabilidade (08/11/2026)

As provas de histórico de execuções e anexos reutilizam somente o schema
produtivo migrado, em bancos privados por teste. Dados, importações, validação
do grafo, rollback e assertions permanecem próprios de cada cenário. Os mesmos
11 testes principais / 21 casos da seleção local passam antes/depois; medições
em `docs/operations/ci-test-cost.md` (issue #1008). Não há mudança no contrato
canônico ou no escopo concluído; o status **Done** permanece.

### Consultas preparadas e qualificação do SQLite (08/11/2026)

A investigação localizou recompilação de SQL na abertura: o driver anterior
mantinha o texto em `Prepare`, mas recompilava a consulta na execução. O uso
isolado de `PrepareStmt` do GORM não resolvia esse custo. O mantenedor autorizou
qualificar `modernc.org/sqlite` com o adaptador oficial do GORM e Go 1.26,
sem fork, e revisar a decisão do AEP-0074 caso aprovada a qualificação.

`internal/sqlite` compõe o adaptador oficial, selecionando o driver pure Go,
o formato de datas SQLite já persistido e a tradução dos mesmos erros de
unicidade/PK/FK. Aplicação e fixtures usam esse ponto único. Não há alteração
manual de dados, formato de anexos ou política de retenção.

O leitor prepara seis formas fixas: página inicial/final, com/sem pai,
leitura limitada das fontes e contagem de filhos. Os builders são os mesmos usados na execução.
Preparo ocorre antes da transação; a primeira leitura continua autorizando e
fixando seu snapshot, e `Tx.StmtContext` vincula os planos à mesma transação.
O conjunto não armazena resultados nem parâmetros e não cresce com IDs ou
paginação. Os handles são liberados pelo `sql.DB.Close`; banco reaberto recebe
outro leitor. Falha parcial fecha os handles criados e permite nova tentativa.

A qualificação encontrou e corrigiu um falso conflito no AEP-0103: o driver
pode reler UTC como fuso fixo de offset zero. O comparador de configuração agora
compara instantes, normalizando somente cópias em memória; não muda os horários
persistidos, não ignora nanossegundos nem campos de autorização. O round-trip
real de importação passou após a correção, sem enfraquecer seus testes.

As consultas também deixam de repetir a seleção recursiva por execução e
colunas de agrupamento funcionalmente determinadas pela identidade. O orçamento
continua incluindo todas as identidades antes de transportar conteúdo; acima
da cota, somente uma linha de controle atravessa o resultado SQL. Não houve
relaxamento de limites, alterações da fixture histórica ou retirada de testes.

Prova final do caminho produtivo, Windows/amd64, Intel Core Ultra 7 155H,
Go 1.27.1 (mesmo compilador do baseline), cinco amostras de 20 iterações,
GOMAXPROCS padrão (22), sem outras suítes em execução. Na fixture histórica
com resultado de 1 KiB, medianas de tempo 4,133760 / 10,856590 / 14,621140 ms
para 100/500/1.000 mensagens, contra tetos 4,4436 / 13,9692 / 15,9204 ms.
Payload 36.477 / 85.960 / 85.961 bytes; medianas independentes de alocação
729.268 / 1.566.436 / 1.559.448 B/op, também abaixo dos tetos históricos.
O preparo inicial está incluído, sem aquecimento adicional no benchmark.
Resultados de ferramenta de 100 KiB/10 MiB permanecem fora da janela:
o maior payload dessas fixtures foi 85.969 bytes.

`BenchmarkCanonicalTimelineColdOpen` mede separadamente abrir pool, preparar,
ler, serializar e fechar a cada operação, em banco em arquivo; não promete
cache frio do SO/disco. No mesmo Go 1.27.1 e protocolo de cinco amostras de
20 operações, o controle com SQL/leitor/driver de `379e49b62` mediu
9,938080 / 17,841930 / 22,080020 ms; a implementação final mediu
11,536935 / 18,459405 / 26,881975 ms. Há custo adicional de primeira abertura
(de 0,62 a 4,80 ms nestas fixtures), não uma melhora universal. A inicialização
atômica das seis formas mantém mapa imutável e evita estados concorrentes de
preparo parcial por consulta. Esse custo é amortizado ao reutilizar o leitor.

Go 1.26.0 foi qualificado separadamente, sem recalibrar os tetos históricos:
controle `379e49b62` em 6,280025 / 14,295700 / 18,055835 ms e implementação
final em 4,705275 / 11,843780 / 14,279225 ms. Os resultados de compiladores
diferentes não são usados para atribuir ganho à implementação. O desempenho
medido combina simplificação SQL e consultas preparadas, não apenas o driver.

Reprodução: compilar `./internal/app` com `go test -c -o` sob `build/bin/`,
executar o binário com `-test.run=^$`,
`-test.bench=^BenchmarkCanonicalTimelineWindow$|^BenchmarkCanonicalTimelineColdOpen$`,
`-test.benchmem -test.benchtime=20x -test.count=5`. Usar o mesmo compilador,
máquina e fixtures no controle; calcular medianas, sem escolher a melhor amostra.
Todos os temporários e caches ficam sob `build/bin/` conforme AGENTS.md.

A qualificação cobre migração/reconstrução de tabela com conteúdo e datas,
FKs, triggers, rollback, snapshots WAL, cancelamento, preparação concorrente,
falha parcial, troca de conexão e reabertura. A checagem de DDL admite somente
a variação equivalente de aspas no nome da tabela produzida pelo adaptador
oficial; continua rejeitando mudança de tipo, CHECK ou identidade. Fixtures de
contenção usam a mesma DSN/busy timeout da produção, sem novos retries.

Builds CLI com Go 1.26 e CGO desativado passaram para Windows/amd64,
Linux/amd64 e arm64, macOS/amd64 e arm64. Isso prova compilação; execução
nativa local foi verificada no Windows. Testes ACP não são executados localmente
por orientação do mantenedor; sua validação continua no CI. Não houve alteração
do banco pessoal nem alegação de medição em sessão instalada. A prova produtiva
acima usa o leitor real da aplicação, sem driver experimental ou fork.

A primeira rodada Copilot no PR #1040 identificou que a espera do mutex de
preparo ignorava cancelamento. A exclusão agora usa aquisição cancelável,
preservando inicialização atômica e mapa imutável. A regressão ocupa a única
conexão, comprova a primeira espera por `WaitCount`, exige o término da segunda
abertura antes de liberar o pool e confirma recuperação posterior. Ela falhou
com o mutex anterior e passou em dez repetições com a correção; 53 testes
focados de timeline, vet e lint incremental também passaram. Revisão
independente adicional aprovou a correção sem pendências.

Nova medição após essa correção, mesmo Go 1.27.1 e protocolo: medianas
3,984585 / 10,418035 / 12,848895 ms, payload 36.477 / 85.960 / 85.961 bytes
e 727.394 / 1.584.730 / 1.562.856 B/op. Todos os limites originais continuam
atendidos. As medições anteriores permanecem registradas para não esconder
variabilidade. CodeRabbit pulou a revisão por exceder seu limite de 100
arquivos; a migração mecânica de imports faz parte do diff revisado localmente.

O CI com detector de corrida expôs duas fixtures concorrentes que abriam
SQLite em rollback journal e com espera nativa zero: reserva única do ledger
e revogação HTTP durante execução. Ambas passam a usar `SQLiteDSN` e WAL como
na aplicação, sem mudar concorrência, asserções, limites de pool ou adicionar
retry. Passaram 98 testes de ledger, 30 de HTTP e cem repetições de cada caso,
mais vet/lint focados e revisão independente. A confirmação sob detector de
corrida fica no CI do commit corrigido; não se apresenta repetição sem race
como substituta dessa prova.

Revisão independente `review_canonical_cleanup`: revisão inicial, incrementos
e revisão final do diff completo, incluindo arquivos novos, sem pendências
funcionais. A documentação recebeu uma rodada adicional sem pendências.
Go 1.26: build e vet passaram; lint incremental contra `379e49b62` retornou
zero ocorrências (o lint global possui ocorrências preexistentes). A seleção
ampla sem ACP cobriu mais de cinco mil testes; regressões encontradas foram
corrigidas e revalidadas. A rodada final passou nos 3 testes do adaptador,
499 de chat, 179 de configuração e 395 de banco. TypeScript, ESLint e Stylelint passaram.
Vitest teve 7.044 aprovações e uma falha de espera no Topbar sob carga;
a repetição do arquivo completo passou em 122/122, sem alteração de código
frontend. CI e review remota permanecem gates da entrega.

### Seleção única e leitura limitada das fontes (07/11/2026)

`ReadBoundedTimelineSources` reúne autorização, seleção da execução vigente,
orçamento e leitura. A consulta materializa apenas identidades e contagens de
bytes; o conteúdo só participa do resultado quando o orçamento completo permite.
O resultado distingue ausência autorizada, excesso de orçamento e conversa
inacessível, inclusive quando há ferramentas sem mensagens persistidas.
Datas lidas como texto também participam do orçamento antes do scan.

Janela, publicação de turno e seleção de itens usam esse leitor. Sai o callback
opcional de guarda, o scanner separado e a repetição da seleção entre orçamento
e payload. A seleção de itens aplica uma única cota global antes de agrupar
escopos ou consultar metadados dos pais, inclusive quando excede um lote de 400
identidades. A recuperação explícita conserva seu contrato próprio.

A contagem de filhos projeta somente identidade e escopo, compartilhando com
a janela os predicados de pergunta válida e execução. Não calcula posição ou
representante que a contagem não utiliza. Não há consulta extra para o caso
sem filhos. O fallback de identidade de ferramenta baseado em iteração foi
retirado: a projeção pública já exige a identidade persistida no ledger.

Provas focadas preservam autorização, nulos legados, IDs opacos, índices e
recusa antes do conteúdo. Cobrem também orçamento global entre escopos/lotes,
ledger sem mensagens, datas excessivas e equivalência entre contagem e janela
durante admissão, retry e vínculo inválido. As fixtures ACP foram alinhadas
à identidade persistida, sem executar testes ACP localmente.

A comparação curta de 100 mensagens entre pai e filho teve tempos praticamente
iguais (6,234 e 6,200 ms), com redução de B/op de 785.189 para 753.030.
Isso não comprova ganho de CPU da leitura unificada. A contagem isolada,
`BenchmarkCanonicalTimelineThreadMetadata`, 100 iterações e cinco amostras,
reduziu as medianas de 0,621 para 0,502 ms sem filhos e de 0,819 para 0,533 ms
com filhos. Essas medições não substituem o orçamento da abertura completa.
O status permanece **In Progress**, com tempo de abertura pendente e sem
alterar baseline ou tolerância.

Na medição da abertura completa anterior à revisão de escopo do ledger,
mesmo ambiente e parâmetros `20x`,
cinco amostras, as medianas independentes foram:

- 100 mensagens: 9,455 ms; 736.822 B/op; 9.083 allocs/op; 36.477 bytes wire.
  Tempos (ms): 8,294 / 8,774 / 9,763 / 9,472 / 9,455.
- 500 mensagens: 23,364 ms; 1.647.604 B/op; 20.586 allocs/op; 85.960 bytes wire.
  Tempos (ms): 23,364 / 21,332 / 15,783 / 26,960 / 26,160.
- 1000 mensagens: 34,750 ms; 1.660.622 B/op; 20.597 allocs/op; 85.961 bytes wire.
  Tempos (ms): 36,599 / 30,217 / 34,750 / 35,961 / 30,954.

Payload e B/op permanecem dentro dos limites; tempo ainda falha. A variação
entre rodadas impede atribuir ganho global à otimização da contagem isolada.

Validação deste recorte: 394 testes seguros de banco, duas provas focadas de
contagem e dez testes de janela do app passaram. Dos 496 testes seguros de chat,
494 passaram inicialmente; dois observadores ainda procuravam a consulta antiga.
Após alinhar a captura de SQL, 62 testes focados passaram, preservando as
verificações de ausência de blobs, ownership e igualdade de projeção. Build/vet
e lint incremental passaram. O revisor independente `review_canonical_cleanup`
revisou o diff completo, apontou perda de contexto e leitura de metadados antes
da cota (corrigidas), solicitou a prova de contagem (adicionada) e encerrou a
última rodada sem pendências técnicas. CI e review remotos pertencem ao PR.

Na revisão complementar, o orçamento do ledger passou a selecionar turnos pela
conversa da pergunta: referências estrangeiras não consomem a cota, enquanto
ferramentas legadas sem `conversation_id` continuam contadas. A prova de plano
mantém a busca pela PK dos IDs solicitados. Treze testes focados passaram.
O helper `messageScopeQuery`, cujo último consumidor foi removido, também saiu
após o lint do CI acusar código morto. A revisão independente confirmou ambos
os ajustes sem pendências. O lint integral de código não usado passou; o lint
local completo ainda aponta cinco diagnósticos preexistentes em `tool_defs.go`
e `task_pagination_test.go`, fora do diff, não reproduzidos no job Linux.

A revisão do Copilot no PR #1038 apontou associação quadrática entre escopos
e fontes. A seleção agora particiona as fontes uma única vez, preserva a ordem
e compartilha referências imutáveis até formar a saída de cada escopo. Um único
registro por escopo reúne pai, referências e fontes, substituindo mapas
paralelos. O teste compara seleção com referências invertidas e fontes
intercaladas às janelas de raiz e threads, preservando DTOs e ordem.
Após a correção, 74 testes focados, vet e lint incremental passaram; a revisão
independente confirmou a partição e o isolamento das cópias sem pendências.

### Contrato compacto e custo da abertura (07/11/2026)

A simplificação aprovada retira campos redundantes do wire, marca a conclusão
nos próprios segmentos e mantém os defaults na borda única do frontend.
A seção DTO wire v1 abaixo contém o contrato vigente; descrições de recortes
anteriores conservam seu contexto histórico. Bindings foram regenerados pelo
Wails em perfil isolado, sem edição manual.

O primeiro snapshot estabelece sequência/revisões e a base limitada de diff,
sem montar operações/journal anteriores ao primeiro consumidor. Publicações
posteriores continuam pelo mesmo codificador. O cache compartilha objetos
imutáveis internamente; snapshots e recuperação continuam independentes.
Por decisão explícita do mantenedor em 07/11/2026, somente a base auxiliar de
comparação usa agora o contador conservador já existente: pode expulsar itens
antes, nunca ultrapassar os mesmos 512 itens/8 MiB. `itemBytes` representa esse
orçamento, não uma medição exata do JSON. Falha do estimador não admite o item.
Itens com referência de recuperação conservam tamanho wire exato, assim como
journal, estágio e reservas. Esta decisão substitui a afirmação histórica de
medição sem estimativa para o cache; não altera os limites de desempenho.

A leitura usa scan direto para identidades/mensagens/contagens, preservando
NULLs legados, escopo, seleção de execução e limites anteriores ao payload.
Conjuntos de IDs reutilizam a codificação hex/JSON que preserva bytes opacos.
Os orçamentos de mensagens/turnos e ferramentas são agregados em uma consulta;
o CASE conserva a recusa antecipada quando as mensagens já excedem o teto.
A prova de plano exige as mesmas buscas indexadas para mensagens, turnos e ledger.
A comparação antes/depois não sustenta ganho conclusivo de CPU: a redução de
consultas é a simplificação entregue, sem declarar atendimento ao gate de tempo.

Medição isolada, Go 1.27.1, Windows/amd64, mesmo Intel Ultra 7 155H e
GOMAXPROCS padrão 22. Benchmark de produção `BenchmarkCanonicalTimelineWindow`,
fixtures de resultados de ferramentas de 1.024 bytes, `-benchtime=20x -count=5`:

- 100 mensagens: 8.378 ms; 774.754 B/op; 9.106 allocs/op; 36.477 bytes wire.
  Tempos das cinco amostras (ms): 8.378 / 7.972 / 8.080 / 8.697 / 8.694.
- 500 mensagens: 19.544 ms; 1.694.415 B/op; 20.476 allocs/op; 85.960 bytes wire.
  Tempos das cinco amostras (ms): 19.544 / 19.289 / 18.702 / 23.947 / 34.111.
- 1000 mensagens: 43.061 ms; 1.678.047 B/op; 20.476 allocs/op; 85.961 bytes wire.
  Tempos das cinco amostras (ms): 37.242 / 40.096 / 45.254 / 43.061 / 44.354.

São medianas independentes por métrica. Payload atende à margem histórica de
+10% nas três fixtures (limites 36.533/87.077/87.078 bytes). B/op agora também
atende a +20% nas três (limites 833.809/1.955.831/1.954.073 B/op). Tempo ainda
não atende. Não há alteração de baseline ou tolerância: o AEP não está concluído.
Uma medição anterior, antes da unificação das consultas, passou em bytes/alocações e
falhou em tempo; a oscilação não justifica declarar atendimento ao orçamento.
O perfil de CPU concentra aproximadamente 81% em `ReadCanonicalWindow`, com
seleção, orçamento SQL e materialização como próximos pontos de investigação.

Uma consulta extra de ausência de filhos foi avaliada e descartada: no benchmark
separado de metadados (`100x`, cinco amostras), reduziu a mediana sem filhos de
0,516 para 0,114 ms, mas elevou com filhos de 0,656 para 0,817 ms. A produção
mantém uma única contagem canônica, sem esse caminho especial. O benchmark
permanece para comparação, sem modificar a fixture histórica de abertura.

Validação local: 6.139 testes frontend em 497 arquivos; 494 testes seguros de
chat; 390 testes seguros de banco e regressões focadas de cursor/scan/contagem;
10 testes de janela do app, cinco de DTO e 13 E2Es de operações de mensagem.
O produtor compartilhado E2E também emite conclusão por segmento.
TypeScript, ESLint, build/vet e lint
incremental passaram. Stylelint mantém advertências anteriores, sem erros.
ACP foi excluído da execução local por instrução do mantenedor; NVDA não foi
executado. A revisão independente `review_canonical_cleanup` não encontrou
pendências técnicas; o desempenho de tempo permanece explicitamente aberto.

As provas de regressão preservam as asserções existentes. A captura de SQL
passou de callback Query para Row onde a leitura usa Rows; exigências de
índices e ausência de blobs permanecem. Novas provas cobrem bootstrap seguido
de replay, mudança da marca de conclusão, cursor de versão antiga, omissão de
defaults em todos os transportes e paridade do scan com GORM para valores/nulos.

### Auditoria consolidada dos critérios funcionais (07/11/2026)

Os recortes de janela, ferramentas, metadados/sessões e leitor único encerram
os caminhos de compatibilidade previstos nesta migração. Não há criação de
mensagem otimista, troca de chave física/visual ou compositor híbrido no frontend.
O adapter operacional de envio/fila/anúncio continua necessário e não armazena
ou ordena o histórico. APIs de contexto do LLM e de exportação não são leitores
alternativos da apresentação e permanecem com seus consumidores.

A auditoria reúne provas já existentes, sem criar testes duplicados para marcar
checklists nem manter código produtivo para fixtures antigas:

- Identidade antes do streaming e ordem: `preparing_window_test.go`,
  `timeline_order_test.go`, `canonical_publication_test.go` e
  `TestFollowTailReceivesNewQuestionAndResponseInCanonicalOrder`.
- Concorrência entre consulta e eventos: `TestTimelineSnapshotReadsOneCommitAcrossWindowAndTurn`,
  `TestLiveProjectionIsolationAndConcurrentSnapshot`,
  `TestTurnRecoverySnapshotDeltaBarrier`,
  `TestTimelineNavigationRejectsConcurrentStaleRequests` e
  `TestCanonicalReplayReconstructsSnapshotAndDoesNotShareMemory`. As provas
  usam barreiras controladas e verificam snapshots, deltas e isolamento; a
  execução com detector de corrida pertence ao CI Linux.
- Terminal, tentativas e releitura: `timeline_execution_group_test.go`,
  `timeline_recovery_test.go`, `automatic_publication_test.go` e
  `internal/agent/execution_writer_test.go`. Ferramentas nativas usam
  `service_native_mcp_test.go`; ACP usa `TestACPCronologiaNoTerminalEReabertura`
  e `agent_activity_ledger_test.go`, executados somente no CI nesta entrega.
- Falhas explícitas e conteúdo parcial: `TestLiveProjectionTerminalPreservesUncommittedContent`,
  `TestTimelineSnapshotDoesNotHideLedgerReadFailure` e os cenários de admissão,
  resultado e persistência parcial de `execution_writer_test.go`. Não se
  executa ferramenta cuja admissão no ledger falhou.
- UI, foco e isolamento: `MessageList.focusRetention.test.tsx`,
  `MessageList.performance.test.tsx`, `ChatSessionLiveState.test.tsx`,
  `ChatSessionContext.window.test.tsx` e `chatTimelineClient.test.ts` verificam
  nó estável, paginação, duas superfícies, troca de sessão e recuperação. As
  fixtures de apresentação ficam fora do store operacional.
- Anexos e armazenamento: `message_attachments_test.go`,
  `message_media_attachments_test.go` e `migration_chat_media_attachments_test.go`
  cobrem deduplicação, proveniência, rollback, isolamento e segundo boot;
  `window_light_read_test.go`/`turn_light_read_test.go` cobrem leitura leve.

A auditoria não transforma o AEP em Done: o orçamento histórico de tempo continua não atendido. O trabalho restante é medir e
reduzir esses custos, com a mesma fixture e sem mover a baseline ou relaxar
limites silenciosamente. A questão de custo global de CI permanece na issue
#1008, separada deste contrato de produto.

### Pressão de bytes na WebView e limite restante (07/11/2026)

O harness versionado em `frontend/performance/timeline-heap/` acrescenta carga
por bytes às provas por quantidade. Depois de duas janelas de 64 mensagens
com 80 KiB por texto, oferece mais de 10 MiB com somente 128 identidades. A
amostra nesse ponto retém 101 itens e 8.343.853 bytes, abaixo de 8 MiB; o teto
de 240 itens não poderia causar essa evicção. Não é inferência a partir de uma
fixture teórica: a inspeção observa o orçamento do cliente real na WebView.

Após cinco ciclos de aquecimento, os trinta ciclos medidos mantiveram 101 itens,
zero apresentações desmontadas retidas e os mesmos bytes de cache. Nas seis
amostras medidas, o heap V8 variou de 15.215.080 a 15.225.220 bytes. Logout zerou
clientes, conversas, apresentações, itens e bytes de cache; o heap do runtime e
módulos permaneceu em 11.939.200 bytes. Não se exige heap zero do processo.

A execução completa percorreu 140 ciclos (100/500/1.000 mensagens e pressão),
com WebView2 157.0.4341.42, perfil exclusivo e janela oculta. A evidência está
em `frontend/performance/timeline-heap/evidence/webview-2026-11-07.json`; o README
contém reprodução e limitações. O runtime difere da medição anterior, portanto
não se atribui a diferença absoluta entre execuções ao produto. Nenhum acesso
a banco/provedor do usuário, ACP ou NVDA. O procedimento altera somente uma
cópia local do Wails para instrumentar o host de medição.

Validação local: TypeScript geral e do harness, ESLint, Stylelint, Vite,
build/vet Go e a execução real dos 140 ciclos passaram. O recorte altera
somente harness/documentação/evidência; o código de produto e suas regressões
são os mesmos validados no recorte anterior (388 testes seguros de banco,
87 de chat e 6.139 frontend). Não se repetiu essa suíte sem mudança produtiva.
Revisão independente por `review_canonical_cleanup`: duas rodadas, sem pendências
na prova de pressão, rastreabilidade dos critérios ou incorporação do reparo de CI.

Após este quinto recorte da sequência autorizada, o único critério de aceitação
aberto é desempenho: tempo/B-op e payload frente à baseline da fase 1. A leitura
canônica e suas provas funcionais estão entregues, mas esses limites continuam
não atendidos. O AEP e o índice permanecem In Progress; nenhum orçamento foi
relaxado e a issue #1008 de custo geral de testes/CI permanece para depois.

### Leitura canônica única e contagem sem cópia de payload (07/11/2026)

`MessageRepository` não possui mais o modo opcional `WithTimelineTurns`.
Toda leitura de janela inclui turnos admitidos e aplica a mesma classificação,
autorização, cursores e cota de identidades antes da materialização. Os wrappers
`GetMessageWindowWithContext`, sem consumidores produtivos, foram retirados;
as regressões de ordenação, paginação, seleção de execução e autorização usam
`ReadMessageWindowWithContext`, o mesmo contrato do leitor canônico.

O estágio de publicação conta bytes pelo encoder existente, sem guardar cópias
do JSON que seriam descartadas imediatamente. A contabilização continua exata
para caracteres escapados e UTF-8; conteúdo repetido em duas superfícies conta
duas vezes. Excesso continua descartando somente o journal e produzindo lacuna
recuperável. A prova `TestCanonicalStageCountsMaterializedPayloadAcrossSurfaces`
verifica materialização e overflow, junto das regressões de rollback/replay.

A referência histórica abaixo a `WithTimelineTurns` descreve uma etapa de
migração já encerrada. Não há mais seleção entre janela legada e canônica no
produto ou nas fixtures desses leitores. Não mudam schema, DTO, ordem de
mensagens, limites de memória ou protocolo; não há alteração de uso da UI.

Permanecem pendentes os gates históricos de desempenho, a prova versionada de
pressão acima de 8 MiB na WebView e a auditoria consolidada de encerramento.
A retirada desses caminhos não é evidência de cumprimento dos orçamentos.

Validação local: 388 testes seguros de banco, 87 de chat e 6.139 testes frontend
em 497 arquivos aprovados; build, vet, golangci-lint incremental, TypeScript,
ESLint e Stylelint passaram. Foram excluídos previamente os arquivos que
mencionam ACP (31 no frontend); não houve testes NVDA. A primeira tentativa
Vitest não iniciou por `spawn EPERM` do esbuild na sandbox; a execução com
permissão de subprocesso passou sem mudar testes. Revisão independente por
`review_canonical_cleanup`: uma rodada, zero pendências.

Cinco amostras de 20 operações por fixture (`BenchmarkCanonicalTimelineWindow`,
Windows/amd64, Go 1.27.1, mesmo equipamento) mantiveram payloads de
64.845/153.878/153.879 bytes para 100/500/1.000 mensagens. Medianas de B/op:
1.760.282/3.802.956/3.805.332, contra 1.753.122/3.768.605/3.802.216 antes.
Não se demonstrou redução de alocações na abertura; a contagem alterada é do
estágio de publicação. Os tempos oscilaram fortemente dentro das séries, sem
alegação de ganho de velocidade: medianas posteriores 8,656/21,306/59,625 ms.
Os gates contra a baseline histórica continuam não atendidos.

O CI deste recorte excedeu o prazo de pacotes gerais em duas execuções, sem
asserção falha nem corrida reportada. No primeiro log, banco e agente passaram
em 932/964 segundos; o tempo acumulado interrompeu `wailsapi` depois. Esse
pacote passa a ter runner próprio, excluído exatamente uma vez do residual,
incluindo automaticamente seus testes futuros. Permanecem `-race`, `-short`,
`-count=1`, timeout Go de 20 minutos e timeout da etapa de 23 minutos. O teste
do script usa Go falso e prova partição, matriz, flags, subpacotes e falhas.

A segunda execução também mostrou que `ParameterizedQueries` não evita o
payload gigante no `Scan` do GORM 1.31.1: ele usa `logger.Recorder` internamente.
A fixture de identidades limita somente seu log a erros, mantendo erros de SQL
e todas as asserções. O teste em modo verboso passou com 168 bytes de saída,
sem o ID sintético de 8 MiB. Isso corrige a limitação da tentativa anterior
descrita abaixo; não altera logger de produção nem reduz cobertura. A mudança
de CI é o reparo necessário aos checks deste PR, não a auditoria ampla da issue
#1008, que continua separada.

Validação da correção: teste do particionador com Go falso, teste de identidades
em modo verboso, build/vet Go e golangci-lint incremental passaram. Segunda
rodada de `review_canonical_cleanup` sem pendências. O novo CI deve confirmar
a execução de todos os grupos; nenhum teste ACP foi executado localmente.

### Metadados e sessões sem espelhamento (07/11/2026)

O Zustand mantém somente `conversationInfoById` para título/canal/contato e
`surfaceSessionsByKey` para estado operacional e visual. A sessão padrão usa
esse mesmo mapa, por sua chave explícita. Foram removidos
`sessionsByConversationId`, a árvore vazia em metadados, `ConversationTimeline`,
`createEmptyChatSession`, `getDefaultChatConversationSession` e
`getConversationSession`, sem consumidores produtivos. `getChatSession` monta
uma leitura transitória para o adapter operacional; não armazena outra cópia.
Os patches visuais não escrevem metadados, e renomear não recompõe sessões.

Mensagens e janelas pertencem exclusivamente à apresentação canônica. O
provider não herda edição ou expansão da sessão padrão antes de materializar
sua própria superfície. A superfície de comandos preserva referências de
metadados e sessão, além dos escalares, para detectar substituições e ABA.
Rascunhos, fila, cancelamento e anúncios permanecem no contrato operacional.

`MessageNode` perdeu `level`, `originalIndex` e `isExpanded`, sem consumidores
produtivos. A posição acessível vem da janela; os componentes controlam a
expansão e a profundidade visual. Mover apenas os índices absolutos da janela
não recria os nós. A CLI (`cmd/asst/history.go`) percorre itens/segmentos e
cursores canônicos; a UI percorre `orderedItemIds`. As ordenações restantes em
`MessageList` tratam índices de virtualização/retenção, não ordem conversacional.

As fixtures de comandos/edição mantêm seus dados de apresentação fora do
store. A sentinela de mensagens dos testes do controller operacional é um tipo
exclusivo do teste: continua provando que ele não escreve histórico. Foram
preservadas as regressões de conflito e identidade; a invalidação de comandos
agora cobre também ABA dos metadados. As provas com provider/cliente reais
cobrem isolamento desde o primeiro render e renomeação sem trocar janela/nós.
`ChatSessionLiveState.test.tsx` cobre mudança de posição sem recriar nós;
`chatSessionLoader.test.ts` verifica posições no contrato de janela, não em
campos derivados eliminados.

Validação local: 6.139 testes frontend em 497 arquivos passaram; 31 arquivos
que mencionam ACP foram excluídos antes da execução. TypeScript, ESLint,
Stylelint, build/vet Go e golangci-lint incremental passaram. Nove testes
selecionados de janela no app passaram. O binário de 14 testes selecionados
de chat compilou, mas terminou com código -1 sem saída; a consulta aos logs
recentes de Application/Defender não trouxe diagnóstico. Não foi repetido
nem houve alteração de código/testes para contornar a condição. Esses testes
não são declarados aprovados localmente; sua validação permanece no CI.
Não há mudança de backend neste recorte. Revisor independente
`review_canonical_cleanup`: três rodadas; dois mocks com nome antigo corrigidos; revisão
seguinte sem pendências técnicas. Não foram executados testes ACP ou NVDA.

Este recorte não conclui os gates de desempenho, a pressão de bytes na WebView
nem a retirada das APIs internas do backend. O AEP permanece In Progress.

A primeira execução remota passou frontend, E2E, bindings, backend completo e
as duas partições de corrida do chat. O grupo de pacotes gerais excedeu 23
minutos, sem asserção falha ou corrida reportada. Seu log de aproximadamente
50 MB incluía os parâmetros sintéticos maiores que 8 MiB da prova de limite
de identidades. O logger exclusivo dessa fixture passou a registrar SQL
parametrizado, mantendo avisos e erros sem imprimir o payload. A prova e
seus limites não mudaram; o teste focado passou localmente. Quarta rodada do
mesmo revisor independente sem pendências. A resolução do timeout depende
da nova execução remota; não foi aumentado o prazo nem reduzida a suíte.

### Ferramentas canônicas e identidade dos detalhes (07/11/2026)

O visual usa somente `turnSegments[].toolInvocations`, inclusive durante
streaming. Foram removidos `StreamingToolCall`, `TurnSegment.toolCalls`,
`diagnostic`, as props `activeToolCalls`/`completedSegments` e o DTO permissivo dos diálogos.
O resumo tem um único tipo no frontend, compartilhado por transporte e visual;
`invocationId` é obrigatório no DTO Go, espelho de eventos e bindings regenerados,
retirando o cast entre esses contratos. Invocações canônicas já eram validadas
pelo backend com ID do ledger; não há mudança de conteúdo para dados válidos.
O controller operacional continua tendo seu estado de anúncios; ele não é
uma segunda fonte para renderizar ferramentas.

`invocationId` do ledger identifica cada linha e o detalhe selecionado.
`callId` do provedor pode ser reutilizado entre execuções; a UI não deduplica
nem substitui uma invocação por outra com esse mesmo valor. O diálogo aberto
acompanha patches da mesma invocação. Se ela sair da janela, conserva o
resumo selecionado até fechar, sob a retenção e o isolamento de usuário já
existentes. Não há geração de IDs ou classificação de execução no frontend.

As fixtures de streaming passaram a fornecer resumos canônicos. A regressão
de `aria-busy` agora materializa ferramentas: antes enviava uma prop ignorada
e exercitava o caminho de texto simples nas duas variantes. A prova exige
leitura sem `aria-busy` em ambas e preserva o comportamento existente fora da
leitura (busy somente para texto simples), sem alterar produção para satisfazer
uma premissa inválida. `ChatMessage.toolDialogs.test.tsx` cobre dois IDs de
ledger com o mesmo call ID, seleção de ambos, reordenação com o mesmo botão
DOM/foco e preservação do detalhe quando outra execução aparece.

A falha anterior à admissão no ledger segue a decisão confirmada em 05/11:
encerra com `persistence_error`, preservando o parcial e sem fabricar uma
ferramenta visual. Saiu a tradução específica do diálogo sem registro; os avisos
canônicos e as provas de erro de persistência continuam presentes.

Ainda faltam a auditoria dos mapas operacionais/metadados, APIs internas sem
consumidores, pressão de 8 MiB na WebView e gates históricos de desempenho.
O recorte não conclui o AEP. Validação final: build/vet Go, golangci-lint
incremental (zero issues), 35 testes seguros de app e 13 de chat aprovados;
TypeScript/ESLint/Stylelint sem erros e bindings regenerados com Wails 2.15.0.
75 regressões focadas passaram. A primeira execução ampliada teve três falhas
no arquivo de paleta não alterado; reexecução focal passou 171/171, e a suíte
ampliada final, sem compilação concorrente e com quatro workers, passou
6.135/6.135 em 497 arquivos, sem alterar timeouts ou CI. Arquivos que mencionam
ACP foram excluídos previamente da execução local; os casos desses arquivos
ficam no CI. Revisor independente `review_canonical_cleanup`: três rodadas,
ajustes de comentários/contrato resolvidos, rodada final sem pendências.

A revisão remota identificou e foi atendida em dois pontos: a fixture de
serialização passou a exigir `invocationId` sem relaxar a exclusão de proveniência
interna; o diálogo conserva o último resumo recebido antes da retirada da
invocação, em vez de regressar ao resumo da abertura. A regressão percorre
execução → conclusão → retirada, com e sem detalhes completos, e mantém a
identidade do diálogo e uma única consulta. O mock de tradução mantém `t`
estável entre renders, como o hook real sem troca de idioma. Os 11 testes do
arquivo e o pacote `internal/apidto` passaram, assim como TypeScript e ESLint.
O mesmo revisor independente concluiu as rodadas 4 e 5 sem pendências.

### Janela canônica única na apresentação (07/11/2026)

`ChatSessionProvider` entrega diretamente `TimelineWindowMetadata` da janela
canônica. `ChatSessionView` e `MessageList` usam essa mesma fonte para posições
absolutas, tamanho do histórico, fronteiras e anúncios de paginação. Foram
removidos o DTO paralelo `MessageWindowState`, a cópia dentro de `session`, as
props duplicadas `hasOlderMessages`/`hasNewerMessages` e o segundo indicador de
carregamento. A navegação preserva um único `presentation.loading`, separado do
estado operacional de geração da resposta.

O store não declara nem inicializa mais janela, lista visível ou flags de
paginação. As injeções dos testes de comandos/ownership passaram para uma
fixture exclusiva de testes, fora do estado do produto. Não há compositor ou
ordenador novo: a lista continua usando integralmente a janela entregue pelo
backend, com virtualização apenas do DOM. Saíram também `messageWindowLimits.ts`,
que só restava num mock, e um ramo impossível de anúncio que comparava o tamanho
da lista com ele mesmo.

`ChatSessionContext.window.test.tsx` usa provider, hook de lifecycle, cliente e
apresentação reais. Verifica posição/tamanho acessível do backend, paginação e
carregamento isolados entre duas superfícies da mesma conversa, recuperação do
indicador após falha e ausência dos campos removidos no store. As regressões de
foco, comandos, edição e anúncios foram preservadas e adaptadas ao contrato.

Continuam pendentes a auditoria dos demais espelhamentos operacionais, provas
consolidadas de concorrência, pressão de 8 MiB na WebView e gates históricos de
tempo/alocações/payload. Este recorte não altera transporte, persistência,
bindings ou comandos. A revisão remota também identificou dois ajustes de
feedback: o carregamento compartilhado usa o texto genérico já traduzido e
janelas vazias não anunciam intervalos inválidos. Foram preservados os anúncios
de páginas não vazias, adicionadas regressões e atualizada a documentação de chat.

Validação local: TypeScript, ESLint, Stylelint, build/vet/lint incremental Go
(zero issues), 35 testes seguros da borda app e 6.131 testes frontend em 497
arquivos aprovados. Após o ajuste final da fixture, os 52 testes afetados
passaram novamente. Revisor independente `review_canonical_cleanup`: duas
rodadas iniciais sem pendências. Após os dois ajustes da revisão remota,
TypeScript/lint e 50 testes locais seguros passaram; terceira rodada independente
sem pendências. As duas regressões de janela vazia dependem do CI.
Os testes locais excluem os arquivos que mencionam ACP; os cenários de paginação em `ChatSessionView.test.tsx`
ficam para o CI porque esse arquivo contém mocks ACP. A prova canônica nova não
depende desses mocks.

### Identidade visual obrigatória e retirada dos mutadores legados (06/11/2026)

`MessageNode.itemId` passa a ser obrigatório. `MessageList` e `MessageNode`
usam diretamente o ID canônico nas chaves React, virtualização e retenção de
interações. Foi removido `getTimelineNodeKey`, que reconstruía uma chave a
partir de papel, ID físico e turno quando a identidade visual estava ausente.
O produtor `ChatTimelinePresentation.nodes` verifica seu resultado com
`satisfies MessageNode`; não há gerador de IDs ou fallback novo no produto.

A busca de consumidores confirmou que todos os mutadores de `chatMessageTree.ts`
eram usados apenas por testes, ou nem isso. Foram retirados a finalização com
substituição de ID, busca/flatten, anexação de filhos, mutações de conteúdo,
segmentos, edição, pin, raciocínio e estado de streaming, além dos campos
`_turnSegments` e `_resumableContent`. O arquivo conserva somente os tipos de
apresentação. Não foi transferido um compositor legado para outro módulo.

As oito regressões de `chatMessageTree.test.ts` passam pelo cliente e pela
apresentação canônicos reais: escopos de thread, referências estáveis de irmãos,
edição, reset por retry, conclusão e atribuição tardia do alvo persistido. A
semântica obsoleta de trocar ID sintético foi substituída pela prova de que o
`itemId` visual permanece estável quando o backend atribui o alvo de ações.
`MessageList.identity.test.tsx` recebe lotes canônicos reais e verifica o mesmo
nó DOM e foco no término, com alvo persistido inicial ou tardio, e a preservação
do foco já deslocado para o compositor. O antigo `it.fails` virou prova positiva.
As sondas do controller continuam exigindo ausência de mutação visual, sem
implementar uma segunda árvore somente para sustentar esses spies.

Este recorte não muda o transporte, backend, DTOs gerados, comandos ou fluxos
visíveis. A montagem dos itens é exclusiva do contrato canônico; as fixtures de
componentes que isolam comandos/ownership continuam sendo injeções de dados de
teste. Ainda faltam auditar flags/espelhamentos de janela, consultas concorrentes,
pressão de 8 MiB e os gates históricos de tempo, alocações e payload.

Validação local: TypeScript, ESLint e Stylelint sem erros (avisos CSS
preexistentes), 174 testes focados e 6.130 testes em 496 arquivos na seleção
ampliada. Após o último enxugamento das sondas, os 79 testes do controller e da
identidade passaram novamente. Build/vet/lint incremental Go (zero issues) e 35 testes selecionados de
timeline/janela da borda app aprovados. A seleção frontend ampliada excluiu os
31 arquivos de teste que mencionam ACP. Uma execução frontend inicialmente
sem esse filtro foi interrompida; não foi executada a suíte Go de ACP.
Revisor independente `review_canonical_cleanup`: três rodadas iniciais sobre o
diff completo sem pendências. A revisão remota pediu explicitar a ausência de
chamadas a `patchConversation` também nos cenários que verificam árvore vazia;
os asserts foram acrescentados e os 79 testes focados passaram novamente.
Quarta rodada local dessa correção sem pendências; resultado final de CI
registrado na entrega do PR.

### Provas de retenção na WebView e custo da publicação (06/11/2026)

`frontend/performance/timeline-heap/run.ps1` compila um host opt-in de medição
Wails/WebView2, isolado do perfil e banco do aplicativo. Usa o provider, hook de
lifecycle, adaptador Wails, cliente canônico e componentes reais. Somente as
respostas RPC de abrir, navegar e fechar são determinísticas. A instrumentação
CDP existe exclusivamente numa cópia do Wails sob `build/bin`, compilada com
`-modfile`; não altera módulo instalado, registro, configuração ou bundle do app.

Cada cenário de 100/500/1.000 mensagens faz cinco ciclos de aquecimento e trinta
aberturas/fechamentos de conversas distintas na mesma sessão. A janela tem até
240 itens, aproximadamente 4 KiB de texto por item; portanto 500 e 1.000 não
significam materialização integral. A coleta usa GC explícito e mede o heap
JavaScript/V8 real. `Runtime.queryObjects` conta clientes, apresentações,
conversas e seus itens cacheados; referências da inspeção são liberadas. Não é
uma medição da memória nativa total da WebView nem do heap Go/SQL/IPC. O runner
verifica renderização, fechamento das janelas, remoção das sessões visuais e
limite da LRU, inclusive seu descarte no logout. Não executa ACP ou NVDA.
Cada desmontagem exige antes a cardinalidade esperada na apresentação
(100 ou 240 itens), além de um nó efetivamente renderizado. A carga abaixo de
8 MiB exercita o limite por quantidade; não comprova pressão no teto de bytes.

Execução em WebView2 156.0.4314.58, Windows PowerShell 5.1, 06/11/2026
(22:03 BRT; timestamp do JSON em UTC). Heap V8 usado após GC,
em bytes (aquecimento → ciclo 30 fechado → logout):

- 100 mensagens: 7.927.148 → 8.113.256 → 7.118.748.
- 500 mensagens: 8.187.196 → 8.191.084 → 7.866.804.
- 1.000 mensagens: 8.198.396 → 8.194.968 → 7.887.744.

Nas 21 amostras com sessão aberta, a LRU ficou em 240 itens e não restaram
apresentações fechadas. Uma sessão conservou três estados de conversa no caso
de 100 itens/página e um nos casos de 240, conforme a LRU global. Nos três
logouts, `queryObjects` encontrou zero clientes, apresentações, estados de
conversa e itens. O heap total remanescente não deve ser confundido com conteúdo
retido por essas instâncias. As [amostras brutas desta execução](../frontend/performance/timeline-heap/evidence/webview-2026-11-06.json)
ficam versionadas junto ao harness, incluindo a versão do runtime. A prova cobre os 105 ciclos,
não todas as formas possíveis de crescimento de memória do aplicativo.

No backend, o perfil da abertura identificou alocações por expansão repetida
dos vetores de DTOs/operações da publicação inicial. A reserva passa a usar o
tamanho conhecido da página somente quando a base de diff está vazia e todos
os itens serão upserts. Leituras estáveis continuam sem alocar esses vetores e
mudanças esparsas não reservam a página inteira; não há novo cache, fallback ou
mudança no journal, revisões e payload. Uma alternativa para a contagem SQL foi
medida e descartada por não apresentar ganho consistente.

Comparação local contra `8f32811d4`, em cinco pares alternados de processos,
20 operações por cenário, Go 1.27.1/Windows, Intel Core Ultra 7 155H,
GOMAXPROCS padrão 22, sem outras suítes deste trabalho concorrendo:

- 100 mensagens: mediana 10,102 → 9,947 ms; 1.842.011 → 1.749.236 B/op;
  15.327 → 15.310 alocações; payload inalterado em 64.845 bytes.
- 500 mensagens: 23,131 → 22,170 ms; 4.107.697 → 3.806.942 B/op;
  34.989 → 34.972 alocações; payload inalterado em 153.878 bytes.
- 1.000 mensagens: 28,388 → 28,208 ms; 4.076.614 → 3.803.825 B/op;
  34.993 → 34.972 alocações; payload inalterado em 153.879 bytes.

[Amostras de cada par](../frontend/performance/timeline-heap/evidence/window-2026-11-06.json)
preservam tempo, bytes, alocações e payload antes/depois.

Há redução de alocações, mas não se afirma ganho geral de latência. Os gates
históricos de +20% em tempo/B/op e +10% de payload continuam **abertos**; esta
comparação com a main atual não substitui a baseline histórica nem relaxa limites.
Os seis testes de `MessageList.performance.test.tsx` passaram: zero renders
adicionais dos nós estáveis por loading e atualização isolada de um nó em
100/500/1.000 itens. Esses testes isolam o renderer dos nós; a prova de retenção
acima exercita os componentes reais.

A auditoria deste recorte identificou mutadores antigos consumidos por testes,
a chave alternativa e uma prova `it.fails` da identidade tardia. A retirada e
a migração dessas regressões foram concluídas no recorte descrito acima.

Validação local: build/vet/lint incremental Go, 486 testes seguros do domínio de
chat (487 após a regressão de importação/fechamento), 35 da borda app;
TypeScript, ESLint e Stylelint. Vitest completo: 7.032
passaram e dois testes de foco de `Topbar.palette.integration.test.tsx` falharam;
a repetição isolada desse arquivo e dos gates de render passou nos
128 testes. Nenhum teste foi removido ou enfraquecido. ACP permanece fora da
execução local, conforme orientação do mantenedor.
Após o ajuste final do timer, 159 testes focados passaram e build/vet/lint foram
repetidos sem falhas. O detector de corrida fica no CI: este ambiente local
está sem compilador C/CGO requerido por `-race`.
O procedimento completo passou também no Windows PowerShell 5.1; a seleção
explícita da sobrecarga `Split(string[], StringSplitOptions)` preserva a âncora
literal nesse shell. O CI da primeira revisão passou no frontend completo.
Revisor local independente `review_opening_performance`: oito rodadas;
corrigidas a limpeza do host em erro CDP e a evicção com timer preexistente,
incluindo a última reserva cancelada. Rodada final sem pendências. A regressão
de importação/fechamento e o teste parametrizado de cancelamento preservam os
prazos de conteúdo retido e exigem liberação do projetor vazio.

### Unificação dos anexos e corte físico do armazenamento legado (06/11/2026)

A v46 migra `media` para os vínculos de anexos e conteúdo binário já usados pelo
áudio, e remove fisicamente `media`, `audio` e `audio_mime_type` de `chat_messages`.
Esses campos passam a ser apenas representações transitórias para consumidores
que precisam de bytes. O modelo runtime não recria as colunas no AutoMigrate;
v19/v45 declaram explicitamente o layout histórico de que dependem.

Cada ocorrência preserva posição, MIME, nome e campos JSON adicionais no vínculo.
O tamanho declarado histórico permanece nos metadados; tamanho real e SHA-256
validam os bytes. Arquivo vazio é conteúdo de zero bytes, distinto de ausência.
Base64 e data URI base64 são separados dos metadados e deduplicados por usuário;
URLs externas permanecem referências, sem qualquer download na migração. Formatos
inválidos ou data URI não suportada interrompem o corte com diagnóstico, sem
silenciar conteúdo nem continuar por um leitor alternativo. `null` não vira
arquivo vazio. Reexecutar v45 após v46 não recria colunas nem altera anexos.

Áudio `received` que representa a mesma ocorrência de `media` perde o vínculo
redundante, mantendo um único binário. `generated` e `legacy_unknown` não são
reclassificados por heurística. Playback prioriza o slot dedicado e pode resolver
o primeiro áudio recebido não vazio de `media`; referências externas e arquivos
vazios são preservados, mas não anunciam playback local. TTS não substitui os
anexos recebidos.
A resolução de áudio compartilhada por retry e histórico normaliza MIME e extrai
o base64 de data URIs (`data` ou `url`), sem encaminhar o prefixo ao transcritor.
Contexto, retry e exportação hidratam anexos explicitamente. Continuação busca a
primeira base com mídia própria sem copiar seus vínculos nem herdar TTS; somente
a base escolhida é hidratada, sem materializar ancestrais descartados. A janela
e o término visual continuam sem blobs; foram retirados os `Omit` defensivos das
colunas que já não existem.

O corte usa backup verificado e uma transação. Preserva IDs, timestamps e nonces;
reinstala somente os triggers de timeline afetados pelo DROP COLUMN e valida
hashes, integridade SQLite, FKs e ownership dos vínculos de anexos. Violações históricas de
outras tabelas não se tornam bloqueios desse corte (AEP-0104/D9). Conversas sem
dono adiam v46 até adoção; mensagem com conteúdo cuja conversa não existe bloqueia
com diagnóstico de reconciliação offline. Uma verificação final impede remover
colunas enquanto restar áudio legado. Adoção e admissão de novos turnos exigem v46.

O envelope de backup continua v4 e aceita v1–v3: exportação recompõe a representação
portável apenas quando solicitada. Não há outra fonte persistida autoritativa.
Importação inválida reverte inclusive overwrite da conversa. As fixtures de
schemas antigos são explícitas; provas visuais usam o escritor normalizado e
conservam os asserts de payload, escopo, ordenação e recuperação.

Evidências: `message_media_attachments_test.go`,
`migration_chat_media_attachments_test.go`, `media_roundtrip_test.go`,
`normalized_audio_history_test.go`, `window_light_read_test.go` e
`turn_light_read_test.go`. Instalação limpa/segundo boot, fixture publicada 0.1.9,
rollback, FTS, bytes/metadados, isolamento, GC e invalidação A→B→A são verificados.
Validação local: build/vet, golangci-lint (zero issues), TypeScript, ESLint e
Stylelint; 381 testes selecionados de banco, 486 de chat, 99 de controllers,
33 de usecases, 38 de speech, 36 das ferramentas de histórico e 35 de comandos
chat/editor/limpeza após atualizar suas fixtures. A suíte de
portabilidade passou antes da adição dos dois round-trips de mídia, também
aprovados; migração v46 e playback tiveram reexecuções focadas após a revisão.
Vitest: 7.006/7.007 na execução ampla; o teste de paleta que excedeu o prazo passou
junto dos 122 testes do arquivo na reexecução isolada, sem alterar timeouts.
O benchmark de recuperação foi executado como smoke test (uma iteração), sem
apresentá-lo como gate comparável de desempenho. Revisor independente:
`review_audio_storage`; rodadas de revisão corrigiram órfãos sem conversa,
validação FK indevidamente global, seleção de áudio vazio e uma fixture inválida;
revisão final sem pendências, incluindo as fixtures compartilhadas de comandos.
A sétima rodada zerou a correção apontada pelo Copilot no retry de áudio:
STT assíncrono e paridade com data URI aprovados, mais 36 regressões selecionadas
de mídia/áudio/histórico/retry; build/vet e lint novamente aprovados.
As rodadas oito e nove zeraram os quatro achados do CodeRabbit (base de continuação,
null, ownership e replay de migração) e a fixture de mídia de canal apontada pelo
Copilot. Revalidação: 388 testes selecionados de banco, 170 de portabilidade e
quatro de canais aprovados; revisão independente final sem pendências.
ACP permanece restrito ao CI e não há validação NVDA nesta etapa.

Este recorte conclui o armazenamento de anexos da fase 4. O AEP permanece
**In Progress**: gates comparáveis de desempenho/heap/renders e a auditoria final
dos consumidores, testes e critérios de aceitação continuam abertos.

### Recorte de armazenamento de áudio (06/11/2026)

A validação remota deste recorte encontrou timeout nos grupos gerais do backend.
Esses jobs passam a emitir eventos JSON por teste e preservar os logs como
artefatos, sem alterar seleção, limites ou critérios de aprovação. A instrumentação
permite distinguir teste preso de compilação ou custo acumulado; timeout não é
considerado aprovação nem atribuído automaticamente à infraestrutura.
A instrumentação revelou duas fixtures ainda legadas: cronologia ACP sem tabela de
anexos e prova de pin com escrita direta na coluna aposentada. Ambas usam agora
schema/escritor canônicos, mantendo as verificações de ordem, ownership e leitura
leve. A prova ACP permanece restrita ao CI, conforme orientação do mantenedor.



O áudio persistido deixa de ser lido ou gravado nas colunas `audio` e
`audio_mime_type` de `chat_messages`. Conteúdos binários são únicos por usuário e
SHA-256 em `chat_attachment_contents`; `chat_message_attachments` associa mensagem,
conteúdo, posição, MIME e origem. Playback, gravação de TTS, contexto LLM e
portabilidade usam esse contrato. Os leitores visuais continuam sem blobs.

Decisões confirmadas pelo mantenedor: áudio antigo sem evidência conclusiva de
origem recebe `legacy_unknown`; nunca inferimos TTS apenas pelo papel da mensagem.
Na exportação, `includeAudio=false` exclui somente TTS `generated`; áudio recebido
e legado desconhecido são preservados. O envelope v4 transporta `audioOrigin`;
v1/v2/v3 permanecem legíveis e seu áudio sem proveniência vira `legacy_unknown`.

A migração v45 cria backup verificável antes de converter conteúdo existente,
valida base64 e bytes, deduplica por usuário e limpa as colunas antigas na mesma
transação. Novas gravações nessas colunas são recusadas. Dados históricos sem dono
ficam intactos e inacessíveis até a adoção no primeiro login. Com v45 vigente,
atribuição de dono e normalização são atômicas. A normalização na adoção só roda
quando houve conversas órfãs atribuídas; login/refresh comum não varre áudios. Se v19 e suas dependentes estiverem
adiadas por falta de dono, a adoção confirma primeiro o proprietário e retoma o
migrador normal fora dessa transação, antes de liberar a autenticação. As migrações
mantêm suas próprias garantias: v19 e v45 criam backups; v42 não cria backup.
Uma falha na normalização mantém o áudio original e permite
retentar com o dono já atribuído. O bootstrap só retorna sucesso após confirmar
v45 no registro. A sequência completa é serializada entre tentativas concorrentes
de adoção. O corte v19 restaura tabela, triggers e conteúdo do FTS na própria
transação de reconstrução, inclusive quando retomado após startup; a fixture
publicada comprova busca de mensagens antigas e indexação de novas sem reiniciar.
Ambiguidades no ledger continuam bloqueando o corte conforme AEP-0104; a adoção
informa códigos de diagnóstico e aponta o runbook de reconciliação offline.
`TestPublishedDatabase019AdoptionBlocksAmbiguityUntilRepair` prova bloqueio sem
perda e retomada após correção explícita. Não há escolha automática entre resultados.
Não existe fallback de leitura para o armazenamento antigo.
Histórico normal e retry consultam apenas áudio `received`, sem carregar blobs
`generated`/`legacy_unknown` que o modelo não usa. MIME é normalizado no consumo
e na exportação rica, com regressões para caixa e parâmetros nos dois lados
da deduplicação, inclusive no campo legado `media`. Retry de áudio recebido sem
texto encaminha o anexo normalizado à resolução compartilhada de STT, mesmo sem
`media`; a prova do use case verifica transcrição única e persistida. Sem STT
server-side configurado, o retry persiste o aviso do resolvedor como o envio normal.
A última referência removida coleta o binário; mudanças de áudio renovam revisões
de conteúdo e invalidam confirmações antigas, inclusive em alterações A→B→A.

Evidências: `TestAudioAttachmentsDeduplicateIsolateAndCollect`,
`TestAudioMutationInvalidatesDestructiveConfirmationIncludingABA`,
`TestAudioMigrationPreservesProvenanceAndBackup`,
`TestAudioMigrationRollsBackOnInvalidBytes`,
`TestLegacyAudioIsNormalizedAtomicallyOnAdoption`,
`TestAudioRoundTripPreservesReceivedAndUnknownWithoutTTS` e
`TestAudioExportVersionPreservesLegacyWithoutInventingOrigin`.

Validação local: build, vet, lint Go incremental, TypeScript, ESLint e Stylelint
aprovados (Stylelint mantém avisos preexistentes). Vitest: 7.007 testes em 526
arquivos aprovados, excluindo ACP. Backend: 370 testes seguros de database,
166 de portability mais 2 novos de áudio, 146 de agent, 38 de speech e 36 de
history aprovados. Dos 485 testes seguros de chat, quatro fixtures precisavam
usar o novo escritor; os quatro passaram na reexecução após a adaptação. Os
dois testes de integração de áudio usam agora schema real e anexos normalizados.
Sem execução local de ACP ou NVDA. Revisor independente `review_audio_storage`:
quatro rodadas, três achados corrigidos (adoção de órfãos, invalidação de
confirmações e timestamp histórico), zero pendências na revisão final.

Revisão remota: a fixture publicada 0.1.9 agora inclui áudio e prova adoção,
retomada real de v19–45 e retry após áudio inválido, sem chamada manual ao migrador
no teste. `TestNormalizedAudioReachesSendAndRetryHistory` prova o consumo do áudio
recebido normalizado no envio e retry, preservando transcrição, outras mídias e
não duplicação. Duas rodadas adicionais do revisor local sobre as correções
remotas zeraram a pendência de concorrência na adoção. Validação adicional:
370 testes de database, sete cenários de adoção, 96 testes selecionados de
autenticação/startup, novo cenário de mídia e paridade de retry aprovados;
build, vet e lint Go incremental novamente aprovados. TTS gerado e origem desconhecida não são inventados como entrada
de áudio do modelo.

A segunda rodada remota corrigiu deduplicação por bytes no contexto (base64
textualmente diferente pode representar o mesmo áudio) e duplicação de áudio
recebido em HTML/PDF. Os dois renderizadores compartilham a seleção de anexos;
`TestRichExportDeduplicatesAudioByBytesAndMIME` verifica players HTML e blocos
PDF efetivos, preservando conteúdo ou MIME distintos. O JSON canônico mantém
ambas as representações enquanto a migração de `media` não estiver concluída.
Revisor local do delta sem achados; 169 testes de portability e a regressão de
histórico de áudio aprovados, sem ACP.

**Parcial:** o campo geral `media` ainda mantém seu formato anterior. A migração
dos demais anexos, retirada física das colunas legadas e gates finais de memória/
desempenho continuam pendentes. Não marcamos a fase de anexos nem o AEP como Done.

### Recorte de leitura leve do término e recuperação (06/11/2026)

Depois do PR #1026, a janela e a publicação já omitiam mídia, mas
`ReadRecoveryTurn`, usado no término, ainda carregava `media`, `audio` e
`audio_mime_type` e resolvia mídia herdada de continuações. Nem o DTO canônico
nem `TerminalPatch` consomem esses blobs. A recuperação passa a omiti-los na
consulta e deixa de resolver referências de mídia. O leitor do contexto LLM e
o playback preservam suas consultas e os bytes persistidos.

A auditoria também identificou `ReadTurn` sem consumidores produtivos. O método,
a exigência na interface e seu terceiro modo de leitura foram removidos. As
provas de identidade, execução, escopo, falha de ledger e paridade foram migradas
para `ReadPublicationTurn`. Uma dupla execução da mesma janela no teste de
snapshot foi substituída pela prova transacional de `ReadRecoveryTurn`; sem manter
`ReadTurn` no código produtivo para sustentar testes.

Publicação e recuperação compartilham a seleção leve, preservando suas diferenças
contratuais: publicação exige pergunta válida e preflight da cota; recuperação
autoriza a conversa mesmo sem pergunta e permite texto confirmado acima da cota
automática. Não reduzimos esse conteúdo nem alteramos o contrato de recuperação.

Evidências: `TestTurnReadersDoNotMaterializeMedia` verifica a consulta e os
objetos antes da projeção, paridade canônica/terminal, ownership, cancelamento e
playback; `TestTimelineReadersSkipContinuationMediaResolution` cobre janela,
publicação e recuperação e comprova que o contexto continua resolvendo a mídia;
`TestRecoveryTurnKeepsTextBeyondPublicationBudget` preserva o texto acima da cota.
`TestTimelineSnapshotReadsOneCommitAcrossWindowAndTurn` prova o mesmo commit nas
três leituras produtivas. `BenchmarkRecoveryTurnMedia` compara recuperação com e
sem 2 MiB em cada campo de mídia/áudio por mensagem.

Medição em Windows/amd64, Intel Core Ultra 7 155H, Go 1.27.1,
GOMAXPROCS padrão (22): cinco pares alternados AB/BA, 20 operações por amostra,
sem suítes/linters concorrentes. O controle usa o leitor de `714bafea1` por overlay
Go e a mesma fixture do binário novo. Medianas independentes:

- Sem mídia: 2,711 → 2,716 ms; 181.630 → 181.918 B/op;
  1.114 → 1.103 allocs/op.
- Com mídia: 11,521 → 2,619 ms (-77,3%); 8.605.413 → 180.117 B/op
  (-97,9%); 1.151 → 1.099 allocs/op.
- O evento terminal tem mediana de 640 bytes, com amostras entre 639 e 640
  bytes nos dois binários; paridade de conteúdo é verificada no teste. Tempos com mídia
  antes: 12,619 / 11,901 / 10,653 / 11,071 / 11,521 ms; depois:
  2,227 / 2,976 / 2,788 / 2,412 / 2,619 ms. A carga vazia ficou estável;
  a melhoria é evitar materialização de blobs, não reduzir o payload wire.

Validação local: build, vet, lint Go incremental, TypeScript, ESLint e Stylelint
aprovados (Stylelint mantém avisos preexistentes). Vitest: 7.034 testes em 527
arquivos aprovados. Dos 485 testes seguros de chat, 484 passaram na execução
inicial; o teste de janelas grandes atingiu deadline de consulta sob carga e
passou em cinco repetições isoladas, sem alterações. Os 146 testes seguros de
agent e a prova específica de retry/continuação com mídia herdada passaram.
Sem execução local de ACP ou NVDA. Revisor independente `review_light_recovery`:
duas rodadas; ajuste da descrição do tamanho medido (mediana e intervalo),
sem pendências de código.

Este recorte fecha a leitura desnecessária de blobs visuais, não a migração de
anexos. Permanecem conteúdo binário único por usuário, vínculos/papéis, integridade
e export/import antes de retirar as colunas antigas, além dos gates globais de
desempenho/payload e heap real da WebView.


### Recorte concluído no PR #1026: custo da abertura e alocações de publicação (2026-11-06)

O PR #1025 foi mergeado com CI verde, Copilot sem achados e três conferências
locais independentes. Este recorte mantém os mesmos itens, payload, transação,
limites e autorização; não introduz cache nem uma segunda leitura de histórico.

O perfil de CPU de `BenchmarkCanonicalTimelineWindow/messages_1000_result_1024`
localizou 54,63% das amostras em `publicationSelectionReadSize`. A fonte SQL do
orçamento agora começa pelas mensagens com `turn_id` selecionado e só depois
valida a pergunta, conversa, escopo e papel. O percurso anterior começava por
cada pergunta e permitia ao planejador escolher uma fonte interna mais ampla.
`UNION` continua deduplicando mensagens pedidas diretamente e por turno. A cota
é verificada antes de materializar conteúdo, na mesma transação autorizada.

O perfil de alocações também identificou cópias descartadas do JSON durante a
contagem dos bytes de cache/journal/reserva. Naquele recorte, `canonicalJSONSize` passou a usar o mesmo
encoder com um writer contador e desconta somente o newline do Encoder. Não
usa estimativa, não altera escape nem aumenta as cotas. Em versões do Go que
usam buffer interno no Encoder, esse buffer pode continuar existindo; a mudança
retira a cópia final que Marshal devolvia e era descartada imediatamente.

Provas deste recorte:
- `TestPublicationSourceSelectsOnlyRequestedMessagesAndValidTurnSources` cobre
  seleção mista, sobreposição, ID solicitado inexistente, conversa e escopo inválidos
  e exclusão de mensagens user do ramo de respostas.
- `TestPublicationBudgetPlanStartsFromSelectedTurnMessages` verifica a busca
  indexada por turn_id, sem depender do nome do índice.
- `TestCanonicalJSONSizeMatchesWireEncoding` compara o tamanho exato com Marshal
  em itens/lotes, arrays nulos/vazios, Unicode, escapes, UTF-8 inválido e texto
  grande. As provas existentes mantêm cotas, recuperação, retenção e replay.

Medição em 06/11/2026 com Go 1.27.1, Windows/amd64 e Intel Core Ultra 7 155H:
controle compilado de `5c32e18e0` e binário deste recorte, cinco pares alternados
(AB/BA), 20 operações por amostra, sem suítes/linters concorrentes. Medianas
independentes de tempo e B/op; payload idêntico antes/depois:

- 100 mensagens: 15,774 → 12,929 ms (-18,0%); 1.996.942 → 1.829.398 B/op
  (-8,4%); 64.845 bytes no wire. Tempos antes: 14,327 / 14,091 / 15,774 /
  17,112 / 17,246 ms; depois: 12,655 / 12,929 / 12,665 / 14,709 / 13,568 ms.
- 500 mensagens: 56,001 → 30,343 ms (-45,8%); 4.477.540 → 4.105.056 B/op
  (-8,3%); 153.878 bytes no wire. Tempos antes: 55,832 / 54,582 / 56,001 /
  60,537 / 56,584 ms; depois: 30,343 / 31,327 / 29,093 / 29,506 / 30,478 ms.
- 1.000 mensagens: 103,018 → 35,151 ms (-65,9%); 4.400.218 → 4.007.541 B/op
  (-8,9%); 153.879 bytes no wire. Tempos antes: 91,540 / 103,018 / 99,584 /
  107,449 / 103,637 ms; depois: 35,151 / 35,120 / 35,051 / 37,475 / 37,939 ms.

A janela continua limitada a 240 itens. Alocações/op (medianas): 14.948 →
14.951, 34.052 → 34.056 e 34.056 → 34.059; a redução é de bytes copiados,
não de quantidade de objetos. Tempos absolutos oscilaram em relação às rodadas
históricas, por isso o ganho deste recorte usa controle atual alternado, não
comparação de execuções distantes. Os gates históricos de +20% de tempo/B-op,
+10% de payload e heap da WebView permanecem abertos.

Reprodução: compilar `./internal/app` de cada revisão com `go test -c -o`
sob `build/bin/`; executar cada binário com `-test.run=^$`,
`-test.bench=BenchmarkCanonicalTimelineWindow/messages_(100|500|1000)_result_1024$`,
`-test.benchtime=20x -test.count=1 -test.benchmem`, alternando a ordem por cinco
rodadas. Configurar GOTMPDIR/GOCACHE/TEMP/TMP/TMPDIR no worktree; isolar também
ASSISTENTE_HOME/USERPROFILE/APPDATA/LOCALAPPDATA do processo de benchmark.

Validação: build/vet Go, 483 testes seguros de chat, 10 de janela/payload do App,
TypeScript, ESLint e 7.034 testes Vitest passaram. Stylelint sem erros, com avisos
preexistentes. Lint incremental sem achados; lint completo local mantém 12
ocorrências em arquivos fora do diff. Revisor independente
`review_opening_performance`: primeira rodada sem achados de semântica ou cota;
segunda rodada conferiu testes e medianas nos logs, sem pendências após duas precisões documentais. CI e review remota
continuam como gates de publicação.
Não há mudança visível de produto, schema ou workflow. ACP/NVDA não são executados
localmente, conforme orientação do mantenedor.

### Recorte concluído no PR #1025: retirada dos adaptadores sustentados por testes (2026-11-06)

O PR #1024 foi mergeado com CI verde e sem threads abertas. Este recorte
retira a cadeia interna que perdeu consumidores de produção após esse merge:
`MessageNode`, `BuildMessageTree`, `BuildMessageNodes`,
`BuildNodesWithTimelineConsolidation`, `BuildTimelineMessageNodes`,
`ConsolidateTimelineTurn`, `CollectTurnIDsWithToolCalls` e seus auxiliares.
Não mover essa implementação para arquivos de teste nem conservar APIs para
sustentar fixtures. A busca de consumidores inclui todos os fontes versionados.

Também sai `legacyRepresentative`: o fallback era calculado na projeção
produtiva para satisfazer o visual antigo mesmo quando o representante explícito
era nulo. A projeção preserva NULL e o conteúdo confirmado. O fallback histórico
usado na ausência de um ChatTurn continua necessário e tem provas próprias.

`TerminalPatch` permanece: `agent.Service` ainda o publica para integrações.
Sua conversão agora vai diretamente de `ResponseSegment` para o DTO de evento,
sem materializar `TurnSegment` ou `EnrichedMessage` intermediários. A função
`EnrichMessage`, cujo único consumidor remanescente era esse adaptador, também sai. O contrato do evento é preservado.
A leitura de janelas usa `CanonicalWindowSnapshotReader` de ponta a ponta;
`WindowSnapshotReader` e `canonicalWindowAdapter` deixam de existir. Guards de
autorização, incarnation, lifecycle e retenção continuam no mesmo percurso.

Critério de retirada de testes: eliminar somente provas da adaptação removida
ou consolidá-las no contrato vigente; não retirar regressões para resolver falhas.
Mapa de cobertura:

- Cronologia de raiz/thread e contagem de filhos: a antiga árvore em memória é
  substituída por `TestCanonicalWindowOrdersRootAndThreadByCreatedAt`, com SQLite
  real e leitura canônica. A ordem de inserção e a ordem lexical dos IDs divergem
  da cronologia esperada.
- Ledger leve, metadados, rodadas silenciosas, calls paralelas, MCP e heurística
  histórica: `TestHistoricalResponse*` exerce `ProjectPersistedResponse`, sem
  converter sua saída para o formato removido. O raciocínio é verificado como
  segmento próprio; a prova de payload serializa o DTO canônico.
- Troca de representante e IDs opacos: `TestCanonicalIdentitySurvivesRepresentativeChange`
  e `TestCanonicalWindowPreservesOpaqueIDsAndIndependentMessages`. As provas do
  placeholder persistido e do terminal do agente também usam a projeção vigente.
- Segmento simples e representante nulo: provas existentes de
  `TestPersistedResponseSimpleSegmentsAndInvocationIdentity` e
  `TestPersistedResponseNullIsNotLegacyOrCompleted`. Saem as expectativas de
  ausência de segmentos e de representante artificial do adaptador extinto.
- Índices/paginação: continuam nas provas canônicas de `timeline_membership_test.go`,
  `timeline_order_test.go` e `preparing_window_test.go`; não conservar OriginalIndex
  num nó de apresentação sem consumidores. A deduplicação do coletor extinto não
  representa um contrato de produto e sua prova sai junto do coletor.

Validação local: build e vet Go passaram; 480 testes seguros de chat e 146 do
agente passaram. Após a retirada final de EnrichedMessage e a simplificação da
declaração do reader, 79 testes focados passaram. TypeScript, ESLint e 7.034 testes
Vitest passaram; Stylelint sem erros, com avisos preexistentes. Lint incremental
sem achados; lint completo local 2.15 mantém 12 ocorrências em arquivos idênticos
à base (CI usa 2.11.4). Revisão independente `review_retire_adapters`: duas
rodadas; corrigida a expectativa herdada que omitiria reasoning, segunda rodada
sem pendências. CI e review remota são os gates de publicação restantes.
Testes ACP e NVDA não executados localmente, conforme orientação do mantenedor. Sem mudança visível de produto,
sem mudança de workflow e sem ampliar orçamentos. Os gates globais de desempenho,
heap real da WebView e anexos permanecem abertos; esta limpeza não os conclui.

### Recorte concluído no PR #1024: retirada das consultas visuais antigas (2026-11-06)

Retirados os bindings/controller `GetMessages`, `GetRecentMessages`,
`GetMessagesBefore`, `GetConversationMessageWindow`, `GetConversationWithThreads`
e `GetMessageChildren`. O CLI, consumidor remanescente de `GetMessages`, passa
pelo leitor canônico autorizado e paginado. Os componentes usam tipos locais
para sua apresentação, sem depender de classes geradas por APIs obsoletas.
As fixtures E2E passam a fornecer a timeline diretamente.

A cobertura de janela migra para `SubscribeTimeline`, preservando recusa de
ownership, escopo, orçamento de fontes, cronologia e exclusão de resultados
integrais de ferramentas. `TestHistoryShowPaginatesRootAndThread` cobre páginas
raiz e thread, e `TestHistoryShowRejectsVersionChangesAndBrokenCursors` impede
misturar versões persistidas ou imprimir páginas sem avanço válido.

A medição atual usa `BenchmarkCanonicalTimelineWindow`; a baseline histórica
abaixo mantém seu nome e valores originais e pode ser reproduzida no commit
registrado. A fixture de 100 mensagens revelou 112.621 bytes no contrato canônico.
O mantenedor autorizou incluir a redução neste recorte, mantendo o teto de 64 KiB.
O payload passou a 64.849 bytes (redução de 42,4%), sem reduzir os 100 itens,
identidades, segmentos, referências de recuperação ou resumos de ferramentas.
A prova de payload mantém tanto o teto quanto a exclusão do resultado integral.

Simplificação do contrato wire, aprovada neste recorte:
- A posição total continua interna ao backend. O DTO de item não envia `position`;
  `orderedItemIds` e splices determinam a ordem, e os cursores continuam nas janelas.
- `representativeMessageId` também é o alvo de thread. Não repetir o mesmo valor
  em `metadata.threadParentMessageId`.
- `createdAt` permanece no wire; milissegundos para exibição são derivados somente
  na apresentação, sem participar de ordem, identidade, paginação ou comandos.
- Source/model vazios, pin falso e contagens/uso zero são omitidos. Uma única
  normalização na borda Wails aplica defaults a snapshots, itens de operações,
  itens de patches e leitura de recuperação. Arrays semânticos vazios e IDs
  nullable permanecem explícitos; não inferir representante nem conclusão.

`TestCanonicalMetadataOmitsDefaultsWithoutLosingValues` prova round-trip,
omissão dos defaults e preservação dos valores não padrão. A prova frontend
`normaliza defaults igualmente em snapshot, operações, patches e recuperação`
compara inclusive a representação integral usada na transferência de recuperação.
DTOs e consumidores de eventos são atualizados no mesmo build, com bindings
gerados novamente; não há formato compacto paralelo nem interpretação de ordem
no frontend. A margem contra a baseline antiga continua um gate global do AEP:
o orçamento de 64 KiB deste teste não substitui a comparação de desempenho final.

Benchmark isolado em 06/11/2026, 20 operações por amostra, cinco amostras,
mesmo equipamento/Go da baseline; medianas independentes de tempo/B/op:
- 100 mensagens: 9,363 ms; 1.979.328 B/op; 64.845 bytes no wire.
- 500 mensagens: 35,263 ms; 4.258.631 B/op; 153.878 bytes no wire.
- 1.000 mensagens: 57,145 ms; 4.290.593 B/op; 153.879 bytes no wire.

A diferença de quatro bytes contra a prova de 64.849 vem do tamanho do resultado
integral na fixture (1 KiB no benchmark, 100 KiB no teste), informado no resumo
leve. Os dois cenários maiores mantêm limite de 240 itens. O teto de 64 KiB vale
para a fixture de 100 itens, não é uma promessa para qualquer janela/conteúdo.
As medianas não satisfazem o gate global de +20% frente à baseline legada.
Esta medição inclui inscrição, publicação e serialização canônicas; permanece
pendente otimizar a abertura e repetir a comparação, sem afrouxar o gate.

Validação anterior à redução: Go build/vet e lint incremental sem achados;
485 testes selecionados de chat, 146 do agente, 20 dos controllers, 15 da API e
16 do CLI passaram, sem ACP. Frontend: 7.030 testes Vitest e 107 E2E passaram
(um cenário previamente desabilitado). Após a redução: Go build/vet e lint incremental passaram novamente; 485 testes
de chat, 10 de janela/cronologia do app (incluindo o teto) e cinco de DTOs
passaram. TypeScript, ESLint, 7.033 Vitest e 107 E2E passaram. Bindings regenerados.
Revisão independente: ciclo inicial com duas rodadas backend (`review_aep`) e
uma frontend (`review_store_coverage`); contrato reduzido com uma conferência
backend e duas frontend. Achados corrigidos e conferidos, sem pendências locais.
CI e review remota permanecem gates de publicação; desempenho global não foi
aprovado por este recorte.

O CI inicial detectou `snapshotTurnIDs` sem uso, deixada pela retirada do leitor.
A função foi removida, 31 testes de snapshot/janela passaram e `review_aep`
aprovou a correção. Lint local completo 2.15 encontrou 12 ocorrências em arquivos
idênticos à base; não são declaradas corrigidas por este recorte. O CI usa 2.11.4.
O Copilot encontrou perda de erro de escrita do cabeçalho no histórico vazio da
CLI. Corrigido com `TestHistoryShowEmptyPropagatesOutputFailure`; 17 testes de
histórico e vet do CLI passaram, com conferência independente de `review_aep`.

Na rodada remota seguinte, o CLI passou a visitar threads de todas as fontes
persistidas com filhos de uma resposta, usando contagens da mesma transação e
sem consultas de escopos vazios. A UI conserva seu alvo no representante.
`TestHistoryShowIncludesIntermediateThreads` e
`TestCanonicalWindowIncludesIntermediateThreadParents` cobrem preservação e
não duplicação. Datas SQLite sem horário/minutos passam pela normalização
backend antes do RFC3339Nano; `TestCanonicalPreparingDateOnlyAnchor` prova o
caso real sem representante. CLI (18), chat focado (5) e vet passaram;
`review_aep` conferiu as correções. A fixture E2E aceita ID explícito para listas
vazias; 13 E2E focados e revisão de `review_store_coverage` passaram.

O resumo final do Copilot apontou separação textual no CLI. O render mantém
fragmentos da mesma fonte unidos e separa fontes distintas, sem ordenar nem
reconstruir conteúdo. `TestHistoryShowPreservesTextSourceBoundaries` passou junto
com os 19 testes de histórico e vet; `review_aep` aprovou a correção.

A prova de transferência de recuperação aplica o teto de 512 KiB aos bytes do
contrato, excluindo somente defaults locais que o backend omite. A comparação
integral continua sobre os objetos normalizados. `timelineWire.ts` centraliza
os defaults usados nos dois percursos. A regressão aceita o wire com exatamente
512 KiB mesmo após normalização, detecta conteúdo divergente e rejeita um byte
adicional; não há aumento da cota. 112 testes focados de transporte, cliente e
apresentação passaram e `review_store_coverage` aprovou a correção.

Permanecem pendentes os adaptadores internos antigos ainda exercitados por
provas de projeção, a migração de anexos da fase 4 e os gates finais do AEP.
Esta retirada de APIs não conclui esses trabalhos.

### Recorte: retirada da reconstrução visual legada (2026-11-05)

Decisão confirmada pelo mantenedor em 05/11/2026: falha ao registrar uma
ferramenta encerra o turno com `persistence_error`, preserva o conteúdo recebido
e impede a execução da chamada sem admissão persistida. Não há diagnóstico de
ferramenta fabricado pelo frontend. Falha ao confirmar o resultado de uma ação
já executada impede retries e a próxima chamada ao modelo; não desfaz o efeito.
A mesma regra encerra o chat se o registro de MCP nativo falhar, embora sua ação
já tenha ocorrido externamente. Um lote paralelo pode conter ações já iniciadas;
nenhum novo grupo sequencial ou retry começa depois de detectar a falha.

`TestExecutionWriterLedgerFailureCannotSilentlyLoseDiagnostic` cobre, com SQLite
real, admissão, confirmação do resultado, falha adicional ao salvar parcial,
load_skill antes de ferramentas regulares, falha de confirmação da skill, MCP
nativo em terminal/iteração/erro e interrupção dos retries de um lote. Conta as
execuções e chamadas ao modelo e verifica o terminal canônico e o texto preservado.
Os quatro testes frontend correspondentes agora verificam o aviso de persistência
e a fonte canônica intacta, com/sem parcial e durabilidade persistida/volátil.

O controlador operacional mantém admissão, fila, cancelamento, anúncios, áudio e
correlação dos eventos. Não cria mensagens, não agrega deltas para apresentação
nem reconcilia patches terminais. A apresentação e a paginação pertencem ao
cliente canônico; o carregador de sessão consulta somente metadados da conversa.
O editor lê a conclusão pelas referências canônicas da execução concluída numa
capability própria, sem polling da árvore da UI. Fechar o modal ou trocar seu
vínculo invalida a leitura. A confirmação e a aplicação também verificam o
vínculo capturado; voltar à conversa anterior não reativa a operação descartada.
A segunda rodada remota do PR #1023 motivou os dois testes de troca durante
leitura e confirmação em `EditorPage.test.tsx` (57 testes do arquivo aprovados).

A migração dos testes acompanha a responsabilidade, sem restaurar um compositor
legado nas fixtures. Provas antigas de composição do controlador são substituídas
por provas do writer real, SQLite, projetor e apresentação, revisadas pelo revisor
independente `review_aep`:

- Retomada do escalar com delta e preservação dos cortes/ferramentas:
  `TestCompositionReplacesConfirmedPartialBySourceThenReturnsToStorage` e
  `TestCompositionKeepsConfirmedPrefixOnceAndScopesRepeatedIterations`.
- Retry com texto igual à resposta anterior e exclusão das ferramentas antigas:
  `TestTimelineExecutionSelectionMatchesWindowAndTerminal`, incluindo conteúdo
  idêntico entre execuções e preservação física da tentativa anterior.
- Retry sem atividade seguido de continuação, com falha ou limite de saída:
  `TestExecutionWriterRetryWithoutActivityThenContinueExcludesDiagnostic`.
- Continuação sobre conclusão editada, inclusive ferramenta antes do texto:
  `TestExecutionWriterContinuationPrefixOccursOnceAcrossToolIterations`.
- Textos idênticos de fontes distintas:
  `TestCompositionPreservesIdenticalTextFromDistinctSources`.
- Retry/continuação somente com ferramentas, conclusão, erro, cancelamento e
  limite: `TestExecutionWriterToolFirstTerminalUsesExplicitExecutionMode`.
  A prova cobre leitura entre iterações e reabertura persistida. A transferência
  de conteúdo/reasoning para a intermediária é atômica, sem duplicar o prefixo
  deixado no representante; `TestTurnIntermediateTransfersContentAtomically`
  verifica rollback na inserção e na limpeza, usuário e execução vigentes.

`chatTimelinePresentation.test.ts` mantém as provas de ordem, identidade,
referências da conclusão e paginação (página vazia, início/fim, loading isolado).
`ChatSessionLiveState.test.tsx` e `MessageNode.navigation.test.tsx` exercitam
atualização seletiva, terminal e interação com a fonte canônica. Testes de
anúncio, arbitragem, admissão e fila continuam na camada operacional.

Implementação e validação local deste recorte concluídas; CI e review remoto
completam o gate de entrega. Não representa conclusão da fase 3.

Evidências adicionais deste recorte:

- `TestExecutionWriterChronologySurvivesTerminalAndPersistenceFailure` verifica
  texto → ferramenta → ferramenta → texto em retry/continuação, terminais sem
  delta, erro, cancelamento, limite e falha de persistência.
- `TestExecutionWriterSecondContinuationKeepsExecutionChain` cobre duas
  continuações consecutivas preservando fontes, reasoning e ferramentas.
- `TestExecutionWriterCancellationPreservesRunningToolChronology` cancela uma
  ferramenta realmente em execução, com e sem falha de gravação.
- `TestTurnIntermediateTransfersContentAtomically` mantém também a atividade
  da conversa na mesma transação, sem avançá-la quando a transferência falha.
- `ChatSessionView.messaging.test.tsx` recusa continuar conteúdo volátil,
  perfil desabilitado ou seleção substituída antes do envio; o caso persistido
  envia a pergunta raiz correta. Ter representante persistido não basta para
  promover bytes voláteis a base de continuação.
- `chatTimelineWails.test.ts` exercita exclusão com o hook real ainda montado,
  isolamento de outra conversa e descarte de Open tardio. O coordenador da
  sessão invalida a apresentação; o store operacional não recebe essa tarefa.

Início/fim continuam sendo comandos de navegação mesmo quando a página já está
na borda: alteram explicitamente o modo histórico/followTail. Flags de presença
de página anterior/posterior não substituem essa decisão do backend.

O antigo cenário de edição de resposta assistant após continuação não possui
caminho de produto: a edição aceita mensagem user raiz. A prova de recusa de
edição assistant permanece; esta migração não cria uma nova modalidade de edição.

Validação local: 6.960 testes frontend passaram em 525 arquivos (18 pulados
pela seleção sem ACP); 144 testes selecionados de agent, 485 de chat e 365 de
banco passaram. A matriz de nove falhas do ledger e o teste E2E do envio pelo
modal passaram. Build, vet, TypeScript, ESLint e lint Go incremental contra
origin/main passaram; Stylelint conserva 2.123 avisos preexistentes, sem erros.
Testes ACP locais e NVDA não foram executados por orientação do mantenedor.

Revisão independente local: `review_aep` e `review_store_coverage`, sem pendências.
Atividade transacional, exclusão da apresentação e guardas do editor foram
corrigidas e revalidadas. O fechamento da política do ledger teve três rodadas
com `review_aep`: corrigiu propagação em retries/skills/MCP nativo e eventos de
início do grupo bloqueado, com aprovação na última rodada. A revisão de cobertura
confirmou a transferência das provas para o backend e a preservação da matriz
frontend; não houve eliminação de regressões de produto para obter teste verde.
CI e review remotos permanecem como gates da publicação.

Primeira revisão remota do PR #1023: três apontamentos do Copilot corrigidos.
A falha ao confirmar ferramenta preserva a intermediária e seu vínculo antes
do terminal; a regressão SQLite demonstrou ferramenta → texto antes da correção
e texto → ferramenta após reabertura com a correção. Comando com fonte explícita
também exige seleção vigente durante Begin/Take; erros técnicos da consulta do
editor ficam no log e a UI usa tradução. Revalidação: 144 testes selecionados
de agent e 112 frontend focados passaram; `review_aep` aprovou o ajuste local.
O inventário de logs foi atualizado de 711 para 708 formatos legados após
conferir a remoção de três formatos do loop, preservando a proibição de Printf.

Segunda rodada remota (#1023, Copilot e CodeRabbit): o vínculo do editor
invalida leitura, confirmação e callbacks tardios; continuação usa o perfil da
superfície e reenvio exige fonte ainda publicada. Diagnósticos operacionais
permanecem disponíveis sem criar mensagens nem autorizar novo envio. Cargas de
metadados são invalidadas por exclusão/reset; abas auxiliares podem tentar de
novo após falha, pelo mesmo caminho assíncrono das abas de chat.

Limpeza confirmada libera as reservas de recuperação pela RPC existente antes
de fechar threads, relê as raízes por Refresh e passa todas a followTail por
Navigate. Assim a janela histórica vazia recebe as próximas mensagens. Não
simula dados nem apaga reservas locais sem confirmação remota. Falha de liberação
mantém a reserva e impede o fechamento; outra conversa não participa da operação.

Falha de SaveIntermediate encerra com persistence_error e preserva o parcial
volátil, sem avançar o modelo. MCP simples também registra eventos nativos;
um erro no lote não impede tentar registrar as demais ações já concluídas.
A persistência desses fatos usa contexto de finalização limitado a três segundos,
preservando identidade e sobrevivendo ao cancelamento do stream. As regressões
SQLite cobrem terminal normal, erro e cancelamento; nenhuma suíte ACP local foi
executada. Revisores independentes `review_aep` e `review_store_coverage`
identificaram os casos de cancelamento e recuperação, corrigidos nesta rodada.
Reset confirmado invalida todas as janelas e leituras canônicas pendentes. A
compensação do vínculo de chat contextual também usa a exclusão coordenada,
fora dos locks de criação, e publica o evento de exclusão. Testes verificam
que a conversa preservada não é excluída e que Open tardio não ressuscita dados.
Validação local consolidada: 6.978 testes frontend (526 arquivos, 18 casos
preexistentes ignorados), 300 testes focados e 146 testes seguros de agent
passaram, além de build/vet/lint. Os nove testes de comandos contextuais passaram e verificam a notificação e a
passagem pelo coordenador na compensação. O E2E de envio pelo modal também passou.


Terceira rodada Copilot (#1023): a limpeza confirmada também autoriza descartar
as versões voláteis presentes no recebimento do evento, após obter snapshot
válido. Não tenta reservar fontes já removidas. Uma publicação nova durante a
operação continua protegida, e Refresh comum mantém o gate de transferência.
Falha da consulta conserva o visual anterior; regressões cobrem ambos os resultados.
A revisão independente também restringiu liberações às reservas capturadas na
confirmação, preservando transferências posteriores. Noventa testes do cliente
e transporte passaram. O E2E de limpar expôs uma fixture que exigia revisão
exata em Refresh; foi alinhada a `acceptsSnapshotRevision` do backend (intervalo
entre último snapshot e revisão atual), mantendo Navigate/SetRetention estritos.
Revalidação: nove E2Es de toolbar aprovados (um skip preexistente), TypeScript
e lint aprovados; `review_store_coverage` aprovou o cliente e a fixture.


Revalidação de cancelamento (#1023): a gravação da intermediária e seu vínculo
usam contexto de finalização limitado a três segundos, preservando o contexto
cancelado do loop. A regressão SQLite agora exige o terminal persistido
interrupted/cancelled com banco saudável e failed/persistence_error quando a
escrita realmente falha. O descarte confirmado também foi provado numa thread
volátil sem Refresh anterior, sem tentar reservar a fonte removida. Passaram
146 testes de agent, 91 de cliente/transporte e build/vet/lint; revisão local
aprovada por `review_aep` (backend) e `review_store_coverage` (regressão frontend).

A identidade autorizada para descarte usa época, item, execução, revisão e
referência de recuperação, reconhecendo clones da mesma versão vindos de
Refresh pendente sem autorizar versões posteriores. Cargas concorrentes dos
metadados compartilham a mesma Promise; exclusão/reset invalidam essa carga,
sem cancelar uma carga nova iniciada depois da invalidação. Regressões cobrem
os dois consumidores, o clone retornado pelo Refresh e as recusas anteriores.
Passaram 172 testes focados, TypeScript e lint; `review_store_coverage` aprovou
a revisão local deste ajuste.

### Decisão: identidade de apresentação após confirmação (2026-11-05)

Aprovada pelo mantenedor para o cutover. Esta decisão substitui a troca de IDs
na confirmação descrita nos recortes de composição e segmentos tipados abaixo.
Persistir os bytes troca sua fonte e durabilidade; não troca a identidade nem
os limites dos segmentos já publicados da mesma execução/geração. Seal com os
mesmos bytes preserva também a posição dos cortes de reasoning. Conteúdo terminal
diferente, retry e reset de transporte são substituições explícitas, com nova
identidade para os segmentos substituídos.

O backend conserva a associação comprovada pelo writer entre mensagem persistida
e faixas publicadas. A associação contém IDs, offsets e hashes de verificação,
nunca uma segunda cópia de texto ou detalhes de ferramenta. Continuações só herdam
associações das fontes explicitamente selecionadas pelo backend; retry não herda
a tentativa anterior. Edição persistida incompatível com os bytes confirmados
não pode ser sobrescrita por um buffer antigo.

A associação permanece disponível para Refresh depois da coleta do estado live
se o item continua materializado por alguma janela. Sua vida pertence à projeção
e à encarnação da conversa. Itens fora de uso podem liberar essas associações;
recriar a projeção não exige reproduzir identidades de uma interface já desmontada.
O orçamento adicional de metadados é 8 MiB por conversa: não expulsar associação
em uso para admitir outra; exceder o limite exige recuperação explícita.

### Recorte: consumidor visual canônico e identidade dos segmentos (2026-11-05)

A lista principal, threads paginadas, streaming, leitura, edição e comandos de
mensagem consomem a mesma fonte canônica por superfície. O backend fornece data,
origem, contagem canônica de filhos, alvo persistido das ações e referências dos
segmentos que compõem a conclusão. O cliente concatena somente essas referências;
não escolhe a última mensagem nem remove sobreposições por texto.

A identidade visual permanece distinta do representante persistido. Comandos,
áudio e envio ao editor preservam os guards de owner, sessão, seleção e revisão.
Em erro de sincronização, o modo de leitura e o menu restrito à leitura podem usar
a mesma referência persistida ainda exibida pela janela aberta da superfície.
As demais ações dependem da consulta canônica vigente.
As interações retêm o item de thread e seus ancestrais nas respectivas janelas.
O ownership das inscrições filhas independe da página visível; fechar a mãe fecha
as descendentes, mesmo após paginar. Uma falha transitória de Open pode ser
recuperada sem desmontar a aba.

SetRetention retorna um recibo produzido sob o lock após o commit. O próximo
comando usa esse checkpoint da mesma época caso o lote de eventos ainda esteja
em trânsito; isso não altera o estado visual nem introduz retry automático.
Refresh normal preserva posição, modo e retenção. Escolher explicitamente as
mensagens mais recentes exige liberar as interações retidas e restabelece
followTail na raiz. Falhas conservam o conteúdo de recuperação; liberar uma
reserva exige decisão explícita. Avisos passam pelo announcer global.

Evidências: `presentation_segments_test.go` (confirmação, terminal, coleta,
edição, encarnação, rollback e conclusão completa),
`timeline_retention_receipt_test.go` (checkpoint e revogação durante commit),
`ChatMessage.test.tsx` (mesmo link e foco durante parcial → confirmação → terminal
→ novo snapshot), `chatTimelinePresentation.test.ts` (ordem, ownership, retenção,
reabertura e Refresh), `chatTimelineClient.test.ts` (recibo antes do evento).
As provas de comandos/edição mantêm recusa por ABA, owner, sessão e mudanças
concorrentes; suas fixtures injetam a apresentação e não restauram leitura de
buffers legados no produto.

Validação local deste recorte: 7.000 testes frontend passaram (522 arquivos;
18 testes pulados pela seleção sem ACP), mais 11 testes focados da apresentação.
Build, vet, TypeScript, ESLint e Stylelint passaram; Stylelint conserva avisos
preexistentes. O lint Go completo aponta 12 ocorrências em arquivos não alterados;
o lint incremental contra origin/main passou com zero ocorrências. A seleção
segura de chat, os 23 testes selecionados de banco e os 21 testes de timeline
Wails passaram. Bindings regenerados pelo Wails, sem edição manual.
Revisor independente `review_aep`: três rodadas de revisão com correções e
rechecagem final; gate aprovado sem pendências. O último apontamento sobre array
nullable foi retirado pelo revisor após conferir o produtor e as provas JSON.
CI e review remotos completam a validação da entrega.

Revisão do consumidor: a fase ativa de raciocínio vem explicitamente do projetor,
não da existência de texto acumulado. A razão terminal da tentativa corrente é
lida na mesma transação e aparece como diagnóstico categórico traduzido junto à
resposta parcial, inclusive após reabrir. Retenção/paginação não alteram o loading
da geração; conclusão não rouba foco da leitura. Paginação por teclado transfere
o foco à borda correspondente; scroll não faz essa transferência. A entrega ao
editor pelo modal libera a fonte visual somente após a transição autorizada,
conservando o ticket backend e as validações de sessão e destino. Edição de thread
é recusada antes de abrir o editor. O E2E usa o contrato canônico no backend
simulado; mantém os testes de comando, teclado, leitura e ferramentas.

Validação das correções de review: 7.013 testes frontend passaram em 523 arquivos
(18 pulados na seleção sem ACP); 479 testes seguros de chat e 12 de banco/startup
passaram. E2E: 239 cenários passaram na rodada completa; os dois casos de foco
restantes passaram na reexecução dos 11 cenários de landmarks/criação de aba,
após aguardar a conclusão assíncrona do F6. Seis casos permanecem pulados pela
suíte existente. TypeScript, ESLint, build/vet e lint Go incremental aprovados.
`review_aep` revisou as correções e confirmou o gate sem pendências, incluindo
compatibilidade de startup anterior à v44 e paginação concorrente com streaming.

Revisão adicional: copiar texto/Markdown de resposta terminal sem representante
persistido usa o mesmo ticket de comando, com capability da janela e identidade
exata da publicação (época, revisão, execução). Backend revalida no handoff;
cancelamento do comando interrompe a consulta. Não há reserva de recuperação,
texto fornecido como prova pelo cliente nem liberação de ações destrutivas.
Contagens legadas continuam refletindo filhos persistidos; contagens canônicas
incluem respostas admitidas e consultam turnos por identidade, a partir dos pais
selecionados, independentemente de ANALYZE. A configuração de voz captura a fonte
canônica mesmo quando o botão entrega uma cópia para renderização.

Validação adicional: 7.017 testes frontend passaram em 523 arquivos (18 pulados
na seleção sem ACP); 23 testes de timeline Wails e 17 testes de comandos App
passaram. A seleção ampla de 482 testes seguros de chat encontrou três
comparações de metadados; corrigido o produtor, as três provas e mais duas de
contagem/Refresh passaram sem alterar suas expectativas. A cópia também cobre
descarte entre Prepare e handoff e cancelamento durante autenticação/consulta.
Build/vet, TypeScript, ESLint e lint Go incremental passaram; bindings regenerados.
`review_aep` fez três rodadas adicionais e uma rechecagem dos ajustes de
compatibilidade, aprovando o gate sem pendências antes do push consolidado.

Na segunda revisão remota, o fim do raciocínio com bytes idênticos preserva
cortes, confirmação e versão de conteúdo, alterando apenas a fase ativa. A
composição protege todos os IDs do snapshot candidato até o fim da publicação;
o orçamento inclui esses itens e uma falha restaura o mapa anterior de
descritores. Regressões atravessam o handler real, duas respostas confirmadas,
coleta live, Refresh e recusa de orçamento sem perda de identidades anteriores.
Salto recusado não desloca foco nem deixa rejeição assíncrona sem tratamento;
nós filhos usam a mesma regra de chave da lista e paginação tem rótulo nos três
idiomas. Nenhum teste ACP é executado para validar esses percursos.

Permanece uma limitação anterior ao cutover: threads ligadas a uma fonte
intermediária não representante de resposta consolidada não têm acesso próprio
na UI. A conclusão desta parte exige metadados backend com alvos reais por fonte
e acesso distinguível a cada escopo; não somar contagens ao representante nem
reatribuir filhos. O teste de identidade agora também atravessa CommitContent,
terminal, coleta live e Refresh real da inscrição.

AEP permanece **In Progress**. O controlador operacional de envio e anúncios
continua contendo reducers visuais antigos, que deixaram de ser fonte da lista e
das ações. Sua retirada, os gates restantes de continuidade/retry/ferramentas e
a margem final de desempenho permanecem pendentes; este PR não declara a fase 3
nem o AEP integralmente concluídos. Testes locais ACP e NVDA não são executados
por orientação do mantenedor.

### Recorte: DOM estável e retenção visual da mensagem focada (2026-11-04)

MessageList usa uma única estrutura de linha nos modos curto e virtualizado.
Cruzar o limite de 40 itens altera posicionamento e faixa materializada, sem
trocar o wrapper do item. O range inclui a identidade focada, inclusive quando
o foco está em um editor, controle de ferramenta ou mensagem filha. Prepend
recalcula seu índice pela identidade; não mantém uma posição antiga como dono.
Retém apenas as linhas com foco ou interações abertas (edição, leitura, menu e diálogos
de ferramentas), sem copiar conteúdo nem acrescentar itens ausentes da janela
recebida. Cada interação adquire sua retenção explicitamente antes da abertura
e libera após restaurar o foco; sair do item não invalida o portal que ele abriu.
Fechamento, substituição e desmontagem liberam as respectivas retenções.

A atualização automática deixa de rolar para o fim enquanto houver foco em uma
mensagem ou interação pertencente a ela. Saída intencional libera a retenção
por foco. Foi removido o mecanismo que
interpretava focusout sem destino como desmontagem e restaurava pelo índice:
não há mais restauração por adivinhação nem frame tardio desse mecanismo capaz
de focar outra mensagem. A navegação explícita por teclado permanece disponível. A entrada pelo compositor na primeira linha usa o fim da conversa. Uma janela histórica volta a seguir o fim antes da transferência de foco; a lista virtualizada monta a última mensagem pelo índice. Home e End sem modificadores continuam restritos à janela carregada. A cobertura inclui a saída e o retorno do último par de mensagens ao DOM em `chat-interaction.spec.ts`.

Evidências: MessageList.focusRetention.test.tsx cobre 40→41→40 com foco real no
item/editor/controle filho, conteúdo e seleção do editor, prepend com conclusão,
liberação ao sair para o compositor, limite de DOM e exclusão sem transferência
de foco. O teste antigo de focusout fabricado foi substituído por uma prova de
produto com elemento realmente focado e prepend. As provas de desempenho de
100/500/1.000 itens continuam exigindo materialização limitada e ausência de
renders adicionais em nós estáveis.

MessageList.interactions.test.tsx usa menu e diálogo de ferramenta reais para
provar abertura, atualização fora da faixa, retorno ao controle original e
liberação ao sair. MessageNode.test.tsx verifica inert dos novos irmãos na
transição 41→40 durante leitura. O isolamento acompanha materializações e
restaura apenas atributos adquiridos por sua instância. As linhas usam top,
sem transform ou contain:layout, preservando o backdrop fixo na viewport.
O salto explícito ao início/fim materializa e foca o índice de destino após
carregar a janela; não depende do último nó já montado nem da rolagem automática.
MessageList.test.tsx prova Ctrl+End com 120 itens e foco retido fora do destino.
ChatSessionView.test.tsx usa a lista real para provar carregamento, anúncio e
foco nos dois limites. O observer de leitura restaura e descarta referências
de irmãos desconectados a cada mutação, sem acumular subárvores virtualizadas.
A edição adquire retenção no commit antes do autofocus, cobrindo o timer do
menu que termina antes do frame do editor. Um snapshot DOM anterior à mutação
preserva o deslocamento na viewport da mesma identidade durante medição e
troca de modo. As regressões cobrem timer→frame e alturas alternadas em 40→41→40.
Na paginação, a restauração pela diferença de alturas só atua quando a âncora
não compensou aquele commit; retenção sem snapshot válido não basta para
suprimi-la. A prova de prepend dispara o carregamento por scroll com o item
visível e alturas totais diferentes, inclusive trocando o foco no mesmo commit.

Limites: a superfície ainda recebe o modelo legado e sua chave existente.
A prova it.fails de identidade de turno recebida tardiamente permanece: este
recorte não declara o cutover nem resolve a mudança de identidade na fonte.
O cutover deve migrar conjuntamente timestamps, threads, alvos de comandos,
referências leves de mídia, recuperação explícita e remoção dos overlays legados.
Nenhum teste ACP local nem teste NVDA é necessário para esta entrega.

### Recorte: Refresh com transferência explícita de recuperação (2026-11-04)

O cliente integra reserva, prova do DTO, promoção e leitura/liberação posterior
em um único ciclo de Refresh. Antes dos RPCs de snapshot, tenta reservar os itens
protegidos pela identidade exata publicada e confronta ReadRecoveryItem com todos
os campos do DTO anterior. Não reconstrói segmentos, não compara prefixos e não
mistura conteúdo de outra execução na timeline atual. A comparação ordena apenas
chaves de objetos JSON; conserva a ordem dos arrays e o limite de 512 KiB.

A projeção passa a publicar `executionId` explicitamente, vindo de
ChatTurn.CurrentExecutionID no persistido e da execução viva na composição. Ele
permanece após conclusão persistida, quando recoveryReference pode desaparecer.
Legado/importação sem identidade explícita não inventam uma execução. Troca de
execução gera upsert canônico, inclusive com o mesmo itemId e o mesmo conteúdo.

Um candidato preserva o item protegido somente na mesma época, com execução
explícita igual e revisão suficiente. Tombstone da mesma época e revisão
suficiente continua sendo remoção explícita. Outra época, outra execução ou
identidade ausente exigem reserva e prova; itemId coincidente não basta. Falha da
reserva não bloqueia um snapshot que comprova continuidade da mesma execução.
Execução ativa, fonte ausente e cotas excedidas continuam sem autorização de perda.
Aquisição percorre capabilities elegíveis do mesmo escopo, respeita reservas já
existentes por referência e tenta outra janela quando uma aquisição é recusada,
inclusive pela cota compartilhada com buffers. Não substitui uma reserva anterior
pela mesma referência em outra época/revisão. Tentativas ambíguas ficam registradas
até sua liberação; a promoção exige também o cleanup dessas tentativas.
Somente reservas verificadas entram no limite preventivo do cliente; recusas
não consomem a cota local nem impedem a tentativa de outro item. O backend segue
autoritativo sobre o limite real, inclusive buffers e aquisições ambíguas.

Depois dos snapshots, reservas não necessárias são liberadas. Antes da promoção,
o cliente revalida candidato e capabilities sem await e registra a transferência
junto da troca do coordenador. Close durante aquisição/leitura/snapshot invalida
a prova; falha parcial conserva a apresentação anterior. Reservas de tentativas
malsucedidas são liberadas; cleanup falho conserva a identidade e exige
cleanupRecoveryItems explícito antes de outro Refresh.
Se eventos mudarem quais reservas são necessárias durante uma liberação, o cliente
recalcula o cleanup após cada liberação até uma passagem não precisar aguardar RPC,
e só então promove. Reserva que passar a ser necessária durante outra liberação
é preservada; a regressão cobre retry recebido durante essa espera.

O cliente mantém somente descritores transferidos, separados da ordem e do índice
normal da timeline. getRecoveredItems lista esses descritores; readRecoveredItem
lê o DTO na capability proprietária; releaseRecoveredItem libera explicitamente
a cópia de recuperação, sem apagar execução persistida. Leituras tardias após
liberação/logout são recusadas. O descritor inclui windowId e não pode operar uma
reserva adquirida após reabrir a mesma superfície. Cleanup revalida exclusão de
Refresh a cada janela e nunca sobrescreve uma operação pendente. Close normal é recusado antes de alterar a
superfície enquanto houver reserva transferida; logout/dispose encerra a sessão
e suas capabilities. Falha de Release mantém a reserva acessível para retry.

Evidências: chatTimelineClient.test.ts cobre o ciclo completo, retry persistido,
mudança de época, recusa de aquisição com continuidade comprovada, divergência de
texto/ferramentas/metadados/identidade, cleanup, Close concorrente e logout,
distribuição entre janelas com cotas compartilhadas, conflito de referência,
descritores após reabertura e cleanup concorrente entre superfícies.
chatTimelineWails.test.ts percorre os DTOs dos RPCs até Refresh/leitura/liberação.
response_projection_test.go e timeline_recovery_reference_test.go provam a
identidade explícita no persistido, no live, no terminal e no retry. Bindings
regenerados; nenhuma edição manual dos modelos gerados.
timeline_snapshot_test.go também comprova que, logo após Begin(retry) e antes
de EnsureResponse, a leitura transacional contém a nova execução sem representante,
mensagens ou segmentos da anterior. A projeção consome fontes já filtradas pela
seleção do banco; continuação pode herdar bases explicitamente vinculadas.

Pendente: ativar o consumidor na UI, apresentar/confirmar liberação do conteúdo
recuperado por teclado/leitor de telas, remover o fluxo legado e medir desempenho.
Reservas continuam em memória e vinculadas à capability; não sobrevivem ao processo.
Execuções mutáveis e conteúdo não reservável conservam a apresentação congelada.
Este recorte fecha o ciclo do cliente, mas não declara os defeitos visuais de foco
resolvidos antes do cutover. Nenhum teste ACP local nem teste NVDA foi executado.

### Recorte: reserva do item canônico publicado (2026-11-04)

`ReserveRecoveryItem` captura o `CanonicalItem` exato já publicado, por
referência completa de execução, itemId, época e revisão do item. Exige execução
finalizada, publicação válida e ausência de estágio provisório. Não reconstrói
fontes no banco, não escolhe revisão mais nova e não interpreta IDs de segmentos.
Cache ausente, coletado ou divergente recusa a aquisição; ausência nunca prova
que o frontend pode liberar conteúdo protegido.

A identidade recuperada pode pertencer à encarnação anterior do armazenamento,
inclusive na primeira aquisição após importação, desde que aquele DTO exato ainda
esteja publicado no cache. A consulta de lifecycle autoriza a conversa atual;
não transforma a encarnação atual em identidade dos bytes antigos. Referência
da encarnação nova não seleciona o DTO antigo. Se a reconciliação já removeu o
DTO do cache ou mudou sua época, a aquisição é recusada. Essa reserva não afirma
que o item representa o armazenamento atual nem o reinsere na nova timeline.

A reserva guarda uma cópia JSON independente do DTO wire, incluindo segmentos,
resumos de ferramentas e metadados. “Item completo” significa todos os campos de
`CanonicalItem`; não inclui blobs de mídia nem argumentos/resultados completos
referenciados pelas ferramentas. A revisão identifica o DTO observado, não uma
prova de que ele contém todos os bytes finais da execução.

`ReadRecoveryItem` devolve esse DTO após revalidar capability, sessão e existência/
ownership da conversa, mesmo após evicção do cache, importação ou mudança de época.
Cada leitura cria contêineres independentes. Aquisição repetida da mesma identidade
é idempotente; identidade diferente não substitui a reserva. Uma revisão diferente
exige liberar explicitamente a anterior antes de adquirir outra. `ReleaseRecoveryItem`
libera somente a identidade exata e é idempotente. Close, exclusão da conversa e
descarte explícito da execução encerram as reservas. Uma resposta perdida exige
repetir aquisição/liberação ou fechar a capability; não implica rollback remoto.

Reservas de buffers e de itens compartilham o máximo de oito entradas e 8 MiB por
janela. A conta soma capacidade dos builders e tamanho JSON reservado; não promete
um limite exato do heap total. Cada DTO reservado tem no máximo 512 KiB; itens
maiores são recusados antes da cópia pelo tamanho já medido na publicação, com
verificação adicional do JSON efetivamente capturado. Nenhum scan, hash ou nova
cópia é feito por delta: o custo ocorre somente na recuperação explícita.

Os três RPCs Wails usam a mesma barreira cancelável e autorização das consultas
existentes. Os bindings são regenerados. ReconcileRecovery reconhece uma reserva
de item como retenção quando a fonte original já não existe. Nesse caso, retained
não promete buffers para ReadRecoveryPage: a leitura é ReadRecoveryItem.

Evidências: timeline_recovery_item_test.go cobre identidade, cotas combinadas,
cache ausente/provisório, imutabilidade, coleta/troca de época, sessão, duas
capabilities e descarte. chat_timeline_recovery_item_test.go percorre snapshot
real → reserva → Refresh → leitura; a matriz de cancelamento da reconciliação
inclui os novos RPCs, com Close/shutdown e espera por writer.

Pendente: comparação e transferência do DTO protegido no cliente, integração no
Refresh, execuções mutáveis, itens acima da cota, cutover visual e métricas finais.
Este recorte não libera cache frontend nem reinsere itens na janela. A reserva
pertence à capability e não sobrevive ao último Close ou ao processo.

### Recorte: leitor explícito de recuperação no cliente Wails (2026-11-04)

`ChatTimelineClient.openRecovery` captura a capability da abertura atual e a
referência emitida pelo backend. Lê uma primeira página, valida sua identidade
e reserva exatamente a versão recebida. Não consulta ReconcileRecovery antes,
não repete aquisição automaticamente e não reconstrói IDs de segmentos.
Execução ainda mutável ou versão alterada retorna o erro do backend.

O handle oferece `next()` serializado e `close()` idempotente. Conserva somente
a primeira página até sua entrega e metadados limitados; não acumula texto.
Fim da leitura não libera a reserva. `handle.close()` libera apenas a reserva;
Close da superfície invalida a capability inteira e todas as suas reservas.
Há no máximo um leitor por abertura, evitando que dois consumidores compartilhem
uma reserva backend e um deles a libere enquanto o outro ainda depende dela.

Cada página valida conversa, referência, versão, ordem estrutural, geração,
offsets em bytes UTF-8 e cursores sem repetição. As cotas são 128 chunks e 64 KiB
de texto por página, cursor de até 16 KiB, 8 MiB de texto total e no máximo 256
páginas. O conjunto de cursores tem, portanto, tamanho limitado; páginas vazias
com cursor novo são válidas e não indicam fim. Strings com surrogates isolados,
identidades divergentes, ausência ou lacunas não são convertidas em conteúdo.
Essas verificações não constituem prova de preservação do item visual inteiro.

Após tentativa de aquisição, até uma Promise rejeitada exige cleanup da mesma
referência/versão: a resposta pode ter sido perdida depois da reserva. Falha de
Release é exposta junto do erro original e conserva o leitor fechado na abertura,
bloqueando outro leitor até `closeRecovery` repetir a liberação ou Close encerrar
a capability. Fechar durante Reserve aguarda o RPC antes de enviar Release;
fechar a superfície cancela pelo Close remoto antes de aguardar consultas.
Resposta tardia não reativa o leitor nem alcança outra abertura ou sessão.
Rejeição tardia de Release só deixa de ser erro de cleanup após Close remoto
confirmado. Invalidação local ou Close malsucedido não bastam; o erro original
de leitura/aquisição continua sendo propagado.

O adaptador Wails usa os DTOs gerados dos três RPCs. O leitor é acessível durante
erro da timeline para recuperação explícita; abertura de leitor e consultas da
superfície compartilham a guarda de operação pendente. Refresh pode continuar
usando a mesma capability depois da aquisição, sem modificar a reserva.

Evidências: timelineRecoveryReader.test.ts cobre páginas, cotas, UTF-8, offsets,
ausência, aquisição ambígua, recibo adulterado, falha/retry de Release e Close
durante RPCs. chatTimelineClient.test.ts cobre isolamento entre janelas,
cleanup pendente, respostas tardias/reabertura e recusa de Refresh que perderia
item protegido mesmo após leitura reservada. chatTimelineWails.test.ts cobre
DTOs e invalidação na troca de sessão.

Pendente: prova e transferência do item protegido completo, integração dessa
decisão no Refresh, execuções mutáveis, cutover visual e métricas finais.
As guardas atuais de apresentação continuam intactas; este recorte não ativa UI.

### Recorte: reserva explícita de buffers finalizados (2026-11-04)

`ChatTimeline.ReserveRecovery` recebe capability, referência completa e versão
dos buffers obtida na leitura. Só admite execução finalizada com a versão exata.
Repete a autorização e leitura leve do lifecycle antes da aquisição; execução
ativa, versão obsoleta, ausência, erro ou excesso de cota não criam reserva.
Repetir a mesma aquisição é idempotente, inclusive após a coleta do turno original.
Resposta perdida não implica aquisição desfeita: repetir o pedido ou fechar a
capability resolve o resultado ambíguo, sem novas reservas.

A reserva pertence à janela e compartilha somente builders, com descritores limitados de geração, partes e
versão imutáveis. Não copia texto nem retém IDs de mensagens, publicationBase ou o restante do turno.
ReadRecoveryPage consulta essa referência exata mesmo após coleta ou importação,
revalidando sessão e existência/ownership da conversa em cada página. A reserva
atravessa Refresh, Navigate e mudança de época, enquanto a capability continuar
válida. ReconcileRecovery informa retained quando só a reserva mantém os bytes.

Por janela, no máximo oito referências e 8 MiB de capacidade dos builders,
contados conservadoramente por reserva mesmo se outra janela compartilha os mesmos
buffers. A aquisição visita no máximo 4.096 iterações/partes e soma Cap() sem
percorrer texto; cotas excedidas recusam a aquisição. Esses limites cobrem a
retenção adicional, não o heap total nem os buffers originais do projetor.
Contêineres e índice também têm percurso limitado. Não há contador novo por delta.

`ReleaseRecovery` é idempotente e exige a versão da reserva existente; libera
apenas sua referência, sem descartar a fonte original. Close/invalidação da
capability e exclusão da conversa encerram suas reservas. Descarte explícito por
DiscardRetained prevalece e invalida as reservas correspondentes de todas as
janelas, inclusive se a fonte original já foi coletada. Exclusão e recriação
com o mesmo ID não reativam a capability antiga. Falha de descarte/autorização
não libera reservas. As operações de reserva não se intercalam com os checkpoints
de publicação: compartilham a barreira da conversa e não participam de staging.

A resposta é uma garantia de retenção em memória da capability, não persistência
durável, sobrevivência ao processo ou transferência automática do cache visual.
Ainda é necessário confrontar os bytes protegidos com os reservados e manter
a capability durante essa proteção. Reservar não autoriza descartar um item
inteiro, que pode conter ferramentas, áudio ou outros dados fora destes buffers.
Execuções mutáveis continuam recusadas; última janela fechada encerra a garantia.
Este recorte não altera as guardas nem ativa a UI.

Evidências: timeline_recovery_reservation_test.go cobre coleta real do turno,
idempotência, cotas, mutação terminal recusada, versão, falhas, duas capabilities,
Release, Close e exclusão/recriação. A integração de importação percorre
export/import reais, Refresh e descarte explícito com e sem reserva.
Os testes Wails cobrem aquisição terminal, recusa ativa/sessão e cancelamento
de ReserveRecovery por Close/shutdown ou espera por writer. Bindings regenerados.

Pendente: integração da prova de bytes/ownership na recuperação frontend,
tratamento das execuções ainda mutáveis, cutover visual e métricas finais.

### Recorte: páginas limitadas dos buffers de recuperação (2026-11-04)

`ChatTimeline.ReadRecoveryPage` recebe a capability existente, a referência exata
e um cursor opaco opcional. Compartilha com ReconcileRecovery a autorização,
barreira cancelável e leitura transacional leve do lifecycle. Não materializa
mensagens persistidas ou ledger. Close/shutdown cancelam a consulta, inclusive
enquanto ela espera por um writer; cada página revalida a sessão.

Cada execução mantém uma versão dos buffers. StartStream e mutações aceitas de
texto/reasoning, Initial, Cut e Seal avançam essa versão. Confirmação no storage
e término sem alteração dos buffers não a avançam. O cursor inclui conversa,
referência completa, versão e posição estrutural; não é uma capability. Mudança
entre páginas retorna erro de cursor desatualizado e exige reiniciar. A leitura
não fixa snapshot nem mantém outra cópia integral: streaming contínuo pode exigir
aguardar estabilização. Retry conserva a versão da execução anterior retida.

Cada página copia no máximo 64 KiB de texto UTF-8 e visita no máximo 128 buffers,
inclusive vazios. Um índice ordenado de iterações, sem conteúdo duplicado, evita
ordenar todos os streams na consulta. Páginas vazias podem ter próximo cursor:
o consumidor deve seguir até cursor vazio. Fatias retornadas são copiadas para
não manter o backing buffer inteiro. Offsets são bytes UTF-8, não índices UTF-16;
nenhuma rune é dividida. Texto inválido ou ainda incompleto é recusado sem
substituição silenciosa; o consumidor pode reiniciar após novos bytes. Identidade
total, incluindo conversa, limitada a 1.024 bytes e cursor a 16 KiB, com envelope
JSON escapado abaixo de 512 KiB. O limite de percurso também vale para milhares
de partes vazias; nenhum hash, snapshot integral ou scan de conteúdo confirmado
é calculado na leitura.

`found=false` distingue referência ausente de execução existente sem texto.
Erros de autorização, storage, cursor ou cancelamento não viram ausência. A versão
identifica somente os bytes observados, não comprova retenção futura, persistência
ou transferência de responsabilidade. O frontend ainda não consome o RPC nem
libera cache protegido com esse resultado.

Evidências: `timeline_recovery_page_test.go` cobre reconstrução, cotas, UTF-8,
fatias independentes, vazio versus ausência, mutadores, retry, importação,
confirmação/terminal, cursor adulterado, autorização e cancelamento;
`chat_timeline_recovery_page_test.go` cobre snapshot → referência → páginas,
capability e sessão; os testes Wails de cancelamento da reconciliação também
exercitam o novo RPC em Close/shutdown e espera pela barreira de um writer.
Bindings regenerados pelo Wails.

Pendente: prova de preservação/transferência dos bytes, integração da recuperação
no frontend, cutover visual e critérios globais de desempenho.

### Recorte: consulta autorizada da referência de recuperação (2026-11-04)

`ChatTimeline.ReconcileRecovery` recebe uma capability de janela existente e a
referência completa emitida pelo backend. Reutiliza a barreira da conversa e
`ReadTurnLifecycles`: uma leitura transacional autorizada e limitada a um turno,
sem materializar mensagens ou ledger. Revalida a sessão após a leitura. Erros de
autorização, storage ou cancelamento não são convertidos em ausência.

O resultado contém conversa, referência e estado observado: `active` para execução
ativa compatível com o lifecycle atual; `retained` para execução não confirmada
conservada em memória, inclusive após retry/importação; `persisted` somente para
terminal compatível, sem volatilidade ou conteúdo não confirmado e com versão de
commit exatamente igual à versão lida; `unknown` quando não há prova suficiente.
Comparar sempre projeção, encarnação original, turno e execução. Recriação da
projeção ou mudança posterior de storage pode produzir `unknown` conservador.

A consulta não altera época, journal, inscrição ou retenção. Não exige que a época
da janela ainda seja vigente, pois serve à recuperação. Não é chamada por delta.
A referência identifica uma execução, não uma versão imutável dos seus bytes:
nenhum destes estados é recibo de transferência ou autorização para liberar o
cache protegido. O frontend ainda não consome esse RPC nem relaxa suas guardas.

Evidências: `timeline_reconciliation_test.go` cobre identidade, retry, importação,
pergunta removida inclusive após commit terminal, confirmação parcial, versão posterior e recusas de sessão,
storage, cancelamento e orçamento; `chat_timeline_reconciliation_test.go` cobre o
binding por capability, resposta ativa recebida a partir do snapshot, troca de sessão e cancelamento de consulta em espera por
Close/shutdown, sem cancelar o contexto pai. Consultas compartilham o cancelamento
da inscrição com Refresh/Navigate, sem adquirir o mutex de emissão.
Bindings regenerados pelo Wails.

Complemento da revisão remota: a barreira da conversa agora aceita contexto,
sem polling nem goroutine por waiter. Writers continuam usando a mesma exclusão;
capabilities compartilham a aquisição cancelável e reautorizam após adquiri-la.
Cancelar a espera devolve a reserva e agenda o cleanup pelo timer único existente,
sem readquirir a barreira no caminho de erro. `projection_mutex_test.go` prova
retorno antes do writer liberar, reservas equilibradas, token preservado e coleta
da última reserva abandonada. A integração Wails cobre Close durante essa espera;
o fechamento ainda drena writers em curso, mas a consulta cancelada já retorna.

Medição local de `BenchmarkLiveProjectionAppend` (Windows, três amostras de 200 ms,
1.000 deltas por operação): mediana de 79,8 µs/85.512 B/43 alocações antes para
112,8 µs/85.624 B/44 alocações depois. O custo adicional é por projeção e pela
exclusão dos deltas; não há consulta SQL por token. A medição não encerra os
critérios globais de desempenho do AEP.

Pendente: leitura limitada e prova de preservação/transferência dos bytes, sua
integração com a recuperação frontend e posterior cutover visual.

### Recorte: identidade de recuperação por execução (2026-11-03)

O item canônico ativo ou volátil carrega `recoveryReference`, emitida pelo backend:
`projectionId`, `incarnation`, `turnId` e `executionId`. A identidade da projeção
é criada por um único construtor, inclusive nas operações em lote; permanece
estável através de mudanças de época e muda quando a projeção é recriada.
A encarnação é a original da execução, mesmo após importação. Retry produz outra
referência e preserva a identidade da tentativa anterior retida no backend.

Snapshots RPC e eventos carregam o mesmo contrato. O frontend valida a referência
e a conserva sem interpretar IDs de segmentos ou reconstruir a execução.
A referência desaparece do item após conclusão confirmada e sem conteúdo volátil.
Ela não é autorização, comprovante de persistência nem confirmação de ownership;
sua ausência não permite descartar conteúdo protegido. As guardas atuais de
retenção e recuperação continuam vigentes.

Evidências: `timeline_recovery_reference_test.go` cobre estabilidade entre chunks,
retry, retenção, mudança de época, recriação, conclusão e criação em lote;
`timelineBatch.test.ts` cobre preservação, troca por retry e recusa atômica de
referências incompletas ou de outro turno. Bindings regenerados pelo Wails.

Pendente: reconciliação autorizada da referência exata, leitura limitada do
conteúdo de recuperação, integração visual e cutover. Este recorte não acrescenta
RPC de confirmação, descarte automático nem consumidor visual.

### Recorte: cliente Wails da timeline por sessão (2026-11-03)

`chatTimelineClient.ts` conecta o coordenador a um listener único, registrado
antes de Open, e às capabilities de cada superfície. O orçamento de cache é
compartilhado por sessão. Navigate e SetRetention usam checkpoints comprovados
pelo backend: a revisão aplicada pelo coordenador ou o recibo de uma retenção
confirmada na mesma época, caso seu evento ainda esteja em trânsito. O recibo
não modifica conteúdo, ordem ou metadados visuais; somente o lote atômico ou
um snapshot aceito os modifica. Consultas simultâneas na mesma superfície são
recusadas como busy.
Não há consulta por delta nem reconstrução semântica adicional no cliente.

Refresh recupera a conversa em um coordenador candidato, com tokens de todas as
superfícies registrados antes das consultas. Só promove o candidato após aceitar
todos os snapshots ainda necessários e seus buffers. Falha parcial conserva o
visual anterior congelado e guarda a base efetivamente retornada para cada
capability. A tentativa seguinte usa essas bases; nova época só entra por Refresh.
Uma posição explícita por superfície permite recuperar âncora histórica perdida,
sem fallback automático. Operações pendentes impedem iniciar a recuperação.

Close remove a superfície imediatamente e chama o backend antes de aguardar
consultas pendentes, permitindo cancelá-las. Um Open tardio é fechado mesmo após
dispose. Falhas de fechamento são reportadas sem reativar o conteúdo local.
`chatTimelineWails.ts` normaliza os DTOs RPC nullable e oferece um cliente lazy por
userId/sessionId; mudança de identidade ou estado desautenticado descarta o cliente.
Importar o módulo não inicia listeners nem inscrições de timeline.

Evidências: `chatTimelineClient.test.ts` cobre evento anterior à Promise, bases
após recuperação parcial, cancelamento, época mista, retenção após patch, lacuna
no buffer, âncora perdida e cota de capabilities aposentadas.
`chatTimelineWails.test.ts` cobre normalização e troca de sessão com Open tardio.

Complemento da revisão remota: capabilities fechadas são aposentadas inclusive
quando Open retorna depois do fechamento ou Refresh é cancelado antes do snapshot.
Durante Refresh, só entram eventos das capabilities ainda ativas. A decisão de
promover consulta os erros atuais do coordenador: fechar uma superfície elimina
seu erro local, mas nunca uma falha global de época/overflow.
O getter também verifica identidade diretamente, sem depender da ordem dos
assinantes do authStore. Liberação explícita de retenção vazia é permitida durante
falha usando época/revisão comprovadas por snapshot ou patch aplicado; não limpa
o fault. CAS stale continua sendo erro do backend, sem retry nem avanço local de
revisão. Se a revisão necessária não for conhecida e a posição não puder ser
recuperada, Close e nova abertura continuam sendo escolhas explícitas.

Close remoto falho mantém o slot fechado e a capability para retry explícito;
não restaura conteúdo. Sem resposta de Open, o fechamento visual é imediato,
mas sua Promise de cleanup aguarda descobrir a capability: o protocolo não tem
cancelamento de Open por request ID. Não introduzir timeout que abandone cleanup.
Coleta oportunista em Open/Close descarta coordenadores sem superfícies,
recuperação ou itens em cache; evicções podem deixar coordenadores vazios até a
próxima coleta. Conteúdo ativo/volatile e a LRU continuam preservados.
Correlação de abertura: o evento Wails agora ecoa `surfaceId` recebido em Open.
O cliente gera um UUID de inscrição novo por abertura, separado da identidade
lógica da superfície e do item/mensagem. Antes da Promise, conversa + inscrição
já permitem rotear; depois dela, windowId também precisa coincidir. Eventos sem
essa correlação não têm fallback. Fechar invalida a inscrição imediatamente,
inclusive após promoção de coordenador e nova abertura, sem copiar nem ampliar
índices de IDs encerrados. O índice limitado do coordenador puro permanece para
seus outros chamadores, mas não é a autoridade de roteamento do transporte.

Erros locais e globais do coordenador são consultados diretamente, sem espelho
no cliente; falha de recuperação por RPC é separada porque pode ter mudado bases
no backend. Ao fechar a última superfície, cache em erro pode ser descartado se
não houver itens ativos/volatile; cache saudável continua na LRU. Conteúdo
protegido não é descartado para liberar um erro: esse caso continua exigindo
ownership/transferência explícita no cutover. Refresh sem superfície ativa não
pode promover um candidato vazio para contornar essa proteção. Antes de toda
promoção, itens protegidos anteriores precisam estar representados no candidato
por revisão suficiente (ou remoção comprovada); caso contrário, a apresentação
anterior é preservada e a transferência de ownership é exigida. Isso também
cobre fechamento durante Refresh, com ou sem outra superfície aberta.
O candidato mantém referências transitórias apenas aos IDs protegidos da origem:
provas de remoção/persistência não são coletadas antes da decisão de ownership.
Essas referências são liberadas antes da promoção, com nova verificação do estado,
ou no dispose do candidato recusado; ausência de item nunca vale como exclusão.
Este recorte ainda não ativa consumidores de UI. Faltam conexão das superfícies
e retenções de foco/leitura/edição, cutover e remoção do fluxo legado, anexos e
medições finais. Replay RPC não é usado neste cliente: recuperação explícita usa
Refresh; a reaplicação local do buffer já pertence ao coordenador. A otimização
por Replay permanece não entregue. Não se afirma corrigida a perda visual de
foco antes do cutover.
### Recorte: coordenador frontend de snapshots, eventos e cache (2026-11-03)

`timelineConversationState.ts` mantém um índice de itens por conversa/época e
janelas por superfície, aplicando o núcleo transacional existente. Cada consulta
recebe um token por identidade de objeto: substituição, fechamento e dispose
invalidam retornos antigos antes de hidratar o índice. Snapshot substitui somente
a janela correspondente, sem rebaixar revisões já recebidas por outra janela.

Eventos recebidos enquanto Open/Refresh/Navigate estão pendentes ficam em buffer
limitado por conversa a 256 lotes/2 MiB. Após aceitar o snapshot, o coordenador
reaplica os lotes contíguos da mesma base e ignora envelopes da base substituída.
Lacuna ou revisão incompatível preserva o conteúdo e solicita recuperação.
Troca de época e overflow congelam a instância: o adaptador deverá construir uma
substituta com snapshots aceitos antes de liberar a apresentação anterior. Não
há RPC, retry automático ou consulta por delta dentro desse coordenador.

`TimelineCacheBudget` é compartilhado entre coordenadores da mesma sessão e
limita a LRU de itens dispensáveis a 240 itens/8 MiB. Janelas e IDs retidos pelo
backend são referências; itens preparing/streaming ou volatile não entram na
LRU. Fechar libera referências e dispose remove os registros da instância.
O adaptador deverá criar um orçamento por sessão e descartar os coordenadores no
logout; compartilhar o orçamento entre usuários não é permitido.

O piso de descarte considera as sequências aplicadas de todas as janelas e as
consultas pendentes. Snapshots anteriores ao piso são recusados mesmo com token
atual. Tombstones não viram conteúdo vivo; um corpo anterior pode permanecer
somente para apresentação da janela atrasada até seu patch, fechamento ou novo
snapshot. Se consultas atrasadas impedirem liberar mais de 240 registros ou
8 MiB sem referências, a instância congela e solicita recuperação, sem apagar o
texto visível nem continuar acumulando deltas. Não há TTL para exclusões.
Essa guarda de registros acima do piso é por conversa; o limite compartilhado
por sessão se aplica somente à LRU dispensável, não é um teto global de heap.
Lotes vazios também liberam registros quando o piso alcança a próxima exclusão;
não é preciso percorrer todo o índice a cada delta de texto.

Evidência: `timelineConversationState.test.ts` cobre eventos antes da Promise,
consultas substituídas, fechamento/reabertura, paginação concorrente, remoção com
janela atrasada, piso após GC, troca de época, overflow, LRU entre conversas,
conteúdo ativo/volatile e descarte no logout; os testes do núcleo continuam ativos.

Recorte preparatório ainda sem listener/RPC ou consumidor de UI ativo. Próximos:
adaptador Wails com listener antes de Open, normalização dos DTOs nullable,
Refresh como recuperação de nova época, fechamento das capabilities e conexão
das superfícies/retenções de foco, leitura e edição.
Referências externas de foco/edição ainda não têm API própria neste coordenador;
a proteção atual usa janelas, retainedItemIds e estados ativos/volatile.
Medidas de heap/renders e cutover com remoção do fluxo antigo continuam pendentes; não se afirma correção
visual de foco nesta entrega.

Complemento da revisão remota: fechar uma capability remove imediatamente seus
envelopes e registra seu windowId para rejeitar entregas tardias mesmo com outro
Open pendente. Retornos descartados de Open também aposentam a capability recém
descoberta. O mesmo descarte ocorre quando um Open atual é recusado por snapshot
inválido (por exemplo, item removido), sem afetar outra abertura pendente.
Refresh/Navigate recusados ou obsoletos não aposentam a inscrição ativa.
Esse índice de IDs encerrados não usa TTL e tem limite de 256 IDs/2 MiB por
instância; exceder a cota congela o coordenador sem apagar o visual. O adaptador
deverá fechar no backend a capability retornada por um Open descartado, inclusive
após dispose/congelamento; ignorar o snapshot local não substitui esse cleanup.
Falhar Refresh/Navigate também libera seus envelopes conhecidos, mesmo havendo
Open em outra superfície; a poda preserva apenas consultas ainda pendentes e
envelopes desconhecidos necessários às aberturas, sem ocupar cota com lotes órfãos.

### Recorte: aplicação transacional de lotes no frontend (2026-11-03)

`frontend/src/services/timelineBatch.ts` prepara um lote canônico sem alterar a
janela aceita nem o cache fornecido. O resultado contém somente os itens alterados
(incluindo tombstones) e a próxima janela; o futuro proprietário deve publicar
ambos na mesma transação síncrona antes de preparar outro lote. O cache consultado
pertence exclusivamente à mesma conversa/época. Não há ordenação ou reconstrução
semântica no frontend.

A sequência pertence a cada capability, pois duas janelas recebem subconjuntos
diferentes do mesmo lote. Revisões uint64 usam BigInt, hidratação antiga não rebaixa
itens e várias operações de segmentos na mesma revisão são aplicadas juntas.
Duplicatas não repetem texto; lacunas, troca de época e lote inválido devolvem
necessidade de recuperação sem publicar alterações parciais. Splices preservam
a ordem do backend; delta de texto conserva a referência da lista de IDs.

Evidência: `frontend/src/services/timelineBatch.test.ts` cobre duas janelas nas
duas ordens de entrega, múltiplos segmentos, atomicidade, sequência acima de 2^53,
patches, hidratação, tombstones e conclusão com o mesmo itemId.
Complementos da revisão remota provam rejeição atômica de upsert/hidratação
com escopo divergente mesmo sem splices, e preservação do estado concluído
quando um segmento é substituído em lote posterior.

Este é um recorte preparatório da fase 3, ainda sem consumidor ativo. Não afirma
corrigir foco/DOM na tela atual. Permanecem necessários: admissão de snapshots e
snapshotRevision, listener antes de Open, buffer limitado e replay, lifecycle de
sessão/capability, índice compartilhado com descarte seguro de tombstones e cotas,
e migração das superfícies com remoção do fluxo substituído. A ausência em uma
página não autoriza remoção global; o helper não decide quando descartar o cache.
Os limites de memória e a recuperação concorrente serão implementados no dono do
estado antes da ativação nas telas. Não serão mantidos dois reducers autoritativos
ativos em paralelo.

### Recorte: transporte de eventos Wails (2026-11-03)

Cada capability aberta mantém um leitor de `TimelineSubscription.Next` e emite
`chat:timeline` fora da barreira do core. O transporte usa o mesmo mapper público
de Replay; não mantém outra fila de conteúdo. O payload inclui conversationId,
windowId, epoch e snapshotRevision. Sua interface TypeScript é manual, pois um
payload exclusivo de eventos não pertence aos bindings gerados pelo Wails.

Refresh/Navigate e emissão compartilham uma exclusão por handle. Somente um
snapshot aceito substitui a base; entrega extraída antes dessa troca é descartada.
A Promise do RPC e o evento continuam sem ordem garantida no frontend: o futuro
consumidor deve registrar o listener antes de Open, bufferizar durante snapshots
e descartar capabilities encerradas. Close, logout e shutdown cancelam e drenam
os workers fora dos locks de autenticação e registry. Falha terminal do transporte
libera capability e cota; a recuperação exige nova abertura autenticada.

Revisão remota do CodeRabbit: Refresh/Navigate recebem contexto derivado do RPC
e ligado ao cancelamento do stream. Fechar a inscrição cancela a consulta em
andamento antes de aguardar a exclusão; shutdown não depende de cancelar depois
o contexto global do App. Prova: `TestTimelineEventStreamCloseCancelsSnapshotQuery`.
Os complementos de cobertura da revisão verificam remoção da capability/cota
quando o contexto da autorização termina e preservação de itens/metadados no wire.
Revisão posterior do Copilot: o gate de registro de Open também recusa contexto
de eventos já cancelado durante a leitura inicial, liberando reserva e inscrição.
`TestChatTimelinePendingOpenRejectsExpiredEventAuthorization` reproduz essa
corrida sem alterar a geração local; a abertura não devolve uma capability morta.

Decisão aprovada pelo mantenedor em 2026-11-03: revogação externa admite prazo
máximo de **1 segundo** para bloquear novas emissões de conteúdo. Uma lease compartilhada por
principal e geração revalida sessão/conta; sua validade é o menor limite entre
início da consulta + 1 segundo e expiração persistida. Consulta lenta não estende
esse prazo. A admissão consulta relógio/contexto/geração, sem SQL por delta, e
bloqueia enquanto uma autorização vencida aguarda renovação. Erro de validação
encerra a lease e seus streams. A exceção `chat:timeline_closed`, aprovada em
20/11/2026 e descrita acima, comunica apenas a identidade da inscrição encerrada
à mesma geração local; não concede leitura. Cada RPC continua revalidando a persistência.
O último emissor libera o worker compartilhado; aberturas pendentes também
possuem uma referência e a liberam se forem recusadas.

Troca local invalida a geração imediatamente. O prazo refere-se à **admissão**
de emissões: eventos já admitidos e enfileirados no runtime não podem ser
recolhidos. O consumidor deve ignorar eventos de handles encerrados, inclusive
depois de logout. Não há consulta persistida nem callback Wails sob o lock do
projetor, e a espera por revalidação não bloqueia a publicação do core.

Provas focadas: `TestChatTimelineEventsMatchReplayAndReleaseFailedTransport`,
`TestTimelineEventStreamDiscardsReplacedSnapshot`,
`TestTimelineEventStreamCloseDrainsEmitterAndReleasesFeed`,
`TestChatTimelineEventAuthorizationSharedUntilLastClose`,
`TestChatTimelineExternalRevocationStopsIdleEventStreams` e testes
`TestTimelineAuthorization*`. Validação local: 210 testes seguros de Wails,
53 de autenticação e 1.180 do App passaram; os testes adicionados depois da
seleção ampla também passaram na rodada focada. Frontend: 5.887 testes em 484
arquivos, TypeScript, ESLint e Stylelint aprovados (avisos preexistentes de CSS,
sem erros). Build/vet e lint Go incremental passaram. ACP excluído das execuções
locais; sem NVDA. Revisor independente `review_aep`: sete rodadas técnicas,
incluindo lifecycle, autorização, integração, diff completo e correções remotas; gate documental
final aprovado, sem pendências.
CI/review remotos completam a entrega. Cutover frontend, anexos e gate global de desempenho
continuam pendentes; esta entrega ainda não altera a apresentação nem comprova
a correção visual do foco.

### Recorte: entrega incremental interna das inscrições (2026-11-03)

TimelineSubscription.Next oferece ao futuro adaptador de eventos os lotes
confirmados do mesmo journal usado por Replay, com o mesmo roteamento por janela.
Não cria fila de conteúdo, polling, goroutine por inscrição nem consulta SQL por
delta. Um sinal coalescido apenas acorda o leitor; o conteúdo é extraído sob a
barreira, copiado e devolvido para processamento fora dela. Existe um leitor por
capability; chamadas concorrentes são recusadas.

O cursor pertence ao estado da janela e acompanha o checkpoint de publicação.
Commit sinaliza inclusive overflow e remoção por revogação; rollback não entrega
operações provisórias. Mudança real de época, exclusão e Close acordam leitores.
Lacuna no journal (256 lotes/2 MiB), erro de publicação ou janela invalidada produz
SyncRequired uma vez e suspende a entrega até um novo snapshot. Open, Refresh e
Navigate posicionam o cursor na mesma barreira do snapshot; Navigate continua
exigindo época vigente, sem substituir Refresh na recuperação de encarnação.

A extração não é confirmação de recebimento: Replay permanece disponível para
falha do transporte. SnapshotRevision distingue uma entrega em trânsito de um
snapshot posterior, mesmo na mesma sequência. A futura borda deve reautorizar a
emissão e coordenar respostas de snapshot com entrega, descartando bases antigas.
Next valida o principal capturado e as invalidações coordenadas; não afirma
revalidar por delta a posse ou revogação persistida externa ainda não observada.
Replay/Refresh conservam suas verificações de storage. Nenhum callback externo
executa sob a barreira da conversa.

Provas em timeline_delivery_test.go: paridade com Replay, cópia independente,
lotes vazios, commit/rollback, overflow por quantidade/bytes/estágio, uma única
indicação de recuperação, cancelamento sem consumo, leitor exclusivo, despertar
por publicação/Close/exclusão/revogação, retomada por Refresh e duas superfícies
com splices e revisões sucessivas. A maioria usa fixture sem banco; os testes de
Refresh e participação usam SQLite e os escritores coordenados existentes.

Este recorte ainda não conecta Next ao Wails nem altera a UI. Eventos Wails,
consumidor frontend, anexos e gate global de desempenho continuam pendentes.
Validação: 438 testes seguros de chat, incluindo oito cenários top-level novos, e 5.887 testes de frontend em 484 arquivos passaram. O teste de espera/concorrência passou em 20 repetições. Build, vet, TypeScript, ESLint, Stylelint e lint Go incremental aprovados. ACP excluído da execução local; sem NVDA. Revisor independente review_aep: duas rodadas técnicas sem pendências; gate documental final aprovado, sem pendências. CI e review remotos completam a entrega deste recorte.

### Recorte: inscrições da timeline na borda Wails (2026-11-03)

ChatTimeline expõe Open, Refresh, Navigate, SetRetention, Replay e Close, usando
o mesmo LiveProjection e DBTimelineReader do runtime. A registry conserva apenas
capabilities e seu principal: não reconstrói itens, ordem ou estado de janelas.
DTOs de pedidos, replay e patches públicos vivem em apidto; índices internos do
journal não atravessam a borda. Lotes vazios continuam avançando a sequência.
Sequências de replay exigem representação decimal canônica de uint64.

A sessão é capturada sob authMu, com userID e SessionID coerentes, e revalidada
nas operações do core por geração atômica, sem readquirir authMu. Nenhum owner ou sessionId vem do payload. Troca de usuário
ou sessão invalida a geração da registry e libera inscrições; refresh da mesma
sessão as preserva. Aberturas pendentes contam no limite global de 256 handles e
reservas, além do limite por conversa do core. Uma abertura invalidada não pode
registrar nem devolver sua inscrição depois de logout/shutdown. Shutdown é
terminal; attach posterior não reabre a registry.

O detach troca a registry sob lock, mas fecha capabilities depois de liberar
authMu e o mutex da registry. Captura, autorização e chamadas ao projetor também
ocorrem fora do mutex da registry, preservando a ordem dos locks.

Cada RPC revalida sessão e conta persistidas com RevalidateLocalSession antes de
entrar no projetor. A consulta ocorre fora de authMu e da barreira, com prazo
limitado; um comprovante privado no contexto vincula a captura ao principal e à
geração efetivamente revalidados. Troca de sessão no intervalo recusa a captura.
Os callbacks do projetor consultam somente a geração atômica, pois a publicação
pode ocorrer sob um guard que já detém authMu.RLock. Isso evita reentrada quando
há um escritor aguardando. A prova de revogação persistida acontece na entrada
do RPC; não é uma transação conjunta entre autorização e snapshot.
Provas focadas cobrem os seis RPCs, replay/ordem, lotes vazios, sequências acima
de 2^53 e inválidas, sessão alheia, limite com reservas, abertura concorrente com
logout/shutdown, descarte de Refresh invalidado durante a leitura e ausência de ressurreição após retorno à sessão anterior. As reservas permanecem contabilizadas até a abertura terminar, mesmo após invalidação da geração.
Esta entrega não emite eventos nem troca o consumidor visual: transporte por
eventos, cutover e gate global de desempenho continuam pendentes.

Validação inicial: 202 testes seguros de wailsapi (incluindo sete focados nos RPCs), 1.170 testes seguros do App (incluindo dois de sessão), quatro
de apidto, 430 testes seguros de chat e 5.887 testes de frontend em 484 arquivos
passaram. Execução local exclui ACP. Build, vet, TypeScript, ESLint e Stylelint
aprovados; lint incremental sem achados. O lint completo aponta 12 achados em
arquivos fora deste diff, preservados para tratamento separado. Bindings gerados
com Wails 2.15.0 em perfil isolado. Revisor independente review_aep: seis rodadas de implementação;
a primeira apontou liberação precoce da cota de aberturas pendentes no detach,
corrigida e coberta por 256 aberturas concorrentes; segunda rodada sem pendências. A terceira confirmou documentação e integração da base remota sem alterar a árvore revisada.
A revisão remota apontou reentrada de authMu sob guard de comando e ausência de
revalidação de sessão persistida. Ambos corrigidos; 15 testes focados de timeline,
autenticação e sessão do editor passaram após a alteração. A regressão de deadlock
falhou com a reentrada reintroduzida e passou na versão final. A quarta revisão
independente aprovou o diff completo, incluindo comprovante privado e geração.
A quinta e a sexta revisões confirmaram os ajustes de lint no ramo de falha do teste, sem mudança de produção; os 15 testes passaram novamente.
CI e nova rodada remota completam a entrega deste recorte.
### Recorte: contrato compartilhado da timeline (2026-11-03)

Os DTOs leves de itens, segmentos, operações, metadados, splices, snapshot e
pedidos de navegação/retenção passam a ter definição única em internal/apidto,
conforme AEP-0088 D5. O domínio usa aliases; não há cópia de structs nem mapeamento
por campo para cruzar a borda. Lotes e patches do journal continuam internos,
pois contêm índices de roteamento que não pertencem ao contrato público.

Snapshots incluem conversationId e scopeParentId mesmo quando não têm itens.
O escopo retornado não compartilha ponteiro com o pedido nem com a inscrição.
Campos JSON usam lowerCamel; navegação mantém posição flat. IDs são strings
opacas e sequence/windowRevision/revision continuam strings decimais, inclusive
acima de 2^53. O resumo de ferramenta mantém seus campos internos fora do JSON.

Provas: internal/apidto/timeline_test.go verifica serialização, precisão e
proveniência; internal/chat/timeline_dto_test.go verifica raiz/thread vazias e
imutabilidade do escopo guardado diante de mutação do pedido e da resposta.
Bindings são regenerados pelo Wails, incluindo a referência ao resumo de ferramenta
em apidto. Este recorte ainda não expõe novos métodos Wails nem muda o consumidor
visual. RPCs, eventos, cutover e gate global de desempenho permanecem pendentes.

Validação local: 429 testes seguros de chat, quatro de apidto e 5.887 testes de
frontend em 484 arquivos passaram; 31 arquivos relacionados a ACP ficaram fora
da execução local. Build, vet, lint incremental, ESLint e Stylelint aprovados.
Bindings regenerados com Wails 2.15.0 em perfil isolado sob build/bin; TypeScript
aprovado sobre o resultado. Revisor independente review_aep: cinco rodadas, sem
pendências locais. CI e review remotos acompanham o PR empilhado.

### Recorte: execução isolada do pacote de chat no CI (2026-11-03)

O job geral com detector de corrida atingiu o limite acumulado de 20 minutos
no run 41600939964, com o teste corrente ativo havia dois segundos e o stack
na preparação SQLite da fixture. Isso comprova o limite da suíte acumulada;
não identifica uma asserção falhando nem demonstra deadlock no teste corrente.

O pacote internal/chat passa a rodar em dois grupos com runners próprios. O grupo geral
exclui exatamente internal/app e internal/chat, preservando subpacotes e novos
pacotes descobertos por go list. A descoberta Go atribui cada teste top-level,
exemplo e fuzz target a um grupo pelo checksum estável do nome; subtestes seguem
juntos. Nomes novos não exigem manutenção de listas nem redistribuem os existentes.
Nenhum teste ou cenário é descartado do chat;
-race, -short, -count=1 e -timeout=20m permanecem. A saída detalhada identifica
os testes em andamento. O agregador backend-race continua exigindo todos os grupos.

As anotações dos jobs 125845109686 e 125845662987 registraram timeout de 25 minutos,
sem disponibilizar o log nativo. A etapa recebe limite de 23 minutos; o job usa
45 minutos para acomodar também preparação e publicação do diagnóstico em caso
de falha. O upload tem limite próprio de dois minutos.
A saída é preservada em artefato por sete dias; pipefail conserva o erro do Go.
O timeout de 20 minutos dos testes não muda. Não se presume a causa do atraso
nem se reduz cobertura para contornar a ausência de diagnóstico.

O teste do script comprova destino único de App/Chat/subpacotes, flags, falhas
de execução, cobertura exata sem sobreposição dos grupos de chat e igualdade da
matriz com --groups. A fixture de snapshot usa logger
SQL parametrizado em nível Error: preserva erros de banco e evita os avisos de lentidão esperados nas cargas sintéticas.
Dados, asserções e timeouts da suíte permanecem iguais. A alteração não modifica
logger de produção nem declara concluído o gate de desempenho do produto.

A seleção local do grupo 0 revelou três linhas de 3 MiB no teste de âncora
excessiva: Scan do GORM 1.31.1 usa um recorder interno e repassa SQL já expandido,
contornando a parametrização do logger. A fixture passa a registrar erros, sem
avisos de SLOW SQL dessas cargas deliberadamente grandes. Dados, asserções e
limites continuam iguais. Essa redução de saída é comprovável localmente, mas
não estabelece sozinha a causa dos jobs remotos sem log; o CI precisa confirmar.
No mesmo teste de âncora, a saída caiu de 9.451.325 para 5.399 bytes. Os 211 testes seguros do grupo 0 desta base e os 429 testes seguros de chat passaram, além de vet e lint incremental.

O encerramento das consultas de preparação, também diagnosticado no run
41606700204, foi incorporado ao PR-base conforme a seção seguinte.

Validação local: bash -n, teste completo do script, 429 testes seguros de chat,
31 testes seguros de usecases,
build, vet e lint incremental aprovados. Sem ACP local. Revisor independente
review_aep: dez rodadas (incluindo integração da base, redução do log da fixture e coerência documental), sem pendências. YAML e propagação de falha pelo tee
validados localmente. No run 41652048015 (commit 8a54813be),
o grupo 0 concluiu os testes Go em 439,808 s e o log nativo ficou disponível. Essa rodada
confirma a execução desse grupo com a saída reduzida, não a conclusão de todo o CI.
O restante da matriz precisa concluir no run vinculado ao PR. Review remota sem achados de
código; a descrição histórica do logger foi alinhada ao nível Error.

### Correção de validação: encerramento da preparação (2026-11-03)

O run 41606500056 falhou ao limpar o banco de
TestSendMessageUseCase_ReturnsErrorWhenNoLLMProviders: PrepareContext cancelava,
mas não aguardava a consulta concorrente da conversa ao retornar por falta de
provedor. Agora cancela e aguarda as leituras antes do retorno, mantendo
paralelismo e precedência do erro. A regressão segura a consulta após o
cancelamento e exige seu encerramento antes de aceitar o retorno.

Essa correção acompanha o PR-base de retenção para não depender de um PR filho
para validar o próprio CI. A distribuição do race permanece no recorte separado.
Validação: 428 testes seguros de chat passaram nesta base; os mesmos arquivos da
correção já passaram por 31 testes de usecases, build, vet e lint na pilha.

### Recorte: retenção por foco/leitura na inscrição (2026-11-03)

SetRetention substitui os IDs retidos com época/revisão vigentes e somente IDs
visíveis. Não altera pinned persistido. Referências e retentionBlocked pertencem
à inscrição e chegam no mesmo lote de conteúdo e splices. Falha reverte janela,
referências, cache e journal. O flush provisório não consome timer, dirty nem
base de turno finalizado: o commit faz esse consumo; rollback conserva o
callback original e o delta pendente, sem mecanismo paralelo de restauração.

FollowTail preserva fronteiras históricas quando a cauda expulsaria um retido
sobrevivente. Exclusão/saída do escopo vence retenção; ausência na cauda não prova
exclusão. Refresh e atualização automática compartilham a seleção e recuperam a
cauda quando ela contém todos os sobreviventes na mesma versão. Fronteira perdida,
intervalo excedente ou retido fora dele exige sincronização local, sem corte.

Na janela historical, uma troca de retenção na mesma versão reutiliza IDs,
fronteiras e contagem já comprovados. Não reclassifica a conversa para confirmar
metadados. Autorização, lifecycle e seleção versionada do conteúdo continuam no
percurso comum; mudança de versão exige nova seleção histórica.

Navigate exige liberação prévia e época vigente: não recupera outra encarnação.
Refresh com posição explícita exige liberação, salvo nova encarnação comprovada
antes de efeitos. Refresh é o único caminho de recuperação da inscrição.
Falha auxiliar na mesma encarnação conserva retenção;
liberação em base invalidada só retira referências e mantém SyncRequired até
snapshot. Nova encarnação não herda referências; Close libera as da inscrição.
Snapshots copiam os IDs.

Refresh/Navigate guardam decisões de validade da janela anterior, na mesma versão,
antes dos efeitos e separadas dos registros completos do snapshot. A atualização
comum comprova os turnos de todas as janelas antes de qualquer corte, em storage
e lifecycle. Pergunta isolada também prova execução/ausência. Retry/exclusão
externa desvincula o stream antigo; execução ativa continua válida fora da página.
Não existe leitura específica duplicada em SetRetention.

A prova de lifecycle inclui também os IDs conservados por janelas syncRequired:
essas janelas não publicam conteúdo, mas ainda referenciam execuções em memória.
Uma transição coordenada de outro item deve desvincular a tentativa substituída
por retry externo sem reativar a janela nem descartar seus buffers. A regressão
timeline_sync_lifecycle_test.go reproduziu a aceitação indevida antes da correção.
O percurso parcelado e versionado é o mesmo; não há consulta por token.

ReadTurnLifecycles seleciona apenas user_message_id, active_execution_id e
current_execution_id, na mesma transação autorizada da versão. Não lê referências
de resposta, mensagens ou ledger. A cota SQL considera os campos lidos, antes da
materialização. O wrapper acumula somente decisões booleanas por turno. Conteúdo
e lifecycle usam visitVersionedSelections, com subdivisão por quantidade/bytes
e mesma versão em cada parcela; registro individual excessivo continua recusado.
Não há cota indevida somando janelas válidas nem SQL por token.

Visitantes respeitam cancelamento/prazo antes e depois da leitura. WithoutCancel
fica na fronteira posterior ao writer, que também precisa reconciliar commits
parciais. Refresh/Navigate cancelados antes da aplicação da prova não alteram
janela, journal ou lifecycle. A leitura completa também verifica cancelamento antes de
aceitar o snapshot e iniciar efeitos, inclusive sem turnos live. Cancelamento
posterior à aceitação pode concorrer com o commit. SetRetention conserva o contexto em todo o percurso
e descarta o estágio cancelado antes do commit. A escrita já confirmada continua
publicada mesmo após cancelamento do pedido.

Evidências em timeline_window_retention_test.go, timeline_window_lifecycle_test.go
e canonical_transaction_test.go: duas superfícies, liberação parcial/total,
replay, exclusão, fronteira perdida, item movido, rollback, pedidos obsoletos,
encarnação, pergunta isolada, retry/exclusão externos, execução fora da página,
corte por ambos os produtores, 80 turnos, três referências de execução de 3 MiB,
registro individual excessivo e falha/drift na segunda parcela. Cancelamento após
versão, durante seleção e prazo menor preservam retenção/janela/journal. Rollback
após flush conserva o callback e entrega o delta no replay, inclusive no terminal
volátil. Reuso histórico prova ausência de releitura só na mesma versão.

Validação: 429 testes seguros de chat, 39 focados e as regressões de snapshot cancelado e janela syncRequired, 33 de banco; 99 de controllers,
53 de handlers/turnos do agente e duas regressões de áudio nas rodadas pertinentes.
Build/vet e lint incremental aprovados. Revisor independente review_aep: vinte e cinco
rodadas, sem pendências locais. Sem ACP local ou NVDA. A fixture pesada compartilha
preparação entre os mesmos cenários e silencia SQL volumoso, mantendo dados e
assertivas. O logger da fixture de snapshot usa nível Error, sem avisos de SLOW SQL.
A parametrização não impede que Scan do GORM repasse SQL expandido em erros; não
há garantia de supressão de payloads nesse caso. A evolução do logger é descrita
no recorte de CI acima.
O perfil local de SetRetention caiu de 2,72 s para 0,32 s após seleção
pontual de âncoras e reuso histórico; a medição não substitui o gate final do produto.
Transporte, cutover e margem global de desempenho permanecem pendentes; este
recorte não declara resolução do foco na UI. CI/review remotos são acompanhados.

### Recorte: acompanhamento explícito da cauda (2026-11-03)

A inscrição passa a declarar modo historical ou followTail no snapshot. Subscribe
continua histórico por padrão. Navigate com Mode=followTail é o comando explícito
para acompanhar a cauda; aceita somente fim/before, sem cursor ou item-âncora,
com limite de 1 a 240. Época e revisão vigentes protegem a troca contra pedidos
atrasados. Navegação comum e Refresh com posição explícita voltam ao histórico;
Refresh sem posição conserva modo e consulta.

Em transições persistidas, followTail seleciona a cauda atual do mesmo escopo e
versão; publica crescimento/corte e cursores novos pelo estágio atômico existente.
A janela histórica mantém suas fronteiras. Exclusão de fronteira e cauda vazia
não interrompem o acompanhamento. Não há consulta por token nem outro pipeline.

Evidências em timeline_window_mode_test.go: duas superfícies com corte/entrada,
replay sem reload, fechamento independente, recuperação mantendo modo, paginação
interrompendo acompanhamento, fronteira excluída, vazio→mensagem, pedidos inválidos
e obsoletos, identidade e ordem da pergunta/resposta durante streaming.

Contrato ainda interno. Retenção por foco/leitura, transporte e consumidor
frontend permanecem pendentes; esta entrega não corrige sozinha o foco da UI.
As cotas por janela/journal e a pendência de benchmark final permanecem vigentes.
Validação: 399 testes seguros de chat aprovados; build/vet e lint incremental
sem erros. Revisor independente review_aep: quatro rodadas, UUID da fixture
corrigido e gate final sem pendências. Review remota do CodeRabbit incorporada:
os testes de vazio e nova pergunta/resposta aplicam os splices recebidos e
comprovam a ordem final; seis regressões focadas, vet e lint passaram. Sem ACP local ou NVDA. CI completo e
review remota são acompanhados no PR antes de iniciar o próximo recorte.

### Recorte: participação histórica e publicação atômica (2026-11-02)

Transições persistidas do lifecycle e escritores coordenados atualizam as janelas
históricas sob a barreira da conversa. A inscrição concentra consulta, IDs ordenados,
metadados, revisão e baseline do último snapshot; o capability não guarda outra
consulta mutável. A seleção preserva as fronteiras aceitas: inclusões externas
mudam contagem/índices e inclusões internas geram splices calculados no backend.
Fronteira removida/movida, thread excluída ou intervalo acima da capacidade emite
SyncRequired somente para aquela janela, preservando seus IDs até Refresh.
Sessão revogada deixa de participar; import substitutivo sempre invalida a época.

Cada escrita produz um único lote lógico com alterações de conteúdo, patches,
materialização de itens que entraram e metadados finais. A entrada de item já
cacheado não inventa revisão de conteúdo. O journal registra o roteamento de
cada lote; replay não filtra operações antigas pela participação atual. Navegação
e recuperação estabelecem um baseline: operações anteriores não são reaplicadas,
e a revisão anterior à última Navigate/Refresh permanece recusada. Refresh pode
usar uma revisão conhecida desde esse baseline, permitindo recuperar uma lacuna
que ocultou revisões automáticas sem sobrescrever navegação/recuperação posterior.

O estágio de publicação respeita 2 MiB. Overflow avança a sequência e deixa lacuna
explícita, nunca um lote parcial. Erro de leitura/composição/cota reverte cache,
journal e todas as janelas antes de liberar a barreira; não desfaz o commit do
writer nem os buffers recebidos. A cota de 8 MiB é validada sobre cada janela
resultante inteira, inclusive itens antigos, evictados e conteúdo live.

Para comprovar que conteúdo e participação pertencem à mesma versão, este recorte
reconcilia os IDs das janelas abertas em parcelas limitadas nas transições
persistidas. Não lê a conversa inteira nem consulta SQL por token/timer. O estágio
retém somente tamanhos por item para a validação agregada, sobrevivendo à evicção
do cache. Essa reconciliação adiciona custo por transição: o gate de desempenho
continua pendente; não se declara ganho ou aprovação do benchmark nesta entrega.

Evidências em timeline_window_membership_test.go: duas superfícies, metadados sem
seguir cauda, entrada/edição/saída antes do replay, baseline sem append duplicado,
entrada já cacheada, transação com inserção e edição em lote único, falha na última
janela, drift entre seleção e materialização, conteúdo externo anterior à escrita,
revogação, cota agregada com item evictado/crescimento sem splice, overflow e
recuperação com revisão automática perdida. Testes de navegação mantêm as recusas
de escopo/cursor e passam a consumir a revisão de SyncRequired quando necessária.

O contrato permanece interno. FollowTail, retenção de foco/leitura, transporte,
cutover frontend, migração de anexos e evidências finais continuam pendentes.
A primeira review remota apontou cotas indevidas entre janelas: entradas de
superfícies distintas eram lidas juntas e payload compartilhado era cobrado
novamente contra a cota de fontes. A materialização agora ocorre no percurso
parcelado único dos participantes; o estágio preenche as entradas e contabiliza
repetições apenas contra o journal. Duas janelas de 5 MiB ou três superfícies
com a mesma entrada de 3 MiB confirmam participação e oferecem snapshot após
lacuna, sem suspender a conversa. A cota final de 8 MiB permanece por janela.

A seleção de identidades respeita a cota por superfície, sem somar IDs repetidos
entre janelas. Regressões cobrem seleções independentes de 3 MiB, recusa de uma
seleção acima de 8 MiB e rollback do lifecycle após CommitResponse com falha na
última janela ou drift: cache, journal e participações são restaurados, enquanto
commit, buffers e conteúdo recuperado permanecem íntegros.

Nenhum teste ACP local ou teste NVDA foi executado neste recorte.

Validação local: 393 testes seguros de chat, 363 de banco, 99 de controllers
e duas regressões de áudio (857), build/vet e lint incremental sem erros. Revisão
independente review_aep: cinco rodadas; cota agregada e atomicidade corrigidas
após a primeira; rodadas seguintes sem pendências, incluindo as correções remotas.
O teste de áudio conserva uma única seleção e a omissão do payload, exigindo agora
todos os participantes em vez de somente o item alterado. Inscrição recusa reader
sem suporte à participação antes de consultar ou registrar a janela. CI completo/
race e review remota são verificados no PR antes da entrega.

### Recorte: fronteiras estáveis para participação histórica (2026-11-02)

ReadHistoricalMembership seleciona o intervalo inclusivo entre os dois cursores
aceitos pela janela, na mesma transação da versão. Reutiliza a chave total,
a autorização e a cota SQL de identidades da paginação canônica. Não consulta
payload de mensagens/ledger e não repete Anchor=end. Inserções e exclusões
anteriores ao intervalo mudam índices/contagem; inserções internas alteram a
participação. Mensagens novas posteriores não deslocam a página histórica.

Fronteira excluída ou movida exige sincronização explícita. Cursores de outro
escopo, limites invertidos ou incompletos são recusados. Crescimento além do
limite retorna erro de cota, sem truncar a janela. Uma janela sem fronteiras
permanece vazia e atualiza somente a contagem; seguir a cauda é contrato separado.
O método exportado do repositório aplica o contexto também ao SQL de fronteiras,
não apenas à autorização.

Evidências: timeline_historical_membership_test.go cobre raiz/thread, inserções
internas/externas, remoção interna e de fronteira, fronteira única/movida,
owner, escopo, cancelamento após autorização, cota de itens/identidades, conteúdo
pesado e commit por outra conexão entre versão e seleção. Este recorte é o
seletor necessário para participação automática: integração com writers,
splices/replay por janela, followTail, foco, transporte e frontend continuam
pendentes. Não altera comportamento visível nem executa testes ACP localmente.

### Recorte: seleção leve para participação de janelas (2026-11-02)

A seleção de identidades/metadados foi extraída da materialização de conteúdo.
SelectTimelineWindowWithContext reutiliza exatamente a paginação canônica,
autorização, validação de cursores e cota SQL de identidades do leitor existente.
ReadMessageWindowWithContext conserva o guard antes do fetch; o caminho legado
continua com sua seleção e materialização originais. Não há algoritmo paralelo
de ordenação/paginação nem consultas por token.

ReadWindowMembership captura versão e seleção na mesma transação SQLite,
sem consultar conteúdo de mensagens ou resumos do ledger. O resultado interno
traz identidades ordenadas, índices, contagem e flags da página; Messages fica
vazio. A validação de pai é compartilhada com a leitura de conteúdo e conserva
ownership, conversa e exigência de raiz.

Regressões em timeline_membership_test.go comparam começo/cauda/around/cursor,
thread e página sem itens com a leitura canônica completa. Conteúdo/áudio/ledger
acima da cota não impede a seleção leve; identidades excessivas continuam
recusadas antes de materializar. Um commit por outra conexão depois da leitura
de versão prova que índices e IDs pertencem ao mesmo snapshot. Revogação de
owner, cancelamento, pai não raiz e âncora excluída falham explicitamente.

Este recorte prepara a atualização de participação, ainda não publica splices,
não acompanha a cauda automaticamente e não muda o frontend. Integração com
writers, retenção por foco, protocolo de transporte e cutover continuam pendentes.
Não há mudança visível nem teste ACP local.

Validação local: 370 testes seguros de chat, 363 de banco e 99 de controllers
aprovados (832); build/vet/lint incremental sem erros. Revisão independente
review_aep: uma rodada, sem pendências.

### Recorte: orçamento agregado das fontes da janela (2026-11-02)

O leitor canônico aplica a cota de 8 MiB existente à soma das mensagens,
metadados de turnos e resumos de ferramentas selecionados, antes de materializar
seus conteúdos. A paginação continua única: o repositório oferece um ponto de
verificação após selecionar os itens e antes de buscar seus payloads, dentro da
mesma transação SQLite do leitor. Não repete seleção nem recarrega a conversa.
O leitor legado permanece sem essa cota durante a migração.

O estimador SQL compartilhado passa a incluir identificadores e vínculos
variáveis, além dos textos, metadados e previews já contados. Metadados de lifecycle acompanham também as perguntas visíveis para desvincular
streams de execuções substituídas/concluídas. Respostas e ledger continuam
restritos aos itens de resposta selecionados; o orçamento inclui os metadados
das perguntas, sem carregar o conteúdo da resposta fora da página. Áudio e mídia continuam fora da materialização.

Antes de recuperar bases de publicação ou compor itens com streaming, a janela
inteira passa por um acumulador conservador compartilhado com a publicação.
Conta o DTO persistido e os buffers live, incluindo overhead e identidades
derivadas, sem clonar texto para descobrir excesso. Mede o escape JSON real das
strings; a margem estrutural ainda pode recusar um DTO pouco abaixo de 8 MiB.
Não soma cópias internas ao DTO: janelas independentes com 4 MiB de texto cada
continuam válidas. Mantém uma consulta de orçamento para mensagens/metadados
e outra para ledger, sem consulta adicional por item. Não percorre tentativas
retidas ou turnos fora da página; não acrescenta trabalho por token.

Excesso retorna ErrTimelineSourceLimit, sem truncar conteúdo, escolher outra
página ou descartar buffers. Navigate e Refresh mantêm consulta, participação e
revisão anteriores. A recusa local não marca erro global de publicação.

Regressões em window_budget_test.go cobrem soma de mensagens/ledger antes do
fetch, perguntas sem resposta fora da página, preservação do legado, recusa de
navegação/refresh com buffers intactos, escape JSON e identificadores extensos.
A prova de snapshot com commit concorrente agora roda também no leitor canônico.
Após review remota, a regressão inclui pergunta persistida e buffer live de
4 MiB + 1 byte cada: o preflight persistido aceita, a composição agregada recusa,
e sequência/cache publicados e inscrição permanecem intactos.

A revisão do Copilot identificou três lacunas adicionais, corrigidas neste PR.
O orçamento do ledger conta o response_message_id por invocação, pois a
continuação pode repetir esse destino em cada resumo. A reconciliação de lifecycle
não depende mais de a resposta estar visível: mantém metadados leves para perguntas
selecionadas, sem puxar seu ledger.

A janela é validada antes de iniciar recuperação pendente de armazenamento. Essa
recuperação percorre todos os lotes para validar as fontes e os buffers antes de
publicar o primeiro. Reutiliza o mesmo percurso em uma segunda passagem, exigindo
versão idêntica; não retém snapshots de todas as janelas simultaneamente. Só o
caminho de recuperação pendente faz duas passagens. A barreira impede crescimento
de buffers entre elas; drift externo mantém a recuperação suspensa.

window_budget_review_test.go reproduz identificador de continuação de 512 KiB
repetido em vinte ferramentas, conclusão/retry fora do projetor com página só de
pergunta e recuperação pendente em mais de um lote, com buffer excessivo dentro
ou fora da página. A recusa preserva cache, sequência, inscrição e bytes recebidos.
Os três testes novos falham contra o código anterior às correções e passam com
elas. As expressões estáticas de tamanho SQL são construídas uma vez; o conjunto
de lifecycle reutiliza a deduplicação já feita durante a leitura.
A consulta de autorização carrega apenas o ID da conversa, mantendo ownership
sem transportar seu resumo. Os conjuntos de IDs do orçamento usam um parâmetro
JSON de hex ASCII, decodificado no lado direito de IN: evita expandir centenas
de placeholders sem alterar bytes opacos (inclusive NUL e UTF-8 inválido).
Regressões exercitam esses IDs e o EXPLAIN continua exigindo buscas indexadas.

A segunda rodada de review inclui a amplificação de identidades por cortes live:
cada ferramenta pode criar um grupo e um corte de texto, contabilizados antes da
clonagem. A regressão específica de offsets ACP fica reservada ao CI; a cota
conservadora também tem teste local sem ACP.

Na recuperação, a segunda passagem prepara contêineres provisórios de cache e
journal, compartilhando valores imutáveis. Falha ou drift posterior restaura toda
a publicação anterior; o teste compara cache, ordem, tamanhos, sequência e batches.
As cotas de cache e replay continuam vigentes, sem reter todos os snapshots.
A autorização por ID também cobre a seleção usada nas duas passagens.

A seleção SQL única agora soma as identidades da página/âncora e mascara os campos
antes do Scan quando excedem a cota. Parâmetros opacos recebem cota antes da
expansão hexadecimal e deduplicação. A regressão inspeciona o resultado SQL cru,
inclusive ID com NUL, e prova preservação da ordenação e contagem. Os testes de
plano continuam exigindo consultas em lote e buscas indexadas; a captura distingue
o preflight de payload da nova soma de identidades na seleção existente.

Validação da primeira rodada: 359 testes seguros de chat, 362 de banco e 99 de controllers
aprovados (820), build/vet/lint sem erros. A conta de escape é confrontada com
encoding/json, incluindo UTF-8 inválido; a codificação de substituição é medida
uma vez para acompanhar a versão ativa do encoder. Nenhum teste existente foi
removido ou relaxado. Revisor independente review_aep: quatorze rodadas, sem pendências.

A terceira rodada de review fecha o orçamento agregado da recuperação: as duas
passagens validam o lote inteiro e subdividem quando fontes ou buffers não cabem,
antes de compor/publicar. Uma recusa indivisível mantém a publicação anterior.
O preflight inclui os campos de identidade/escopo da pergunta por turno, sem seu
conteúdo; a validação do pai lê apenas conversa e presença de pai, sem turn_id.
Regressões cobrem nove buffers de 1 MiB, perguntas sem resposta com parent_id
extenso e página de thread vazia cujo pai tem turn_id legado excessivo.

Validação da segunda rodada: 364 testes seguros de chat, 363 de banco e 99 de
controllers aprovados (826), build/vet/lint sem erros; o cenário específico ACP
permanece para o CI. Revisor independente review_aep: rodada 10 sem achados
bloqueantes. As execuções interrompidas por falta de espaço não foram contadas;
foram repetidas depois de limpar apenas artefatos de build deste worktree.

Validação da terceira rodada: 367 testes seguros de chat, 363 de banco e 99 de
controllers aprovados (829), build/vet/lint sem erros. Revisor independente
review_aep: rodada 11 identificou teste de observação da consulta antiga,
corrigido; rodadas 12 e 13 aprovadas. O EXPLAIN detectou varredura na soma de
escopo, corrigida com busca pela PK, e o teste de deduplicação impediu contar
novamente a resposta selecionada pelo turno. Nenhum desses testes foi relaxado.

A validação remota da terceira rodada aprovou chat, backend, frontend, bindings
e E2E, mas revelou disputa de temporização na fixture de estados do ledger:
TestServicePersistsStatusesAndRetryable compartilhava 5 ms entre cancelamento e
timeout. O prazo curto agora pertence somente ao cenário de timeout; as asserções
de persistência, estado e retry permanecem intactas. Os 97 testes seguros do pacote
toolinvocations e 30 repetições do cenário passaram, assim como vet/lint; revisor
review_aep aprovou a rodada 14. A correção não altera contratos de produção.

Medição anterior à segunda rodada de review (não representa as novas proteções): Windows/amd64, três pares intercalados de 200
operações com GOMAXPROCS=2, fixture de 100 perguntas. Medianas de 5,625 ms e
925.935 B/op na base versus 6,771 ms e 1.047.161 B/op neste recorte: +20,4% de
tempo e +13,1% de alocações. O caso pequeno ainda não demonstra margem sob o
critério final de +20%; esse critério permanece pendente, sem declarar a fase
concluída. Séries locais anteriores tiveram grande variação de tempo inclusive
na base, motivando a comparação intercalada. Os números medem o leitor, não
composição live, recuperação pendente ou UI.

São cotas de fonte e estimativa de composição, não um teto do heap do processo:
SQLite, caches, cópias transitórias e buffers recebidos têm custos distintos.
O envelope wire final ainda não existe; medição do DTO completo e seu limite,
participação automática, transporte, cutover e migração de anexos continuam
pendentes. Nenhuma alteração visível de UI ou teste ACP local/NVDA neste recorte.

### Recorte: leitura leve da janela canônica (2026-11-02)

A materialização canônica de mensagens exclui media, audio e audio_mime_type no
SQL. Janela e seleção por IDs usam o mesmo fetch; foi removida a configuração
duplicada da seleção. A exclusão fica restrita à consulta de mensagens, sem
contaminar consultas de autorização/modelos diferentes no mesmo snapshot GORM.
O leitor canônico também deixa de resolver mídia herdada de continuações, que
não integra seu DTO atual. O caminho legado mantém sua mídia e resolução.

A identidade de mensagem ganha método de repositório injetado e parent_id entre
seus vínculos. As duas validações do pai da janela passam por essa consulta leve,
preservando ownership, conversa e recusa de pai que não é raiz. Nenhum blob ou
texto do pai é lido para conferir esses vínculos; nenhum dado persistido é alterado.

`window_light_read_test.go` cobre raiz/thread com blobs de 2 MiB, SQL sem as
colunas pesadas, metadados do pai, igualdade do DTO, isolamento de usuário,
recusa de pai não raiz e preservação do armazenamento/caminho legado. A regressão
de continuação prova que a consulta recursiva de mídia só ocorre no leitor legado.

Medição local Windows/amd64, fixture de duas mensagens com media e audio de
2 MiB cada, três amostras de cinco operações: medianas de 188,37 ms e 17.041.398
B/op no leitor legado versus 2,26 ms e 203.779 B/op no canônico. Ambos produziram
DTO de 2.183 bytes. Tempo e alocações incluem leitura, projeção canônica e
serialização JSON. É uma comparação controlada dos dois caminhos, não uma promessa
de desempenho da UI nem uma medição do heap retido.

Controle sem blobs, mesma máquina/benchmark de participação (100/500/1.000
perguntas, três amostras de cinco operações): medianas canônicas de
5,73/10,32/14,58 ms, ante 5,74/11,03/14,87 ms na base. Validação: 350 testes
seguros de chat, 362 de banco, 99 de controllers e 38 de speech aprovados; build/vet/lint sem
erros. Review_aep independente: três rodadas, zero pendências. As listas
exatas de colunas nos testes de controllers e speech incluem agora parent_id; continuam
recusando payloads. Nenhum teste ACP local ou NVDA; frontend inalterado.

Orçamento agregado de fonte/DTO, participação automática e transporte continuam
pendentes. A fase 4 não está concluída: a UI legada ainda usa sua leitura anterior,
e anexos referenciados/migração da duplicação de áudio exigem recorte próprio.

### Recorte: navegação da janela inscrita (2026-11-02)

`TimelineSubscription.Navigate` muda a fatia da inscrição na mesma barreira usada
pelos writers e pela recuperação. Preserva `windowId`, sessão, conversa e escopo;
o pedido só informa posição/direção/limite e a época/revisão esperadas. Consulta,
composição, publicação e troca dos IDs inscritos acontecem antes de liberar a
barreira. A leitura utiliza o leitor canônico existente e seu limite de 240 itens;
não existe algoritmo de paginação paralelo. Esse limite não é uma cota de bytes:
o orçamento agregado de payload da janela permanece pendente. As cotas de fonte,
cache e replay da publicação não limitam a materialização completa deste snapshot.

Snapshots internos passam a informar `windowRevision`, uma string decimal
independente da sequência de conteúdo. Cada snapshot aceito avança essa revisão,
inclusive Refresh. Entre pedidos concorrentes baseados na mesma revisão,
somente um navega; o outro recebe `ErrTimelineWindowStale`. Cursor inválido,
âncora removida, sessão revogada e leitura malsucedida preservam a consulta e os
IDs anteriores. Import/recriação detectado durante a leitura recusa época antiga
antes de trocar a inscrição. Recuperação explícita continua em Refresh.

Após a review remota do #997, Refresh aceita uma posição explícita de recuperação,
compartilhando `TimelineWindowPosition` e a montagem da consulta com Navigate.
Posição nula repete a última consulta; posição explícita permite abandonar um
cursor cuja âncora foi excluída, inclusive após mudança de época, sem recriar a
inscrição nem trocar seu escopo. Não há fallback silencioso. Replay também exige
a revisão da janela: pedido antigo que espera atrás de uma navegação não recebe
operações filtradas pela página nova. As assinaturas internas foram atualizadas
nos consumidores de teste, preservando todas as asserções anteriores.

A segunda rodada remota identificou mais duas intercalações: autorização anterior
à espera pela barreira e recuperação sem revisão concorrente. Os três métodos do
capability agora compartilham autorização após adquirir a barreira; Subscribe
também reconfirma a sessão após esperar. O autorizador confiável não reentra no
projetor. Refresh exige revisão da janela, independente da época: ainda recupera
import/recriação, mas não sobrescreve navegação ou recuperação mais recente.
Regressões sincronizam revogação após a reserva efetiva da chamada e recuperação
atrás de Navigate/Refresh. Nenhuma consulta de conteúdo ocorre na recusa.

`timeline_navigation_test.go` cobre paginação real por cursor, duas superfícies,
preservação da consulta em Refresh, revisão obsoleta, pedidos concorrentes,
falha sem mudança de participação, fechamento/revogação, escopo de thread,
âncora excluída e troca de época durante leitura. Duas regressões adicionais
cobrem cursor previamente aceito que se torna obsoleto (com/sem nova época) e
replay concorrente bloqueado atrás de navegação, sem sleeps de sincronização.

Validação local final: 348 testes seguros de chat, 99 de controllers e a regressão de áudio/timeline aprovados; build/vet e lint incremental
sem erros. Revisão independente review_aep: cinco rodadas, sem pendências finais após corrigir quatro apontamentos remotos e precisar o escopo de memória. Race local indisponível
por ausência de CGO/compilador C; validação com detector de corrida fica no CI.

Este contrato ainda é interno: não adiciona binding/evento nem altera a UI.
Orçamento agregado de payload da janela, participação automática com splices,
followTail, retenção por foco, transporte e
cutover permanecem pendentes. A fixture completa de crescimento simultâneo de
duas janelas continua aberta. Nenhum teste ACP local ou NVDA neste recorte.

### Recorte: limpeza coordenada de órfãos (2026-11-02)

As entradas legada e limitada de limpeza de órfãos passam pela mesma coordenação
de manutenção da retenção por idade. O predicado de orfandade é único para
seleção, descoberta e escrita; sua política não foi alterada. Cursores só avançam
após commit, e a primeira inscrição usa a barreira do projetor compartilhado.

No caminho limitado, a descoberta restringe pais à página e filhos ao mesmo
prefixo que pode ser desvinculado. A ordem parent_invocation_id + rowid mantém
esse prefixo estável usando o índice existente, sem ordenar todos os IDs de
filhos. A união das linhas selecionadas não varre invocações fora da página para
montar a projeção. Quando restam filhos, a próxima passagem retoma a página.

A transação comum mantém callback e COMMIT em tentativa única; adquirir
BEGIN IMMEDIATE preserva o retry cancelável canônico. A retenção por idade mantém
seu retry externo; órfãos não reexecutam callback/COMMIT automaticamente em busy. Mudança do conjunto afetado continua exigindo redescoberta limitada,
antes de qualquer escrita. A consulta de schema também observa cancelamento.

`orphan_publication_test.go` integra serviço, SQLite e projetor: entradas legada
e limitada, rollback de detach, cursor preservado, filhos em conversas distintas,
limite da descoberta por passagem e retirada do órfão da base publicada sem
apagar mensagens. Testes anteriores de cursores/limites continuam presentes.

A limpeza limitada classifica a página de IDs numa única leitura indexada. Quando
a página é saudável, o cursor avança após a conclusão desse SELECT em autocommit,
sem transação de escrita ou descoberta de leitores. Havendo candidatos, descoberta,
revalidação e mutação usam os IDs da página e reaplicam o predicado de orfandade.
`TestOrphanScanBoundsHealthyPagesAndRevisitsEarlierIDs` verifica progresso e
ausência de publicação em páginas saudáveis; `TestOrphanScanRechecksCandidateRestoredBeforeWrite`
cobre a restauração concorrente. A cadência da manutenção e os limites de detach
permanecem os mesmos.

Validação: 339 testes seguros de chat, 97 de toolinvocations, 382 de jobs e
25 de App aprovados; build/vet/lint sem erros. Review_aep aprovou o código e
solicitou precisão sobre retry de BEGIN IMMEDIATE, já corrigida neste texto.
Frontend inalterado; nenhum teste ACP executado localmente.

No CI do #996, duas execuções atingiram o timeout agregado padrão de 10 minutos
do pacote App (1.394 testes), com o teste corrente ativo por apenas 13–14 segundos.
O orçamento da suíte com cobertura passa a 15 minutos por pacote, com 30 minutos
para o job incluindo preparação e compilação. Nenhum teste ou asserção foi removido.
Uma execução intermediária falhou por SQLITE_BUSY na preparação de um teste de
comandos; esse teste passou em dez repetições locais consecutivas.

Participação de janelas, transporte e cutover frontend continuam pendentes;
este recorte não declara os sintomas de foco/ordem da UI resolvidos.

### Recorte: retenção de ferramentas por idade (2026-11-02)

O repositório de ledger do bootstrap recebe a coordenação de manutenção do mesmo
projetor. A retenção opcional por idade descobre somente identidades das conversas
afetadas, incluindo filhos que serão desvinculados e origens legadas autorizadas.
Sob manutenção → barreiras ordenadas do projetor → transação SQLite imediata,
revalida esse conjunto antes de executar o delete atômico existente. Mudança de
escopo aborta sem escrita e refaz a descoberta, com limite de oito tentativas.

`ApplyStorageBatchMutation` reutiliza a reserva de lotes e a reconciliação do
writer individual. A primeira inscrição espera o commit; buffers não são
separados como na importação. Erros da escrita permanecem erros; falhas posteriores
de leitura não incentivam repetir um delete confirmado. O writer de retenção
reutiliza o helper de desvincular filhos, eliminando a cópia do mesmo SQL.

Evidências: `maintenance_publication_test.go` integra serviço/repositório, SQLite
e projetor, cobrindo commit, rollback de delete+detach, filhos em outra conversa,
revalidação de escopo que mudou e primeira inscrição concorrente. Testes existentes
de retenção por idade preservados. A primeira revisão identificou dois P2:
vínculos legados por turn_id fora da descoberta e contexto ausente na consulta
inicial. A descoberta agora usa a união dos vínculos da v43, mais origem pré-v18,
com owner em todos os ramos e contexto nas consultas. Regressões reais cobrem
conversation_id nulo/divergente e cancelamento aguardando conexão.
Validação: 338 testes seguros de chat, 97 de toolinvocations, 382 de jobs e
25 de App aprovados; build/vet/lint sem erros. Revisão independente review_aep:
dois P2 corrigidos, rodada final sem pendências. Nenhum teste ACP local.
Frontend inalterado, mantendo validação da base.

Limpeza de órfãos, participação de janelas, transporte e cutover frontend seguem
pendentes. Dry-runs operacionais não pertencem à timeline de chat. Este recorte
mantém a política opcional e o escopo transacional por usuário já existentes;
não declara limitação por quantidade de registros nem problemas de foco resolvidos.

### Recorte: importação coordenada de conversas (2026-11-02)

A importação usa `ApplyConversationImport`, compartilhando a barreira e a
reconciliação de `ApplyStorageMutation`, para envolver cada transação de
conversa, inclusive a busca por conteúdo existente. O bootstrap injeta o mesmo
projetor dos demais escritores nas três entradas Wails. `ConversationImportHooks`
reúne a coordenação de escrita e o restore pós-commit, substituindo a assinatura
anterior sem manter outro pipeline público de importação.

O coordenador recebe o ID opaco e seleciona todos os itens materializados antes
da substituição. Reconciliação acontece sob manutenção antes de liberar tombstones;
falha de uma conversa não desfaz commits anteriores nem publica conteúdo revertido.
Parsing, credenciais e demais recursos continuam fora da barreira da timeline.
A ordem runtime → lifecycle → manutenção → projetor → SQLite permanece vigente.

Evidências: `import_publication_test.go` integra importador, SQLite, projetor e
inscrição reais; verifica substituição, retirada das fontes antigas da resposta, rollback
parcial, identidade de janela preservada e recusa antes do writer. A asserção
pós-commit inspeciona a base publicada antes de Refresh, evitando que releitura
mascare ausência de coordenação. Os três entrypoints verificam propagação dos
hooks em `export_import_test.go`.

A primeira revisão identificou sobreposição de buffers voláteis quando o backup
reutiliza o mesmo execution ID. Após commit, a importação separa os buffers
anteriores em retained e invalida suas capabilities antes de reconciliar; em
rollback preserva a projeção. A regressão exporta/reimporta v3 com execução
terminal volátil e comprova conteúdo restaurado e recuperação dos bytes antigos.
A regressão falhou com a coordenação genérica anterior e passou com a correção.
Validação: 333 testes seguros de chat, 195 de Wails, 166 de portabilidade e 42
de App aprovados; build/vet/lint sem erros. Frontend não alterado, mantendo a
validação da etapa anterior. Review_aep: duas rodadas, P2 corrigido e nenhuma
pendência. Nenhum teste ACP executado localmente.

A review remota identificou buffers retidos inacessíveis quando a importação
remove a pergunta original. `ReadRecoveryTurn` autoriza a conversa e lê o turno
opcional na mesma transação; recuperação/descarte não dependem mais da presença
da pergunta. Leitura estrita continua rejeitando pergunta ausente e publicação
mantém seu orçamento. A regressão comprova recuperação e descarte sem a pergunta,
recusa para outro usuário e recusa após excluir a conversa. Correção validada
com 334 testes seguros de chat e 137 de agent. A revisão local também identificou
um fake que precisava manter a leitura estrita; corrigido. Review_aep: quatro
rodadas ao total, última sem pendências.

Manutenção, participação automática das janelas, transporte e cutover frontend
permanecem pendentes. A descoberta de novos itens para janelas abertas pertence
ao recorte de participação; este PR não declara foco/ordem da UI resolvidos.

### Recorte: exclusão coordenada de conversas (2026-11-02)

Exclusão individual, lote e limpar todas compartilham a escrita sob manutenção
no controller. O bootstrap liga essa escrita ao projetor; não há outro pipeline
de delete nem outra transação. A ordem permanece runtime → lifecycle → manutenção
→ projetor → SQLite, com finalize/reset/evento somente após invalidar a projeção.
O seam redundante de delete sob lifecycle foi removido do controller.

O projetor reserva os IDs do lote e adquire as barreiras em ordem estável antes
do writer. A primeira inscrição também aguarda a operação. Após commit, somente
as conversas efetivamente excluídas perdem janelas, replay, bases e buffers;
capabilities antigos deixam de aceitar tokens ou devolver conteúdo, inclusive
após recriar o mesmo ID. Falha da transação não altera a projeção nem produz
efeitos pós-commit. Locks de conversa são liberados antes de readquirir o mutex
global no cleanup, evitando inversão de ordem em lotes concorrentes.

Evidências: `conversation_timeline_deletion_test.go` cobre SQLite/projetor/inscrição
reais, as três entradas, rollback, outro usuário, runtime ocupado, ordem dos
efeitos e integridade das conversas preservadas. `conversation_deletion_test.go`
cobre capabilities, liberação do conteúdo, recriação do ID, rollback, autenticação,
primeira inscrição concorrente e lotes em ordem inversa com IDs duplicados.
Validação: 99 testes seguros de controllers, 330 de chat e 362 de database,
mais build/vet/lint, aprovados. Frontend: tsc, ESLint, Stylelint (sem erros)
e 5.887 testes em 484 arquivos aprovados. Revisão independente review_aep:
duas rodadas sem pendências. Nenhum teste ACP foi executado localmente.

Importação, demais escritores de manutenção, participação automática das janelas,
transporte e migração frontend permanecem pendentes. Não declara foco/ordem da UI
resolvidos. Este recorte mantém o contrato de normalização do delete existente.

### Recorte: limpeza do conteúdo de conversa (2026-11-01)

As três entradas de limpeza do controller compartilham a coordenação da operação
inteira, selecionando todos os itens materializados para remover conteúdo antigo.
A conversa permanece existente. Reset de serviços e evento de limpeza ocorrem
após reconciliação, ainda sob os contratos de runtime/lifecycle e guard existentes.
A ordem de locks é runtime → lifecycle → guard → manutenção → projetor → SQLite.

A comparação de revisão e a exclusão continuam na mesma transação. A entrada
interna foi substituída pela variante `WithinMaintenance`, cujo caller já mantém
lifecycle e manutenção; não há aquisição recursiva nem wrapper produtivo sem
consumidores. Fixtures de storage assumem explicitamente a manutenção antes da
mesma operação, preservando todas as asserções anteriores.

`TestConversationClearCoordinatesBeforeEffects` usa banco/projetor/inscrição reais
para limpeza simples, com revisão e guardada, revisão obsoleta, guard recusado e
rollback. Verifica ordem manutenção/projeção, reconciliação antes dos efeitos,
conversa preservada, histórico vazio no refresh e integridade de mensagens,
ledger e resumo nas recusas. A revisão identificou normalização indevida em
dois helpers de limpeza; ambos preservam agora o ID opaco exato. Regressão
com conversas `conversation` e ` conversation ` cobre as três entradas, mensagens, ledger, resumo
e inscrições independentes; o cenário simples falhou antes da correção.
Validação: 98 testes seguros de controllers, 362 de database, build/vet/lint
aprovados. Review_aep: duas rodadas, P1 corrigido e nenhuma pendência.

Exclusão de conversas (inclusive lote), importação e demais escritores de manutenção
permanecem pendentes, assim como participação de janelas, transporte e cutover
frontend. Não há alteração da confirmação pública nem da UI. Nenhum teste ACP
é executado localmente.

### Recorte: persistência de áudio (2026-11-01)

`DBAudioStore` recebe obrigatoriamente o coordenador compartilhado do bootstrap.
Todas as gravações de áudio por speech e canais passam pela mesma instância;
geração TTS e transporte ficam fora da barreira. Apenas a gravação e a
reconciliação da mensagem/resposta são serializadas com a timeline.
A pré-leitura autoriza e seleciona somente ID, conversa e turno, sem materializar
o áudio anterior. IDs de turno vazios não viram identidades de resposta.
Falha do writer é preservada; ausência do coordenador impede a gravação.

`TestAudioPersistenceCoordinatesTimelineWithoutReadingPayload` usa SQLite,
projetor e inscrição reais para mensagens avulsas, resposta vinculada e vínculo
legado vazio. Cobre áudio anterior de 2 MiB, identidade, omissão de payload na
projeção, renovação do snapshot, recusa de ownership antes da coordenação e
falha de escrita sem alterar áudio confirmado. Não há mudança do contrato de
speech ou geração de bindings; armazenamento unificado de anexos continua na fase 4.

Limpeza/import/manutenção, participação de janelas, transporte e cutover
frontend continuam pendentes. Validação: 38 testes seguros de speech, build,
vet e lint aprovados; review_aep, primeira rodada sem pendências.
Nenhum teste ACP é executado localmente.

### Recorte: criação avulsa de mensagens (2026-11-01)

As seis entradas de criação de `ConversationsController` delegam a um núcleo
único que envolve a gravação no coordenador compartilhado e informa os IDs
persistidos após o commit. A criação usa seleção vazia inicialmente, sem
reler todos os itens materializados. Conteúdo, mídia, tokens, modelo e escopo
filho mantêm o contrato original; falha do writer não inventa identidade nem
vira sucesso. O pipeline de envio do agente mantém sua admissão própria,
sem adquirir recursivamente a barreira pelo repositório de storage.

`TestMessageCreationReconcilesAllControllerEntries` cobre as seis entradas com
SQLite, projetor e inscrição reais, reconciliação antes do retorno, metadados,
omissão de mídia na projeção, escopo filho e recusa de ownership.
`TestMessageCreationPreservesWriterFailureAndMissingRepository` cobre preservação
do erro original e configuração incompleta. Nenhum teste ACP é executado localmente.

A participação automática de itens novos em janelas ainda depende do recorte de
janelas; nesta etapa a inscrição descobre a criação ao renovar seu snapshot.
Validação: 96 testes seguros de controllers, build, vet e lint aprovados;
revisão independente review_aep, primeira rodada sem pendências.

Persistência de áudio, limpeza/import/manutenção, transporte e cutover frontend
continuam pendentes. Não há alteração de UI, bindings ou do contrato público.

### Recorte: edição, fixação e exclusão de mensagens (2026-11-01)

`ConversationsController` compartilha o coordenador do projetor para os comandos
guardados de editar, fixar e excluir, e para os métodos de mensagem ainda usados
por outros consumidores. Exclusão em lote é uma operação coordenada inteira:
mesmo quando um item posterior falha, a projeção reconcilia exclusões anteriores
já confirmadas sem converter o erro original em sucesso.

Os comandos mantêm a ordem lifecycle → guard de sessão/workspace → manutenção →
projetor → transação SQLite. `MutateMessageCommandWithinMaintenanceWithContext`
unifica a gravação transacional de editar/fixar/excluir. Os dois entrypoints antigos,
que ficaram sem consumidores produtivos, foram removidos; a aquisição de manutenção
nos testes de storage passou ao fixture, preservando suas asserções. O controller
usa o núcleo comum depois de adquirir os locks externos. Revisão
esperada, ownership, cancelamento/preparo e confirmação de ações permanecem nos
mesmos contratos. Eventos existentes são emitidos após sair da barreira do projetor.

Edições e fixações selecionam somente o item físico e a resposta de seu turno,
quando existente. Exclusões reconciliam os IDs materializados para cobrir cascatas.
Não se adiciona consulta por delta nem reconstrução de grupos no frontend.
A pré-leitura de edição, fixação e exclusão legadas (inclusive lote) autoriza e seleciona apenas ID, conversa e turno,
sem materializar texto, áudio ou anexos para entrar no coordenador.

Evidências em `controllers/conversation_timeline_mutation_test.go`: sete caminhos
reais com banco e projetor compartilhado, incluindo fixação do representante,
edição da pergunta/resposta, exclusão em cascata e lote parcialmente confirmado.
O evento só ocorre após a leitura de reconciliação; os comandos comprovam aquisição
de manutenção antes da projeção. Guard recusado não chega ao projetor.
Regressão com áudio de 2 MiB verifica as colunas da pré-leitura e a recusa de
ownership antes da coordenação, atendendo ao achado do Copilot.

Validação local: 362 testes seguros de database, 94 de controllers e 21 de app
(timeline/janelas/comandos de mensagem) aprovados; build, vet e golangci-lint
incremental sem novas ocorrências. O frontend não mudou desde a validação da
etapa anterior (TypeScript/ESLint/Stylelint e 5.887 testes seguros). Revisão local
independente review_aep: a revisão completa da oitava rodada identificou vínculo legado composto apenas por espaços; a geração de IDs agora ignora respostas sem identidade, preservando IDs opacos válidos sem normalização. Regressão com espaços ASCII e Unicode e ID opaco verifica edição, fixação e atualização da inscrição sem bloquear a publicação. A nona rodada confirmou a correção, sem pendências.
Nenhum teste ACP executado.

Limites deste recorte: criação de mensagens, limpeza de conversa/import/manutenção
e gravações de speech ainda precisam completar a integração. Participação de
janelas, transporte e cutover frontend permanecem pendentes; o contrato público
atual de eventos não foi substituído nesta entrega.

### Recorte: reconciliação de mutações e ledger (2026-11-01)

Falha auxiliar de publicação não bloqueia páginas legadas autorizadas; journal/replay e snapshot canônico continuam suspensos. Regressão com resposta acima de 8 MiB cobre página pequena, revogação e recuperação. O executor coordenado tem provas com ferramenta bloqueada (leitura e mutação concorrentes) e falha de MarkRunning (exclusão reconciliada antes do retorno), usando SQLite e projetor reais.

`ApplyStorageMutation` mantém a barreira da conversa durante a operação externa
inteira e sua reconciliação. Reserva a instância mesmo sem observadores prévios,
para a primeira inscrição não ultrapassar um commit pendente. Sem bases ou
observadores, libera a instância após a gravação sem consultar uma projeção inútil.
Callbacks de storage não reentram no projetor nem emitem eventos; a ordem é
barreira do projetor antes da transação SQLite. Uma falha após escrita parcial
também reconcilia o estado confirmado, preservando o resultado original do writer.

`ReadSelection` autoriza a conversa e lê IDs explícitos, seus escopos reais,
mensagens, turnos e ledger no mesmo snapshot. Ausência nesta seleção pode emitir
`item_remove`; ausência numa página continua sem significar exclusão. A seleção
omite mídia/áudio e aplica o orçamento de fonte antes da materialização. O
preflight usa até duas consultas por lote de 400 âncoras, não duas por item;
seleção apenas de mensagens dispensa a consulta de ledger. O orçamento distingue
mensagens e turnos: uma pergunta isolada não paga pelas respostas/ferramentas
fora da seleção. A fonte do SUM usa buscas indexadas e UNION sem dupla contagem.
O filtro de IDs antecede a classificação compartilhada; `EXPLAIN QUERY PLAN`
com 1.000 mensagens comprova busca por PK e pelo índice de turno/escopo, incluindo
o preflight de mensagens, a busca do ledger por usuário/origem/turno e a leitura
final dos payloads. Esta também seleciona por UNION antes de materializar,
mantendo escopo, filtro de execução e omissão de mídia.
Pergunta legada com `turn_id=id` só entra em `message:<id>`; orçamento e leitores
de resposta excluem `role=user` antes de carregar conteúdo, inclusive no lifecycle.

Falha de reconciliação suspende publicação/replay e troca a época. Recuperação
reconcilia todos os IDs materializados antes de liberar a publicação; conserva
buffers válidos e desvincula execuções comprovadamente substituídas/excluídas.
Cada inscrição precisa renovar seu próprio snapshot da nova época. Há um
suplemento limitado a 512 IDs de criações ainda não materializadas; além dessa
cota, o snapshot solicitado descobre os itens, sem fila ilimitada durante falha.
A recuperação parcela conjuntos maiores, reduzindo o lote quando atingir 8 MiB,
e exige versão idêntica entre parcelas antes de liberar replay. Uma execução
concluída ainda pendente de publicação também renova sua base; resultado tardio
do ledger não pode ser sobrescrito pelo flush terminal. Regressões cobrem duas
janelas independentes acima de 8 MiB somadas e drift depois da primeira parcela.
Recuperação explícita de turno permanece disponível se a publicação auxiliar
continuar acima da cota: `ReadTurn` autoriza e devolve persistência/buffers,
enquanto journal e replay ficam suspensos. A leitura não publica o item grande
nem ignora revogação; reduzir o conteúdo permite recuperar a publicação normal.

O bootstrap compartilha o mesmo projetor entre agente e ledger. Criação,
running, conclusão e exclusões de compensação passam pelo coordenador; a tool
executa fora da barreira. A atualização de vínculos de apresentação feita pelo
agente também participa. Origens antigas usam a mesma resolução autorizada de
`Create`, sem reconstrução de autoridade no frontend. Argumentos/resultados
permanecem exclusivamente no ledger (AEP-0104).

Evidências: `storage_publication_test.go` cobre escopo/ownership, exclusão com
erro parcial e preservação de buffers, item fora da seleção, recuperação e
época por janela, criação durante falha, primeira inscrição concorrente e ledger
real composto com texto vivo. A prova de lote verifica uma consulta para 80
mensagens e duas ao incluir turnos. Pergunta isolada com resposta e ledger acima
de 8 MiB fora da janela continua recuperável; seleção mensagem+turno não duplica
bytes. Não representa ainda medição de heap nem benchmark do cutover.

Validação local: 327 testes seguros de chat, 362 de database, 137 de agente, 96 de toolinvocations
e 10 de app; build/vet e lint Go incremental aprovados. TypeScript, ESLint e
Stylelint passaram (2.124 avisos CSS preexistentes, zero erros); Vitest seguro:
484 arquivos, 5.887 testes aprovados. Nenhum teste ACP foi executado localmente.
Revisor independente review_aep: quatorze rodadas; a primeira identificou a corrida
com a inscrição inicial e o custo por âncora. Corrigidos ambos, gate final aprovado
sem pendências. Copilot apontou o orçamento agregado, a base terminal antiga e
o filtro tardio da seleção; corrigidos com regressões e nova aprovação local.
Segunda rodada remota identificou custo/escopo excessivos no preflight; corrigidos
com seleção por tipo de item e EXPLAIN também das consultas de orçamento.
Terceira rodada remota identificou bloqueio da recuperação explícita por item
acima da cota; regressão cobre leitura autorizada, buffer, replay suspenso,
revogação e recuperação posterior da publicação. Nona revisão local aprovada.
Quarta rodada remota apontou payloads com filtro OR e a pergunta legada no
orçamento; corrigidos com EXPLAIN da materialização e regressão de pergunta
acima de 8 MiB com resposta curta, lifecycle e Refresh após mutação de ledger.
A revisão remota e o CI completam a entrega do PR.

Limites: o coordenador já trata exclusões, mas os comandos de edição/exclusão de
mensagens, import, manutenção e speech ainda precisam aderir. Patches de participação
das janelas, emissor autenticado, bindings Wails e consumidor frontend continuam
pendentes. Não há promessa de sincronização pública completa neste recorte.

### Recorte: publicação automática do lifecycle (2026-11-01)

O orçamento automático conta apenas mensagens de resposta; texto da pergunta não é consumido e não entra na cota. Isso inclui perguntas legadas com turn_id=id, excluídas também da materialização de resposta. A regressão de orçamento cobre pergunta acima de 8 MiB com resposta pequena, vínculo normal e legado.

Recuperar um turno removido também libera o flush de terminais pendentes de outros turnos, após leitura autorizada, mesmo sem item próprio para publicar. A matriz de recuperação cobre ausência do turno/resposta.

Admissão, início/alteração de stream, confirmação de conteúdo e terminal alimentam
o mesmo codificador de operações usado por snapshot e replay. Tokens apenas
alteram buffers e agendam um timer por conversa, com coalescing de 24 ms; não
consultam storage. Admissão e terminal descarregam sincronamente os itens sujos.
Geração do timer e identidade da instância impedem callbacks antigos após flush
ou evicção. O terminal volátil conserva conteúdo também na leitura de recuperação.
Flush e recuperação usam a mesma decisão de composição: terminal confirmado não
é substituído por um stream vazio, preservando o motivo persistido de falha do
provedor. Falha na gravação terminal permanece volátil mesmo sem stream ou com
todos os conteúdos já confirmados; durabilidade inclui o estado, não só o texto.

A base persistida é renovada sob a barreira nas transições do writer, por leitura
restrita ao turno. É uma cópia sem áudio/mídia e com orçamento de 8 MiB de JSON por
conversa (estimativa de retenção, não medição de heap). Conclusão publicada libera
a base; buffers não confirmados continuam disponíveis para recuperação explícita.
`ReadPublicationTurn` verifica bytes e custo por registro no SQL, dentro do snapshot
autorizado, antes de materializar mensagens/ledger. A pergunta carrega só metadados;
mídia/áudio não entram nessa leitura. Uma estimativa conservadora limita também a
cópia/serialização da projeção, incluindo expansão por escape JSON. Esse limite pode
recusar uma base menor que 8 MiB serializada; a recuperação explícita permanece disponível.
Leitura auxiliar tem prazo de três segundos, inclusive após cancelamento do caller.
Falha ao renovar invalida a base, suspende replay e muda a época uma única vez
enquanto houver erro. Não reclassifica um commit bem-sucedido como falha de escrita.
Leitura autorizada restaura a base e compõe os buffers atuais, sem perder deltas.
Ao remover o último erro, descarrega todos os turnos sujos e libera bases terminais,
tanto na recuperação individual quanto na leitura canônica de janela.
Desvinculação comprovada retira o turno dos bloqueadores de publicação, mantendo
os bytes retidos para recuperação explícita.
Admissão e leituras compartilham a reconciliação de encarnação: a troca comprovada
invalida bases/erros antigos também fora da página, sem apagar buffers recuperáveis.
O flush só admite a encarnação atual. Descarte autorizado e leitura de janela
legada descarregam os turnos pendentes depois de remover bloqueadores; leituras
recusadas não alteram publicação.
Turnos com erro ou publicação pendente não expiram pelo prazo de retenção de
60 segundos; permanecem até publicação ou reconciliação/descarte explícito.
Os quatro caminhos de recuperação também são exercitados após esse prazo.
Descarte da execução visual atual reconcilia o journal com a resposta persistida
ou `item_remove` quando ela não existe. Se outro bloqueador impedir publicação,
invalida época e journal, exigindo snapshot sem reproduzir operações descartadas.
Descartar tentativa antiga retida não altera a execução atual. O codificador
compartilhado de remoções é introduzido aqui e reutilizado pelas mutações externas.

Limite deste recorte: publicação automática no journal interno para os escritores
do lifecycle integrados. Alterações externas de mensagens/ledger, patches de
participação das janelas, emissor autenticado e bindings Wails seguem pendentes.
Não há ainda entrega pública completa nem migração do frontend. A fase 2 permanece
In Progress; o próximo recorte conecta invalidações e exclusões ao mesmo projetor.

Testes `AutomaticPublication` cobrem admissão sem representante, publicação
sem leitura por token, terminal antes do retorno, callback antigo, falha de leitura
após commit, recuperação com buffers novos, cancelamento/retry e limite/isolamento
da base, deadline após commit e desvinculação sem bloquear outro turno, inclusive
após terminal confirmado, replay recusado durante falha, recuperação com outro turno
pendente e limites antes da leitura (inclusive ledger legado). Passaram 309 testes seguros de chat, 137 de agente e
dez de app; build/vet e lint incremental sem ocorrências novas. Revisor independente
review_aep: três rodadas; corrigidos deadline ausente e bloqueio após desvinculação
nas variantes ativa e concluída. Terceira rodada aprovada sem pendências.
Revisão remota CodeRabbit: corrigidos flush incompleto na recuperação e limite tardio
da base; adicionada a asserção de replay sugerida. Duas rodadas locais adicionais de
review_aep corrigiram a leitura da pergunta e a cobertura de vínculos legados no
preflight; segunda rodada adicional aprovada sem pendências.
Copilot: corrigidas composição do erro sem chunks e durabilidade de terminal não
gravado; regressões com SQLite comparam journal e recuperação nas três variantes.
Sexta rodada local review_aep valida essas correções antes do push.
Segunda rodada Copilot apontou flush entre encarnações e desbloqueio sem flush
no descarte/janela legada. Corrigidos com regressões de publicação, retenção de
bytes, callback antigo e recusa de autorização; sétima revisão local aprovada.
Terceira rodada Copilot apontou expiração de terminais pendentes; retenção
corrigida e regressão temporal aprovada na oitava revisão local.
Quarta rodada Copilot levantou descarte sem correção do journal; a nona revisão
local cobre estado persistido, ausência comprovada, outro bloqueador, tentativa
antiga, idempotência e recusa de autorização em `discard_publication_test.go`.
Nenhum teste ACP executado localmente.

### Recorte: inscrições internas com recuperação explícita (2026-10-31)

O projetor oferece um capability interno por sessão/superfície/conversa/escopo.
A sessão vem de um adaptador confiável que a revalida, não de IDs no pedido da UI.
Abrir inscreve a janela e captura seu snapshot sob a mesma barreira; fechar libera
somente esse capability, inclusive depois de revogação, sem retornar conteúdo.
Há limite de 64 inscrições por conversa. Inscrições mantêm a instância viva.

Refresh é explícito. Replay é restrito aos IDs materializados daquela janela;
lotes sem alteração local continuam avançando a sequência. A posse é reautorizada
no storage e qualquer mudança de versão desde o snapshot exige recuperação,
impedindo ressuscitar itens excluídos por replay antigo. Snapshots não compartilham
memória mutável com publicação. Fechar uma janela não encerra a outra.

Este recorte permanece interno: sem binding Wails e sem emitter global de dados.
Não entrega ainda atualizações automáticas, coalescing de 24 ms, tombstones,
windowPatches, modo followTail/pins ou invalidações de ledger/storage conectadas a
todos os produtores. O adaptador de sessão do transporte e sua integração com
logout/revogação também devem ser conectados antes da API pública. Assim o front
não recebe um contrato parcialmente implementado. A fase 2 continua In Progress.

Testes TimelineSubscriptions/TimelineSubscription cobrem duas superfícies,
fechamento independente, troca/revogação de sessão, superfície duplicada,
recuperação após exclusão, isolamento das cópias e limite de 64 inscrições com
liberação após Close. Revisor independente review_aep: duas rodadas, sem pendências.
Build/vet e lint incremental passaram; 293 testes seguros de chat passaram.
Revalidação de sessão é por chamada; nenhuma entrega é enfileirada neste recorte.
Sem execução local de ACP.

### Recorte: operações canônicas e replay interno (2026-10-31)

Leituras coordenadas de turno/janela passam pela mesma projeção leve e pelo mesmo
codificador de operações. Identidade do item permanece estável; conteúdo crescente
no mesmo segmento gera append, substituição gera replace e mudança estrutural gera
upsert. Comparar prefixos aqui codifica um delta entre segmentos de identidade já
comprovada; não adivinha proveniência nem deduplica fontes.

O journal conserva as próprias operações canônicas, até 256 lotes/2 MiB, com
sequência decimal independente das revisões de storage e runtime. Snapshot/replay
não expõem referências mutáveis do journal. Lote maior perde continuidade de replay
e exige snapshot. O cache de base de diff tem limite separado de 512 itens/8 MiB de
JSON; evicção não remove buffers vivos nem conteúdo do usuário, e a próxima
publicação do item usa upsert. Medição de heap real continua pendente.

Limite explícito: publicação ainda é sob demanda nas leituras coordenadas. Alterações
sem leitura não são publicadas automaticamente. Não oferecer este replay como
sincronização integral nem expor API pública v1 antes da conexão dos produtores,
coalescing, inscrições e invalidações de storage/ledger. Ausência em uma página não
produz tombstone. Metadados/anexos completos e patches de janela seguem pendentes.

Testes `CanonicalPublication`, `CanonicalReplay` e `CanonicalItem` verificam delta,
reset, identidade nullable, limites, evicção, mudança de época, aplicação das operações
contra snapshot e isolamento de cópias. Build/vet e lint incremental passaram;
289 testes seguros de chat passaram. Revisor independente review_aep: desenho
revisado em duas propostas e gate final sem pendências. A revisão remota do
CodeRabbit sugeriu provar a fronteira do replay após evicção: after=0/43 recusados,
after=44 entrega sequências 45–300; após lote excessivo, after=300 recusa e
301 aceita vazio. Cinco testes focados passaram. Nenhum teste ACP local.

### Recorte: cursores canônicos validados no snapshot (2026-10-31)

A janela interna agora fornece e consome cursores opacos versionados com conversa,
escopo e chave total exata do banco. Owner é reautorizado antes da decodificação;
a chave da âncora é comparada na mesma transação da página. Âncora removida ou
movida exige sincronização, sem resposta vazia que pareça fim do histórico.
Cursor não é credencial; entrada malformada, escopo divergente ou âncoras
simultâneas são recusados. O tamanho aceito é limitado a 8 KiB.

`TestCanonicalCursorRoundTripAndInvalidation` e
`TestCanonicalCursorDoesNotGrantAccessOrChangeScope` cobrem ida/volta, mudança de
posição, exclusão, falta de autenticação, outro owner, escopo e entradas inválidas.
Revisor independente `review_aep`: uma rodada sem achados bloqueantes. Sem ACP local.

A API pública aguarda publicação coordenada e inscrições: este recorte não
expõe sequência fictícia nem um DTO provisório. Próximos recortes: mecanismo
único de lotes/snapshot e inscrições/recuperação, antes do cutover do frontend.

### Recorte: janela canônica desde a admissão (2026-10-31)

A consulta canônica inclui os turnos admitidos na mesma classificação SQL de
ordem, contagem e paginação, antes de existir mensagem representante. Pergunta
continua slot 0; resposta mantém slot 1 mesmo em preparing ou falha de criação.
Nenhum registro de mensagem é inventado na leitura. A exclusão da pergunta
remove também o item; âncoras podem identificar diretamente um item sem mensagem.

`ReadCanonicalWindow` usa a mesma barreira de admissão/streaming/commit e a mesma
composição da recuperação de turno. Autorização e escopo precedem qualquer
conteúdo em memória. Turnos fora da página não são confundidos com exclusões.

Compatibilidade temporária: `ReadWindow`/`MessageWindow` continuam contando somente
nós materializáveis pelo consumidor antigo. Ambos usam a mesma consulta e
projeção; `WithTimelineTurns` habilita exclusivamente a inclusão dos turnos sem
conteúdo para a nova fronteira. Remover essa opção e o adaptador antigo no
cutover da fase 3, quando todos os consumidores aceitarem representante nullable.
A etapa seguinte expõe a leitura canônica pelo contrato wire.

Evidências: `TestCanonicalWindowIncludesPreparingAndMissingRepresentativeWithoutMessages`
e `TestCanonicalWindowComposesActiveContentAndSharesTurnRecovery`, além das provas
existentes de barreira, ownership, thread, paginação e contagem. Não houve teste
ACP local nem alteração de mensagens otimistas ou identidade no frontend.
Também passaram as provas de isolamento de thread e `historical_unknown` sem
conteúdo. Build/vet e lint incremental passaram; 281 testes seguros de chat,
31 de banco e 10 de app passaram, além dos quatro casos canônicos finais.
Revisor independente `review_aep`: duas rodadas, sem pendências técnicas.
Revisão remota: paginação `around` com item sem representante e diagnóstico de
âncora ausente cobertos; o erro identifica `anchorItemId` ou `anchorMessageId`.

`BenchmarkCanonicalWindowTurnMembership` (20 operações, cinco amostras,
Windows/amd64, execução isolada) mediu medianas legado/canônico de
4,505/5,447 ms em 100 perguntas; 9,334/17,375 ms em 500; 21,180/26,752 ms
em 1.000. Em 100, retornam respectivamente 102/202 itens; nos demais, 240,
mas a composição difere: o canônico inclui respostas sem mensagem. B/op
canônico: aproximadamente 939 mil/1,062 milhão/1,063 milhão, contra
749 mil/1,539 milhão/1,541 milhão. Esses números revelam custo adicional,
não demonstram cumprimento do orçamento histórico nem uma comparação de
saídas equivalentes. O gate de desempenho permanece aberto: antes do cutover,
comparar saídas equivalentes e avaliar/otimizar a consulta canônica. Não há
SQL por delta neste recorte.

### Recorte: composição de fontes confirmadas e streaming (2026-10-31)

A recuperação coordenada fornece um item composto da execução ativa comprovada,
reutilizando a projeção de segmentos persistida. Cada stream substitui sua fonte
pelo ID confirmado pelo writer; não há comparação de prefixos ou deduplicação por
texto. Conteúdo confirmado usa o snapshot do banco, inclusive após edição.
Geração/execução/iteração identificam drafts. A regra original de substituir seus
IDs na confirmação foi superada pela decisão de identidade de apresentação de
2026-11-05: confirmar preserva IDs/cortes e troca somente a fonte dos bytes. Fonte confirmada ausente exige
recuperação explícita. Tentativas retidas/desvinculadas continuam separadas.

O compositor de mensagens aplica posições válidas de atividade por fonte, mesmo
quando o turno contém ferramentas locais e nativas. Chamadas sem posição válida
permanecem na ordem do ledger; nenhuma chamada é descartada ou duplicada. Esse
algoritmo é compartilhado por leitura persistida, terminal e composição live.

Evidências: `TestCompositionReplacesConfirmedPartialBySourceThenReturnsToStorage`,
`TestCompositionKeepsConfirmedPrefixOnceAndScopesRepeatedIterations`,
`TestCompositionPreservesLiveCutsAndTextIdentityDuringReasoning`,
`TestCompositionRejectsOtherAttemptAndPreservesGenerationIdentity` e
`TestMixedInvocationOriginsKeepKnownTextPositions`. Testes ACP são compilados,
mas não executados localmente; cobertura de origens mistas é executada no CI.

Este recorte não expõe novo RPC nem troca o consumidor visual. Os próximos quatro
recortes deste lote são janela com turnos sem representante, DTO/cursores,
inscrições por superfície e atualização/recuperação do protocolo. A fase 2 e o
cutover frontend permanecem incompletos; não há promessa de foco corrigido.

Validação: chat 278, runtime/recuperação 36 e janelas App 10 testes locais
selecionados passaram; build/vet/lint incremental sem ocorrências. Frontend
idêntico à árvore validada no lote anterior (1a80d4602a8e2fa432d8897ce1be6b46e8a04f3d).
Comparação sequencial 5×20 da janela, 100/500/1.000 mensagens: pai
4,977/12,622/32,177 ms; composição 4,933/12,942/31,882 ms. B/op:
812.847/1.776.597/1.777.231 → 822.723/1.775.402/1.831.903; payload inalterado.
O incremento contra o pai fica abaixo de 3,1%. Ambas as versões estão mais
lentas que a medição histórica neste ambiente, sobretudo no caso 1.000; isso
não comprova atendimento ao gate absoluto original, que permanece aberto para
o encerramento da fase. Não se redefine a baseline nem se declara ganho.

### Decisão: retry substitui a execução apresentada (2026-10-31)

Decisão explícita do mantenedor: repetir uma resposta substitui no visual toda a
execução anterior, inclusive intermediárias e ferramentas, preservando-a no
backend. Não acumular automaticamente as execuções no mesmo item. A identidade
`turn:<questionId>` e a posição permanecem estáveis. Tentativa da ferramenta é
um conceito diferente de execução da resposta.

A inspeção reproduziu uma mistura real: depois de concluir B, a projeção continha
uma intermediária de A e o final de B. Além disso, o final de A era sobrescrito.
Somente adicionar um ID não preservaria esse conteúdo. A implementação deve
criar um representante por execução e selecionar explicitamente a execução
exibida, sem apagar a anterior nem inferir sua identidade.

A v44 prepara seis vínculos nullable, sem atribuição retrospectiva:

- `chat_messages.chat_execution_id` e `tool_invocations.chat_execution_id`:
  proveniência única; legado/import continua NULL quando não há evidência.
- `chat_turns.current_execution_id`: seleção persistente após o terminal,
  distinta de `active_execution_id`, que representa trabalho em curso.
- `chat_turn_attempts.response_message_id`: representante daquela execução.
  O ponteiro do turno é mantido com ele na mesma transação, não outra seleção.
- `base_execution_id` e `base_response_message_id` na tentativa: continuação
  declara de onde herda intermediárias/tools e qual texto originou seu prefixo.
  Base legada pode ter mensagem conhecida e execução desconhecida.

A base é capturada antes de começar a continuação. Novos vínculos são validados
por turno/conversa/escopo e não podem ser reatribuídos. O prefixo é preservado
como conteúdo da nova resposta; edição posterior da base não o reescreve.
`base_response_message_id` só pode ser limpo pela exclusão real da mensagem-base;
NULL passa a significar indisponibilidade, sem apagar a execução-base, o modo
de continuação ou o prefixo já copiado. Essa forma também é restaurável no
import. Uma base indisponível não autoriza escolher outra por heurística.
Novas continuações exigem base disponível; restauração histórica pode declarar
a indisponibilidade sem inventar vínculos.
A referência à execução impede ciclos: aponta a execução anterior concluída e
não pode ser modificada. Anexos continuam referenciados pela base; não copiar
blobs para preservar uma continuação textual.

Ativação em recortes após #977 (portabilidade separada para revisão antes dos writers):

1. Schema aditivo e invariantes (este recorte). Não ativa novos writers.
2. Seleção compartilhada antes de limites/paginação: janela, terminal, contexto
   do LLM e hidratação. Auditoria, exportação e métricas preservam todas as execuções.
3. Portabilidade das execuções e seleção, com validação e preservação dos IDs estáveis (AEP-0047).
   Importação não pode tornar conteúdo substituído novamente atual.
4. Ativação atômica no lifecycle e em todos os produtores, com representante novo
   e vínculos explícitos para mensagens e ledger. Legado continua reconhecível.
5. Composição live/persistida na recuperação e janela por esses vínculos; retenção
   volátil anterior continua separada. Lotes, inscrições e cutover visual vêm depois.

Evidências de schema: `TestExecutionContentMigrationKeepsLegacyUnattributed`,
`TestExecutionContentSchemaRejectsCrossScopeAndReassignment`,
`TestExecutionContentSchemaMarksDeletedBaseUnavailable` e
`TestExecutionContentMigrationRollsBackOnFailure`. A migração não altera texto,
usage, IDs nem seleção de dados existentes e não inventa execução no upgrade.

### Recorte: ativação dos escritores por execução (2026-10-31)

A admissão atribui current_execution_id e active_execution_id à mesma tentativa,
limpa o representante do turno e captura a base explícita de continuação. A
criação da resposta gera outro registro persistido, vincula-o à tentativa e ao
turno na mesma transação; repetir a chamada de criação é idempotente. Retry não
sobrescreve a resposta anterior. O item lógico turn:<questionId> permanece igual;
a troca dos consumidores frontend para essa identidade continua pendente.

Continuação copia o prefixo textual/raciocínio uma única vez. Mídia é resolvida
pela cadeia de referências na projeção e no contexto do modelo, sem duplicar
blobs em chat_messages. Áudio gerado para o texto anterior não é atribuído ao
novo texto. Uma base excluída não é substituída por outra inferida.

Mensagens intermediárias e todos os produtores de ledger do agente (local,
nativo e atividade externa) recebem a proveniência da execução admitida. Os
writers de inserção são compartilhados com importação; modelos de leitura não
reatribuem proveniência em Save/Update. Dados legados continuam sem atribuição.
Tentativas de ferramenta e tagging de assistant_message_id são isolados por
execução; concluir uma ferramenta já registrada pode atualizar o resultado
anterior, mas não admite outra chamada daquela execução depois do terminal.

Retry/continue preservam o resumo na admissão se o marco vigente na raiz precede
a pergunta na ordem (created_at, id) e nenhuma mensagem raiz vinculada ao turno
integra esse prefixo. Nos demais casos, invalidam o resumo na mesma transação. O commit assíncrono compara o resumo anterior e
confirma que suas mensagens-fonte continuam selecionadas, sob o writer lock.
Resumo obsoleto é descartado sem anúncio falso de conclusão; não há contador
paralelo nem coluna nova para resolver essa corrida.

Se o marco salvo deixou de pertencer à raiz vigente, a próxima sumarização elegível reconstrói o resumo com as mensagens remanescentes. O commit compara texto, ID e presença do marco com a leitura usada para preparar o pedido, além de validar as fontes. Os testes `TestRebuildOrphanedSummary` e `TestSummaryCheckpointRejectsChangedBoundary` cobrem a recuperação e o descarte em caso de mudança.

Evidências: `TestExecutionWritersPreserveRetryHistoryAndRejectStaleSummary`,
`TestInvocationWriterScopesAttemptsAndAllowsLateResult`,
`TestExecutionWriterNativeCallsRetryAndReferencedMedia`,
`TestExecutionWriterContinuationPreservesReasoningThroughRuntime`,
`TestExecutionWriterContinuationPrefixOccursOnceAcrossToolIterations`,
`TestTurnExecutionAtomicResponseAndLateWrites` e
`TestTurnRuntimeRecoveryKeepsOneAttemptAndResponse`. Testes de identidade foram
ajustados ao contrato aprovado: exigem registro novo e preservação do anterior,
sem retirar rollback, terminais atrasados, usage e identidade do item lógico.

O prefixo de continuação deixa de ser reaplicado depois que uma intermediária
foi confirmada. Recuperação sem confirmação mantém o prefixo; callbacks de
thinking compõem o raciocínio novo com a base, sem apagá-la no terminal.

Validação local: database 361, chat 274, agent 136, ledger 96, portabilidade 166,
sumarização 16 e App 29 testes selecionados passaram, sem execução ACP/NVDA.
Build/vet e lint incremental passaram. A árvore frontend permanece idêntica à
validada nesta pilha (484 arquivos/5.887 testes, TypeScript, ESLint e Stylelint).
Benchmark de janela: medianas 4,109/10,366/14,051 ms e
805.380/1.752.802/1.775.588 B/op para 100/500/1.000 mensagens, cinco amostras de
20 operações; payload 37.262/88.881/88.882 bytes. A última medição foi isolada
por tamanho: duas execuções agrupadas exibiram dispersão de 24–29 ms no caso
1.000, enquanto suas duas primeiras amostras ficaram em 13–14 ms. Esse ruído
fica registrado; não é evidência de ganho. A medição isolada atende ao limite
histórico de +20%, e a fixture continua sendo de histórico legado.

A composição entre segmentos voláteis e persistidos, a prova de ordem final de
origens mistas, o protocolo de lotes/inscrições e o frontend ainda são pendentes.
Esta etapa não declara resolvida a perda de foco nem encerra a fase 2.

### Recorte: portabilidade da seleção e do histórico de execuções (2026-10-31)

O envelope v3 preserva turnos, seleção atual, execuções, representantes e bases
explícitas, junto de todas as mensagens e ferramentas. IDs estáveis seguem o
AEP-0047; colisões não são remapeadas silenciosamente. Leitura do conteúdo e dos
metadados ocorre no mesmo snapshot transacional. Arquivos v1/v2 continuam aceitos
sem proveniência inventada; campos de execução exigem v3.

A importação valida o grafo e restaura bases em ordem topológica, dentro da mesma
transação da conversa. Usa as invariantes produtivas de admissão para inserir a
proveniência imutável; nenhuma tarefa, evento ou lease é criado. Tentativas que
estavam ativas são restauradas como interrupted/restart; seleção continua
persistida, active_execution_id fica NULL. Falhas revertem inclusive overwrite.
O export rico mantém o histórico completo, associando ferramentas à sua execução;
o JSON canônico conserva os metadados necessários para a seleção na reimportação.

Evidências: `TestExecutionHistoryRoundTripPreservesSelectionAndAudit`,
`TestExecutionHistoryContinuationAndActiveImport`,
`TestExecutionHistoryRejectsInvalidGraphAndRollsBack`,
`TestExecutionHistoryLegacyContinuationPreservesUnknownProvenance`,
`TestExecutionHistoryCollisionDoesNotOverwriteOtherConversation`,
`TestExecutionHistoryRichExportKeepsToolsInTheirExecution` e
`TestExecutionHistoryRequiresVersionThree`, `TestExecutionHistoryPreservesOpaqueIDs`
e `TestImportConversationsPreservesOpaqueRestoredIDsBeforeHook`.
Ainda não ativa produtores; lifecycle e invalidação de sumários são o próximo
recorte. A composição live/persistida e o cutover visual permanecem pendentes.

### Recorte: seleção por execução antes dos limites (2026-10-31)

A seleção compartilhada usa `current_execution_id` e a cadeia-base explícita.
Retry exclui da apresentação intermediárias e ferramentas anteriores; continuação
herda somente bases declaradas e não repete seus finais já copiados no prefixo.
Sem seleção explícita, o legado continua sem atribuição inventada. A filtragem
ocorre antes de limites, contagens, paginação e janela de contexto do modelo.
Janela e terminal usam a mesma leitura; exportação/auditoria não filtram execuções.

O ledger distingue `(executionID, callID)` e agrupa `(executionID, iteration)`;
a profundidade da cadeia ordena bases antes da execução selecionada. Identidades
opacas não são concatenadas para deduplicação. Hidratação preserva `LedgerID`
até a sumarização; registros novos sem vínculo de mensagem não recebem associação
por heurística de iteração. `get_messages` por ID de resposta preservada consulta
aquela execução, enquanto o ID da pergunta expande a seleção atual. Ambos usam
a mesma seleção de cadeia, com autorização por usuário.

Evidências: `TestExecutionSelectionRetryAndContinuationBeforeLimits`,
`TestExecutionSelectionLegacyBaseAndUnavailableBase`,
`TestExecutionSelectionKeepsCallsDistinctAcrossContinuations`,
`TestGetMessagesHistoricalExecutionDoesNotHydrateCurrentTools`,
`TestSummarizationExecutionIdentitySurvivesRepeatedCallIDs` e
`TestTimelineExecutionSelectionMatchesWindowAndTerminal`.
As fixtures de leitores aplicam as migrações produtivas 41/44; não mantêm DDL
paralelo nem adicionam fallback de schema ausente ao código de produção.
O CI identificou duas fixtures de atividade/cronologia ACP ainda sem esses
metadados; ambas passam a aplicar as mesmas migrações. A compilação do pacote
agent foi validada localmente, sem executar ACP; a execução fica no CI.

Desempenho: a seleção do ledger é relacionada uma vez por `JOIN`; a janela
sem âncora calcula total e página na mesma consulta (`COUNT(*) OVER ()`). Não há
cache de conteúdo nem modo alternativo por heurística. Medianas finais de cinco
amostras de 20 operações: 100 mensagens 4,134 ms / 805.094 B; 500 mensagens
10,150 ms / 1.755.961 B; 1.000 mensagens 13,443 ms / 1.796.902 B. A confirmação
isolada de 1.000 variou de 13,208 a 13,636 ms. Tempo e B/op ficam no orçamento
original de +20%; payload permanece 37.262 / 88.881 / 88.882 bytes, sem aumento
neste recorte. A execução agregada teve dispersão em 1.000 (13,385–30,596 ms);
a comparação do pai no mesmo ambiente também apresentou dispersão tardia.
Registrar ambas, sem tratar a melhor amostra como resultado. A implementação
inicial excedia o orçamento em 100; os números acima são após reduzir as consultas.

Este recorte ainda **não ativa escritores com proveniência**. Antes da ativação,
a invalidação de resumos deve abranger qualquer resposta substituída, mesmo quando
o boundary do resumo pertence a um turno posterior. Lifecycle, export/import,
associação explícita de todos os produtores e composição live/persistida ainda
são pendências. A ordem final de segmentos em continuações com origens mistas
precisa de prova integrada no recorte de composição; a projeção SQL de âncora
por si só não comprova essa ordem. Lotes, inscrições e cutover visual continuam
posteriores. Não reportar a fase 2 como concluída.

### Recorte: itens compartilhados e proveniência do streaming (2026-10-31)

`TimelineItem` amplia a projeção de resposta existente para mensagens independentes.
A janela produtiva materializa itens na ordem SQL e seu adaptador legado passa a
consumi-los diretamente: não reagrupar mensagens, reordenar nem selecionar outro
representante nesse adaptador. Leitura de turno e janela compartilham segmentos,
IDs de mensagens, escopo e chave de posição com timestamp SQLite exato.
A chave interna não aloca codificação opaca que o adaptador antigo não usa;
a codificação pertence à futura borda wire. O
representante nullable continua explícito; a compatibilidade visual fica na borda.
`CommitContent` exige o ID retornado pelo writer. O snapshot de cada stream informa
esse vínculo e se seus bytes continuam confirmados; deltas posteriores retiram a
confirmação, e uma nova geração de transporte não herda o vínculo por texto igual.

Evidências: `TestTimelineItemsShareWindowAndTerminalProjection`,
`TestTimelineItemsPreserveNullRepresentativeAtLegacyBoundary`,
`TestTimelineItemPositionPreservesSQLitePrecision`,
`TestTimelineItemsRejectMissingMaterialization` e
`TestTimelineContentAcknowledgementKeepsPersistedIdentity`.
Este recorte ainda não publica DTO wire, não inscreve janelas e não troca o
consumidor frontend. A composição live/persistida, resposta sem mensagem na
paginação, lotes, recuperação incremental e migração visual continuam pendentes.
Não renomeia a revisão interna ou o contador do storage para sequence wire.

Medição deste recorte: a primeira implementação excedeu o orçamento de
alocações; foi corrigida antes do push, retirando a codificação antecipada e a
cópia de ordenação para turno com uma mensagem. A rodada final 100/500/1.000
teve medianas 3,751/9,932/17,408 ms; a última fixture variou de 13,549 a
23,045 ms. Repetição isolada de cinco amostras de 20 operações confirmou
13,508 ms para 1.000 (13,164–14,061). Registrar a dispersão, sem escolher a
melhor amostra. As medianas de alocação foram 770.479/1.693.573/1.693.625 B/op
(último valor da repetição isolada), abaixo do limite histórico de +20%; o
payload legado permanece 37.262/88.881/88.882 bytes. A medição isolada final
fica dentro do orçamento de tempo, sem alegação de melhoria de UI.


### Recorte: barreira da janela produtiva (2026-10-31)

O controller de conversas recebe `Service.ReadTimelineWindow` no wiring do App.
Sem leitor explícito, a operação retorna erro; não existe fallback de consulta
direta fora da barreira. As fixtures de janela também usam o coordenador.
A abertura/paginação passa pela mesma barreira por usuário/conversa usada por
admissão, deltas, commits e recuperação do turno. A consulta continua transacional
e autorizada pelo leitor compartilhado. Falha não retorna memória nem altera a
execução; fatos de turnos presentes na página desvinculam uma execução que o banco
já não reconhece. Ausência em outra página não equivale a exclusão. Os bytes
recebidos permanecem recuperáveis, sem aceitar novos callbacks do vínculo antigo.

`TestWindowRecoverySerializesDeltasAndPreservesOffPageExecution`,
`TestWindowRecoveryFailureDoesNotChangeExecution` e
`TestWindowRecoveryUsesAuthorizedTransactionalReader` cobrem esses contratos.
`TurnIDs` é metadado interno da leitura, não campo novo no payload da janela.
A leitura de turno também deixa de montar `Nodes`: após o adaptador terminal
consumir `Response`, essa árvore era calculada e descartada em produção. As
provas de snapshot, cronologia, escopo e paridade agora verificam o patch ou a
projeção consumidos em produção, sem manter trabalho runtime só para fixtures.
Não há SQL por delta, nova tabela nem reconstrução de mensagens no frontend.

Medição local sequencial, cinco amostras de 20 operações na fixture
`BenchmarkConversationMessageWindowBaseline`, resultado de tool 1 KiB:
100/500/1.000 mensagens. Pai: 3,834/9,919/13,531 ms e
837.098/1.850.400/1.929.640 B/op. Coordenado: 3,804/10,015/13,539 ms e
830.000/1.868.543/1.892.318 B/op. Payload igual nos dois:
37.262/88.881/88.882 bytes (exceção já documentada da fase 2).
O incremento de tempo contra o pai fica abaixo de 1%; tempo e B/op coordenados
ficam dentro de +20% da baseline histórica. Uma amostra preliminar sob condições
diferentes deu 4,840 ms para 100 mensagens; a comparação sequencial posterior
substitui essa amostra, não é evidência de ganho por remoção de trabalho.

Validação: build, vet, lint incremental e testes direcionados de chat, agent,
controller e janelas App passaram, sem executar ACP. Frontend idêntico ao #974:
reutilizada validação da mesma árvore (484 arquivos/5.887 testes, TypeScript,
ESLint e Stylelint; 31 arquivos ACP excluídos). Não houve mudança de bindings.

Este recorte coordena a leitura persistida existente; não entrega ainda janela
wire com overlay live, inscrição, cursor opaco ou replay. Esses itens, a emissão
por lotes e o cutover frontend seguem pendentes; fase 2 permanece In Progress.

### Recorte: segmentos de recuperação (2026-10-31)

`LiveStreamSnapshot` usa `ResponseSegment`, removendo `LiveFragment` e o formato
paralelo de pares texto/raciocínio. Snapshots omitem segmentos vazios e conservam
bytes, cortes e ordem das iterações. IDs incluem execução, iteração, geração de
transporte, corte e tipo: append preserva identidade, reinício explícito troca
segmentos sem trocar `itemId`. O teste
`TestLiveProjectionTypedSegmentsDoNotReuseTransportIdentity` comprova essas regras.

A confirmação persistida continua substituindo a origem por referências do banco;
a decisão de 2026-11-05 preserva os IDs de apresentação já publicados. A fonte
persistida e a identidade visual são contratos distintos; confirmação não é reset. Este modelo é interno,
não anuncia `revision` como sequência wire nem acrescenta um novo evento paralelo.
Lotes, inscrições e cutover permanecem pendentes; a fase 2 continua parcial.

### Recorte: adaptador terminal da resposta (2026-10-31)

O patch terminal passa a consumir `PersistedResponse.TerminalPatch`, eliminando
seleção de nós e conversão de segmentos no serviço de execução. Janela e terminal
consomem os segmentos da mesma projeção. Um representante explicitamente nulo não
é substituído por uma mensagem intermediária no terminal: o adaptador legado de
janela ainda pode apresentá-la, mas não comprova conclusão nem persistência final.
`TestPersistedResponseTerminalRefusesNullRepresentative` cobre essa separação.

Este recorte não conclui a fase 2: faltam composição live unificada, janelas sob
barreira, lotes/inscrições wire e migração dos consumidores. Não altera o payload
de janela nem acrescenta SQL por delta. Testes ACP permanecem excluídos localmente.

A projeção de resposta expõe `canResumeAfterOutputLimit` quando a cadeia selecionada permite a continuação explícita por limite de saída (AEP-0064). O frontend aceita essa indicação mesmo quando o representante está vazio.

## Resumo

A elegibilidade de **Continuar resposta** após um reinício inclui o campo
opcional `metadata.canResumeTools`. O backend o calcula a partir da cadeia
selecionada e das invocações persistidas no snapshot. A interface pode oferecer
a ação mesmo antes de haver texto. A admissão revalida a base na transação do
retry conforme o AEP-0064. O campo não autoriza executar uma ferramenta.


Unificar a representação da conversa entregue pelo backend para abertura,
paginação, streaming e conclusão. O frontend aplica atualizações e apresenta
itens; não reconstrói a identidade, a ordem ou a composição conversacional.
A migração deve reduzir estados inconsistentes possíveis e remover mecanismos
substituídos, sem manter duas arquiteturas de chat em paralelo.

Este AEP propõe a direção e os critérios de entrega. Não altera o contrato em
produção nem autoriza a remoção imediata de fallbacks. A fase 1 fecha o schema
wire e as decisões de persistência antes da implementação dependente.

Relaciona-se às AEPs [0040](0040-backend-driven-messaging.md),
[0057](0057-chat-session-identity.md), [0059](0059-long-conversation-performance.md),
[0064](0064-streaming-recovery-explicito.md) e
[0104](0104-tool-invocations-como-ledger-canonico.md).
Os contratos vigentes continuam valendo até a entrega de cada recorte. Seus
status globais não são alterados por esta proposta.

## Motivação

A investigação identificou responsabilidades repetidas:

- A janela recebe nós consolidados no backend, enquanto o streaming monta
  segmentos, ferramentas e continuação em `chatEventController.ts`.
- `chat:messages_ready` entrega ID e texto, mas a UI atribui horário local.
- `sortTimelineNodes` compara índices quando ambos existem e horários nos
  demais pares. Esse comparador admite relações não transitivas.
- A chave visual pode passar de `message:<id>` para `turn:<turnId>` quando o
  turno chega depois; a recuperação de foco usa posição no array.
- Timeline, sessão padrão e superfícies mantêm representações de mensagens
  que exigem combinação e espelhamento. Flags de paginação também se repetem.
- O terminal pode chegar sem `turnPatch` se sua montagem falhar. A preservação
  local atende a uma falha real e não pode ser removida sem substituição.

Referências: `frontend/src/services/chatSessionRegistry.ts`,
`frontend/src/services/chatEventController.ts`, `frontend/src/store/chatStore.ts`,
`frontend/src/components/chat/MessageList.tsx`, `internal/core/ports/chat_events.go`
e `internal/agent/service.go`.

### Evidências e limites

Experimentos exploratórios em 30/10/2026, sobre o checkout de investigação
baseado em `2da2160a7` (com alterações locais preexistentes em bindings e Go):

- O ordenador produtivo coloca resposta de timestamp 150 antes da pergunta
  com timestamp local 200.
- A(index=0,time=300), B(index=1,time=100), C(sem índice,time=200) produzem
  A<B, B<C e C<A nas comparações par a par.
- No jsdom, `MessageList` real com conteúdo do nó substituído por uma div
  focável perde foco ao trocar a chave, sem `focusout` artificial. Com turno
  definido desde a criação, o mesmo elemento e foco são preservados.

São reproduções de mecanismos, não diagnóstico confirmado de uma sessão real.
Os scripts exploratórios ficaram fora do versionamento; a fase 1 deve converter
as reproduções em fixtures versionadas, executadas sobre uma base limpa.
325 testes frontend focados existentes passaram; testes Go direcionados de
consolidação e janela também. Isso não equivale a cobertura integrada completa.

O benchmark existente `BenchmarkConversationMessageWindowBaseline`, executado
com `-benchtime=1x`, resultado de tool de 1 KiB e 100/500/1000 mensagens, mediu
respectivamente 4,46/8,94/11,41 ms e 33.212/79.161/79.162 bytes de janela.
São amostras exploratórias de SQLite, projeção e serialização, sem orçamento
estatístico, renderização ou extrapolação para mídia pesada.

Correção da investigação: `BuildMessageNodes` preserva a ordem recebida;
`BuildTimelineMessageNodes` não reordena a janela pela mensagem representante.
Não há evidência para reescrever o armazenamento apenas por custo da consulta.

## Decisões

### 1. Item conversacional explícito

O backend fornece identidade estável do item, vínculo com pergunta/turno,
ordenação, estado e segmentos identificados. O ID da mensagem persistida é
uma referência para operações e não determina a identidade visual do turno.
A resposta não pode anteceder sua pergunta. A ordenação deve ser total e
consistente entre páginas, eventos e reload; relógio local não participa dela.

A identidade existe antes do primeiro evento materializável. Eventos de
preparação sem item não criam mensagens. Retry/continuação mantêm as identidades
conversacionais aplicáveis, mas distinguem tentativa/execução para impedir que
terminais antigos afetem a execução atual (AEP-0064).

### 2. Uma projeção para snapshot, deltas e terminal

Backend é responsável por composição de texto, reasoning, referências leves
às invocações e continuação. A UI não detecta texto já representado para montar
cronologia. Janela e terminal usam o mesmo contrato de item; deltas identificam
o item e segmento que atualizam.

Preservar coalescing e aplicação por frame. Não reenviar conteúdo acumulado por
token, reconsultar SQLite a cada delta nem recarregar a conversa inteira após
tools. A projeção incremental deve ter custo proporcional à mudança; o reload
reconstrói a mesma estrutura a partir das fontes persistidas.

Tools permanecem exclusivamente em `tool_invocations`, com detalhes lazy/batch
(AEP-0104). A projeção não cria outro ledger nem copia resultados integrais.

### 3. Precedência e recuperação fazem parte do protocolo

Definir na fase 1 época/revisão, sequência e regras para repetição, lacuna,
snapshot antigo, exclusão e eventos atrasados. Uma consulta iniciada antes do
terminal não pode desfazer a conclusão ao retornar depois. Recriar uma conversa
ou trocar usuário/sessão não reaproveita estado de outra identidade.

`chat_message_revisions` já protege comandos com revisão opaca. Avaliar seu
reuso sem tratá-la como contador ordenável ou expor tokens de autorização como
versões públicas. Revisão de item, revisão da janela e identidade da execução
têm finalidades distintas; o schema deve explicitar a relação entre elas.

Se persistência ou projeção terminal falhar, o backend informa estado e
recuperação explícitos. Preservar conteúdo já entregue, distinguir memória de
durabilidade e não declarar sucesso falso. Retomada após reinício precisa ter
resultado definido; conteúdo não persistido não pode ser prometido como
recuperável. Só remover `preserveReceivedSegments` e caminhos equivalentes
após comprovar o substituto em erro/cancelamento/falha do patch.

### 4. Frontend apresenta e mantém estado de interação

Um índice de itens por conversa, com cada superfície recebendo do backend uma
lista de IDs na ordem canônica, sem reordená-la localmente.
Foco, modo de leitura, expansão, edição, scroll e rascunho permanecem locais à
superfície; não migram ao backend. Dados conversacionais não são espelhados em
árvores independentes por sessão. Política de cache deve limitar retenção sem
expulsar itens em uso; fechar superfícies deve ter efeito verificável na memória.

Conclusão atualiza o mesmo item e preserva seu componente. Revisar também a
mudança de estrutura DOM ao ativar virtualização, elementos internos focados e
conteúdo em leitura. Usar identidade lógica para recuperação inevitável;
conservar saídas intencionais para input/modal/outra superfície. Um item em
leitura/foco deve permanecer materializado enquanto necessário.

### 5. Persistência acompanha o produto, sem remodelagem especulativa

`chat_messages` tem consumidores reais para conteúdo, reasoning, tokens,
modelo, origem, fixação e relações. Não remover campos por aparência de legado.
Separar conceitualmente mensagem, turno/tentativa, anexo e projeção; decidir as
tabelas e constraints na fase 1 com os escritores e importadores inventariados.
Não há decisão antecipada de materializar uma tabela de timeline.

O caminho de áudio recebido pode persistir o mesmo base64 em `media` e `audio`;
a janela busca registros completos antes de omitir áudio do DTO. Evoluir para
conteúdo de anexo único, com papéis explícitos (recebido/gerado), metadados leves
e leitura sob demanda. Preservar TTS, STT, contexto multimodal, exportação e
importação; migrar com verificação de integridade e recuperação documentada.

`parent_id` tem leitores, importação, exclusão de descendentes e API pública;
a ausência de chamada UI não autoriza removê-lo. Inventariar o uso efetivo e
propor eventual depreciação separada. Tokens acumulados e ocupação de contexto
não são intercambiáveis. Ownership continua ancorado na conversa e validado em
toda consulta, evento e cache.

### 6. Migração finita e compatibilidade

Não criar outro SendMessage/RetryMessage. Inventariar Wails, eventos, canais,
ACP, CLI/HTTP quando aplicável, tools de histórico, speech, exportação/importação
e consumidores de contexto. Atualizar schemas e regenerar bindings; payloads
de eventos seguem interfaces próprias, conforme AGENTS.md.

Adaptadores temporários só nas fronteiras, com consumidores e condição de
remoção listados. Nunca executar duas reduções autoritativas concorrentes.
Cada PR declara o que substitui e remove. Atualizar AEPs relacionados quando o
contrato mudar e docs/content no mesmo PR de comportamento visível.

## Fases

### Fase 1 — Contrato e provas versionadas

- [x] Inventariar produtores, consumidores e escritores de cada campo relevante (adendo abaixo).
- [x] Versionar reproduções de ordem/foco e fixtures de paridade entre eventos e reload (seção Provas).
- [x] Fechar DTOs, ordenação/cursor, precedência, tentativas e recuperação de falhas (adendo wire v1).
- [x] Decidir persistência, constraints, upgrade/import e política de cache (adendo de armazenamento).
- [x] Fixar ambiente e medir baseline repetido; definir limites de regressão antes de alterar código (seção Medição).

Saída: adendo deste AEP com decisões fechadas e testes de contrato. Dependências
não resolvidas bloqueiam os recortes correspondentes, não são fallbacks implícitos.

### Fase 2 — Projeção canônica no backend

- [x] Produzir item estável antes de streaming; projetar segmentos incrementalmente. Evidências na auditoria consolidada e nos recortes acima.
- [x] Unificar janela e terminal e implementar precedência/recuperação acordadas. Evidências na auditoria consolidada e nos recortes acima.
- [x] Cobrir sucesso, tools locais/nativas/ACP, erro, retry, continuação e cancelamento. Evidências na auditoria consolidada e nos recortes acima.

Saída: contrato backend testado e adaptadores temporários identificados.

Primeiro recorte da fase 2: identidade aditiva na fronteira atual. `itemId`
passa a acompanhar os nós consolidados de histórico, `chat:messages_ready`
(pergunta), `chat:stream`, `chat:done` e o envelope `turnPatch` (resposta).
Uma única regra backend distingue `message:<id>` de `turn:<userId>`. Trocar a
mensagem representante, repetir ou terminar uma execução não troca o item.
Terminais operacionais anteriores à existência de turno omitem itemId; não
inventam mensagem local nem usam o ID de uma mensagem assistant como fallback.

Adaptadores temporários: `MessageNode`, `TurnPatchEvent` e os eventos atuais
transportam a identidade que será usada por `TimelineItem`. As interfaces de
eventos e bindings refletem o campo, mas a UI ainda não o usa como chave. Retirar
esses adaptadores no cutover da fase 3, após consumidores Wails/CLI/canais
migrarem. Não há nova store, reducer ou fluxo de envio neste recorte.

Evidências: testes de timeline preservam itemId quando muda o representante e
mantêm mensagens legadas independentes; handlers verificam primeiro delta e
retry; terminal compara identidade com janela e preserva-a mesmo se persistência
ou patch falhar. O evento da pergunta só publica sua identidade após commit.
Testes ACP locais permanecem suspensos por solicitação do mantenedor.

Revisão remota deste recorte: os segmentos preservam IDs de invocação e de chamada do provedor; teste com SQLite verifica patch → consulta dos detalhes sem colisão entre IDs distintos. O cache frontend preserva as mesmas referências na consulta e na invalidação, com regressão de entradas independentes. Além disso, o patch seleciona o nó por itemId de resposta,
nunca por posição na lista. Uma pergunta legada com turn_id igual ao próprio ID
continua independente e, sozinha, não produz patch de resposta. IDs não vazios
mantêm seus bytes originais na identidade, agrupamento e hidratação de tools;
`u` e ` u ` não podem colidir. O helper de placeholder também preserva o turno ao criar/reutilizar a resposta; regressão SQLite compara persistência, retry e identidade da projeção. Regressões cobrem ambos os casos.

Limite deste recorte: a preservação de IDs acima vale para identidade aditiva,
placeholder, projeção e consulta/cache de detalhes, não para toda a aplicação.
A escrita/validação do ledger (`toolinvocations/lifecycle.go`, `repository.go`)
ainda normaliza IDs; os testes SQLite provam leitura fiel de registros existentes,
não preservação global ao criar invocações. Associação de tools, lifecycle/cleanup
(`agent/service.go`, `chat/timeline.go`, `database/message_repository.go`),
prefill/finalização de messageId e alvo de contexto ainda possuem normalizações
legadas. `chatEventHub.ts` e `chatSessionRegistry.ts` continuam normalizando turnId
até o cutover. Auditar e tratar essas fronteiras em recorte dedicado das fases 2–3
antes de prometer preservação global de IDs opacos; não é uma migração global neste PR.
Validação local do recorte: build/vet, ports/chat/events e seleção explícita
dos handlers/terminais de agent e das projeções de toolinvocations passaram sem executar ACP. TypeScript, ESLint,
Stylelint (avisos preexistentes) e 6.848 testes Vitest em 515 arquivos passaram.
Bindings regenerados com Wails 2.15.0, a versão do go.mod. Lint Go local 2.15.0
mantém 12 ocorrências fora do diff; análise contra a base 977a950cc tem zero novas.

Benchmark isolado no mesmo ambiente da fase 1, cinco amostras de 20 operações:
medianas de 3,568 / 9,299 / 12,324 ms para 100/500/1.000 mensagens; memória de
710.935 / 1.637.854 / 1.636.750 B/op. Não interpretar variações de tempo como
ganho causado por identidade: não houve otimização da consulta. Payload de
37.262 / 88.881 / 88.882 bytes, acréscimo de 4.050 / 9.720 / 9.720 bytes
(aproximadamente 12,2%) sobre a baseline. Tempo e B/op ficam dentro de +20%.

Exceção de payload limitada a este adaptador de migração: o itemId precisa
conviver com message.id, turnId e originalIndex enquanto a UI antiga consome
esses campos. O aumento é linear nos no máximo 240 itens e não inclui conteúdo
pesado, consultas ou eventos novos. Evitar o campo obrigaria o frontend a
continuar reconstruindo a identidade; remover campos antigos agora quebraria
consumidores. No cutover da fase 3, retirar o envelope legado e medir de novo;
esta exceção não relaxa o orçamento geral de +10% para o DTO final.

Segundo recorte da fase 2 ([issue #962](https://github.com/inclunet/assistente/issues/962)):
leitura de resultados para `get_messages` e sumarização preserva IDs de mensagem,
turno, chamada e invocação, inclusive ao deduplicar tentativas e associar resultados
à mensagem assistant. Espaços só detectam entrada vazia; não alteram identidades.
A hidratação reutiliza a deduplicação de IDs existente antes de separar lotes,
sem novo normalizador, ledger ou fallback. Conteúdo e permissões continuam nos
mesmos caminhos. Não há migração de banco, novo evento ou consulta por token.

Regressões SQLite: `TestHydrationPreservesOpaqueIDsAndRetryIsolation` cobre turnos,
chamadas, retry com timestamps invertidos, repetição entre lotes e isolamento de
usuário; `TestGetMessagesPreservesOpaqueMessageTurnCallAndLedgerIDs` percorre a
ferramenta pública; `TestSummarizationPreservesOpaqueIDsFromLedgerToPrompt` percorre
consulta, vínculo de mensagem, prompt e contagem sem duplicação. Este recorte
fecha a fronteira de leitura da issue #962; normalizações na escrita do ledger,
lifecycle/cleanup e consumidores visuais antigos continuam pendentes conforme
os limites acima. Não conclui a projeção incremental nem a fase 2.
Pendências da fase 2: projeção incremental de segmentos, sequência/época,
cursores, inscrições de janela e recuperação unificada da projeção. As caixas acima permanecem abertas; este recorte não corrige sozinho
ordenação ou foco da UI e não conclui a fase 2.

Terceiro recorte da fase 2: migração v41 (aguarda a conclusão da v19, inclusive
adoção de usuário no upgrade 0.1.9) e repositório transacional de
`chat_turns`/`chat_turn_attempts`, sem duplicar texto, usage ou ferramentas.
O backfill em lotes reutiliza a seleção legada de representante, preserva IDs
opacos e registra `historical_unknown`/`legacy`; não inventa tentativas nem
converte presença de texto ou tokens em evidência de sucesso. Vínculos de
resposta incompatíveis ficam sem representante; mensagens originais são
preservadas. Perguntas órfãs de conversa ficam fora dos novos metadados, com
contagem registrada, sem bloquear a abertura nem apagar o histórico. Backup consistente com manifesto SHA-256 precede a transação de
DDL, constraints e backfill; falha reverte toda a nova estrutura.

O repositório gera executionId no backend, admite uma tentativa ativa por
turno e rejeita terminais de execuções anteriores. Retry/continue preservam
o turno. Finalização pode compartilhar a transação do chamador que grava
resposta/usage. Recuperação marca tentativas interrompidas por reinício,
limitada ao usuário; sua chamada deve anteceder a admissão dos workers.

O terceiro recorte preparou o armazenamento sem ativá-lo. A integração abaixo
reconcilia o intervalo entre a migração e sua ativação antes de usar os vínculos.

Evidências: `chat_turn_repository_test.go` cobre concorrência, terminal
atrasado, escopo por usuário, constraints, rollback junto da resposta,
recuperação, cascata, lotes, idempotência, backup restaurável e rollback de
schema. `TestPublishedRelease*` verifica upgrades das fixtures publicadas e
reabertura. Testes ACP locais permanecem excluídos por orientação do mantenedor.

Quarto recorte da fase 2: lifecycle integrado ao único pipeline de envio.

- [x] Admitir tentativa após confirmar a pergunta e antes de preparar a resposta;
  retry/continue ganham executionId, recovery de transporte preserva a tentativa.
- [x] Criar/reutilizar response_message_id explícito em transação vinculada à tentativa ativa;
  continuação lê esse ID exato, sem selecionar o primeiro assistant nem normalizá-lo.
- [x] Confirmar resposta, reasoning, usage e terminal atomicamente; rejeitar gravações
  parciais e terminais antigos por executionId antes de tocar no conteúdo.
- [x] Encerrar erros de preparação/provider, cancelamento, limites e panic; garantir
  chat:done mesmo se TTS/notificação falhar após um commit confirmado.
- [x] Recuperar tentativas sem lease vivo antes dos workers e reconciliar
  legados sem tentativas; retry/continue também reconciliam esse subconjunto.
  Em SQLite WAL a reconciliação começa por uma leitura que admite outros
  escritores. Se a promoção de uma fotografia antiga para escrita falhar por
  contenção, a transação reinicia com reserva de escrita e retentativa limitada.
  `TestChatTurnStartupReconciliationWithConcurrentWriter` intercala uma escrita
  de outra conexão tanto num banco canônico quanto na presença de legado.
- [x] Importar mensagens e metadados juntos, com origem imported e estado
  historical_unknown, sem restaurar execuções ou inferir sucesso pelo texto.

Falha de persistência publica erro sem patch obsoleto. Se o terminal também não
puder ser salvo, o Service retém apenas a chave usuário/conversa/turno e executionId
que ele encerrou localmente. Antes de novo BeginTurn, confirma failed/persistence_error
para essa execução por CAS. Erro mantém a pendência e impede nova admissão; stale
remove a pendência sem alterar execução posterior. Não recupera execução viva por
relógio ou pelo conteúdo. Reinício usa a recuperação persistente já definida.

Evidências: `TestTurnExecution*` verifica atomicidade, writes atrasados, reconciliação
e recuperação no boot; `TestTurnRuntime*` usa SQLite real para recovery de transporte,
retry, cancelamento, falhas de placeholder/gravação/terminal, ID opaco, provider sem
terminal e panic pós-commit; `TestImportConversationCreatesHistoricalTurnAtomically`
prova importação com rollback. Fixtures isoladas de handlers recebem TurnStore
explícito; produção exige o repositório real. Nenhum teste ACP local foi executado.

Revisão remota deste recorte: a reserva desktop não exclui CLI (AEP-0111).
Cada worker adquire lease nativo de executionId antes da admissão no banco e o
mantém até terminar seus writes e liberar a execução. Startup só recupera uma
tentativa cujo lease consiga adquirir, confirmando o terminal por CAS; posse
ocupada preserva a tentativa viva, independentemente da superfície. Não inferir
morte por PID, tempo ou disponibilidade do lock desktop. A migração v42 adiciona somente lease_path à tentativa. Sidecars privados e
estáveis ficam junto do banco; o endereço absoluto é gravado antes de publicar
active_execution_id. Recuperação abre exatamente esse endereço, inclusive com
cache/ambiente divergentes. Desktop e CLI podem abrir o mesmo caminho canônico simultaneamente. Se outro hardlink nomeia o mesmo arquivo, sua abertura aguarda o fechamento dos participantes por ação do usuário: a tentativa concorrente retorna erro antes de abrir o SQLite. O registro persistente por identidade física, no diretório privado da conta do sistema, preserva o último nome. Na troca de nome, um WAL ou journal pendente é recuperado pelo caminho anterior antes de admitir o novo. Arquivo anterior indisponível com journal pendente exige recuperação pelo caminho registrado. Essa garantia começa na primeira abertura instrumentada; um arquivo legado com WAL deve ser aberto primeiro pelo nome usado pela aplicação anterior. Evidências: `TestSQLiteAliasRespeitaPosseDoPool`, `TestSQLiteAliasMesmoCaminhoConcorrente` e `TestSQLiteAliasRecuperaCommitAposQueda`. O recovery de execução não recria arquivo
ausente como prova de morte. Controle ilegível preserva a tentativa ativa, registra
diagnóstico e não bloqueia a recuperação das demais nem o startup. A ação de
operação é encerrar todas as interfaces e restaurar cópia consistente da pasta
de dados (banco e controles); não oferecer encerramento forçado sem prova de posse.
Recusas comprovadas antes do INSERT removem o sidecar ainda não admitido; falhas
de armazenamento/COMMIT preservam-no porque o resultado pode ser ambíguo.
Não são conteúdo nem executáveis. Cópia/movimentação
de banco ativo entre máquinas/usuários e remoção externa dos sidecars não são
prova suportada de encerramento. V41/v42 pendentes bloqueiam o
envio antes de gravar a pergunta, mantendo login/adoção disponíveis para concluir
o upgrade no próximo boot. `TestTurnRuntimeStartupPreservesLiveCLIAndRecoversReleasedExecution`,
`TestExecutionLeaseExcludesAnotherOwnerUntilReleased` e
`TestSendMessageRejectsPendingTurnMigrationBeforeWriting` verificam essas fronteiras.
Reconciliação não atualiza representante inalterado; a leitura legada em lotes
continua necessária para detectar escritas de versões anteriores após v41. Não
adicionar um segundo checkpoint derivado sem contrato de invalidação.


Limite: a janela e o patch visual ainda usam o contrato legado. Projeção incremental,
época/sequência, recuperação de conteúdo volatile e cutover do frontend permanecem
pendentes; esta entrega não declara corrigidos foco/ordem da UI nem conclui a fase 2.
Não há consulta por delta nem duplicação de conteúdo em chat_turns.

Quinto recorte da fase 2: a migração v43 (dependente da v42) adiciona
`chat_timeline_versions`, sem copiar mensagens ou ferramentas. Cada conversa
possui uma incarnation aleatória e um contador inteiro de alterações persistidas.
O par muda ao excluir/recriar a conversa mesmo com o mesmo ID. Triggers de
mensagens, ledger de chat, catálogo de ferramentas, turnos, tentativas e conversa participam da mesma
transação dos escritores, incluindo SQL direto, importação e speech. Mudanças
de vínculo invalidam origem e destino; updates sem alteração não incrementam.
Cascatas apenas atualizam registros existentes, sem recriar conversas excluídas.

`ReadChatTimelineVersion` autoriza por usuário e exige que o consumidor passe a
mesma transação de leitura dos dados projetados. Ausência de metadado é erro,
não versão zero. O contador não é sequence de eventos, epoch do projetor nem
revisão de comando; deltas voláteis continuam fora dele. Nenhum writer executa
invalidação adicional, nenhuma consulta por token foi adicionada. Migrações que
acrescentem colunas às fontes devem reinstalar os triggers na mesma migração.

Evidências: `TestChatTimelineVersion*` verifica escrita direta, no-op, rollback,
lotes, autorização, lifecycle, mudança de conversa/vínculo nulo, cascatas,
recriação, reinstalação, snapshot WAL e dependência/atomicidade da migração.
`TestTimelineVersionFollowsLedgerProjection` verifica resumos reais após mudar
catálogo ou invocações com conversation_id nulo/divergente; a invalidação segue
também turn_id, com owner, conforme a leitura existente. Um índice parcial por
catálogo limita a busca das referências de chat. Importação real e rollback são
verificados em `TestImportConversationCreatesHistoricalTurnAtomically`. O consumidor da
barreira, DTO com representante nullable e projeção incremental continuam
pendentes. Não ativar seleção por ponteiro no adapter antigo: uma resposta
excluída pode deixar intermediários com representante NULL; o DTO novo deve
preservar esse estado sem eleger outra resposta. Janela e terminal também devem
ler referências/conteúdo consistentemente e não confundir corte de segmentos
com referência inválida.

Medição do quinto recorte: `BenchmarkChatTimelineInvalidation`, Windows/amd64,
mesmo processador/Go da baseline, SQLite em memória, `-benchtime=100x -count=5`.
Medianas sem/com triggers: mensagem de 64 KiB 0,120/0,228 ms e 1.297/1.386 B/op;
update de invocação 0,011/0,182 ms e 1.063/1.303 B/op; catálogo referenciado por
100 conversas/1.000 invocações 0,009/5,404 ms e 1.047/1.241 B/op. São custos
adicionados de escrita, não ganho de desempenho nem medição ponta a ponta. O
catálogo só invalida quando id/nome/display_name/origem mudam; renovar seu
updated_at não propaga invalidação. `TestChatTimelineVersionCatalogUsesReferenceIndexes`
verifica o plano das buscas. O orçamento de janela/DTO final permanece pendente
para o cutover; este microbenchmark não o substitui.

Validação local do quinto recorte: build/vet, lint sem ocorrências novas,
testes selecionados de database e integração real de importação/ledger;
TypeScript/ESLint/Stylelint sem erros e 5.887 testes Vitest em 484 arquivos.
Por restrição do mantenedor, não executar ACP localmente: 31 arquivos frontend
que mencionam ACP também foram excluídos. Review independente local: três
rodadas; dois achados de cobertura na primeira, corrigidos e verificados nas
seguintes, sem pendências na terceira.

Sexto recorte da fase 2: `DBTimelineReader` reúne a leitura produtiva da janela
e do patch terminal. A primeira consulta autoriza a conversa e lê a versão v43;
mensagens, paginação, metadados nullable de turnos, resumos do ledger e contagem
de filhos da janela vêm da mesma transação SQLite. O leitor do ledger recebe o
handle transacional explicitamente, sem voltar ao banco global nem transformar
schema ausente em histórico vazio. A consolidação visual ocorre após encerrar
a transação, sobre os dados capturados; uma única conversão de Summary substitui
as cópias no controller e no serviço do agente.

`ReadTurn` autoriza a pergunta, conversa e escopo dentro do snapshot. Lê somente
esse turno e remove o corte silencioso de 1.000 mensagens, com a mesma completude
do item carregado pela janela. O terminal mantém WithoutCancel + timeout de 3 s
para concluir após cancelar a geração; a janela continua cancelável. O timeout
não é limite de memória: turnos grandes ainda são materializados integralmente;
a projeção incremental permanece necessária. O serviço do agente recebe o leitor
como dependência obrigatória; fakes existem apenas nos testes isolados de handlers.

O snapshot preserva ausência de registro de turno e response_message_id NULL,
sem reeleger um representante persistido. `MessageWindow`/`TurnPatchEvent` seguem
adaptadores antigos; ainda usam a seleção visual legada até o DTO nullable. Os
outros leitores legados de lista/árvore não são novos consumidores deste snapshot.
A versão fica no backend e não amplia o payload Wails.

Limite explícito: esta é consistência de leitura persistida, não a barreira do
projetor com eventos. Uma consulta posterior a um retry captura o estado atual;
não identifica qual execução motivou a consulta. Epoch, sequence, precedência de
terminais atrasados, recuperação volatile e cutover continuam pendentes. Não
prometer correção de foco/ordenação nem fechamento da fase 2 neste recorte.

Evidências: `TestTimelineSnapshotReadsOneCommitAcrossWindowAndTurn` intercala um
commit externo WAL entre versão e consultas e prova ausência de snapshots
híbridos (texto, ferramenta, estado, filhos). Regressões cobrem owner, thread,
metadado ausente, NULL/legado, cancelamento, retry e turno acima de 1.000 mensagens.
`TestTurnRuntimeRecoveryKeepsOneAttemptAndResponse` compara o patch realmente
emitido com a janela. A fixture de benchmark da janela mantém SQLite em memória;
as novas integrações usam InitPath com as migrações reais.

Validação local deste recorte: build, vet, golangci-lint (zero issues), testes
focados de snapshot, janela, runtime, envio e ledger; TypeScript, ESLint,
Stylelint e 5.887 testes frontend em 484 arquivos aprovados. Testes ACP não foram
executados localmente. A primeira execução frontend teve duas falhas sensíveis
a timing no Topbar; o arquivo isolado (122 testes) e a repetição completa com
quatro workers passaram sem alteração de expectativas.

Benchmark comparativo em cinco amostras de 20 iterações, mediana, mesma máquina:
para históricos de 100/500/1.000 mensagens, o tempo foi respectivamente de
3,197/9,013/11,768 ms para 3,553/9,362/12,242 ms (+11,1%/+3,9%/+4,0%).
Alocações passaram de 711.323/1.637.081/1.636.437 B/op para
777.663/1.772.782/1.792.104 B/op (+9,3%/+8,3%/+9,5%). Payloads permaneceram
37.262/88.881/88.882 bytes. Todos dentro do orçamento de 20%. A baseline usa o
commit f21161683 do recorte anterior; a candidata inclui metadados de turno
persistidos no preparo da fixture, fora da medição. O snapshot de turno com mais
de 1.000 mensagens teve mediana de 18,565 ms e 5.133.805 B/op em cinco amostras
de dez iterações, evidenciando a materialização ainda proporcional ao turno.
Revisão local independente: agente review_aep, três rodadas; zero pendências
na rodada final, incluindo conferência das métricas e diff --check.

Sétimo recorte da fase 2: `PersistedResponse` é o modelo interno compartilhado
pelos adaptadores da janela e do terminal. Quando existe `chat_turns`, seu
representante, estado e origem são a autoridade; referência não nula ausente ou
fora de conversa/turno/escopo falha explicitamente. Não há eleição por usage ou
data para substituir o representante persistido. NULL continua NULL mesmo com
mensagens intermediárias restantes. Ausência do registro usa a política legada
e `historical_unknown`, sem inferir sucesso a partir de texto ou tokens.

O motor existente agora produz `ResponseSegment` com identidade derivada de
mensagem/tipo/offset inicial ou da primeira invocação do grupo, usando codificação
inequívoca dos IDs opacos. Texto igual em mensagens diferentes não colide;
crescimento do texto não troca o segmento. Raciocínio é um segmento próprio;
resumos continuam leves e referências do ledger não são IDs do provedor.
A projeção mantém segmentos até para uma resposta simples. O adaptador antigo
suprime o caso simples e mantém o reasoning no campo antigo da mensagem.

Compatibilidade explícita: `legacyMessage` ainda escolhe uma mensagem para
apresentar quando o representante persistido é NULL, porque `MessageNode` não
admite mensagem nula. Essa escolha não altera o representante, o estado ou os
segmentos da projeção. Leitores antigos de árvore/lista continuam usando a
política histórica. Não há uma segunda montagem de segmentos: ambos os caminhos
usam o mesmo motor, com políticas distintas de seleção e adaptação.

Este modelo não é o DTO wire v1 completo: ordem total de itens/paginação,
representação visual de turno sem mensagens, epoch/sequence/revision, barreira
com eventos, projeção incremental e frontend permanecem pendentes. Janelas
projetam somente respostas materializadas; a leitura de turno preserva metadados
mesmo sem conteúdo. Não inserir respostas fora da janela nem inventar contagens.

Evidências: testes `TestPersistedResponse*` cobrem representante contrário à
heurística, estado explícito, NULL/legado, referências inválidas, IDs estáveis,
reasoning e vínculo opaco com espaços. `TestTimelineSnapshotProjectsSameAuthoritativeResponse`
compara projeção e adaptadores após edição tardia e exclusão do representante,
incluindo janela que contém somente a pergunta. Teste ACP teve somente adaptação
de nomes de campos ao tipo de segmento; não foi executado localmente.

Validação local deste recorte: build/vet, golangci-lint (zero issues), regressões
chat/snapshot/janela/runtime/envio, TypeScript, ESLint e Stylelint aprovados;
5.887 testes frontend em 484 arquivos aprovados, excluindo ACP. Não foi rodada
a suíte Go integral local nem qualquer teste ACP.

Comparação isolada contra o snapshot do PR #968, mesma fixture e binário Go,
cinco amostras de 20 iterações: medianas de tempo para 100/500/1.000 mensagens
3,640/9,470/12,696 ms → 3,674/9,414/12,568 ms (+0,9%/-0,6%/-1,0%).
B/op: 774.978/1.806.732/1.771.229 → 833.128/1.916.088/1.914.372
(+7,5%/+6,1%/+8,1%). Payload idêntico: 37.262/88.881/88.882 bytes.
Contra as alocações da baseline fixa da fase 1, o acumulado fica em
+19,9%/+17,6%/+17,6%: ainda no orçamento, mas o caso de 100 mensagens está
próximo do limite e deve ser acompanhado nos próximos recortes. A exceção de
payload já documentada no primeiro recorte não muda nesta entrega.
Revisão local independente: agente review_aep, quatro rodadas. Um achado de
normalização de IDs foi corrigido com regressão; gate final sem pendências.

Oitavo recorte da fase 2: a janela persistida usa a chave total do adendo
`(anchor.created_at, anchor.id, slot, itemId)`. Respostas usam a pergunta como
âncora, slot 1; mensagens independentes usam a própria identidade, slot 0.
Ordenação ascendente/descendente, contagem antes da âncora e paginação
before/after/around usam a mesma chave, com comparação binária dos IDs. A chave
temporal conserva a representação exata do SQLite, sem conversão ou perda de
nanossegundos ao montar os parâmetros da próxima consulta.

A classificação fica no CTE compartilhado: somente pergunta `user` na mesma
conversa e escopo pode ancorar uma resposta. A própria pergunta nunca participa
do grupo de resposta, mesmo com `turn_id` legado igual ao seu ID. Vínculos
inválidos são itens independentes com diagnóstico estruturado por fatia; a cópia
de mensagem retornada omite esse vínculo para os adaptadores não a reagruparem.
Nenhum reparo é gravado no banco. O teste de vínculo vazio usa o conjunto Unicode
White_Space no SQL e no Go; os bytes de IDs não vazios continuam intactos.

O CTE agrega os membros por item, removendo o ROW_NUMBER que elegia a primeira
mensagem para ordenar a resposta. Mensagens internas continuam buscadas em lote;
a pergunta só vem quando seu item está na janela. Uma âncora inválida/excluída
produz erro explícito mesmo em conversa vazia ou consulta de limite zero. Não
há novo cursor wire ou evento de sincronização neste recorte: a API atual mantém
seu contrato de erro e os limites da janela.

Evidências: `TestTimelineOrder*` verifica todos os limites before/after/around,
âncora intermediária, empates binários, nanossegundos, timestamps invertidos,
pergunta com vínculo próprio, vínculos inválidos/cross-conversa/cross-thread e
âncora excluída. Integração com migrações reais comprova classificação até os nós,
contagem/OriginalIndex, janelas só de pergunta/resposta e ausência de escrita na
leitura. Regressão percorre Unicode White_Space com perguntas realmente existentes
para impedir divergência entre a classificação SQL e a montagem Go.

Limites: este recorte ordena carregamento e paginação persistidos. Streaming ainda
usa eventos/adaptadores anteriores; não declarar corrigida a ordenação em tempo
real ou o foco. Projetor incremental, barreira snapshot/eventos, epoch/sequence,
inscrições/cursors wire e migração do consumidor frontend permanecem pendentes.

Medição isolada deste recorte contra #970, mesma fixture, cinco amostras de
20 iterações: medianas de tempo 100/500/1.000 mensagens
3,862/9,938/13,039 ms → 3,913/10,265/13,620 ms (+1,3%/+3,3%/+4,5%).
B/op: 827.238/1.914.348/1.935.189 → 827.231/1.867.098/1.885.280
(aproximadamente 0%/-2,5%/-2,6%). Payload inalterado: 37.262/88.881/88.882 bytes.
As alocações acumuladas contra a baseline fixa ficam +19,1%/+14,6%/+15,8%,
dentro do orçamento de 20%; o caso de 100 mensagens ainda exige acompanhamento.
Não houve nova consulta por mensagem nem ampliação do payload Wails.

Validação local: build/vet, golangci-lint (zero issues), testes focados de banco,
ordenação, snapshot, janela e runtime aprovados. TypeScript, ESLint, Stylelint
e 5.887 testes frontend em 484 arquivos aprovados. Nenhum teste ACP executado
localmente; suíte Go integral local não executada. Revisor independente
review_aep: três rodadas, achado de divergência Unicode corrigido com regressão;
zero pendências no gate final, incluindo conferência das métricas.

Nono recorte da fase 2: `LiveProjection` recebe comandos diretamente dos
handlers, antes dos timers de IPC, e conserva texto/raciocínio por execução,
iteração e fragmento. O lifecycle instala um binding imutável após admissão no
TurnStore; a factory de handlers agênticos deve implementá-lo. Callbacks de
execuções substituídas, tentativas de transporte anteriores e streams selados
não alteram a projeção. Retry de transporte reinicia explicitamente sua iteração;
retry explícito troca executionId e conserva itemId da pergunta.

A serialização é por usuário/conversa. Não há SQL por delta nem novo timer de
coalescing. O ledger permanece autoridade de ferramentas; o projetor não copia
argumentos/resultados nem cria uma segunda máquina de estados dessas atividades.
IDs `draft:<execution>:<iteration>:<fragment>` identificam fragmentos internos
voláteis; não são IDs persistidos de segmentos nem um novo contrato wire. Seal
aceita a substituição explícita do conteúdo final pelo provider. A revisão interna
não é a sequence do protocolo. A futura hidratação precisa declarar a substituição
dos fragmentos pelo modelo persistido, preservando itemId.

Conclusão distingue confirmação do conteúdo de confirmação apenas do estado.
Panic/retorno sem terminal após chunks conserva conteúdo volatile, mesmo quando
o metadado failed foi salvo. Falha de gravação mantém failed/persistence_error.
Conteúdo concluído e confirmado pode ser descartado após 60 s; ativo/volatile
não expira. Uma tentativa volatile substituída permanece retida por executionId.
O segundo PR deste par entrega leitura/descarte autorizado e barreira com storage;
este primeiro PR não expõe ainda esse conteúdo por RPC nem promete recuperação
visual. Os acumuladores legados permanecem temporariamente até o cutover, sem
terceira cópia consolidada; medir o custo incremental é parte deste recorte.

Evidências: `TestLiveProjection*` cobre callback antigo, retry de transporte e
explícito, segmentos, substituição final, snapshot concorrente, isolamento,
retenção e terminal sem conteúdo confirmado. O runtime real usa as migrações e
prova preservação antes de flush e falha de escrita parcial. Eventos legados
continuam sujeitos ao contrato anterior: a guarda do projetor não torna a emissão
IPC atômica com a troca de execução. Foco, protocolo wire, inscrições e migração
do frontend permanecem pendentes; fase 2 continua In Progress.

Confirmação de parcial/intermediário ocorre explicitamente após a escrita
correspondente, por iteração e bytes exatos; novos deltas invalidam essa confirmação.
Isso permite expirar cancelamentos já salvos sem perder trechos posteriores nem
intermediários cuja gravação falhou. A substituição/descarte de reasoning abrange
o stream inteiro, inclusive após cortes.

Validação local: build/vet e golangci-lint (zero issues); regressões de projeção,
lifecycle real, patches e finalização aprovadas. TypeScript, ESLint e Stylelint
aprovados (2.124 avisos CSS preexistentes), Vitest com 484 arquivos e 5.887 testes
aprovados. Os 31 arquivos frontend relacionados a ACP foram excluídos; nenhum
teste ACP nem a suíte Go integral foram executados localmente. O detector de corrida
local não executou porque o toolchain disponível está sem CGO; CI mantém esse gate.

`BenchmarkLiveProjectionAppend` isolado, cinco amostras de 100 operações, cada
operação criando uma execução e recebendo 1.000 deltas de 18 bytes: mediana
57,868 microssegundos, 84.825 B/op, 35 allocs/op. Isso mede custo incremental do
projetor, não heap retido ou ganho contra o handler. O snapshot, o IPC e o buffer
legado não participam dessa fixture; a duplicação transitória dos acumuladores
continua explícita até a fase 3. Não houve alteração de SQL/payload da janela.
Revisão independente `review_aep`: problemas de confirmação de conteúdo e
substituição de reasoning corrigidos com regressões; gate técnico sem pendências.

Revisão remota adicional: o runner agêntico verifica a propriedade do stream
antes de interpretar o resultado. Rejeição por binding substituído encerra a
iteração, sem converter resultado zero em rodada de ferramentas vazia ou erro
repetível do provider. Regressão cobre OnDone e OnToolCalls atrasados, sem retry
nem segment_done; o resultado selado de um binding válido permanece aceito.

Décimo recorte da fase 2 (PR empilhado sobre o nono): `ReadTurnRecovery`
coordena leitura persistida autorizada e buffers em memória pela mesma barreira
por usuário/conversa. Até a primeira leitura reserva a instância, impedindo que
uma admissão simultânea crie outro projetor. Referências de operações impedem
evicção sem manter o mutex global durante I/O de uma conversa. Admissão,
atribuição da resposta, gravações de conteúdo e commits terminais usam essa
barreira. Setters/finalizadores diretos substituídos foram removidos.

O resultado separa `Persisted`, `Active` e `Retained`. Active exige executionId
e incarnation compatíveis; ausência de active_execution_id no banco não prova
compatibilidade com uma execução terminal. Tentativas retidas não são mescladas
por texto, prefixo ou horário, e representante persistido nulo continua válido.
Leitura recusada por propriedade/exclusão/erro de storage não expõe conteúdo da
memória. A cópia permanece protegida para nova consulta autorizada.

`FinishResponseWithVersion` captura incarnation/revision na própria transação
que grava resposta e estado. O adaptador de patch terminal só usa o persistido
quando há prova positiva da execução e versão exata. Assim, o terminal A não
publica o patch de B, mesmo se B já terminou. Mudança posterior de storage sem
prova de compatibilidade retorna recoveryRequired e inicia nova época interna,
sem repetir a troca para a mesma versão. Isso é conservador: até uma mudança
legítima de outro turno pode exigir ressincronização. A leitura sempre reidrata
o estado persistido atual; não há cache persistido nem SQL por delta. O lifecycle
de startup reutiliza a mesma gravação sem exigir v43 antes da migração; a admissão
de novos envios exige v43 antes de gravar a pergunta.

`DiscardRetainedTurn` endereça usuário/conversa/turno/executionId, autoriza pelo
banco e é idempotente. Recusa execução ativa; uma execução incompatível com o
storage precisa primeiro ser marcada como desvinculada na recuperação para
permitir descarte. Retry conserva conteúdo não confirmado da tentativa anterior,
mas essa retenção não bloqueia o patch de uma nova tentativa confirmada.

Evidências: `TestTurnRecovery*` cobre snapshot/delta, commit/leitura, primeira
leitura/admissão, independência de conversas sob I/O, terminal A/retry B ativo e
concluído, versão externa, mudança de incarnation, falha de autorização, descarte
idempotente e recusa de execução ativa. Integração com SQLite real cobre representante
nulo, exclusão, retenção após término sem gravação, retry, descarte e versão do
commit terminal. Testes de lifecycle/startup e v43 permanecem íntegros.

Limites: essas APIs são internas do backend. O adaptador terminal já usa a leitura
coordenada, mas recuperação visual/descarte ainda não estão expostos por Wails.
O par não entrega protocolo wire, inscrições, cursores ou consumidor frontend.
Eventos legados continuam sem garantia atômica entre verificação e emissão;
correção integral de foco/ordenação permanece dependente do cutover. Fase 2 segue
In Progress; não declarar esses defeitos de UI resolvidos por esta entrega.

Validação do décimo recorte: build/vet, golangci-lint (zero issues), regressões
selecionadas de projeção/recuperação/runtime/finalização/lifecycle/v43 aprovadas.
TypeScript, ESLint e Stylelint aprovados (avisos CSS preexistentes); Vitest com
484 arquivos e 5.887 testes aprovados, excluindo os 31 arquivos relacionados a
ACP. Nenhum teste ACP nem a suíte Go integral foram executados localmente;
detector de corrida fica no CI por indisponibilidade local de CGO.

Benchmark incremental isolado, comparando #972 (7708c31f4) com este recorte,
mesma fixture de 1.000 deltas/18.000 bytes e cinco amostras de 1 s:
medianas 78,225 → 87,899 microssegundos (+12,4%), 84.824 → 84.984 B/op (+0,19%),
35 → 36 allocs/op. A alocação adicional corresponde à liberação da referência
que impede evicção durante I/O. As amostras curtas de 100 operações apresentaram
variação alta e não foram usadas nesta comparação. O benchmark mede admissão
em memória e append, não custo SQL, heap retido ou UI; SQL/payload da janela
persistida não foram alterados. Revisor independente `review_aep`: prova positiva
do terminal e barreira da primeira leitura corrigidas com regressões; gate
final sem pendências, incluindo captura dinâmica de conteúdo não confirmado.


### Fase 3 — Consumidor frontend e remoções

- [x] Migrar para itens e janelas por IDs, preservando isolamento das superfícies. Evidências: consumidor canônico e retirada do compositor descritos acima.
- [x] Retirar chave alternativa e mutadores de reconstrução semântica mantidos apenas por testes. Evidências: `MessageNode.itemId` obrigatório, chaves diretas e regressões canônicas descritas acima.
- [x] Concluir auditoria dos espelhamentos substituídos e confirmar ausência de ordenador híbrido ativo em todos os consumidores. Evidências: metadados/sessões únicos, apresentação por `orderedItemIds`, CLI por janela canônica e regressões descritas acima.
- [x] Unificar ferramentas no resumo do ledger e retirar formato transitório da UI; provar identidade dos detalhes com call IDs reutilizados, conforme evidências acima.
- [x] Unificar corte da janela e eliminar flags derivadas duplicadas. Evidências: metadados canônicos diretos, único carregamento, retirada dos campos do store e prova `ChatSessionContext.window.test.tsx`, descritos acima.
- [x] Preservar identidade DOM/foco/leitura, inclusive no limiar de virtualização. Evidências: `ChatMessage.test.tsx`, `MessageList.focusRetention.test.tsx` e `ChatSessionLiveState.test.tsx`.
- [x] Validar descarte de cache: medição V8 e contagem de instâncias/itens em 105 ciclos de abertura/fechamento/logout, descritas acima.
- [x] Consolidar evidências de consultas concorrentes com eventos na auditoria final. Evidências na auditoria consolidada e nos recortes acima.
- [x] Exercitar pressão acima de 8 MiB com menos de 240 itens na WebView. Evidência: 140 ciclos, cenário de 128 itens oferecidos/101 retidos e descarte após logout, descritos abaixo.

Saída: uma única aplicação do contrato, sem caminho antigo ativo em paralelo.

### Fase 4 — Anexos e recortes de armazenamento

- [x] Remover leitura desnecessária de áudio da janela e do término/recuperação; provas em `window_light_read_test.go` e `turn_light_read_test.go`.
- [x] Unificar anexos e migrar duplicação de áudio com integridade e portabilidade. Evidências: v45/v46 e testes de anexos/round-trip descritos acima.
- [x] Implementar mudanças de anexos aprovadas na fase 1, incluindo retirada das colunas legadas na v46. Vínculos de threads são preservados.

Pode ser PR independente após fechar o contrato de anexos; não bloqueia a
correção inicial de identidade e foco das fases 2–3.

### Fase 5 — Encerramento e evidências

- [x] Remover adaptadores e APIs comprovadamente sem consumidores. Evidências na auditoria consolidada e nos recortes acima.
- [x] Preservar regressões de produto ao substituir testes de mecanismos removidos. Evidências na auditoria consolidada e nos recortes acima.
- [x] Medir consultas, payload, retenção de memória e renders antes/depois. Retenção V8 e renders verificados em 06/11; payload e alocações atendem aos limites históricos em 07/11. Tempo de abertura aprovado em 08/11 com os limites originais; custo da primeira abertura registrado separadamente acima.
- [x] Atualizar documentação de usuário, AEPs afetados e índice com evidências. Evidências na auditoria consolidada e nos recortes acima.

Não apagar ou enfraquecer testes para obter aprovação. Reescrever cobertura de
mecanismos extintos somente mantendo os comportamentos e falhas relevantes.

## Riscos

- Troca de chave, wrapper ou conteúdo interno pode perder foco mesmo com ID estável.
- Projeção incremental e reload podem divergir se usarem regras independentes.
- Revisão mal definida pode rejeitar atualização válida ou ressuscitar item excluído.
- Retirar fallback sem recuperação perde texto em falhas de persistência.
- Cache normalizado sem descarte mantém crescimento de memória.
- Migração de anexos pode quebrar mídia histórica, exportação ou referências.
- Transferir trabalho ao backend sem limites pode aumentar IPC, SQL e latência.

## Critérios de aceitação

- [x] Resposta nunca precede sua pergunta; ordem total é igual em janela, eventos e reload. Evidências na auditoria consolidada acima.
- [x] Conclusão não remonta o item em leitura nem desloca foco intencional. Evidências na auditoria consolidada acima.
- [x] Snapshot antigo, duplicação, lacunas e terminais de outra tentativa têm comportamento testado. Evidências na auditoria consolidada acima.
- [x] Exclusão, troca de usuário/sessão e duas superfícies preservam isolamento. Evidências na auditoria consolidada acima.
- [x] Histórico após reload equivale à projeção persistida dos eventos, inclusive tools e continuação. Evidências na auditoria consolidada acima.
- [x] Erro de persistência/projeção é explícito e não apaga silenciosamente conteúdo recebido. Evidências na auditoria consolidada acima.
- [x] Frontend não infere identidade, ordem, representante ou composição conversacional. Evidências na auditoria consolidada acima.
- [x] Anexos não duplicam áudio recebido nem entram integralmente na janela sem necessidade. Evidências na auditoria consolidada acima.
- [x] Metas de desempenho da fase 1 passam em fixtures reprodutíveis e comparáveis. Medição final de 08/11 acima, com Go 1.27.1 e limites originais; primeira abertura em arquivo qualificada separadamente.
- [x] Não restam adaptadores sem prazo de remoção nem duas fontes autoritativas. Evidências na auditoria consolidada acima.

NVDA não é requisito desta investigação/PR documental, por orientação do
mantenedor. Os critérios de teclado, foco, semântica acessível e leitura
continuam obrigatórios; testes DOM não serão apresentados como validação NVDA.

## Adendo da fase 1 — contrato e inventário (30/10/2026)

Este adendo especifica o alvo das fases 2–4. Os DTOs abaixo ainda não são
bindings produtivos. As provas adicionadas nesta fase não implementam o protocolo.

### Inventário de responsabilidades e consumidores

- Entrada e retry: `internal/core/usecases/send_message.go`,
  `internal/chat/interactor.go`, `internal/chat/handler.go`. Persistem a pergunta,
  resolvem mídia, asseguram placeholder e finalizam a resposta. Manter um único
  pipeline e a fila por conversa; preparar identidade antes de emitir item.
- Streaming direto/agentic: `internal/agent/simple_stream_handler.go`,
  `stream_handler_base.go`, `agentic_loop.go`, `service.go`; ACP:
  `agent_activity.go`. Produzem texto, reasoning, segmentos, tools e terminal.
  Devem alimentar um projetor comum em vez de diferentes montagens da timeline.
- Eventos auxiliares: `internal/events/base_handler.go` e `emitter.go` também
  emitem stream/thinking/erro. Inventário da migração inclui esses caminhos;
  preparação sem mensagem permanece aviso, sem criar item local.
- Persistência e projeção de janela: `internal/database/message_repository.go`,
  `controllers/conversations_controller.go`, `internal/chat/timeline.go`.
  Retornam ordenação/contagem da mesma unidade; retirar inferência de representante
  do consumidor sem perder âncoras internas e autorização por conversa.
- Frontend: `chatEventHub.ts` filtra execução; `chatEventController.ts` monta
  segmentos e continuação; `chatSessionRegistry.ts` e `chatStore.ts` espelham
  árvores/janelas. Substituir a montagem, não duplicar esses caminhos.
- Consumidores laterais: `TokenStatsButton.tsx`, `TokenStatsModal.tsx`,
  `useEditorInlineChatPatch.ts`, `useEditorInlineChat.ts` e os serviços de voz
  dependem de eventos de término/tools. Preservar seus efeitos uma única vez;
  evento de sincronização/reload nunca repete fala, aplicação no editor ou aviso.
- Canais: `internal/messaging/gateway.go`, `notifier.go` e o controller de
  messaging encaminham respostas e limpam callbacks. Não presumir que um novo
  evento visual substitui o notifier; terminal mantém a conclusão operacional
  e a liberação em `OnFinished` do pipeline existente.
- Exposição: `internal/wailsapi/conversations.go` e `speech.go`; controllers
  são fronteira reutilizada pelos transportes. `cmd/asst/chat.go` chama
  SendMessage/GetConversation/CancelStreamingForConversation no App;
  `adapters/cli/emitter.go` consome stream, done, error, segment_done, notice e
  tool events, incluindo espera de término. Migrar esse adaptador junto do
  contrato, preservando stdout incremental e término idempotente. As rotas em
  `internal/httpapi/server.go` expõem autenticação e execução/consulta de comandos
  externos, não um endpoint de snapshot/stream de timeline. A fonte de comando
  `chat` não equivale a transporte de histórico. Não criar envio paralelo nem
  exigir superfície Wails para projetar uma conversa.
- Contexto e sumarização: `internal/chat/history.go`, `media.go`,
  `internal/summarization/service.go`, tools em `internal/tools/history/` e
  estatísticas em `internal/database/token_repository.go` leem mensagens/ledger.
  Não substituir contexto do LLM pela projeção visual nem contar itens como chamadas.
- Importação/exportação: `internal/portability/service.go` escreve diretamente
  mensagens e remapeia relações; deve invalidar a projeção e reconstruir metadados.
  Speech em `internal/speech/service.go` grava áudio posteriormente; pin, edição,
  exclusão e limpeza no repositório também são mutações, não apenas SendMessage.

### Campos persistidos: decisão de retenção

- `id`, `conversation_id`, `role`, `content`: manter. Escrita pelo repositório,
  pipeline e importador; leitura por histórico, contexto, ferramentas e exportação.
- `created_at`: manter imutável durante edição/continuação; usar como dado legado
  de ordenação no backend. `updated_at`: manter para auditoria, nunca como identidade
  ou precedência pública. Imports substitutivos invalidam a época da projeção.
- `turn_id`: manter como vínculo à pergunta; `parent_id`: manter para threads,
  exclusão e importação. Validar mesmo owner/conversa e ciclos; não remover por
  ausência de chamada UI a `AddChildMessage`.
- `reasoning`: manter; handler/repositório gravam, projeção e leitura consomem.
- `prompt_tokens`, `completion_tokens`, `total_tokens`, `cache_read_tokens`,
  `cache_write_tokens`, `cache_miss_tokens`, `model`: manter valores reportados.
  Estatísticas agregadas e ocupação atual são consumidores distintos. Não usar
  `total_tokens > 0` para escolher a identidade da resposta.
- `source`, `pinned`: manter origem e ação persistente de fixação; projeção entrega
  metadados sem inferência visual. Speech não deve invalidar foco ao atualizar áudio.
- `media`, `audio`, `audio_mime_type`: manter compatibilidade até fase 4; migrar
  para anexos com referência única e papéis received/generated. Primeiro áudio
  recebido não será copiado em dois lugares. Contexto e playback resolvem a mesma
  referência; arquivos externos só se houver gestão de ciclo de vida e backup.
- `chat_message_revisions`: manter exclusivamente para comandos/concorrência
  existentes. Seu nonce não vira número de versão nem credencial da timeline.
- `tool_invocations`: continua fonte única técnica. Migração não reintroduz
  `tool_calls`, `tool_call_id` ou mensagens `role=tool` persistidas.

### DTO wire v1 e ordenação

IDs e cursores são strings opacas; inteiros incrementais são strings decimais
para não perder precisão no JavaScript. Todos os retornos são autorizados pelo
usuário/sessão do transporte, nunca pelo owner fornecido no payload.

- `TimelineItem`: `itemId`, `scopeParentId` (omitido na raiz), `turnId`
  (omitido sem turno), `representativeMessageId`, `revision`, `state`,
  `durability`, `segments`, `metadata` (data, papel, fonte, pin, uso e modelo).
  A conversa vem do envelope autorizado. Não repetir `conversationId`, `kind`,
  `replyToItemId` ou `messageIds` no item: identidade e vínculo de turno já são
  determinados pelo backend, e a UI não reconstrói agrupamento nem ordenação.
  `state` ausente significa ausência de estado de execução conhecido;
  `durability` ausente significa `persisted`. Valores não padrão são explícitos.
  Defaults são normalizados uma única vez na borda frontend, igualmente para
  snapshot, evento e recuperação. `metadata.origin` não integra o wire; a
  proveniência permanece no armazenamento e na projeção interna.
- `TimelineSegment`: `segmentId`, `kind` (text/reasoning/tool_invocations),
  `text` ou `invocations` (resumos do ledger); ordem é a posição no array.
  `conclusion: true` identifica os segmentos de texto da conclusão escolhida
  pelo backend, sem lista paralela de IDs. Ausência significa false; mudança
  dessa marca exige substituição do segmento, mesmo quando o texto só cresce.
  Proibido transportar argumentos/resultados integrais de tools nesta projeção.
  Esta simplificação foi aprovada pelo mantenedor em 07/11/2026, mantendo os
  limites históricos de tempo, alocações e payload.
- `TimelineWindow`: `conversationId`, `scopeParentId`, `epoch`, `sequence`,
  `items`, `orderedItemIds`, `totalCount`, `startIndex`, `endIndex`, `hasBefore`,
  `hasAfter`, `beforeCursor`, `afterCursor`. Índices são de itens navegáveis.
- `TimelineUpdate`: `conversationId`, `epoch`, `sequence`, `executionId` quando
  houver execução, `operations`. Operações: item upsert/remove, segment insert/
  append/replace/remove e metadados de contagem. A ordem materializada é entregue
  em patches de janela descritos abaixo; frontend não compara `position` localmente.
- `TimelineSyncRequired`: `conversationId`, nova `epoch`, razão controlada.
  Não remove dados visíveis enquanto sincronização não completar; bloqueia
  aplicação de deltas incompatíveis e sinaliza carregamento/erro de forma acessível.

Janelas parciais têm `windowId` atribuído pelo backend, vinculado à sessão,
superfície, conversa e escopo; fechar superfície cancela essa inscrição. O
backend conhece os IDs materializados e entrega, no mesmo lote, `windowPatches`
endereçados por windowId com splices (índice local, quantidade removida, IDs
inseridos), itens necessários e metadados finais de paginação/contagem. Os
índices são calculados pelo backend e aplicados na ordem do lote. Cada patch
informa a revisão anterior da janela; divergência exige resync dessa janela.
Atualização de conteúdo de item existente não substitui a lista nem seu DOM.

Evento fora da janela atualiza somente itens já presentes no cache compartilhado
e os metadados de contagem/cursores enviados pelo backend. Não insere item sem
patch endereçado, não procura predecessor ausente e não dispara reload. Janela
histórica preserva suas âncoras; janela inscrita em modo followTail recebe os
splices de crescimento/corte. Mudar de modo é comando ao backend. Foco/leitura
fixam IDs via inscrição para impedir corte; fechar libera essa retenção. A
mesma conversa pode ter duas janelas diferentes e uma única sequência: lotes
sem alteração local também avançam essa sequência. Snapshot/paginação atualizam
a inscrição na mesma barreira do projetor. Snapshot não é disparado por cada
token; somente lacuna real, época ou revisão incompatível exige recuperação.

Fixture obrigatória na fase 2: duas superfícies, uma no início do histórico e
outra na cauda, recebem nova pergunta/resposta. A primeira mantém IDs/foco sem
reload e recebe contagem; a segunda recebe inserções ordenadas. Incluir remoção
da âncora, paginação concorrente e fechamento de uma das inscrições.

Identidade: mensagem simples usa `message:<id>`; resposta usa `turn:<userId>`
desde o primeiro evento. `representativeMessageId` pode mudar sem trocar itemId.
Uma mensagem histórica sem turno permanece item message até migração explícita,
que inicia nova época; não se promove silenciosamente durante streaming.

Ordem backend: chave total `(anchor.created_at, anchor.id, slot, itemId)`,
onde resposta usa a pergunta como anchor e slot=1; mensagem simples slot=0.
Escopo de thread é separado. A comparação é feita no backend com a precisão do
banco e comparação binária de IDs, não `localeCompare`. Import com vínculo
inexistente não inventa pergunta: rejeitar vínculo inválido no novo formato;
legado é classificado e preservado como item independente com diagnóstico.

A posição interna conserva a chave completa. Cursores opacos v2 codificam
conversa, escopo, identidade e data; a identidade determina âncora e slot,
validados novamente na mesma leitura do banco. Não são autorização. Cursores
v1 são rejeitados; reinício/atualização exige snapshot da nova época. O item wire não repete posição; sua ordem vem da janela. Paginar
por cursor validado no mesmo owner/conversa; âncora excluída retorna sincronização
necessária, nunca outra conversa nem janela vazia falsamente definitiva.

### Sequência, consulta concorrente e tentativas

Projetor por conversa serializa mutações visuais. `epoch` é UUID aleatório por
instância da projeção (reinício/evicção/import substitutivo); `sequence` cresce
por lote emitido. `revision` do item é a sequence de sua última mutação nessa
época. Não comparar sequências de épocas diferentes.

Snapshot captura estado do projetor em uma barreira; consulta persistida e
alterações concorrentes são reconciliadas pelo backend antes da resposta.
Cliente registra eventos antes da consulta e mantém buffer limitado. Ao receber
snapshot S, aplica-o e reaplica apenas eventos contíguos posteriores a S na
mesma época. Se já processou estado mais novo, não sobrescreve diretamente com
S. Duplicatas são ignoradas; lacuna, overflow ou mudança de época exige resync,
sem interpretar timestamps. Paginação em andamento usa a mesma regra, com
identidade da solicitação/superfície para descartar retorno de sessão encerrada.

Limites iniciais: buffer de até 256 lotes ou 2 MiB por conversa; atingir qualquer
limite descarta o buffer e pede snapshot. Backend mantém até 256 lotes/2 MiB
para replay na época; fora disso entrega snapshot. Esses limites não descartam
texto exibido, apenas o histórico de transporte. Deltas seguem coalescing de
24 ms; terminal descarrega o lote pendente antes de concluir.

Cada tentativa tem `executionId` próprio gerado/validado pelo backend, vinculado
a usuário, conversa e turno. Retry/continuação não mudam itemId nem a posição;
mudam execução e estado, com reset explícito de segmentos definidos pelo backend.
Evento de execução encerrada não altera a atual. Remoção gera tombstone na
sequência; após resync o snapshot substitui a janela e remove itens ausentes,
impedindo ressurreição por respostas antigas.

### Estado, falhas e armazenamento aprovado para fase 2

Estados da resposta: preparing, streaming, completed, interrupted, failed e
historical_unknown (somente legado sem evidência terminal).
`durability`: persisted ou volatile. Falha antes de criar pergunta retorna erro
operacional sem item. Uma pergunta confirmada e uma falha em criar resposta não
são confundidas com resposta vazia concluída.

Adicionar `chat_turns` com `user_message_id` (PK/FK), conversation_id,
response_message_id (FK nullable), state e active_execution_id; e
`chat_turn_attempts` com execution_id (PK), turn_id (FK), modo new/retry/continue,
state, início/fim e motivo terminal controlado. Não duplicar texto/usage/tools
nessas tabelas. Constraints de estados/modos; vínculos pertencem à mesma conversa
na transação. Exclusão da pergunta remove metadados do turno e suas tentativas.
Não criar tabela materializada de timeline ou cópia persistida do JSON visual.

`response_message_id` torna explícita a mensagem final, eliminando escolha por
uso/timestamp nos turnos novos. Mensagens intermediárias continuam conteúdo;
ledger fornece a relação e os offsets para tools/ACP. IDs de segmentos derivam
de referências persistidas e posição de trecho, não do texto. Edição/retry pode
substituir segmentos por operação explícita; identidade do item permanece.

Upgrade: backfill determinístico usa o consolidador atual uma única vez para
selecionar representante; não inventa execução histórica. Turnos legados recebem
origem imported/legacy em metadado de migração separado do estado operacional.
Somente registro terminal explícito comprova completed/failed/interrupted;
texto ou tokens não provam término. Sem essa evidência, expor historical_unknown,
sem indicador de erro/interrupção nem oferta automática de continuação. Preservar
leitura normal do conteúdo histórico; ação explícita de nova execução passa pelo
mesmo comando e validações do backend. Não disparar retry automático no upgrade. Backup,
transação e verificação de vínculos precedem ativação; qualquer falha preserva
schema anterior. O importador reconstrói vínculos/identidades, não restaura
executionId ativo de outra instalação. Rollback após novas escritas exige
exportação compatível ou restauração de backup, nunca downgrade silencioso.

Mutação de mensagem/ledger/turno invalida projeção pelo caminho transacional
comum. Escritores diretos (import, manutenção, speech) precisam participar;
triggers de invalidação persistente por conversa cobrem SQL fora do repositório.
Esse contador detecta alterações de storage, não substitui a sequência de deltas
voláteis. Antes de snapshot o projetor verifica o contador; alteração externa
não reconciliável inicia nova época. Nenhuma consulta SQL por token.

Ao falhar gravação terminal, manter projeção incremental volatile e emitir
failed com causa persistence_error, sem sucesso falso. Snapshot de recuperação
na mesma instância entrega essa projeção; após reinício só conteúdo confirmado
é recuperável e tentativa antes ativa vira interrupted. Falha em consultar o
patch não perde texto: projetor já possui estado recebido, emite estado com
recoveryRequired e repete sincronização limitada. Liberação da fila/OnFinished
é garantida mesmo se gravação ou emissão falhar. Novo envio não apaga item
volatile; ele permanece até descarte explícito ou persistência bem-sucedida.

### Cache e anexos

Frontend mantém referências às janelas (limite atual de 240 itens), foco/leitura,
edição e execuções ativas; itens sem referências entram em LRU limitada a 240
itens ou 8 MiB por usuário. Fechar última superfície remove sua janela e libera
referências; sem itens protegidos, o coordenador daquela conversa é descartado
para permitir a reabertura com nova época. Logout limpa todo o cache. Itens ativos/volatile não são expulsos
silenciosamente: limite excedido bloqueia novas retenções opcionais e pede
resolução explícita quando não houver conteúdo dispensável.

Backend conserva projetor enquanto houver execução, assinante ou referência de
operação. Turnos concluídos não voláteis, sem erro de publicação nem publicação
pendente, podem ser retidos por até 60 s após o término; o projetor já vazio,
sem turnos, tentativas retidas, janelas ou referências de operação, é descartado
imediatamente, inclusive quando uma importação o esvazia antes do timer vencer.
Esta precisão foi confirmada pelo mantenedor em 06/11/2026 e não introduz cache
adicional. Conteúdo volatile exige persistência ou descarte explícito, não
timeout. Reinício/evicção produz nova época e snapshot. Não armazenar JSON
integral de tools no cache visual. Medir retained heap e contagem de itens em
abertura/fechamento repetidos na fase 3.

Fase 4 adiciona anexos referenciados por mensagem, com ID, papel, MIME, tamanho
e conteúdo binário único; deduplicação limitada ao usuário. Tabela de vínculos
preserva ordem dos anexos e distingue recebido de TTS gerado. Migração valida
bytes/hash e export/import antes de retirar media/audio; payload visual contém
somente metadados e IDs. Não adotar arquivos soltos sem lifecycle/backup.

### Provas executáveis e transição dos testes

`frontend/src/services/chatTimelineContract.test.ts` registra os contratos de
ordem hoje violados. `MessageList.identity.test.tsx` registra perda de foco sem
focusout artificial e controles de identidade estável/saída intencional.
Três casos usam `it.fails`: a expectativa é o comportamento correto, a falha é
conhecida e obrigatória nesta fase. Não são testes pulados; se o defeito deixar
de ocorrer, Vitest exige retirar `.fails`. A fase 3 deve convertê-los em testes
normais, sem inverter expectativas. Não alterar testes existentes para mascarar
falhas. O renderer do nó é simplificado; não é validação de Markdown/NVDA.

`TestACPCronologiaNoTerminalEReabertura` compara agora o patch completo do evento
terminal com reconstrução em outra instância, em sucesso, erro, cancelamento e
cauda vazia. Isso comprova paridade do contrato atual no caso ACP; não comprova
o protocolo futuro. Fase 2 acrescenta as mesmas provas para DTO v1, ferramentas
locais/nativas, concorrência snapshot/delta, exclusão e mudança de época.

### Medição reproduzível e limites

Baseline: Windows/amd64, Intel Core Ultra 7 155H, Go 1.27.1 (toolchain local),
checkout limpo de produção em c7a75bf72; alterações desta fase são testes/docs.
Temporários e GOCACHE dentro de build/bin do worktree. Dependências frontend
reutilizadas localmente; CI valida instalação pelo lockfile.

Comando: `go test ./internal/app -o build/bin/phase1/window-benchmark.test.exe -run '^$' -bench
'BenchmarkConversationMessageWindowBaseline/messages_(100|500|1000)_result_1024$'
-benchmem -benchtime=20x -count=5`. Comparar mediana de cinco amostras, nunca o
melhor resultado. Fixtures usam SQLite em memória, ledger e serialização; medir
mídia pesada e cold disk separadamente na fase 4.

Medição isolada em 30/10/2026, após encerrar as suítes concorrentes, com
GOMAXPROCS padrão (22). Cada amostra executou 20 operações:

- 100 mensagens: amostras 3,703 / 3,721 / 3,801 / 3,641 / 3,614 ms;
  mediana 3,703 ms, 694.841 B/op, 10.630 allocs/op; janela 33.212 bytes.
- 500 mensagens: 10,181 / 11,447 / 11,641 / 11,666 / 13,682 ms;
  mediana 11,641 ms, 1.629.859 B/op, 24.140 allocs/op; janela 79.161 bytes.
- 1.000 mensagens: 13,779 / 13,267 / 13,255 / 13,498 / 12,813 ms;
  mediana 13,267 ms, 1.628.394 B/op, 24.136 allocs/op; janela 79.162 bytes.

Bytes e alocações são medianas independentes das cinco amostras. As quantidades
100/500/1.000 são mensagens persistidas; a consulta limita a janela a 240 linhas,
não transfere todo o histórico. Esta execução substitui a amostra exploratória
única citada no diagnóstico. A rodada sob carga concorrente foi descartada como
baseline; não comparar seus tempos com os isolados como ganho de implementação.

Orçamentos antes da implementação: mediana de tempo e B/op da mesma fixture no
mesmo ambiente não cresce mais de 20% contra baseline; payload da janela não
cresce mais de 10% sem justificativa revisada. Zero queries por delta; terminal
não recarrega a conversa inteira. Na UI, testes existentes de MessageList
performance exigem zero renders adicionais de nós estáveis por mudança de
loading e um único nó atualizado quando só seu conteúdo muda, em 100/500/1000
nós. Medida de heap de WebView permanece gate da fase 3, não resultado desta fase.

### Validação e restrições desta entrega

TypeScript, ESLint e Stylelint passaram (Stylelint mantém avisos preexistentes).
Vitest completo inicial: 515 arquivos, 6.846 testes; após revisão remota,
12 testes focados passaram, incluindo controle separado de índices e a prova
de transitividade para todas as triplas distintas. TypeScript e ESLint dos
arquivos alterados passaram novamente. Go build e vet passaram. Antes da
restrição abaixo, a fixture ACP de paridade passou, inclusive em execução com
binário de saída explícito. Esses resultados não significam correção de runtime.

golangci-lint local 2.15.0 apontou 12 ocorrências em arquivos idênticos à base;
`golangci-lint run --new-from-rev=c7a75bf72` passou com zero ocorrências novas.
Não declarar o lint global limpo; CI usa a versão configurada no workflow.
Revisor independente `review_aep`: quatro rodadas; primeira com três achados,
segunda aprovou as correções, terceira aprovou o diff completo e quarta aprovou
os ajustes da revisão remota sem pendências. CodeRabbit: achado de transitividade
e sugestão de identidade DOM atendidos no mesmo push consolidado.

A suíte Go completa foi interrompida: houve timeout do teste de scheduler do
atualizador sob carga (três repetições isoladas passaram) e encerramentos
0xffffffff em pacotes ACP. A pedido do mantenedor, não repetir testes ACP
localmente: podem disparar antivírus e alertas de Infosec. Não executar
`go test ./...` localmente nesse contexto. Preservar os testes versionados e
registrar a restrição; a cobertura completa fica a cargo do CI remoto.


Revisão do recorte de áudio (#1028): retry de imagem sem texto não recebe aviso
exclusivo de áudio sem STT; regressão cobre STT vazio e WebSpeech. O diagnóstico
pós-adoção reutiliza a descoberta de recursos legados do backfill para contar
recursos sem proprietário mesmo sem estado de ledger. A fixture publicada 0.1.9
prova bloqueio sem atribuição nem perda de output; o runbook descreve reconciliação
offline com evidência de propriedade.

Na superfície do chat, a projeção é a fonte dos fragmentos de raciocínio. O handler do agente anuncia início e fechamento por `chat:thinking` e evita transmitir novamente o prefixo durante o stream. A apresentação mantém a ordem e a identidade de cada segmento de raciocínio entre textos e invocações, inclusive ao reabrir a janela. As regressões em `chatTimelinePresentation.test.ts` e `ChatMessage.chronology.test.tsx` exercitam essa ordem. A janela conserva a escolha de expansão e apresenta cadeias extensas em um documento contínuo carregado progressivamente. Os testes `TestLongReasoningPublishesOnlyLifecycleEvents` e `TestReasoningSnapshotsKeepTheirPrefixAfterAppendAndReset` verificam os eventos e a imutabilidade dos snapshots. O teste de leitura contínua em `frontend/src/components/chat/ReasoningSection.test.tsx` cobre Unicode, foco e novos fragmentos.

O item que recebe foco pelas setas referencia a prévia acessível da mensagem. O raciocínio público usa prévia textual limitada no nome do item e no anúncio de voz de origem `thinking`; no modo de leitura, o conteúdo é exibido progressivamente em lotes. Durante o streaming, a cauda longa usa texto simples até a conclusão do trecho. Regressões em `MessageNode.navigation.test.tsx`, `ReasoningSection.test.tsx` e `chatSpeak/index.test.ts`.
