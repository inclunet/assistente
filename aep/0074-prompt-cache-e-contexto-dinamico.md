# AEP-0074 — Prompt Cache, Custo de LLM e Layout da Request

Status: In Progress — implementação e testes sintéticos entregues; validação de cache hit/read com provider real permanece aberta
Criado em: 2026-06-16
Atualizado em: 2026-06-22
Implementada em: 2026-06-22
Implementada por: PR #296, PR #298, PR #301, PR #302, PR #304, PR #305, PR #306
Depende de: AEP-0075 (Context Providers), AEP-0072 revisada (Skill Loading Runtime)
Relacionado: AEP-0012, AEP-0059, AEP-0051, AEP-0039

## Resumo

O Assistente deve tratar prompt/context caching como uma capacidade arquitetural explícita da request inteira, não apenas do system prompt. Providers modernos reduzem custo e latência quando chamadas consecutivas compartilham um prefixo idêntico; por isso, a request deve ser montada sempre em uma ordem previsível: conteúdo estável primeiro, conteúdo de conversa depois, e conteúdo do turno atual no fim.

Esta AEP define:

- normalização simples das métricas de cache reportadas pelos providers;
- layout cache-friendly sempre ativo para system prompt, ferramentas, resumo, histórico e contexto dinâmico;
- controles ativos de cache controlados pelo perfil, não inferidos magicamente pelo provider;
- uso dos controles de histórico e orçamento que já existem no código;
- uma sequência enxuta de PRs para implementar cache sem refazer o subsistema de contexto.

Ordem arquitetural atual:

1. AEP-0075 separou memória, workspace, tasklists e outros estados dinâmicos em Context Providers.
2. AEP-0072 revisada definiu skills como módulos estáticos de instrução/workflow, com modos `base`, `on_demand` e `disabled`.
3. Esta AEP otimiza cache sobre essa base: skills estáticas no prefixo, contexto dinâmico no sufixo, e controles ativos partindo do perfil.

A seleção pós-turno preserva as extremidades de cada fonte extensa em até 2.000 bytes, incluindo o marcador de omissão. Quando o bloco de resumo persistido excede o orçamento de caracteres do próximo pedido, a seleção das extremidades respeita o envelope e a sanitização existentes. Evidências em `TestBuildSummarizationUserPrompt`, `TestRebuildOrphanedSummary` e `TestContextProviderRespectsSummaryBudget`.

## Baseline anterior à implementação

Esta seção registra o baseline usado no planejamento. As Fases/PRs abaixo já
foram implementadas e as evidências atuais são registradas após o plano.

Já existe:

- `profiles.Profile.Chat.ContextWindow` / `profiles.ChatConfig.ContextWindow`, que define a janela de contexto do modelo;
- `profiles.Profile.Chat.MaxContextMessages` / `profiles.ChatConfig.MaxContextMessages`, com default efetivo de 50 mensagens;
- `profiles.Profile.Chat.MinContextMessages` / `profiles.ChatConfig.MinContextMessages`, com default efetivo de 10 mensagens preservadas após sumarização;
- resumo incremental persistido em `Conversation.Summary` e `SummaryUpToMessageID`;
- `HistoryLoader`, que remove do contexto mensagens já cobertas pelo resumo;
- truncamento por quantidade de mensagens, preservando turns a partir de mensagens `user`;
- `MediaHistoryLoader`, que remove mensagens antigas de `tool` e placeholders de tool calling para economizar tokens;
- trigger de sumarização baseado em orçamento: `context_window - max_tokens - margem de segurança`;
- proteção contra sumarizações concorrentes via `SummarizingInProgress`;
- estatística de uso da janela baseada no último usage reportado pelo provider;
- Context Providers com `ProviderBudgets`, incluindo `tasklist` com budget e truncamento.

Portanto, esta AEP não propõe reimplementar janela deslizante, trigger de resumo, mínimo de mensagens preservadas, nem budget básico de contexto. O foco é organizar e instrumentar o que já existe para favorecer cache.

## Motivação

