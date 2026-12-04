# AEP-0121 — Monitores de execução e eventos

**Status:** Draft

## Resumo

Um monitor acompanha uma fonte de eventos enquanto a conversa ou a automação segue trabalhando. Este AEP propõe um serviço do backend para conversar com essa fonte, controlar sua duração e entregar os eventos ao destinatário correto. O mesmo serviço atende à ferramenta `monitor`, aos jobs e aos monitores declarados por plugins. Este PR documenta o projeto. Todas as fases de implementação estão pendentes.

## Motivação

Quem pede “acompanhe o CI deste PR enquanto revisamos o código” precisa continuar a conversa e receber o resultado depois. Um subagente pode precisar de uma decisão antes de terminar. Um job pode precisar de uma mensagem de um serviço WebSocket para executar o passo seguinte. O Assistente já dispõe de autorização de shell e rede, eventos de execução, agendador, conversas sem aba e componentes de interação. Esses caminhos devem continuar sendo a referência para cada operação.

## Decisões

### Início, propriedade e entrega

- A ferramenta oferece iniciar, listar e parar. Ao iniciar, recebe a descrição, uma única fonte e o prazo ou a condição de término aplicável. A resposta identifica o monitor e seu estado. Reportar “em acompanhamento” exige que a fonte tenha sido aberta. O erro de abertura deve chegar ao chamador.
- O backend deriva a conta, a conversa, o workspace e, quando aplicável, a execução do subagente ou do job a partir do contexto autorizado. Listar, consultar detalhes, interagir e parar exigem acesso à origem. Repetir a mesma tentativa de início deve recuperar sua instância, inclusive se a primeira resposta se perder. O protocolo deve distinguir o identificador estável dessa operação das tentativas de transporte.
- Cada evento identifica monitor e execução de origem. A entrega ao chat usa o fluxo de mensagens do backend e respeita a fila da conversa, inclusive se a pessoa já tiver enviado outra mensagem. Uma mensagem da fonte é dado para o destinatário. Qualquer ação posterior do modelo continua sujeita às permissões da ferramenta utilizada.
- Ao delegar em segundo plano, a conversa pai já acompanha os pedidos de intervenção e a conclusão do filho. A conclusão reutiliza a entrega existente do AEP-0068, com deduplicação por execução. Um pedido de intervenção deve identificar a pergunta pendente e permitir que a resposta chegue ao subagente certo. Progresso intermediário é optativo. Um filho pode manter seus próprios monitores sem jamais abrir aba.

### Fontes e operações

- **Comando.** Reusar seleção de shell, diretório, confirmação e política do executor existente (AEP-0117). A pré-aprovação e as negativas têm o mesmo efeito do caminho normal. Um comando iniciado como monitor pode produzir avisos durante a execução. Acompanhar um terminal preexistente exige distinguir a assinatura de saída da propriedade da sessão.
- **WebSocket.** A ferramenta abre uma conexão e entrega as mensagens ao longo do tempo. Reutilizar a política de rede e as credenciais por destino do cliente HTTP da aplicação (AEPs 0017–0019), inclusive na resolução do destino e no handshake. A origem guarda a identidade pública necessária para exibição. Credenciais não entram em eventos, histórico ou endereço exibido.
- **Execução de subagente.** Acompanhar pelo identificador nativo da execução, sob a autorização da conta e da conversa pai. O backend observa seus eventos uma vez. A lista da conversa, o mini-chat e a página Monitores exibem a mesma execução.
- **Operação WebSocket da ferramenta `http_request`.** Usar a mesma implementação de transporte da fonte contínua. A operação pontual tem condição de conclusão e prazo finito, devolve o resultado ao chamador e fecha a conexão em sucesso, falha ou cancelamento. Exemplo: aguardar a primeira mensagem por até 20 segundos como passo de job. Chamadas HTTP já existentes preservam seu comportamento. Formato dos argumentos, envio de mensagens pelo cliente e tratamento de frames binários requerem especificação antes da entrega.

### Eventos de listas de tarefas

