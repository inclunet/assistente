---
title: "Listas de Tarefas"
weight: 4
---

# Listas de Tarefas

O sistema de listas de tarefas permite gerenciar tarefas com workflows customizáveis, suporte a subtarefas e visualização em lista ou kanban.

## Conceito

Cada lista de tarefas possui:

- **Título e descrição**
- **Workflow**: Define os status possíveis e transições permitidas
- **Tarefas**: Itens com título, descrição e subtarefas
- **Modo de visualização**: Lista ou Kanban

## Operações

### Listas

| Ação | Descrição |
|---|---|
| **Criar** | Nova lista com título e descrição |
| **Editar** | Alterar título e descrição (menu Configurações da lista) |
| **Clonar** | Duplicar lista com workflow e tarefas (menu Configurações) |
| **Deletar** | Remover lista completamente (menu Configurações) |

### Configurações da lista

Ao criar uma lista, uma disputa transitória pelo banco pode causar uma breve
espera enquanto outra gravação termina. A lista e seu workflow são salvos juntos;
uma falha não deve deixar uma lista criada pela metade. O limite de listas e a
unicidade do slug também são conferidos durante essa gravação.

O botão **Configurações** na toolbar da lista reúne as ações administrativas:
editar a lista, editar o workflow, ações customizadas, duplicar, limpar e
apagar. O vínculo da lista com uma conversa é automático, via chat embutido
da aba.

O botão informa ao leitor de telas que abre um menu e se ele está expandido.
Com o foco no botão, use Enter ou Espaço para abrir as opções.
Se a edição da lista falhar, o formulário permanece aberto com os dados
digitados e a interface informa o erro, sem confirmar o salvamento.

### Tarefas

| Ação | Descrição |
|---|---|
| **Criar tarefa** | Com título, descrição e tarefa-pai (subtarefas) |
| **Atualizar status** | Mover tarefa entre status (validado pelo workflow), no Kanban ou no seletor de status dos detalhes do card |
| **Reordenar** | Arrastar tarefas dentro de um status |
| **Subtarefas** | Criar tarefas filhas para quebrar em partes menores |

### Copiar o código de um card

Nos detalhes do card, o código de referência externa aparece como um botão,
separado do status. Clique nele ou use Tab e Enter/Espaço para copiar o código
para a área de transferência. A confirmação é exibida e anunciada pelo leitor
de telas. Se a cópia falhar, uma mensagem permite identificar a falha e tentar
novamente. Quando há um link cadastrado, use **Abrir link do card** ao lado do
código para acessar o sistema de origem.

### Workflow

Cada lista tem seu próprio workflow com:

- **Status**: Lista de status possíveis (ex: A Fazer, Em Progresso, Concluído)
- **Transições**: Regras de quais status podem avançar para quais (configuradas no detalhe de cada status)
- **Reordenação**: Status podem ser reordenados (Alt+Setas no grid)

### Editar workflow e ações customizadas

As telas **Editar Workflow** e **Ações customizadas** (menu Configurações)
salvam cada alteração na hora: criar, editar, apagar ou reordenar já persiste,
sem botão Salvar. Ao abrir, o foco fica no grid.

- **Ctrl+N** cria um novo status ou uma nova ação customizada.
- **Enter** no grid abre a edição do item focado; **Aplicar** salva e volta ao grid.
- **Esc** fecha a tela (ou só o formulário do item, se ele estiver aberto).
- Ao apagar um status que ainda tem tarefas, o Assistente pergunta para qual
  status movê-las antes de remover.
- Se o salvamento falhar, a mensagem de erro aparece e a tela volta ao último
  estado salvo; no formulário do item, o que foi digitado é mantido para tentar
  de novo.
- Se o workflow ou as ações forem alterados em outro lugar enquanto a tela está
  aberta (em outra aba ou pelo agente), o Assistente não sobrescreve essa
  alteração. Ele avisa, atualiza a tela com a versão atual e mantém o que você
  digitou no formulário, para você conferir e aplicar de novo. Se o item que você
  editava foi apagado, o aviso diz isso e o formulário fecha.

#### Ações com contexto de coluna

Em **Onde aparece**, marque **Coluna do Kanban** para usar o status da coluna
na ação. A toolbar usa a coluna atual do quadro. O botão direito no cabeçalho
ou no espaço da coluna usa a coluna onde você abriu o menu, mesmo se estiver
vazia. Pelo teclado, use **Shift+F10** ou a **tecla Menu**. Em um card, abra
o submenu **Ações da coluna**. Em uma coluna vazia, o gesto abre esse menu
diretamente. A coluna fica definida quando você aciona a ação. Se houver
confirmação, o diálogo identifica essa coluna.

Use `.column.id` (ID numérico do status) e `.column.label` (nome do status) em
`when`, no modelo de payload e no link. A condição `when` é verificada para
cada coluna antes de exibir a ação. O evento inclui `column_id` e
`column_label`, preenchidos pelo Assistente a partir do workflow.
**Menu do quadro** continua disponível para ações gerais da lista. Se uma ação
tiver as duas superfícies, a toolbar do Kanban usa a versão contextual sempre
que houver uma coluna atual. Nesse caso, a condição da coluna determina se a
ação aparece.

## Modos de Visualização

- **Lista**: Visualização linear com agrupamento por status
- **Kanban**: Colunas por status, com drag-and-drop

Alterne entre modos via botão na toolbar.

### Listas grandes

