# AEP-0034: Unified Workspace

- **Status**: Done
- **Autor**: Leonardo Gleison Ferreira
- **Data**: 2026-03-20

## Resumo

Unificação da experiência do Assistente em torno do conceito de **Workspace** — um container de abas mistas (chat, editor, terminal, tasklist) que substitui a navegação fragmentada entre mini apps separados. Abas de qualquer tipo coexistem na mesma barra, eliminando troca de contexto.

## Motivação

Hoje o Assistente tem vários mini apps (chat, editor, terminal, e o futuro tasklist), cada um com seu próprio sistema de abas e navegação. O usuário precisa ir para o editor, voltar pro terminal, ir pra tasklist — fragmentando o contexto de trabalho.

O padrão de abas se repete em todos eles: são sessões paralelas dentro de um container. Mas vivem isolados, sem relação entre si.

### Problemas

- **Fragmentação de contexto**: trocar de app = trocar de contexto mental
- **Navegação ineficiente**: ir e voltar entre áreas diferentes
- **Abas duplicadas**: cada app tem seu sistema de abas independente
- **Sem relação**: chat não sabe que existe um terminal ou editor relacionado
- **Sem agrupamento**: não há como organizar abas por projeto ou atividade

## Filosofia

```
Mini apps separados   →  Tipos de aba dentro de um workspace
Navegação entre apps  →  Navegação entre abas (Ctrl+Tab)
Contexto fragmentado  →  Contexto unificado
Cada app com suas abas →  Uma barra de abas com tipos mistos
```

## Modelo Core

### Três camadas

```
Conteúdo (entidade independente da aba)
  │  Conversa, arquivo, terminal session, tasklist
  │  Tem ID único; a persistência depende do domínio
  │
Aba (view de um conteúdo dentro de um workspace)
  │  Pertence a UM workspace (morre com ele)
  │  Aponta para UM conteúdo
  │  Tem posição, ordem, estado visual
  │
Workspace (container de abas)
     Criado pelo usuário, tem nome e ID
     Contém N abas (exclusivas dele)
     1 workspace ativo por janela do app
```

### Regras fundamentais

| Regra | Detalhe |
|-------|---------|
| Mesmo conteúdo em workspaces diferentes | ✅ Cada workspace tem sua própria aba apontando pro conteúdo |
| Mesmo conteúdo 2x no mesmo workspace | ❌ No máximo 1 aba por conteúdo por workspace |
| Deletar workspace | Abas morrem, conteúdo sobrevive |
| Deletar conteúdo | Abas que apontam pra ele em qualquer workspace são removidas |
| 1 janela do app | 1 workspace ativo, workspace picker pra alternar |
| Múltiplas janelas | Cada janela pode ter um workspace diferente |
| Reabrir app | Abre no último workspace usado |
| Workspace novo | Sempre abre com 1 aba de chat vazia |
| Limite de abas | Ilimitado |
| Limite de workspaces | Ilimitado |
| Abas órfãs | Permitidas — qualquer aba pode existir sem depender de outra |

Sessões de terminal são a exceção quanto à persistência: conforme a AEP-0089,
o `terminalId` identifica um PTY vivo e não sobrevive ao processo do
Assistente. A independência continua válida durante sua vida — fechar uma aba
não encerra a sessão, e outra aba ou chat pode referenciá-la. Um transcript
encerrado, quando preservado, não é uma sessão reconectável.

### Diagrama

```
┌─ Workspace "On-call" (janela 1) ──────────────────────┐
│ [💬 FSD-456] [💬 FSD-789] [✅ Tickets] [>_ terminal]  │
│      │            │            │              │        │
│      ▼            ▼            ▼              ▼        │
│   conv-abc    conv-def    tasklist-01    term-sess-1   │
└────────────────────────────────────────────────────────┘
                    │
                    │ mesmo conteúdo (conv-def)
                    │
┌─ Workspace "Review" (janela 2) ───────────────────┐
│ [💬 FSD-789] [📝 notas.md]                         │
│      │            │                                │
│      ▼            ▼                                │
│   conv-def    file-notas                           │
└────────────────────────────────────────────────────┘
```

## Tipos de Aba

| Tipo | Ícone | Conteúdo | Toolbar específica |
|------|-------|----------|-------------------|
| Chat | 💬 | Conversa com LLM | Modelo, perfil, título, limpar, exportar |
| Editor | 📝 | Edição de arquivo | Arquivo, linguagem, salvar, encoding |
| Terminal | >_ | Shell interativo | Shell, diretório atual, limpar |
| Tasklist | ✅ | Lista de tarefas | Filtros, ordenação, fonte (local/jira) |