Uma conversa ou um subagente pode pedir “quando alguém acrescentar uma nota a este ticket, retome a investigação aqui”. O monitor assina o evento nativo `tasklist.note.added` para a tarefa identificada na conta atual. Para esperar uma mudança de estado, usa `tasklist.task.status_changed` e o estado de destino escolhido. Também é possível acompanhar eventos de uma lista específica. O monitor resolve a identidade do alvo ao iniciar e filtra pelos identificadores e pelo esquema do evento, inclusive quando há tickets com o mesmo título.

Reutilizar o catálogo e o barramento do [AEP-0067](0067-tasklist-domain-events-and-custom-actions.md). A detecção de ouvintes no produtor deve considerar a assinatura do monitor mesmo quando nenhum job assina o evento. Preservar as assinaturas dos jobs ao parar o monitor. O vínculo opcional de tarefas e listas a conversas do [AEP-0073](0073-tasklist-conversation-linking.md) pode ajudar a escolher o alvo. Vincular uma tarefa não inicia acompanhamento por si só; o destinatário é a conversa ou execução que fez o pedido.

Um aviso entregue à fila existente permite retomar a investigação com a aba fechada. Antes de usar o conteúdo, revalidar o acesso da conta e consultar a tarefa e a nota atuais pelas operações nativas. Preservar a proveniência da cadeia para que uma nota escrita pela própria investigação não volte a acordá-la indefinidamente. Na espera por uma única ocorrência, consumir a condição uma vez. O barramento atual publica em melhor esforço: o contrato cobre eventos observados enquanto a assinatura estiver ativa. Uma garantia de recuperar todas as alterações após interrupções exigiria entrega durável.

Na página e no picker, identificar o ticket e o evento aguardado. A ação de abrir a tarefa usa a navegação existente da lista. Parar o monitor remove a assinatura e preserva o ticket e seus vínculos. Ao observar a exclusão do alvo, encerrar a espera e informar sua remoção ao destinatário autorizado. Excluir uma tarefa preserva o monitor da lista inteira. Excluir a lista encerra também as esperas por tarefas removidas com ela.

### Jobs e automações

Um job pode invocar a mesma ferramenta sob as permissões de sua execução. Em “começar a acompanhar”, a conclusão do passo significa que o monitor abriu. O monitor pode sobreviver ao sucesso desse passo até sua condição de término. Em “aguardar o resultado”, apenas o evento esperado permite avançar o passo dependente. Na modalidade de espera, cancelar o job encerra a espera e o monitor criado para ela. Na modalidade de início, o monitor fica sob a execução até a confirmação durável do passo. Cancelar antes dessa confirmação libera o monitor. Depois da confirmação, gerenciá-lo pela conversa ou pela página Monitores preserva a intenção do passo de iniciar acompanhamento independente. Expiração, desconexão prematura e cancelamento produzem resultados distintos de sucesso. Definir a representação da espera junto ao executor de jobs, preservando o contrato de tentativas e concorrência do AEP-0106.

Uma execução sem conversa tem seus monitores identificados pelo job e pela execução na página dedicada. Para uma programação que promete notificar a pessoa, o destino da notificação precisa estar configurado. Se houver conversa associada, usar sua fila de entrega. Recuperar ou repetir o passo usa a identidade da mesma tentativa lógica; uma nova ocorrência agendada pode iniciar seu próprio monitor.

### Duração e encerramento

Fechar a última aba, navegar para outra página ou trocar de workspace mantém o acompanhamento enquanto o aplicativo está em execução. Reabrir a conversa recupera a mesma instância. Parar explicitamente encerra o monitor. Excluir a conversa encerra seus monitores e descarta os avisos em trânsito destinados a ela. Encerrar o Assistente libera processos e conexões. O histórico pode continuar legível após o encerramento.

Um monitor iniciado pelo subagente termina, no máximo, quando aquela execução termina ou é cancelada. Um monitor do plugin pode permanecer ativo enquanto sua sessão e sua ativação forem válidas. Desativar, remover ou substituir a revisão interrompe a execução associada à concessão anterior. O transporte relata a queda da conexão. Ausência de mensagens durante uma conexão saudável é uma espera válida.

**Proposta a validar:** para pedidos avulsos sem prazo explícito, usar 30 minutos e avisar ao expirar. Exibir a condição real de término em cada superfície. Antes de implementar a política de duração, definir limites máximos, renovação e eventual reconexão. A proposta de 30 minutos é um padrão do Assistente em discussão.

