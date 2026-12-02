# AEP-0102 — Resultados grandes de tools

**Status:** Done

## Resumo

Define o contrato model-facing para resultados grandes: o conteúdo não recebe
avisos de truncamento; paginação, proveniência e retomada viajam em
`ToolResult.Annotations` e chegam ao modelo por `ContentForModel`. Saídas
estruturadas e `raw` são integrais ou falham explicitamente.

## Motivação

Uma leitura de 8.203 linhas e cerca de 428 KiB produziu aproximadamente 100 KiB
para o modelo e manteve o provider ocupado por tempo excessivo. Além do custo,
avisos como `(TRUNCADO...)` misturados ao corpo alteravam texto, podiam corromper
JSON e não ofereciam retomada exata.

## Decisões

1. `ResultAnnotations.OutputWindow` informa `has_more`, unidade, offset,
   quantidade devolvida, total quando conhecido, próximo offset e `result_id`
   quando o host preservou o resultado.
2. `read_file` devolve no máximo 2.000 linhas e 50 KiB por leitura, pelo limite
   atingido primeiro. `next_offset` é uma linha 1-indexada exata. Texto é
   percorrido em streaming e continua cancelável.
3. `read_file raw:true` devolve somente o trecho textual exato, sem cabeçalho,
   números ou envelope. Se o trecho solicitado não couber em 50 KiB ou no
   limite menor do executor, falha com `raw_result_too_large`.
4. O executor é a última barreira. JSON canônico (`Structured` ou JSON válido)
   e `RawExact` nunca são cortados; exceder o budget gera erro estável. Texto
   comum é preservado num LRU em memória (64 itens, 32 MiB agregados) e recebe
   uma prévia retomável por `read_tool_result`.
5. `run_command`, `web_fetch` e `http_request` usam o mesmo armazenamento para
   texto grande. Busca/listagem que para por teto informa `has_more` somente nas
   anotações; não inventa cursor onde não há continuação determinística.
6. `subagent raw` é exato-ou-erro. Jobs continuam usando o executor comum e seu
   budget próprio; resultados estruturados permanecem JSON válido ou falham.
7. MCP bridge não interpreta nem altera campos do servidor. Acima do budget, o
   host preserva a representação completa e entrega uma prévia explicitamente
   delimitada com `result_id`. MCP nativo ocorre dentro do provider e não passa
   pelo executor local; portanto seu resultado não pode ser interceptado por
   esta política sem suporte do protocolo/provider.
8. Downloads HTTP acima do teto de segurança são detectados lendo um byte
   adicional e rejeitados, em vez de parecerem respostas completas.
9. O pre-check da janela de contexto reaplica a quota calculada ao contrato da
   tool: recompõe a janela e seus offsets, preserva a delimitação MCP e converte
   `Structured`/`RawExact` que não caibam em falha explícita, sem segundo corte. Se nem o código de diagnóstico couber, o loop encerra com aviso antes da próxima chamada.
10. Recortes `raw` por linhas incluem o separador original entre páginas, para
    que sua concatenação reproduza o texto. Proveniência de projeção permanece
    no resultado técnico, sem ser prefixada ao conteúdo `raw` model-facing.
11. A cópia limitada de auditoria nunca persiste prefixos. Quando conteúdo,
    metadata e anotações não cabem juntos, grava-se uma omissão explícita; assim
    a hidratação não apresenta corpo parcial como completo nem anuncia offsets
    ou IDs efêmeros inválidos. `Structured`/`RawExact` são serializados quando
    íntegros.
12. `run_command`, `web_fetch` e `http_request` usam o budget de produção quando o usuário não informa um limite (até 100 KiB no chat e o budget próprio nos jobs).
    O histórico de terminal limita uma cópia, sem mutilar o objeto bruto
    devolvido à tool.
13. Itens do LRU pertencem ao usuário e, quando existente, à conversa que os
    criou. `read_tool_result` valida ambos e responde como não encontrado fora
    desse escopo. Cópias persistidas, inclusive o fallback `role=tool`, omitem
    explicitamente prévias com `result_id` efêmero.
14. Consumidores machine-facing, como jobs, exigem resultado integral: acima do
    budget próprio ou diante de qualquer `OutputWindow.has_more`, falham em vez
    de receber uma prévia que não conseguiriam paginar. Isso também vale para o
    fallback de jobs executado sem o serviço de auditoria.
15. Respostas JSON/raw de `http_request` e corpos paginados de tools web
    carregam status, método, URL e media type em anotação model-facing separada.
    A última página de `read_tool_result` pode ser persistida integralmente, mas
    sem o `result_id` efêmero.