DeepSeek, OpenAI, Anthropic, Gemini, xAI, Qwen, Mistral, Kimi, LiteLLM e OpenRouter oferecem alguma forma de prompt/context caching. O mecanismo varia, mas a regra prática converge: conteúdo repetido e idêntico no começo da request tende a ser cacheável; conteúdo dinâmico cedo demais reduz cache hits.

Hoje o Assistente já economiza tokens com resumo, janela de mensagens e remoção de tool messages antigas. Isso é correto e deve ser preservado. O problema restante é que a request inteira ainda precisa ficar mais previsível e observável:

- métricas de cache reportadas pelos providers ainda não são normalizadas;
- custo estimado ainda trata todos os prompt tokens como custo cheio;
- o layout do system prompt ainda mistura alguns blocos estáveis e dinâmicos;
- a ordem e o tamanho dos blocos devem ser fáceis de auditar;
- hints e cache control precisam partir do perfil, junto da configuração de modelo/parâmetros, porque a decisão de política depende do modelo/rota usados naquele perfil.

## Providers com cache relevante

### Cache automático por prefixo

- DeepSeek: automático; usage com `prompt_cache_hit_tokens` e `prompt_cache_miss_tokens`.
- OpenAI: automático para prompts longos; usage com `prompt_tokens_details.cached_tokens`; algumas APIs aceitam `prompt_cache_key`.
- xAI/Grok: automático; recomenda `x-grok-conv-id` ou `prompt_cache_key`; usage com `cached_tokens`.
- Gemini 2.5+ / Vertex: cache implícito automático em modelos recentes; usage com `cachedContentTokenCount`.
- Qwen/DashScope: cache implícito por padrão; usage com `cached_tokens`.
- Moonshot/Kimi: prefix cache com `prompt_cache_key`; usage com `cached_tokens`.

### Cache explícito ou híbrido

- Anthropic: `cache_control` em blocos; usage com `cache_creation_input_tokens`, `cache_read_input_tokens` e `input_tokens`.
- Gemini/Vertex: `cachedContents` explícito com TTL, além do implícito.
- Qwen/DashScope: `cache_control`, session cache e cache implícito.
- Mistral: `prompt_cache_key`; usage com `prompt_tokens_details.cached_tokens`.

### Gateways

- LiteLLM: suporta/normaliza prompt caching para OpenAI, Anthropic, Gemini/Vertex, Bedrock, DeepSeek, xAI, DashScope/Qwen, OpenRouter e outros. Pode expor campos OpenAI-style ou campos específicos.
- OpenRouter: pode expor `cached_tokens`, `cache_write_tokens` e `cache_discount`, dependendo da rota.

## Decisões

### D1. Layout cache-friendly é arquitetura base

O prompt deve ser montado sempre em ordem cache-friendly, mesmo quando o perfil não habilita hints ou cache control explícito.

Isso não é uma feature toggle. É uma simplificação da arquitetura:

1. conteúdo estável primeiro;
2. contexto de conversa depois;
3. contexto dinâmico e turno atual no fim.

O perfil controla se o runtime envia hints ou usa cache control explícito. Diagnósticos de cache devem ser coletados sempre que disponíveis. Budgets e ativação de Context Providers pertencem à AEP-0075, não a esta AEP. O perfil não deve controlar se a request é montada de forma organizada.

### D2. A unidade cacheável é a request inteira

O cache não depende só do system prompt. A request enviada ao provider inclui system, tools, histórico, resumo, contexto dinâmico e mensagem atual. A ordem alvo é:

```text
prefixo estável:
  - base_skill emitida pelo Context Provider `skills`
  - catálogo compacto de skills on_demand emitido pelo Context Provider `skills`
  - protocolo catalog-first emitido pelo Context Provider `tool_protocol`, quando aplicável
  - protocolo de deep links emitido pelo Context Provider `deeplink_protocol`
  - instruções estáveis de outros Context Providers
  - definições estáveis de tools/MCP

contexto de system prompt por volatilidade:
  - workspace/tasklist: estado do app que muda quando abas/listas mudam
  - memory: fatos importantes selecionados para entrar no prompt
  - conversation_summary: resumo acumulado da conversa, quando existir

histórico recente:
  - mensagens preservadas após summary_up_to_message_id

sufixo do turno:
  - context providers fast/turn serializados como `<turn_context>` na mensagem user atual
  - mensagem atual do usuário, serializada em `<user_request>` com escape de `&`, `<` e `>` para segurança de tags
```