### Chat modal por aba

Editor, terminal e tasklist podem abrir um **chat modal** vinculado à própria aba do workspace. Esse modal:

- Usa a **mesma conversa persistida por aba** usada por uma aba de chat dedicada
- Usa o **mesmo pipeline de envio** do chat principal, sempre endereçado por `conversationId`
- Deriva o contexto da superfície ativa a partir de `WorkspaceTab.state` + contexto transitório do envio
- Não cria um produto paralelo; é apenas outra superfície para a mesma conversa

Se a aba ainda não tiver conversa, o `conversationId` é criado sob demanda e persistido na configuração da aba do workspace antes do primeiro envio.

### Contrato com o chat

O workspace continua sendo o dono do contrato persistido da aba:

- `tab.type` identifica a superfície
- `tab.state` identifica o conteúdo persistido da aba

Quando a superfície envia uma mensagem ao chat, ela deriva dois blocos:

- `surfaceState`: espelho de `tab.state`
- `surfaceContext`: contexto transitório do envio atual

Isso evita criar um modelo paralelo para chat modal e mantém o contrato do workspace como fonte de verdade.

## Split View e Acessibilidade

O workspace suporta split view — múltiplas abas visíveis simultaneamente na tela.

Porém, para acessibilidade (leitor de tela), o comportamento é **sempre 1 aba por vez**. O split é puramente visual e não altera a semântica de navegação.

## Layout da Janela

```
┌─────────────────────────────────────────────────────────────┐
│ Workspace Toolbar                                           │
│ [📂 On-call ▾] [+ ▾]                      [🔍] [⚙️]       │
├─────────────────────────────────────────────────────────────┤
│ Tablist                                                     │
│ [💬 FSD-456] [💬 FSD-789] [✅ Tickets] [>_ terminal]       │
├─────────────────────────────────────────────────────────────┤
│ Content Panel Toolbar                                       │
│ (específica do tipo de aba ativa)                           │
├─────────────────────────────────────────────────────────────┤
│                                                             │
│ Content Area                                                │
│ (conteúdo da aba ativa)                                     │
│                                                             │
├─────────────────────────────────────────────────────────────┤
│ Status Bar (futuro)                                         │
│ Jobs rodando, conexões MCP, notificações                    │
└─────────────────────────────────────────────────────────────┘
```

### Camadas

| Camada | Responsabilidade | Sempre visível |
|--------|-----------------|----------------|
| **Workspace Toolbar** | Identidade do workspace, criar/trocar, ações globais | Sim |
| **Tablist** | Abas do workspace, navegação, criar/fechar/mover | Sim |
| **Content Panel Toolbar** | Ações específicas do tipo de conteúdo ativo | Sim (muda conforme a aba) |
| **Content Area** | O conteúdo em si | Sim |
| **Status Bar** | Info contextual, jobs, status de conexões | Futuro |

### Landmark Navigation (F6)

F6 cicla entre as landmarks em ordem circular. Shift+F6 faz o ciclo inverso.

```
F6 →  Workspace Toolbar
F6 →  Tablist
F6 →  Content Panel Toolbar
F6 →  Content Area
F6 →  Status Bar (quando existir)
F6 →  Workspace Toolbar  ← volta ao início
```

Cada landmark é uma ARIA landmark region. Dentro de cada região, Tab e setas navegam os elementos internos.

## Atalhos de Teclado

### Workspace

| Atalho | Ação |
|--------|------|
| **Ctrl+Shift+N** | Novo workspace |

### Abas

| Atalho | Ação |
|--------|------|
| **Ctrl+T** | Nova aba (chat por padrão) |
| **Ctrl+N** | Menu "Criar..." (chat, editor, terminal, tasklist) |
| **Ctrl+W** | Fecha aba ativa |
| **Ctrl+F4** | Fecha aba ativa (alternativo) |
| **Ctrl+Tab** | Próxima aba |
| **Ctrl+Shift+Tab** | Aba anterior |
| **Ctrl+PageDown** | Próxima aba |
| **Ctrl+PageUp** | Aba anterior |
| **Ctrl+1..9** | Vai direto pra aba N |

### Chat

| Atalho | Ação |
|--------|------|
| **Ctrl+M** | Abre o seletor de modelos do chat interativo ativo |
| **Ctrl+H** | Abre o histórico do painel de chat ativo |
| **Ctrl+P** | Abre o seletor de perfil de interação do chat ativo |
| **Ctrl+L** | Limpa a conversa do painel de chat ativo |