### Experiência e acessibilidade

- A toolbar do chat apresenta um picker apenas quando houver monitores a listar naquela conversa, incluindo os de subagentes vinculados. Selecionar um item abre o detalhe. A página dedicada usa a grade, a toolbar, o menu de contexto e os comandos existentes, com foco inicial na grade. A página oferece os mesmos detalhes, inclusive para jobs sem conversa.
- **Chat:** abrir a conversa existente no mesmo `WorkspaceChatModal` usado pelo editor e pelas listas de tarefas. O picker e a página fornecem a identidade da conversa e a origem para restauração do foco. Se o modal precisar aceitar uma conversa sem aba própria, ampliar o contrato compartilhado, mantendo o envio, o histórico e os comandos no fluxo nativo. Distinguir “Parar de acompanhar” de “Cancelar execução do subagente”.
- **Terminal:** apresentar a sessão vinculada usando a mesma superfície do terminal do workspace. Hoje `TerminalWorkspacePanel` monta `TerminalPage` com o identificador da sessão. Se a apresentação em modal exigir separar a parte vinculada à sessão da parte vinculada à aba, extrair a superfície uma vez e usá-la nos dois locais. Histórico, entrada, estado e execução de comandos continuam com os mesmos componentes e controladores. Para processo criado pelo monitor, oferecer “Encerrar comando e monitor”. Para sessão preexistente, parar de acompanhar preserva o terminal.
- **WebSocket:** mostrar estado, horário e mensagens, com ação de desconectar. Novas mensagens preservam a posição de leitura e o foco. Ações de interagir com uma origem respeitam suas permissões próprias.
- Fechar o detalhe restaura o foco e mantém o acompanhamento. Na conversa, devolver o foco ao picker ou, se ele desaparecer, a um controle estável da toolbar. Na página Monitores, devolver o foco à grade ou, se ela ficar vazia, à ação estável da página. Usar o mapa de comandos (AEP-0103), os diálogos existentes, rótulos nos três idiomas e anúncios acessíveis de mudanças relevantes. Validar com teclado e NVDA.

### Compatibilidade com Claude Code