A tela carrega até 100 tarefas principais por vez, preservando a ordem visual e
as subtarefas de cada item. Na visualização em lista, use **Carregar mais
tarefas** para buscar a página seguinte. No Kanban, as páginas restantes são
carregadas automaticamente, em sequência, até que todas as colunas estejam
completas. O quadro já pode ser navegado assim que os primeiros cards aparecem;
as páginas seguintes entram em segundo plano sem retirar o foco do card atual.
O progresso fica visível e é anunciado de forma discreta. Se uma página falhar,
os cards disponíveis continuam utilizáveis e a tela oferece uma ação para
tentar novamente.

Essa paginação evita que abrir ou atualizar um quadro grande dispare todas as
consultas ao mesmo tempo. Ela não remove nem reordena tarefas: cada página
continua exatamente do cursor anterior.

A tela de listas carrega primeiro apenas os dados do catálogo e as contagens,
sem baixar os cards de todas as listas. Os cards da lista escolhida aparecem em
páginas; subtarefas em qualquer profundidade acompanham a tarefa principal. Se
você sair do Kanban durante uma página lenta, o carregamento para antes da
próxima página e pode continuar normalmente ao voltar.

## Integração com IA

O assistente pode gerenciar listas de tarefas via tool calling:

- `list_task_lists` — listar todas as listas
- `create_task_list` — criar nova lista
- `create_task` — adicionar tarefa
- `update_task_status` — mover tarefa entre status

Isso permite pedir ao assistente: "crie uma lista de tarefas para o projeto X" ou "mova as tarefas concluídas".

### Filtrar e paginar tarefas

Para boards grandes e automações, a tool `task_list` aceita consultas
limitadas no banco. Informe `task_list_id` ou `task_list_slug` e combine:

- `status_id`: retorna apenas tarefas daquele status do workflow;
- `limit`: limita a página entre 1 e 100 tarefas (padrão 100);
- `sort`: usa `created_at:asc` (padrão) para as primeiras criações,
  `created_at:desc` para as últimas criações ou `updated_at:desc` para as
  atualizações mais recentes na base local. O ID desempata na mesma direção.
- `cursor`: continua a partir do `next_cursor` retornado pela página anterior.

O cursor indica uma posição na ordenação. Um card atualizado entre duas
páginas pode mudar de posição na consulta com `updated_at:desc`.
A comparação segue os valores armazenados no SQLite. Se a base tiver
horários com offsets de fuso diferentes, a ordem pode divergir da ordem em UTC.

O resultado informa `has_more` e `next_cursor`. Enquanto `has_more` for
verdadeiro, envie o cursor seguinte mantendo a mesma lista, o mesmo
`status_id` e o mesmo `sort`. O cursor é opaco: não deve ser editado nem
reutilizado com outro filtro.

Exemplo para buscar as 20 tarefas mais antigas do status 1:

```json
{
  "task_list_slug": "noticias-tai",
  "status_id": 1,
  "limit": 20,
  "sort": "created_at:asc"
}
```

As páginas são planas para que `limit` seja um limite real. Subtarefas
aparecem como itens próprios com `parent_id`. Sem os parâmetros de filtro e
paginação, a leitura completa anterior continua disponível e preserva a
hierarquia.

### Ler e paginar notas

A tool `task_note` mantém as operações existentes de criação, atualização e
sincronização. Para ler notas sem alterar dados, envie `list: true`. A consulta
é feita diretamente no banco, retorna no máximo 100 itens e pode ser global ou
limitada a uma tarefa:

- `task_id`: UUID exato da tarefa;
- `task_code`: código da tarefa, opcionalmente desambiguado por
  `task_list_id` ou `task_list_slug`;
- `source`: origem externa exata, como `jira`;
- `type`: `1` interna, `2` cliente, `3` agente ou `4` sistema;
- `external_id`: identificador exato do comentário remoto;
- `external_parent_id`: identificador exato do pai ou da thread;
- `limit`, `sort` e `cursor`: mesmo contrato de páginas estáveis usado para
  tarefas.

Nos filtros externos, omitir o campo significa “não filtrar”. Enviar `null`
seleciona notas sem aquele valor; por exemplo,
`"external_parent_id": null` retorna notas no nível principal. Strings vazias
não são aceitas como filtro.

Exemplo para processar respostas de clientes mais antigas:

```json
{
  "list": true,
  "type": 2,
  "limit": 20,
  "sort": "created_at:asc"
}
```

O resultado contém `notes`, `has_more` e `next_cursor`. Para continuar, repita
`list: true`, os mesmos filtros, `limit` e `sort`, acrescentando o cursor
recebido. O cursor é opaco e não funciona com filtros diferentes. A ordem usa
`created_at` e o UUID da nota como desempate determinístico.

### Consultar cards e notas em lote

Para localizar cards, use `task_list` com a lista e um conjunto de códigos ou IDs, por exemplo `{"task_list_slug":"minha-lista","codes":["FSD-123","FSD-456"]}`. Cada card na página traz seu `code`. Para consultar notas de vários cards, use `{"list":true,"task_list_slug":"minha-lista","task_ids":["uuid-1","uuid-2"],"source":"jira"}` em `task_note`. Acrescente `external_ids` para selecionar comentários específicos.

Cada conjunto aceita de 1 a 100 entradas. Espaços nas extremidades são removidos, repetições contam como um único valor e a caixa é preservada. Os filtros se combinam por interseção. Para continuar, envie o `next_cursor` com a mesma lista, filtros e ordenação. O `limit` controla apenas a quantidade de resultados por página.

## Deep Links

Acesse uma lista diretamente via: `assistente://tasklist/{id}`