Os quatro atalhos são contextuais à surface de chat ativa. Não são capturados
quando o foco pertence a Monaco, campo editável, terminal, modal ou diálogo
incompatível, menu, picker já aberto ou outra surface; repetições de tecla são
ignoradas. O chat modal é a exceção entre os modais: quando estiver aberto,
somente a toolbar desse modal, se ele estiver no topo, responde aos atalhos.

Observação: quando um **chat modal** estiver aberto, a troca de abas fica bloqueada até ele ser fechado. Isso evita que o modal continue apontando para uma superfície diferente da aba original.

### Movimentação (Alt+Setas — convenção interna)

| Atalho | Ação |
|--------|------|
| **Alt+←** | Move aba pra esquerda (com foco na aba) |
| **Alt+→** | Move aba pra direita (com foco na aba) |
| **Alt+↑** | Move aba pra esquerda (alias — tablist é single row) |
| **Alt+↓** | Move aba pra direita (alias — tablist é single row) |

Alt+Setas é contextual — o foco deve estar no elemento (aba) para movimentá-lo. Dentro de outros componentes (editor, tasklist), Alt+Setas move o elemento focado naquele contexto.

### Menu Ctrl+N

```
Criar nova aba:
  💬 Chat              Ctrl+N, C
  📝 Editor            Ctrl+N, E
  ✅ Tasklist           Ctrl+N, T
  >_ Terminal          Ctrl+N, R
```

## Workspace Toolbar

```
┌─────────────────────────────────────────────────────────┐
│ [📂 On-call ▾]  [+ ▾]                  [🔍] [⚙️]      │
│  workspace picker  new tab               busca  config  │
└─────────────────────────────────────────────────────────┘
```

### Workspace Picker

```
Workspaces:
  ● On-call                   ~/dev/assistente
    Dev Assistente             ~/dev/assistente
    Pessoal                    (avulso)
  ──────────────
  🔍 Buscar workspace...
  ──────────────
  + Novo workspace            Ctrl+Shift+N
  📁 Abrir pasta como workspace...
```

## Páginas de Listagem

Cada tipo de conteúdo que precisa de gerenciamento tem uma **página de listagem** acessível como área default ou via navegação.

### Comportamento

| Ação | Resultado |
|------|----------|
| Clica no item da lista | Abre **modal** com o detalhe |
| Menu de contexto → "Enviar ao workspace" | Cria aba no workspace ativo com esse conteúdo |
| Menu de contexto → "Renomear" | Renomeia o conteúdo |
| Menu de contexto → "Deletar" | Deleta o conteúdo (remove abas em todos os workspaces) |

### Listagens

| Página | Descrição |
|--------|-----------|
| `ChatHistory` | Histórico de conversas — busca, listagem, acesso |
| `TasklistLibrary` | Acervo de tasklists — listagem, criar, gerenciar |

Editor não tem listagem própria. Terminal oferece, na toolbar da aba, um
seletor das sessões vivas definido pela AEP-0089; transcripts encerrados podem
ganhar uma listagem de auditoria separada em evolução posterior.

### Componentes reutilizáveis

O componente de detalhe é o mesmo tanto no modal da listagem quanto na aba do workspace:

| Componente | Usado em |
|------------|----------|
| `ChatView` | Modal da ChatHistory + aba no workspace |
| `EditorView` | Aba no workspace |
| `TerminalView` | Aba no workspace |
| `TasklistView` | Modal da TasklistLibrary + aba no workspace |

## Persistência

### Decisões

| O quê | Onde | Formato |
|-------|------|---------|
| Estado do workspace + abas | `.assistente/workspace.yaml` | Arquivo YAML |
| Conversas | DB (como hoje) | SQLite/IndexedDB |
| Índice de workspaces do cliente | Banco selecionado, escopo local do desktop (AEP-0118) | Tabelas normalizadas |

### Localização do workspace

| Tipo | Caminho |
|------|---------|
| Vinculado a pasta/projeto | `<pasta>/.assistente/workspace.yaml` |
| Avulso (criado na UI) | `~/.assistente/workspaces/<id>/.assistente/workspace.yaml` |
| Default (primeira abertura sem diretório) | `~/.assistente/workspace.yaml` |

### Compatibilidade publicada