16. O armazenamento recuperável aceita apenas conteúdo UTF-8 e contextos com
    usuário autenticado. Se outro teto não comportar uma janela natural sem
    `result_id`, o host preserva somente a página já produzida, cria paginação
    por bytes sobre ela e mantém a janela natural em `source_window`. Assim, o
    prefixo nunca é apresentado como resultado integral e, ao terminar a página
    preservada, o cursor original continua disponível.
17. Modos `raw`, inclusive `read_file`, só anunciam exatidão para bytes UTF-8
    válidos; caso contrário falham com `raw_invalid_utf8`. JSON estruturado
    também exige UTF-8 válido, e sua formatação usa números sem conversão por
    `float64`, preservando inteiros grandes.
18. O LRU preserva também a proveniência model-facing do resultado; cada página
    de `read_tool_result` repete, por exemplo, o contexto HTTP sem alterar os
    bytes do corpo.
19. Budget zero nunca desativa a barreira. `read_tool_result` exige presença
    explícita de `offset`, inclusive quando o valor é zero. Validações de
    exatidão raw consideram somente o trecho solicitado; com `limit` positivo,
    o streaming encerra assim que esse recorte e seu separador forem conhecidos,
    e aplica o teto de linhas à quantidade efetivamente encontrada.
   Na recusa por tamanho de uma página de `read_tool_result`, o backend pode
   orientar uma nova leitura exata do mesmo offset com limite menor. O cálculo
   considera o primeiro caractere UTF-8, envelope com proveniência, limite do
   executor e, no chat, o orçamento estimado da próxima iteração. A orientação
   é produzida a partir de uma leitura já autorizada. Cada nova chamada valida
   o dono e a disponibilidade do resultado novamente. Evidência em
   `TestReadToolResultRetryFitsNextIteration`.
20. `http_request` oferece materialização explícita em artefato local por
    `extract_mode=file`: o download usa streaming, o modelo recebe somente
    metadados pequenos e a pasta controlada é limpa por TTL ou no encerramento
    do app. `extract_mode=jsonpath` executa no executor um subconjunto restrito
    de seletores de campos, aplicando `max_response_size` ao resultado extraído;
    filtros, scripts e comandos não são aceitos.

## Fases

- [x] Envelope e armazenamento recuperável.
- [x] `read_file` limitado, retomável e com `raw`.
- [x] Migração das tools próprias com truncamento textual.
- [x] Proteção da bridge MCP e documentação do MCP nativo.
- [x] Regressões de bytes, linhas, JSON, raw, jobs/loop e MCP.

## Riscos

- O armazenamento recuperável é efêmero e limitado; um `result_id` pode expirar
  por pressão do LRU ou reinício. A tool retorna erro explícito e orienta repetir
  a origem.
- Uma linha individual maior que o budget não admite retomada por linha;
  `read_file` falha em vez de cortar silenciosamente.
- MCP nativo permanece sujeito aos limites do provider.

## Critérios de aceitação

- [x] Nenhum aviso de truncamento é inserido no conteúdo model-facing.
- [x] `read_file` respeita 2.000 linhas e 50 KiB, com retomada exata.
- [x] `raw` pequeno é exato e `raw` grande falha sem conteúdo parcial.
- [x] JSON estruturado nunca é corrompido por corte.
- [x] Texto grande e MCP bridge podem ser relidos por identificador opaco.
- [x] O pre-check de contexto não invalida JSON/raw nem offsets de retomada.
- [x] Resultados preservados não atravessam usuário/conversa nem viram prefixo
  silencioso em jobs ou na auditoria.
- [x] Limitação de MCP nativo está explícita.
- [x] Documentação de usuário e contratos relacionados foram atualizados.
- [x] Respostas HTTP grandes podem ser materializadas ou reduzidas localmente
  sem inserir o documento original no contexto do modelo.

O teto interativo final é 512 KiB. A produção interativa que consulta o orçamento da ferramenta continua limitada a 100 KiB. O orçamento de contexto pode exigir uma janela menor. JSON nativo e saída raw exata excedentes falham integralmente. Uma retomada de JSON nativo exigiria um contrato distinto para fragmentos, semântica de remontagem e preservação da autorização.

Se a política de redação altera o corpo armazenado, a prévia em memória preserva o resultado autorizado ao chamador. A janela indica `read_redacted_copy_from_start` para ler a cópia protegida desde o byte zero. A ferramenta de continuação precisa estar disponível para o perfil e permitida pelo escopo vigente.
