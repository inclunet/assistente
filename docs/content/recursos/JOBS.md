---
title: "Jobs — Automação"
weight: 5
---

# Jobs (automação)

Jobs são automações do tipo "uma ferramenta por disparo": cada job chama uma tool do catálogo quando um gatilho acontece, com entradas fixas ou por template.

Os perfis **Padrão**, **Programação** e **Editor de Texto** oferecem `job` e
`job_pipeline` sob demanda. No chat, você pode pedir para criar uma automação
agendada ou acionada por evento, consultar falhas de um job ou habilitar um grupo
de jobs em conjunto. Para usar essas ferramentas num canal externo, habilite-as
no perfil associado ao canal.

## Preservar um job de plugin

Abra o job e escolha **Criar cópia independente**. A cópia usa a última versão
salva na sua conta. Para incluir alterações que você ainda está editando,
salve o original primeiro. A cópia começa desativada. Revise suas entradas e
ative-a quando quiser. As autorizações de perfil e o histórico continuam
associados ao original. Você também pode fazer a cópia depois de remover o plugin.

## Definições de saída e atalhos

A definição completa usada para identificar o job aceita até **1 MiB** de JSON
serializado, incluindo schema de saída, entradas e demais campos de execução. O limite vale tanto antes quanto depois da canonicalização JSON (que pode expandir números em notação científica).
Esse limite é da configuração; não define o tamanho máximo da resposta da tool.

Jobs sem hotkey não participam da montagem dos atalhos globais. Se a definição
de um job com hotkey for inválida ou exceder esse limite, os atalhos desse job
ficam indisponíveis e um aviso identifica o job no log. Os demais atalhos e o
envio de mensagens continuam disponíveis. Corrija a configuração e recarregue
os jobs para reavaliar seus atalhos; o conteúdo persistido não é apagado.

Veja também [Comandos e acionadores](../COMANDOS/).

## Persistência sob carga

O registro incremental de execução reserva a escrita no SQLite antes de ler
o estado que vai atualizar. Estado, evento e encaminhamento para ativações de
comandos são gravados juntos, sem repetir a execução da ferramenta. A espera
pelo banco inclui as consultas iniciais e a obtenção de conexão, com orçamento
total de até quatro segundos (ou o prazo menor do chamador). Um writer externo mantido por muito
tempo ainda pode produzir erro no log; a correção não elimina toda contenção.

## Conceito

- Cada job tem nome, pipeline opcional, entradas e política de erro (`retry`/`skip`/`stop`).
- A estratégia `retry` repete falhas transitórias até `max_retries`; falhas
  permanentes classificadas pela tool, como argumentos/configuração inválidos,
  profile indisponível ou autorização sem interlocutor, encerram o run na
  primeira tentativa.
- Em `run_command`, se o prazo vencer após a aprovação, o job encerra a
  tentativa. Isso vale também quando a política dispensa o diálogo.
- Se `output.map` falhar depois que a ferramenta concluir a execução, o job
  informa o erro e preserva o registro da chamada. Isso inclui falhas ao
  consultar um segredo no mapeamento. Uma nova execução exige outra chamada.
- Armazenado no SQLite, com retenção de 30 dias e isolado por usuário.
- Gerenciado em **Jobs**: grid com busca, criar/editar, ativar/desativar, ver logs e timeline.

## Subagentes com perfil específico

Quando a tool de um job é `subagent` e o input `profile` aponta para um perfil
específico, o aplicativo pede uma autorização explícita no desktop. A permissão
vale somente para aquele usuário, job, perfil alvo e configuração da expressão
de `profile`.

- Profile literal: ao salvar ou ativar sem permissão, confirme uma vez. Se
  recusar ou fechar o diálogo, o job fica salvo desativado.
- Profile por template: abra **Perfis autorizados para este job** no editor e
  autorize cada perfil instalado separadamente. O valor recebido de um evento
  nunca é liberado automaticamente. Se o template resolver para vazio, a
  execução falha em vez de herdar outro perfil.
- Se você alterar a expressão de `profile` no editor, salve o job antes de
  autorizar ou revogar perfis; os controles ficam indisponíveis enquanto o
  rascunho diverge da configuração salva.
- Use **Revogar** ao lado de um perfil para impedir execuções futuras. Uma
  execução que já começou não é interrompida.
- Alterar a expressão de `profile`, excluir o job ou excluir o perfil revoga a
  permissão aplicável. Alterações de nome, descrição ou prompt não pedem nova
  autorização.

Importar ou duplicar um job nunca importa permissões. Sem um grant válido,
disparos cron/event/headless falham antes de criar conversa ou run de subagente
e não abrem diálogo.

Na atualização que introduz esse controle, jobs `subagent` antigos com um
`profile` explícito são desativados até que cada perfil necessário seja
autorizado. Jobs que omitem esse input e herdam o profile continuam inalterados.

## Navegação e ações pelo teclado

- Navegue pelas células da grade com as setas e pressione `Enter` para abrir os logs do job focado.
- Pressione `Delete` para excluir o job focado. A exclusão sempre pede confirmação.
- Jobs não usam seleção múltipla. Depois de excluir, ativar/desativar, executar ou fechar um menu/modal, o foco retorna a uma célula válida da grade.
- Se um filtro remover o job focado, a referência é reconciliada com a lista visível. Quando não houver jobs, o foco retorna a um controle utilizável da página.

## Gatilhos

- `cron` (expressão), `interval` (`a cada 30m`), `event` (reage a `on_success`/`on_failure` de outro job), `hotkey`, `manual` e `webhook`.
- Vários por job; campo `when` filtra o disparo.

## Execução e encadeamento