Workspaces foram publicados a partir da 0.2.0; a 0.1.9 ainda não continha este
domínio. Fixtures de 0.2.0, 0.3.0, 0.4.0 e 0.5.0 atravessam diretamente o
loader atual e cobrem remap de conversa/tasklist, estado de editor/terminal,
perfil base e override por aba. O remap só é removido depois que todos os
workspaces conhecidos foram persistidos, mantendo a migração idempotente.

### Resolução ao abrir o app

```
App abre em <path>
  │
  ├── <path>/.assistente/workspace.yaml existe?
  │     └── Sim → carrega esse workspace
  │
  ├── Não → é um diretório válido?
  │     └── Sim → cria workspace novo ali
  │
  └── Sem path (abriu o app direto)?
        └── Carrega último usado (via banco)
              └── Se não tem histórico → default
```

### Entrada do desktop (16/11/2026)

O argumento posicional é a escolha explícita de pasta: `assistente .` e
`assistente "caminho"`. Sem argumento, `Initialize("")` restaura o último
workspace ou cria o padrão na home. O cwd herdado do launcher não escolhe
workspace. `--workdir` deixa de constar nas chamadas do instalador e é recusado.
O workspace é inicializado após as migrações existentes e antes dos serviços; sua pasta alimenta o diretório inicial das tools e dos terminais. Isso não redefine a resolução do banco nem muda o cwd do processo. A reserva
existente continua apenas apresentando uma instância já aberta (AEP-0111).
Consumidores não desktop, como `asst`, conservam seu comportamento de cwd.

No desktop, falha de inicialização do workspace deve alcançar o resultado do startup,
que já impede autenticação sobre serviços incompletos e reporta o erro.
No desktop, não expor o controller como pronto após uma falha de criação/carregamento. A CLI conserva o registro do erro e a continuidade dos comandos que não dependem de workspace.

Evidências automatizadas: `TestWorkspaceStartupRestoresLastWithoutUsingLauncherDirectory`
(contraprova falha na versão anterior), `TestWorkspaceStartupEmptyDirectoryHasChatAndCommandContext`,
`TestWorkspaceStartupFirstLaunchUsesHomeDefault`,
`TestWorkspaceStartupFailureDoesNotExposeController`, `TestWorkspaceStartupFailureStopsStartupBeforeServices` e `TestParseWorkspaceArgs`.
A revisão remota acrescentou `TestWorkspaceStartupCLIPreservesTolerantInitialization`, `TestWorkspaceStartupDeepLinkTerminalUsesWorkspaceDirectory` e `TestInstallerWorkspaceCommandsAcceptDriveRootAndSpaces` (Windows) para preservar CLI, alcançar o controller usado pelos deep links e testar o parsing nativo dos comandos do instalador. O teste de pasta vazia gravável já passava antes: não atribui a ele a causa
histórica da falha de comandos nas máquinas atualizadas. Status permanece **Done**.

### Identificação

```yaml
# .assistente/workspace.yaml
id: "ws-a1b2c3"          # ID único (nunca muda)
name: "On-call"           # display name (renomeável livremente)
```

Pasta de workspaces avulsos usa **ID**, não nome. O nome é só metadata dentro do YAML.

### Índice legado (importação única pelo AEP-0118)

O índice ativo reside no banco. O YAML abaixo só é lido para migração; sua
remoção exige importação confirmada e conteúdo ainda idêntico ao importado.
Workspaces avulsos antigos permanecem nos caminhos originais. O identificador
local `desktop-client-id` separa clientes antes do login, inclusive em banco
compartilhado. O AEP-0052 continua governando o acesso aos conteúdos das abas.


```yaml
# ~/.assistente/workspaces/index.yaml
last_opened: "ws-d4e5f6"
workspaces:
  - id: "ws-a1b2c3"
    name: "On-call"
    path: "~/.assistente/workspaces/ws-a1b2c3"
    last_used: "2026-03-20T14:30:00Z"
  - id: "ws-d4e5f6"
    name: "Dev Assistente"
    path: "~/dev/assistente"
    last_used: "2026-03-20T10:00:00Z"
```

### workspace.yaml

```yaml
id: "ws-d4e5f6"
name: "Dev Assistente"
created_at: "2026-03-20T10:00:00Z"
last_used: "2026-03-20T14:30:00Z"

tabs:
  active: "tab-3"
  items:
    - id: "tab-1"
      type: chat
      content_id: "conv-abc123"
      title: "Feature Workspace"
      position: 0
      model_override: claude-sonnet-4
      model_provider: anthropic

    - id: "tab-2"
      type: terminal
      content_id: "term-def456"
      title: "build"
      position: 1

    - id: "tab-3"
      type: editor
      content_id: "file-main-go"
      title: "main.go"
      position: 2
      state:
        scroll: 142
        cursor: { line: 42, col: 8 }

    - id: "tab-4"
      type: tasklist
      content_id: "tasklist-fsd"
      title: "Tickets FSD"
      position: 3
```