O adaptador de plugins do AEP-0119 deve ler `monitors/monitors.json` e a declaração `experimental.monitors` inline ou por caminho. A declaração explícita substitui a localização convencional, inclusive se as duas estiverem presentes. Cada item tem `name`, `description`, `command` e `when` opcional. Quando `when` é omitido, aplicar `always`. Iniciar `always` ao abrir a sessão e ao recarregar o plugin. Na recarga, substituir a instância anterior e manter uma única instância ativa por monitor na sessão. Para `on-skill-invoke:<skill>`, iniciar na primeira invocação da skill indicada. Reabrir uma aba não cria nova sessão. A autorização do comando e da revisão continua sob as políticas do Assistente. Declarar requisitos que impeçam iniciar o programa, incluindo shell indisponível. [Referência do manifesto](https://code.claude.com/docs/en/plugins/manifest-reference#monitors)

A ferramenta nativa do Claude Code também permite iniciar um acompanhamento avulso com comando ou `ws`, com prazo e parada explícita. No modo WebSocket, a origem aceita `url` e `protocols` opcional. Isso orienta o desenho da ferramenta nativa do Assistente. A declaração de plugin do Claude exige `command`. [Referência da ferramenta](https://code.claude.com/docs/en/tools-reference#monitor-tool)

## Proposta adiada — eventos dirigidos a uma execução de job

Hoje, um evento usado como gatilho inicia uma execução de job. A ferramenta devolve seu resultado e outros jobs podem reagir ao evento de conclusão. Foi levantada a possibilidade de usar um contrato comum para jobs e monitores no qual uma execução de ferramenta permaneceria ativa, publicaria eventos intermediários e, se aceitasse entrada, receberia eventos destinados àquela instância. Por exemplo, uma nova nota no ticket poderia ser entregue ao processo que já investiga esse ticket.

**Decisão adiada.** O Assistente ainda não oferece essa comunicação bidirecional. As fases e os critérios de aceite deste AEP não exigem sua implementação. Um job iniciar um monitor ou aguardar seu resultado, como descrito acima, não pressupõe entregar mensagens à execução de ferramenta em andamento.

## Fases

1. **Backend e contrato de eventos.** Propriedade, estados, início idempotente, fila, parada, expiração e descarte. Validar com uma fonte controlada.
2. **Ferramenta e fontes.** Ligar a assinatura de tarefas e listas ao barramento existente. Integrar shell e autorizações existentes. Implementar transporte WebSocket compartilhado, operação finita em `http_request` e acompanhamento contínuo em `monitor`.
3. **Subagentes e jobs.** Entregar intervenção e conclusão, exercitar monitor de filho sem aba e as duas formas de consumo pelo job.
4. **Superfícies acessíveis.** Picker, grade dedicada e modais por origem com ações distintas. Aferir foco, comandos e leitura com NVDA.
5. **Plugins e aceite.** Adaptar declarações Claude, verificar ativação, revogação e comportamento das amostras. Documentar o comportamento disponível no guia de usuário em cada entrega visível.

## Riscos

Saída contínua pode crescer sem limite ou monopolizar a conversa. Definir limites de volume, tamanho de mensagem, retenção e ritmo dos avisos, com indicação perceptível de truncamento ou perda. A fonte pode terminar entre a autorização e o início, ou emitir eventos enquanto a conversa é excluída. O backend deve revalidar o dono e liberar os recursos mesmo quando falhar a entrega. Uma retomada automática após reiniciar o aplicativo exigiria uma política explícita de reautorização e deduplicação.

## Critérios de aceitação

- [ ] Fechar a última aba, receber um evento e reabrir a conversa preserva o destinatário e uma única instância. Excluir a conversa durante a entrega descarta o evento e mantém os monitores de outra conversa.
- [ ] O shell respeita aprovação, recusa e revogação. Parar o acompanhamento de um terminal preexistente preserva o terminal. Parar um processo criado pelo monitor encerra seus recursos.
- [ ] A mesma política de destino é observada na operação WebSocket pontual e na contínua. Verificar mensagem recebida, silêncio, recusa de rede, expiração, desconexão e liberação após cancelamento.
- [ ] Um subagente sem aba pede intervenção enquanto a pessoa conversa com o pai, recebe a resposta no mini-chat e entrega uma única conclusão. O filho também deve receber um evento de seu próprio WebSocket sem ter aba e concluir uma única vez para o pai. Encerrar o filho libera os monitores de sua execução.
- [ ] Repetir um passo depois de perder a resposta de início mantém uma conexão. O job que aguarda resultado avança apenas quando chega o evento esperado. Cancelar o job durante a espera libera o monitor criado pelo passo. Testar o cancelamento imediatamente antes e depois da confirmação durável na modalidade de início independente. Um job sem conversa aparece na página Monitores.
- [ ] O picker e a página abrem a mesma conversa ou sessão nos componentes compartilhados do chat e do terminal. Testar as entradas pelo editor, pela lista de tarefas, pela aba de terminal e por Monitores. Conferir que abrir e fechar o detalhe preserva a identidade e o histórico e que uma ação de envio autorizada produz uma única operação. A entrega não cria telas paralelas de mini-chat ou mini-terminal.
- [ ] Pelo teclado e pelo NVDA, localizar um monitor no picker e na página, abrir cada tipo de detalhe, ler resultados, distinguir as ações de cancelamento e fechar com restauração de foco. Incluir o caso do último monitor de um job sem conversa desaparecendo enquanto o detalhe está aberto.
- [ ] Com a aba fechada e sem job inscrito, uma nota no ticket observado retoma a investigação uma vez. Notas em outra tarefa ou conta não acordam a conversa. Cobrir uma transição para o estado escolhido, uma nota escrita pela própria investigação e a parada de um monitor enquanto um job continua inscrito. Excluir o alvo de uma espera encerra apenas os monitores afetados; verificar que a assinatura da lista continua ao excluir um único ticket.
- [ ] O adaptador importa exemplos com os dois gatilhos do Claude, verifica que omitir `when` equivale a `always` no início da sessão e na recarga do plugin, verifica uma única instância ativa após a recarga, inicia apenas a declaração explícita quando o pacote também contém o arquivo convencional e mostra o diagnóstico de um requisito indisponível. Substituir ou remover a revisão encerra seus monitores.