Jobs publicam eventos (`on_success`/`on_failure`) no barramento interno; outros
jobs com gatilho `event` reagem, formando pipelines. O histórico do run guarda
estado, trigger, duração, erro e a timeline operacional. Ao abrir os detalhes,
tool, entradas redigidas e saída são lidas da invocação técnica associada; não
há uma segunda cópia desses payloads no run. O replay em `dry-run` usa essa
invocação canônica e fica indisponível quando a entrada foi redigida. Se um
comando usa um template de segredo, o campo `command` também aparece redigido
nos metadados do resultado, tanto em execuções como em testes de ferramenta.
O histórico do terminal persistente e o contexto que você envia dele ao chat
também usam esse comando redigido. O programa recebe o valor resolvido e o
texto que ele imprimir em sua própria saída continua visível.

Jobs autônomos e o teste manual de ferramenta do catálogo não têm interlocutor,
mesmo com uma conversa aberta no aplicativo. Se o comando depender de uma
nova confirmação, a tentativa termina antes da execução. Um comando comum
pode prosseguir quando a política o permite ou existe uma concessão válida.
A opção de testar ferramentas com efeitos não concede autorização de shell.

Quando uma chamada traz a origem de uma conversa e precisa de consentimento,
a pergunta chega ao desktop ou ao canal dessa conversa. No Slack, o texto da
pergunta conserva referências como `<!channel>` e `<url|rótulo>` literalmente.
Links da pergunta aparecem como texto, com as prévias de sites e mídia desativadas.
Se o corpo da pergunta contiver caracteres de controle ou de formatação invisíveis,
o canal o mostra entre aspas e representa esses caracteres por sequências de escape.

Em um terminal persistente, a pergunta informa que o diretório atual pode ter mudado. Um diretório público chamado `[redacted]` segue a política normal da chamada. A proteção depende da origem do valor no cofre.

Para comandos protegidos, a decisão vale apenas para aquela execução. A pergunta pode mostrar
o template original, por exemplo `example {{ secret "token" }}`, se ele contiver
o nome literal do programa seguido apenas de referências simples ao cofre.
Se o programa vier do cofre, a pergunta informa que os detalhes ficam ocultos.
Quando houver outros dados, ela mostra no máximo o nome verificável
do programa. O valor resolvido e o diretório ficam ocultos.

Quando apenas o diretório de trabalho vem do cofre, a pergunta mostra o
comando e oculta o caminho. A autorização vale para uma execução. O terminal
usa o diretório escolhido e o oculta nos metadados e na lista de sessões,
inclusive ao retomar um terminal persistente. A saída do shell continua
visível. O prompt interativo e comandos que imprimem o diretório podem
mostrá-lo nessa saída.

Eventos não ficam em fila. Quando nenhum consumidor está habilitado — porque o
job ou a pipeline consumidora foi desativado — o evento é descartado e não
aparece no run como emitido. O log registra um aviso limitado por evento para
facilitar o diagnóstico sem repetir a mesma mensagem continuamente. Reative o
consumidor antes do próximo disparo do produtor para retomar o encadeamento.

### Origem dos eventos de tasklists

As mutações de tasklists usam uma entrada interna autenticada no desktop.
Quando há um job inscrito, o backend identifica a origem e vincula o disparo
ao usuário e à sessão atuais. Campos recebidos no payload não concedem essa
autoridade. Jobs encadeados preservam a origem, sem reiniciar o histórico.

Se a sessão mudar antes da execução, a origem antiga não autoriza ativação de
camadas de comandos. Isso não transforma todos os eventos do barramento em
eventos confiáveis nem concede permissões às custom actions. A publicação de
eventos de domínio continua best-effort: uma falha é registrada no log e não
desfaz a mutação da tasklist já concluída.

## Encerramento da manutenção

Ao fechar o aplicativo, a manutenção é cancelada e seu término é aguardado.
Esse cancelamento esperado não é registrado como falha de retenção. Erros de
armazenamento e estouros do prazo operacional continuam aparecendo no log.

Para ler apenas uma entrada de configuração, use a ferramenta `job` com `{"job_id":"meu-job","field":"inputs.jql"}`. A leitura aplica a mesma proteção de segredos da definição completa. Use chaves de objeto separadas por ponto. Sem `field`, a ferramenta lê a definição inteira.

## Publicar um evento por item

Em `events.for_each`, use `data.items` para percorrer o array no resultado da tool ou `event.data.items` para percorrer o array do evento de entrada. O prefixo `event.` é reservado. Caminhos aninhados usam pontos.

Para cada item, `emit_when` decide se ele deve ser publicado e `payload_template` monta o conteúdo. Ambos podem usar `.output` (item atual), `.event` (evento original) e `.tool_output` (resultado completo da tool). Para encaminhar o resultado completo durante o fan-out, selecione-o explicitamente no template.

Um array vazio encerra a publicação normalmente com zero eventos. Um caminho ausente ou que aponte para outro tipo também suprime a publicação e registra `invalid_for_each` na execução. A tool já terminou com sucesso e não será repetida.

## Comparar datas antes de atualizar

Para emitir um evento de atualização quando as datas diferirem, use a condição abaixo.

```yaml
events:
  emit_when: '{{ not (sameInstant .event.updated .output.external_updated_at) }}'
```

`sameInstant` compara o instante, inclusive as frações de segundo até nanossegundos. Aceita `Z` e offsets como `-03:00` ou `-0300`. Uma data ausente, inválida ou com precisão superior a nanossegundos resulta em `false`, permitindo a atualização nesse exemplo. A função também aceita valores de tempo nativos do template, como `.now`.