Essa ordem deve respeitar os controles já existentes de `MaxContextMessages`, `MinContextMessages`, `ContextWindow` e sumarização. Esta AEP não substitui esses controles.

Contexto `fast_dynamic` e `turn_dynamic` não deve ser inserido no system prompt antes do histórico recente, pois provedores com cache automático por prefixo (sem cache markers explícitos) deixariam de reaproveitar o histórico que vem depois de um bloco volátil. Esses blocos são renderizados apenas na request LLM do turno, antes do texto da mensagem atual, sem persistir no banco. O texto do usuário mantém whitespace e aspas, mas `&`, `<` e `>` são escapados dentro de `<user_request>` para impedir fechamento/injeção de tags de prompt.

### D3. Skills são estáticas por contrato

Skills no runtime novo são Markdown estático e não usam templates. Não existe mais política de cache para templates de skills, nem classificação de skill dinâmica.

Regras:

- a primeira skill habilitada no perfil é `base` e pode entrar completa no prefixo estável;
- skills `on_demand` aparecem no catálogo compacto até serem carregadas;
- `base` e catálogo `on_demand` são blocos do Context Provider `skills`, não montagem especial do `prompt.Builder`;
- skills `disabled` não aparecem nem carregam;
- conteúdo completo de skill `on_demand` carregado por ferramenta entra no fluxo daquele turno, não no prompt inicial cacheável;
- argumentos de invocação explícita de skill pertencem ao turno atual, não ao corpo estável da skill;
- qualquer resquício de template em skill é bug e deve ser removido, não compatibilizado.

### D4. Context Providers são o lugar do dinamismo

Memória, workspace, tasklists, resumo da conversa, superfície ativa e outros estados do app entram por Context Providers. Eles ficam fora do prefixo estável, mas não são igualmente voláteis.

Política:

- `memory` pode ter instruções estáveis curtas, mas records/memórias carregadas são dinâmicas;
- `workspace` e `tasklist` tendem a ser menos voláteis que memória e resumo, porque mudam quando o estado do app/conversa vinculada muda;
- `memory` tende a ser menos volátil que `conversation_summary`, porque só records selecionados para contexto automático entram no prompt;
- `conversation_summary` é rolling context e muda conforme a conversa é compactada;
- `surface_context` e dados específicos do turno são os blocos mais voláteis;
- providers devem produzir blocos pequenos, ordenados e com budget;
- budgets default são parte do runtime, e overrides por perfil são definidos pela configuração de Context Providers da AEP-0075.

### D5. Histórico atual é preservado

O sistema já controla quantidade de mensagens, budget de contexto e momento de sumarizar. Esta AEP não propõe uma nova estratégia de histórico como pré-requisito.

Decisão:

- manter `HistoryLoader` e `MediaHistoryLoader` como fonte canônica da janela enviada ao modelo;
- manter remoção de mensagens antigas de `tool` e placeholders de tool calling;
- manter `summary_up_to_message_id` como limite entre resumo e mensagens recentes;
- manter trigger de resumo por budget;
- só fazer ajustes pontuais se uma medição real mostrar problema.

### D6. Ordenação determinística é obrigatória

Qualquer lista que entra na request deve ter ordem estável:

- skill base e catálogo de skills;
- tools e MCP tools;
- context blocks;
- tasklists e tasks;
- mapas serializados em JSON que entrem no prompt;
- mensagens conforme ordem persistida pelo banco.

Se a ordem semântica importa, ela deve ser persistida. Se não importa, ordenar por chave estável.

### D7. Métricas de cache devem ser normalizadas

`llm.Usage` deve distinguir:

- prompt total reportado;
- completion tokens;
- cache hit/read tokens;
- cache miss tokens;
- cache write/creation tokens;
- provider shape original quando necessário para auditoria.

Mapeamento:

- OpenAI-style: `cached_tokens` é hit/read; miss = `prompt_tokens - cached_tokens`;
- DeepSeek: `prompt_cache_hit_tokens` e `prompt_cache_miss_tokens` são campos diretos;
- Anthropic: preservar `cache_creation_input_tokens`, `cache_read_input_tokens` e `input_tokens`;
- Gemini: `cachedContentTokenCount` é hit/read;
- Kimi/Qwen/OpenRouter/LiteLLM: best-effort por campos reportados.

O custo estimado deve usar tokens billable por classe quando o provider reportar os dados. Quando não reportar, o cálculo antigo permanece como fallback.

### D8. Controles ativos de cache partem do perfil

Provider informa capacidade técnica; perfil decide política. Em gateways como LiteLLM e OpenRouter, essa política não pode ser decidida apenas pelo provider cadastrado, porque o mesmo gateway pode rotear modelos com capacidades de cache diferentes. Por isso, os controles ativos de cache pertencem ao perfil, na mesma área conceitual em que o usuário ajusta modelo e parâmetros do modelo.

Configuração conceitual no perfil:

```json
{
  "chat": {
    "prompt_cache": {
      "enabled": true,
      "provider_hints": true,
      "explicit_cache_control": false
    }
  }
}
```

Utilidade dos campos:

- `enabled`: permite que o perfil use mecanismos ativos de cache quando o modelo/rota suportar. `false` desliga hints e cache control explícito, mas não muda o layout cache-friendly nem impede coleta de métricas reportadas pelo provider. Métricas e diagnósticos continuam sempre ativos.
- `provider_hints`: controla se o runtime pode enviar hints simples e semanticamente neutros, como `prompt_cache_key` ou headers equivalentes. Esses hints ajudam providers/gateways a associar chamadas consecutivas ao mesmo prefixo/conversa, mas não devem conter conteúdo sensível nem mudar a resposta esperada. O uso efetivo depende da capability resolvida para o modelo/rota.
- `explicit_cache_control`: controla mecanismos que alteram o payload em blocos, como `cache_control` da Anthropic. É separado de `provider_hints` porque é mais específico e tem maior risco de incompatibilidade em gateways. O default deve ser conservador, especialmente em LiteLLM/OpenRouter, até haver capability explícita para o modelo/rota.

Regras:

- diagnósticos e métricas de cache reportadas pelo provider são coletados sempre; não há configuração de perfil para "não diagnosticar";
- a UI deve expor estes campos na guia ou seção de modelo e parâmetros do modelo do perfil, não na aba de Context Providers;
- configurações de Context Providers, incluindo `enabled`, budgets e settings próprios, ficam na AEP-0075 e não dentro de `prompt_cache`;
- modelo/rota sem suporte deve ignorar/falhar de forma auditável, sem alterar a resposta;
- chaves de cache não podem conter conteúdo de mensagens, email, nomes de usuário, tickets ou secrets.

## Fases / PRs entregues

As descrições abaixo registram o escopo implementado; os verbos no infinitivo
foram preservados do plano para rastreabilidade.

### PR 1 — Atualizar esta AEP ✅

Atualizar a AEP-0074 para refletir o estado atual após AEP-0072 e AEP-0075.

Entrega:

- remover premissas antigas sobre templates de skills;
- documentar controles existentes de contexto e resumo;
- definir o plano enxuto abaixo.

### PR 2 — Métricas de cache, persistência e stats ✅

Estender `llm.Usage`, providers, persistência e estatísticas para capturar métricas de cache quando reportadas.

Escopo:

- `CacheReadTokens`;
- `CacheWriteTokens`;
- `CacheMissTokens`;
- mapeamento OpenAI-compatible/DeepSeek, Anthropic e Gemini;
- salvar métricas em mensagem ou estrutura JSON compatível;
- propagar nos eventos finais de resposta;
- atualizar estatísticas de token;
- manter compatibilidade com mensagens antigas;
- testes com payloads de usage e persistência.

Não muda layout de prompt.

### PR 3 — Layout cache-friendly e determinismo da request ✅

Reorganizar o system prompt e garantir ordenação estável do que já entra na request.

Escopo:

- prompt base e instruções estáveis primeiro;
- skill base e catálogo de skills no prefixo;
- resumo depois do prefixo estável;
- Context Providers dinâmicos depois do resumo;
- conteúdo específico do turno no fim;
- skills e catálogo com ordem estável;
- tools e MCP tools com ordem estável;
- context blocks com ordem estável;
- serialização JSON que entra no prompt com ordem determinística;
- testes de regressão do builder;
- testes focados em duas chamadas com mesmo estado produzindo prefixo estável.

Não muda a estratégia de histórico.

### PR 4 — Configuração de cache no perfil ✅

Adicionar configuração de cache no perfil.

Escopo:

- `prompt_cache.enabled`;
- `prompt_cache.provider_hints`;
- `prompt_cache.explicit_cache_control`;
- validação;
- defaults conservadores;
- tipos Wails/frontend quando necessário.

O layout cache-friendly continua sempre ativo.

### PR 5 — Cache hints controlados pelo perfil ✅

Enviar hints apenas quando perfil e capability do modelo/rota permitirem.

Escopo:

- capability técnica resolvida para provider, gateway, modelo e rota;
- `prompt_cache_key` ou header equivalente em OpenAI-compatible/LiteLLM/DeepSeek-like;
- chave segura derivada de provider, perfil e conversa, sem dados sensíveis;
- fallback silencioso quando não suportado.

### PR 6 — Cache control explícito ✅

Implementar cache control para providers que exigem marcação explícita.

Escopo:

- Anthropic `cache_control` em blocos estáveis;
- Gemini/Vertex apenas se o caminho estiver claro;
- só quando `prompt_cache.enabled=true` e `explicit_cache_control=true`;
- nunca aplicar genericamente em gateways sem capability resolvida para o modelo/rota.

### PR 7 — Custo e UX básicos ✅

Expor os resultados de cache para o usuário.

Escopo:

- tokens cache read/write/miss;
- hit rate;
- custo estimado quando possível;
- fallback claro quando provider não reporta cache;
- avisos simples quando cache está habilitado no perfil mas provider não suporta ou não reporta.

### Evidências da entrega

- Métricas e persistência: `internal/llm/usage.go`,
  `internal/llm/usage_test.go` e `internal/database/cache_token_stats_test.go`.
- Layout determinístico: `internal/prompt` e seus testes de builder.
- Política e hints: `internal/chat/prompt_cache.go`,
  `internal/chat/prompt_cache_test.go` e providers em `internal/llm`.
- Perfil e UX: `frontend/src/components/profiles/ProfileChatSection.test.tsx`
  e `frontend/src/components/chat/TokenStatsModal.test.tsx`.
- Cache control explícito Anthropic: commit `e622bbd5`.

Não foi encontrado no repositório nem no histórico acessível um registro
reproduzível de chamada real/manual em provider mostrando cache read/hit. Os
testes comprovam parsing, persistência, propagação, hints, cache control e UX,
mas não substituem esse critério operacional.

## Riscos

- Provider/gateway pode reportar métricas incompletas ou inconsistentes.
- Cache hints podem ser ignorados silenciosamente por gateways.
- `cache_control` explícito pode quebrar chamadas se aplicado em provider incompatível.
- Reordenar o system prompt pode alterar ligeiramente a prioridade percebida pelo modelo.
- Prefixo estável grande demais pode aumentar custo em providers sem cache efetivo; por isso layout cache-friendly não deve significar despejar mais conteúdo.

## Critérios de aceitação

- [x] AEP reflete que skills são estáticas e sem templates.
- [x] Métricas de cache são capturadas quando o provider reporta.
- [x] Métricas são persistidas e aparecem nas estatísticas.
- [x] System prompt é montado com conteúdo estável antes de conteúdo dinâmico.
- [x] Controles de contexto existentes continuam funcionando: `ContextWindow`, `MaxContextMessages`, `MinContextMessages`, resumo e `summary_up_to_message_id`.
- [x] Provider hints e cache control dependem da configuração de cache do perfil.
- [x] Ativação, budgets e settings de Context Providers são configurados pela AEP-0075.
- [x] Chaves de cache são derivadas sem conteúdo de mensagens ou secrets, conforme testes de `internal/chat/prompt_cache_test.go`.
- [ ] Pelo menos um provider compatível mostra cache read/hit em uso real ou manual, com evidência reproduzível registrada.