### Mudança de localização

| Ação | O que acontece |
|------|---------------|
| Vincular workspace avulso a uma pasta | Move `.assistente/workspace.yaml` pra nova pasta, deleta pasta avulsa |
| Desvincular de pasta | Move de volta pra `~/.assistente/workspaces/<id>/` |
| Renomear workspace | Só muda `name` no YAML, pasta não muda |

## Perfis

### Cascata

```
Perfil padrão do aplicativo (base)
  └── Perfil escolhido na conversa (opcional)
      └── Modelo escolhido na aba (opcional)
```

O aplicativo define o perfil padrão (modelo LLM, skills, comportamento). O chat guarda o perfil escolhido na conversa. Na atualização, todas as conversas existentes começam com o padrão do aplicativo. Os slugs antigos nas abas são ignorados. Modelos antigos sem identificação do provedor voltam ao modelo do perfil. Uma nova escolha de modelo vale apenas para o provedor que o ofereceu. A [issue #118](https://github.com/inclunet/assistente/issues/118) acompanha a persistência da escolha e a resolução do perfil pelo identificador da conversa em reenvios. Uma aba ainda pode escolher outro modelo. O workspace não persiste nem seleciona perfil próprio.

**Exemplo:**
- Padrão do aplicativo → perfil `programacao`, modelo `claude-sonnet-4`
- Aba "Chat rápido" → override: modelo `claude-haiku`

## Notificações

| Situação | Comportamento |
|----------|--------------|
| Atualização em workspace inativo | Badge no workspace picker (número de atualizações) |
| Ao abrir o workspace | Badge na aba específica que teve atualização |

## Integração com Jobs (AEP-0001)

### Status Bar (futuro)

```
🔄 2 jobs ativos  │  🟢 MCP: 4 connected  │  📡 Telegram: ok  │  ⚠️ 3 notificações
```

### Fluxo integrado

Com Jobs + Tasklist + Workspace, o fluxo de trabalho fica rastreável:

1. **Job busca tickets** no Jira → atualiza tasklist
2. **Tasklist** mostra tickets como abas potenciais
3. Usuário abre **aba de chat** pra investigar ticket específico
4. Chat cria **aba de terminal** se precisar rodar comandos
5. Resultado da investigação pode **voltar pro Jira** via Job

O contexto é rastreável de ponta a ponta — ticket → tasklist → conversa → ação.

## Roadmap

### v1 — Core Workspace

- Modelo workspace → abas → conteúdo
- Tipos de aba: chat, editor, terminal, tasklist
- Workspace Toolbar + Tablist + Content Panel Toolbar + Content Area
- Landmark navigation (F6)
- Todos os atalhos de teclado
- Persistência em workspace.yaml
- Índice global (index.yaml)
- Workspace picker (lista, busca)
- Perfil da conversa com modelo opcional por aba
- Páginas de listagem (ChatHistory, TasklistLibrary) com modal
- "Enviar ao workspace" das listagens
- ~~Split view (visual) com acessibilidade (1 aba por vez)~~ → Extraído para **AEP-0035**
- Restauração completa ao reabrir o app
- Mover abas entre workspaces (drag & drop / menu)
- Exportar/importar workspace (estrutura, sem conteúdo)

### v2 — Expansão

- Status Bar (jobs, MCP, notificações)
- Busca cross-workspace
- Templates de workspace (on-call, dev, etc.)
- Vinculação automática conversa ↔ ticket
- Dashboard de workspaces (visão geral de todos)

## Revisão: padrão do aplicativo e organização das barras (2026-11-16)

Status: Done (contrato original preservado; revisão implementada neste recorte).

O seletor global de perfil do workspace foi removido, incluindo seu setter e
campo YAML. `default_profile` é apenas projeção transitória do padrão do app no
snapshot versionado; não é uma configuração do workspace. Overrides por aba
permanecem prioritários. A lista de workspaces fica na toolbar do workspace,
com menu acessível e restauração de foco. A paleta usa Ctrl+Shift+P pelo catálogo
(AEP-0103), sem listener paralelo.

Evidências: `internal/workspace/command_snapshot_authority_test.go`,
`frontend/src/components/layout/Topbar.palette.integration.test.tsx` e
`frontend/src/components/pickers/Combobox.test.tsx`.