---
title: "Chat"
weight: 3
---

# Chat

## Escolher o perfil da conversa

Ao atualizar, todas as conversas de chat passam a usar o perfil padrão do aplicativo.
O histórico é preservado. Para usar outro perfil, abra a conversa e use o seletor
de perfil na barra de ferramentas. Ao reabrir essa conversa em outra aba, a escolha
continua valendo. Ao selecionar um perfil local, a escolha é aplicada diretamente. O leitor de telas anuncia a seleção quando ela é salva.

## Sair e voltar durante uma resposta

Uma resposta em andamento pertence à conversa. Ao visitar configurações e voltar
ao chat, o indicador de recebimento e o botão de cancelar continuam disponíveis
enquanto a execução estiver ativa. Outras superfícies da mesma conversa mostram
esse mesmo estado, mantendo seus próprios rascunhos e posição de leitura.

Se as atualizações forem interrompidas, o chat conserva o texto recebido e tenta
retomar automaticamente, verificando novamente a autorização. Não é necessário
clicar para iniciar essa tentativa. O aviso e a ação de sincronizar aparecem se
a retomada falhar ou se o novo histórico ainda não puder ser reconciliado com o
conteúdo exibido. Enquanto houver erro de sincronização, Enter abre a leitura das
mensagens persistidas ainda visíveis. A tecla Aplicações abre o menu com a opção
de leitura. As demais ações voltam quando o histórico estiver sincronizado.
Uma mensagem mantida na tela por foco ou interação também é preservada na
retomada, mesmo que já esteja fora das mensagens mais recentes. Ao concluir a
interação, a janela pode voltar a acompanhar a cauda da conversa.

## Ler uma mensagem pelo teclado

Na lista de mensagens, foque uma mensagem e pressione **Enter** para abrir o
modo de leitura. **Escape** sai da leitura e devolve o foco à mensagem.
Isso também vale para respostas em streaming ou recém-concluídas: não é
necessário trocar de aba ou recarregar a conversa para ler o texto recebido.
Abrir a leitura não cancela a geração e não inicia leitura em voz alta (TTS).
Durante a leitura, os novos trechos permanecem disponíveis sem esperar a resposta
terminar, e o foco não é reiniciado a cada trecho. Escape devolve o foco à mesma
mensagem; é possível entrar novamente enquanto a geração continua. Isso não
ativa anúncios automáticos de cada trecho nem outra voz concorrente.

No histórico, a cadeia de comentários, raciocínio e ferramentas começa recolhida, inclusive no
modo de leitura, e pode ser expandida pelo botão da mensagem. Ao terminar uma
resposta em andamento, a cadeia também é recolhida. Se você estiver lendo a mensagem, com
foco em um elemento da cadeia ou com um diálogo de ferramenta aberto, ela
permanece aberta para preservar sua posição e o retorno do foco.

Quando uma pergunta de autorização interrompe o chat, ao respondê-la o foco
retorna ao controle anterior ou à região da mensagem que permanece em modo de
leitura. Se esse local não estiver mais disponível e não houver outro modal,
o aplicativo tenta o campo de envio da aba ativa quando a origem não pertencia
a outro modal. Outra pergunta aberta ou uma nova escolha de foco tem prioridade
sobre esse retorno.

Quando uma resposta não possui mensagem final confirmada, o encerramento não
substitui o conteúdo recebido por uma mensagem intermediária do mesmo turno.

A abertura e a paginação do histórico são coordenadas com a execução em curso.
Quando a leitura confirma que uma tentativa foi substituída no armazenamento,
seus callbacks antigos deixam de alterar a projeção em memória.

## Consistência do histórico

Ao sair do chat para configurações e retornar, o histórico é carregado novamente
sem exigir recuperação quando a sessão foi fechada normalmente. Conteúdo de
respostas ainda não confirmado continua protegido em caso de falha real.

Se o histórico precisar ser sincronizado, a barra do chat oferece o botão
“Sincronizar histórico” e anuncia sua disponibilidade sem mudar o foco. Quando
há conteúdo protegido que precisa de atenção, um diálogo explica a situação e
permite examinar o conteúdo recuperável ou adiar a decisão. A liberação da cópia
exige confirmação; se a sincronização da posição atual falhar, o diálogo também
oferece recuperar nas mensagens mais recentes.
Se você adiar a recuperação depois de fechar o chat, a barra principal oferece
“Retomar recuperação do chat”. O conteúdo continua preservado até sua decisão.

Durante a navegação pelo histórico, o indicador informa “Carregando...” tanto
para mensagens anteriores quanto posteriores. O leitor de tela anuncia o
intervalo carregado quando há mensagens na janela; uma janela vazia não anuncia
um intervalo inválido.

Cada ferramenta mantém seus próprios detalhes, mesmo quando duas execuções
reutilizam o identificador de chamada do provedor. Um diálogo aberto acompanha
as atualizações da ferramenta selecionada e não muda para outra execução quando
a lista é atualizada. Ao fechar, o foco retorna ao controle que abriu o diálogo
quando esse controle continua disponível.

Menus e detalhes de ferramentas mantêm sua mensagem disponível enquanto estão
abertos, mesmo quando novas respostas ou o carregamento do histórico mudam sua
posição. Ao fechar, o foco retorna ao controle que abriu a interação. Durante a
leitura, novas mensagens não ficam disponíveis para interação fora dela.
A mensagem em interação mantém sua posição na tela ao alternar o modo da lista.
Abrir a edição pelo menu preserva o rascunho enquanto o editor recebe o foco.

Enquanto uma mensagem ou um controle dentro dela está focado, novas atualizações
não rolam a lista para o fim. A mensagem continua montada mesmo quando a conversa
cresce e passa a renderizar apenas parte do histórico visível. Isso preserva o
foco e o rascunho de edição ao cruzar esse limite. Ao mover o foco para o
compositor, a lista volta a poder liberar as mensagens fora da área visível.
Excluir uma mensagem não transfere o foco automaticamente para outra que ocupe
sua posição.

Para excluir uma mensagem e suas respostas, selecione a mensagem no histórico
e pressione Delete, ou escolha **Excluir mensagem** no menu de contexto.
Confirme no diálogo. A exclusão aguarda o fechamento da confirmação, mesmo
quando a interface demora a atualizá-la; cancelar o diálogo preserva o conteúdo.

Ao carregar o histórico ou concluir uma resposta, o aplicativo lê o texto e os
resumos das ferramentas a partir do mesmo estado salvo. Isso evita combinar
conteúdo antigo com resultados novos durante uma alteração concorrente.
Respostas com muitos trechos também preservam o conteúdo final ao concluir,
sem o corte anterior de 1.000 mensagens internas por turno.

## Conversa indisponível ao enviar

Se uma aba aponta para uma conversa que não está disponível para o usuário atual,
o envio informa a causa no chat e pelo leitor de tela, tanto pelo botão quanto
pelo teclado. O rascunho permanece no campo: copie-o e abra uma nova conversa
para enviar. O app não cria uma conversa nem reenvia o texto automaticamente.

## Fixar mensagens

Para guardar uma mensagem importante dentro da conversa:

1. Foque a mensagem e pressione `Shift+F10` ou a tecla Menu de Contexto.
2. Escolha **Fixar mensagem**.
3. Para remover a fixação, abra o mesmo menu e escolha **Desafixar mensagem**.

O estado é salvo no banco e permanece após reiniciar o aplicativo. A indicação
**Mensagem fixada** aparece junto ao cabeçalho da mensagem, com texto e ícone,
sem depender apenas de cor.

O botão **Mensagens fixadas** da barra do chat abre uma lista acessível de todas
as fixadas naquela conversa. A lista também inclui mensagens persistidas de
threads e ferramentas. Itens técnicos transitórios exibidos durante streaming
não podem ser fixados porque ainda não correspondem a uma mensagem persistida.

Fixações pertencem à conversa e ao usuário autenticado. Outros usuários da
mesma instalação não conseguem listar nem alterar essas mensagens.

## Respostas em andamento e fila

Cada conversa executa um turno por vez. Se você enviar outra mensagem ou tentar
novamente enquanto a resposta atual ainda está em andamento, a ação entra na
fila daquela conversa e o chat informa quantos turnos aguardam.

Cancelar a geração interrompe somente a resposta atual; não apaga os itens já
enfileirados. Conversas diferentes continuam respondendo em paralelo. Ao
terminar um turno com ferramentas, o chat atualiza apenas a resposta daquele
turno, preservando a posição e a janela de histórico que você estava lendo.

Pergunta e resposta permanecem separadas. Ao concluir o turno, a atualização
da resposta usa o texto do assistente, inclusive ao retomar históricos antigos;
o texto da pergunta não deve aparecer no lugar da resposta.

Ao consultar resultados de ferramentas no histórico, selecionar uma mensagem
pode incluir resultados de outras etapas da resposta dentro do mesmo turno.
As referências do histórico são preservadas na consulta e na preparação dos
resumos, sem confundir turnos distintos.

Se a preparação do envio falhar por falta de provedor configurado, o chat
cancela e aguarda suas consultas em andamento antes de encerrar a preparação.
O aviso de configuração continua sendo o motivo apresentado para a falha.

## Retry e persistência

Quando o prazo para autorizar o acesso a um arquivo termina, a chamada falha. O chat não repete automaticamente essa chamada nem abre uma segunda confirmação para ela.

O máximo de tentativas configurado no perfil inclui a primeira chamada. Com o padrão de três, o Assistente pode repetir a chamada até duas vezes. Renovar uma credencial rejeitada ou negociar o modo MCP pode exigir uma requisição adicional. Desativar a recuperação permite uma única tentativa. Quando uma ferramenta termina e o modelo precisa ler o resultado, essa nova chamada recebe seu próprio limite.

Se a conexão cair ou ficar ociosa enquanto chega apenas texto, o Assistente pode salvar o trecho recebido e pedir ao modelo que continue dali. O texto salvo também é preservado quando você usa **Continuar resposta**. A resposta continua no mesmo item do histórico e usa o limite de tentativas do perfil. A chamada de continuação só pode produzir texto. Cancelar a geração interrompe também a recuperação. O Assistente preserva o parcial para continuação manual quando há atividade de ferramenta, raciocínio, MCP nativo ou um agente externo ACP na chamada.

Se o provedor esgotar as tentativas de recuperar o streaming, o chat apresenta o erro e encerra aquela resposta. Você pode repetir a mensagem pelo histórico.

**Continuar resposta** usa a conclusão salva da resposta selecionada e depende
de a opção estar habilitada no perfil. Se a gravação falhou, copie o conteúdo
recebido antes de sair: a continuação não usa uma versão antiga e incompleta do
banco. Ao continuar várias vezes, o texto anterior aparece uma única vez, mesmo
quando a nova etapa começa com uma ferramenta ou é cancelada durante sua execução.

Durante o streaming via OpenRouter, o chat exibe o texto ou resumo de raciocínio que o provedor disponibiliza. Cada trecho aparece na etapa correspondente, entre comentários e chamadas de ferramenta. O controle de raciocínio permite expandir e recolher a leitura durante a geração. Ao navegar pelas mensagens com as setas, o leitor de tela usa uma prévia textual do raciocínio expandido. O trecho expandido forma uma leitura contínua. O conteúdo longo aparece em lotes, sem botões para avançar e voltar. Durante a geração, a cauda longa usa texto simples. Ao terminar, os blocos Markdown são formatados progressivamente. Se um único bloco ultrapassar a janela de análise de 16.384 unidades UTF-16, ele e o restante do trecho continuam disponíveis em texto simples. Se o provedor devolver somente a contagem de tokens ou dados cifrados, não há texto de raciocínio para ler.

Quando a geração atinge o limite de saída, **Continuar resposta** também funciona
com a conclusão vazia. O modelo recebe o progresso salvo e os registros recentes
das ferramentas para consultar o que aconteceu antes de prosseguir com as ações
pendentes permitidas pelo perfil. Se uma ação continuar incerta depois da
consulta, o modelo é orientado a informar a pendência e continuar o trabalho
independente. Quando a tentativa veio de uma delegação ou usou uma skill e suas permissões anteriores
não podem ser reconstituídas, a retomada usa os registros em modo de texto.
Uma tentativa sem progresso retoma a partir da pergunta original.

Se o aplicativo fechou durante uma ferramenta, **Continuar resposta** também
pode aparecer antes de existir texto. A continuação usa os resultados salvos da
tentativa interrompida. Se uma ação ficou sem confirmação, o Assistente pode
consultar o histórico ou ler um arquivo, conforme as permissões do perfil. Se
isso for insuficiente, ele deve indicar o que ficou incerto. Para autorizar
outras ações, envie uma nova mensagem. Com um agente externo (ACP), a continuação segue na sessão do agente. O
aplicativo avisa que não consegue confirmar quais ações o agente já executou
antes do fechamento.

Ao excluir uma conversa, suas mensagens deixam de aparecer também nas superfícies
que ainda estiverem abertas. Outras conversas continuam disponíveis.

Repetir uma mensagem usa a pergunta raiz selecionada como âncora. O histórico e
as políticas de contexto são carregados somente até essa pergunta; mensagens,
respostas e resumo posteriores não entram no novo payload. Mídias da pergunta
continuam disponíveis. A resposta do turno pode ser usada para **Continuar
resposta** quando essa ação explícita estiver habilitada; em um retry normal, o
backend não envia `assistant` trailing acidentalmente.

Em conversas longas, essa preparação busca uma janela limitada diretamente no
banco, sem carregar a conversa inteira para repetir uma pergunta antiga. As
regras do limite de contexto e do resumo são preservadas. Isso reduz o trabalho
local do retry, mas não muda a velocidade de geração do provedor.

Quando o banco está temporariamente ocupado, o aplicativo repete apenas a
gravação da mensagem, com espera limitada. Isso não chama novamente o modelo
nem executa ferramentas outra vez.

Se ainda não for possível salvar a resposta, o turno termina com um aviso
específico. O texto e a sequência de ferramentas recebidos permanecem na superfície em que você iniciou a
resposta; **copie-o antes de fechar ou recarregar a conversa**, pois não há
garantia de que tenha sido salvo. Um snapshot antigo do banco não substitui
esse texto no encerramento com falha de gravação. Não há notificação de sucesso,
TTS ou sumarização nesse caso.

Se o aplicativo não conseguir registrar uma ferramenta no banco, a chamada
não é executada e a resposta termina com erro de persistência. O conteúdo já
recebido permanece disponível. Se a falha acontecer ao salvar o resultado, a
ação pode já ter ocorrido: o app encerra o turno sem repetir a ferramenta ou
continuar consultando o modelo. Isso também vale para registros de ferramentas
nativas já executadas pelo provedor.

## Limites e truncamentos

No ChatGPT e em provedores que usam Responses, o chat continua na mesma
requisição quando o servidor envia um comentário para manter a conexão aberta.

O chat diferencia seis situações:

- **Limite de geração (`output_limit`)**: o provedor informou que atingiu o
  limite de saída solicitado. Uma resposta curta também pode consumir o limite
  com raciocínio interno não exibido; por isso o aplicativo não tenta
  contradizer esse sinal pela quantidade de texto visível. Em modelos que contabilizam o raciocínio
  na saída de Chat Completions, ele compartilha o limite com a resposta. No perfil,
  escolher o esforço `low` pede menos raciocínio quando o modelo aceita esse
  nível. Sem uma lista de níveis no catálogo, o perfil permite digitar um valor
  aceito pela conexão. A opção “Omitir parâmetro” omite o parâmetro nesse protocolo e o provedor
  pode aplicar seu próprio padrão. Para modelos que aceitam `none`, esse valor
  solicita explicitamente a desativação. Ao atingir o teto, o log registra
  `output_limit` e `reasoning_effort_sent` da requisição efetiva.
- **Limite de iterações (`limit_reached`)**: o agente esgotou o número de ciclos
  permitidos entre modelo e ferramentas. Não significa que o provedor atingiu
  seu limite de tokens.
- **Saída truncada para exibição ou contexto**: previews e resultados extensos
  de ferramentas podem ser recortados localmente. Esse recorte é identificado
  como truncamento local e não produz `output_limit`.
- **Stream interrompido (`streaming_interrupted`)**: um transporte OpenAI
  encerrou sem informar motivo de finalização e sem concluir uma ferramenta.
- **Timeout de inatividade (`streaming_idle_timeout`)**: o provedor parou de
  enviar eventos depois que texto visível ou uma ação não repetível já tinha
  sido apresentado; repetir poderia duplicar conteúdo ou efeitos. Nos
  transports OpenAI, raciocínio isolado é descartado e a tentativa pode ser
  repetida.
- **Tentativas esgotadas (`streaming_retries_exhausted`)**: falhas transitórias
  sucessivas impediram a conclusão mesmo após as repetições automáticas.

Quando o provedor informa limite de geração, o chat preserva o texto recebido e
oferece **Continuar resposta**. Se o provedor encerrar o stream sem motivo de
finalização (`streaming_interrupted`) ou parar de responder no meio da geração
(`streaming_idle_timeout`), o chat exibe erro visível traduzido, sem deixar a
resposta congelada. Se já houver texto parcial, o aviso de erro aparece depois
dele para deixar explícito que a resposta não foi concluída. Internamente, o
fluxo simples entrega esses erros no campo `error` do evento `chat:stream`,
enquanto o loop com ferramentas usa o campo `errorMessage` de `chat:done`. Os
logs técnicos registram apenas metadados como provedor, modelo, motivo de
término, limites e contagens; o conteúdo da resposta não é incluído nesse
diagnóstico.

Se o limite interromper a preparação de chamadas de ferramenta executadas pelo aplicativo, o lote inteiro é descartado. Quando há uma iteração disponível, o chat pode pedir ao modelo uma única reformulação. Para documentos grandes, a orientação é aproveitar edições incrementais disponíveis no conector, preservar o que já foi feito e explicar a limitação se a tarefa exigir uma gravação única que não cabe ou se o conector só oferecer substituição integral.

O timeout de streaming mede **inatividade**. Uma geração pode durar mais que
o prazo configurado quando o provedor continua enviando eventos. Na API
Responses, cada evento com dados reinicia a contagem. Se chegarem apenas
comentários de manutenção, o prazo continua correndo desde o último evento.

## Cancelamento e próximos envios

Cancelar alcança também a preparação da resposta, inclusive a transcrição de
áudio. O próximo envio da mesma conversa aguarda o encerramento do trabalho
anterior; mensagens já enfileiradas são preservadas. Outras conversas continuam
independentes. Eventos atrasados de uma execução cancelada não devem encerrar
o novo envio ou retry iniciado pela interface.

## Acompanhamento por leitor de tela

O chat informa o início das ferramentas enquanto ainda estão pendentes, sem
esperar o fim da rodada. Eventos próximos são agrupados em uma janela curta de
250 ms: ferramentas que já terminaram são anunciadas como concluídas, não como
se ainda estivessem executando. Os avisos identificam as ferramentas; falhas e
novas tentativas continuam sendo anunciadas pelo serviço global.

O progresso respeita a superfície ativa e a proteção de leitura existentes.
Não há regiões de anúncio extras por mensagem nem mudança de foco. Ao cancelar
ou encerrar a execução, avisos transitórios pendentes são descartados.

## Fluidez da lista de mensagens

Durante a execução, os textos intermediários e as ferramentas aparecem na
timeline sem esperar a resposta final. A ferramenta pendente mantém seu estado
de execução; os passos anteriores continuam disponíveis, inclusive falhas.
Entre rodadas sem texto, a interface informa que aguarda a próxima etapa.
O aviso de turno sem resposta é reservado ao turno encerrado, nunca à espera
por uma ferramenta. Ao terminar, o resultado persistido substitui o estado ao
vivo. Isso não altera a duração permitida para trabalhos longos.

O turno é apresentado de cima para baixo: mensagens intermediárias, ferramentas
da rodada, próximas etapas e resposta final. A conclusão fica depois da
atividade, inclusive após reabrir a conversa. O controle de recolher a cadeia
oculta os detalhes sem mover a conclusão para cima nem duplicá-la; a cadeia
preserva a leitura em andamento ao terminar. Em turnos sem texto, o aviso de
ausência de resposta aparece depois das ferramentas.

Cada ferramenta mostra uma ação curta e seu estado. As ferramentas nativas
prioritárias passam ao passado após o sucesso, por exemplo, “Leu arquivo”. As
integrações MCP mantêm o texto “Consultando [nome do provedor]” mesmo depois de
concluídas, pois o chat não deduz a ação a partir do nome da integração. Durante
a execução, um resultado ainda incompleto é identificado sem mostrar dados
técnicos no card.
Na leitura, cada chamada começa recolhida. O botão anuncia a operação e seu estado. Pressione Enter ou Espaço para expandir a chamada. Dentro dela, **Detalhes técnicos** mostra os parâmetros e a saída. Quando disponíveis, as outras ações abrem o arquivo, o link ou a lista de resultados. Escape fecha os detalhes ou resultados e devolve o foco ao botão que os abriu. Outro Escape sai da leitura da mensagem.

Alguns modelos enviam poucas mensagens intermediárias. Nesses casos, o chat
continua mostrando o estado real das ferramentas e os avisos de progresso,
sem inventar uma descrição do que o modelo pretende fazer.

Atualizações do rascunho e do estado da sessão preservam as mensagens que não
mudaram, evitando renderizações repetidas da lista. Navegação por teclado,
menus, foco e paginação continuam disponíveis. O conteúdo da resposta em
andamento ainda precisa ser renderizado quando muda; esta otimização não
altera a velocidade de geração do provedor.

## Limite do texto

O texto de cada nova mensagem pode ocupar até **512 KiB em UTF-8**. Letras
acentuadas, caracteres combinantes e emojis podem usar mais de um byte. Se o
texto exceder esse limite, o chat anuncia o erro antes de iniciar o envio e
mantém o rascunho e o foco para correção.

Anexos não entram nessa contagem: mídia e arquivos têm validação própria. O
limite protege a comunicação interna, a serialização e o uso de memória.

## Superfícies e rascunhos

Cada painel, aba ou modal de chat mantém seu próprio rascunho, anexos, foco,
scroll e janela do histórico. Duas superfícies que apontam para a mesma
conversa compartilham a timeline persistida, mas uma superfície que está lendo
mensagens antigas não é reposicionada quando chega uma mensagem nova em outra.

Renomear uma conversa atualiza seu título sem mudar a página do histórico,
o rascunho ou a mensagem em leitura. Ao abrir outro painel da mesma conversa,
a edição e as expansões de mensagens continuam pertencendo ao painel onde
foram iniciadas.

Ao enviar, o texto e os anexos são limpos imediatamente para que o compositor
fique pronto para outra ação. Se o envio for rejeitado — por exemplo, por
exceder o limite de 512 KiB ou o tamanho permitido de mídia — o rascunho é
restaurado. Se você começar a digitar enquanto o envio ainda é preparado, o
novo texto é preservado e o envio duplicado é bloqueado até a aceitação ser
resolvida. Itens transitórios de streaming aparecem somente na superfície que
originou o turno; as outras superfícies exibem apenas o que foi persistido.


## Interrupções e novas tentativas

Uma nova tentativa mantém o vínculo com a pergunta. O backend seleciona a nova
execução para o histórico, incluindo suas falas intermediárias e ferramentas,
e preserva a anterior. A substituição visual completa ainda depende da
integração dos consumidores do chat. Continuar usa o texto da resposta
selecionada como prefixo; repetir começa outra resposta. Repetições automáticas
por falha de conexão pertencem à mesma execução.
Ao reabrir o aplicativo após uma interrupção, o histórico preserva o conteúdo que
foi salvo; a geração não é retomada automaticamente nem marcada como concluída.

Se o armazenamento falhar, o chat informa o erro e não substitui o texto recebido
por uma cópia antiga. Uma nova tentativa depende de o armazenamento voltar a
aceitar gravações. Conversas importadas preservam suas mensagens, sem retomar
execuções da instalação de origem.


Para turnos com uma resposta final registrada, o histórico e a conclusão usam
essa referência. Editar uma mensagem intermediária depois da conclusão não a
transforma na resposta final nem troca os dados de uso exibidos por esse motivo.

Quando uma resposta combina atividades posicionadas no texto e outras
ferramentas, o histórico conserva as posições conhecidas de cada atividade.
A presença de uma ferramenta de outra origem não desloca essas atividades para
fora do trecho correspondente.


Ao carregar ou paginar o histórico, cada resposta permanece junto da pergunta
que a originou, mesmo quando suas mensagens internas têm datas anteriores ou
posteriores. A navegação usa essa mesma ordem. Mensagens antigas com um vínculo
inválido continuam legíveis como mensagens independentes. Se a mensagem usada
como âncora foi excluída, a consulta informa erro em vez de apresentar um fim de
histórico vazio como se a navegação tivesse sido concluída.

Durante a geração, o backend também conserva os trechos recebidos antes da sua
emissão em lote. Se a execução terminar inesperadamente, essa cópia em memória
não é tratada como conteúdo salvo apenas porque o estado da tentativa foi
gravado. A integração dessa cópia com a recuperação visual ainda está em
andamento; reiniciar o aplicativo continua recuperando somente dados persistidos.

A conclusão de uma tentativa verifica a execução e a versão gravada antes de
aplicar o patch do histórico. Se outra tentativa ou edição já tiver alterado o
estado, esse patch não é atribuído à tentativa anterior. O backend também possui
leitura e descarte autorizado dos trechos retidos; a apresentação desses recursos
na interface ainda será integrada. Isso não altera a recomendação de preservar
conteúdo importante antes de reiniciar após uma falha de gravação.

Ao repetir ou continuar, resumos antigos que poderiam conter a resposta
substituída são invalidados. Se o trecho resumido termina antes da pergunta e
permanece intacto, o Assistente reutiliza o resumo nas próximas tentativas. Um resumo que já estava sendo gerado não deve
restaurar esse conteúdo depois. A integração da identidade lógica da resposta
com todos os consumidores visuais ainda está em andamento.

Ao resumir mensagens antigas e resultados de ferramentas extensos após um turno, o Assistente envia ao modelo o início e o fim de cada texto, com um marcador onde o meio foi omitido. Se as anotações da ferramenta consumirem o espaço disponível, o corpo pode ser omitido para preservar a identificação da fonte ou do erro. Assim, uma decisão no fim de uma mensagem pode chegar ao resumo. Se o próprio resumo exceder o espaço disponível no próximo pedido, o chat também prioriza as duas extremidades. O histórico original continua disponível.

Se você excluir a mensagem que marcava até onde a conversa havia sido resumida, o chat passa a usar as mensagens restantes. Quando o histórico voltar a precisar de compactação, o Assistente refaz o resumo a partir dessas mensagens e preserva as mais recentes conforme o perfil.

Quando uma resposta permanece visível após falha de gravação, **Copiar mensagem**
e **Copiar como Markdown** também podem preservar seu texto. A cópia vale para a
versão exibida: se a resposta mudar ou a janela for fechada durante a operação,
selecione novamente a mensagem antes de tentar copiar.

Ao limpar uma conversa, as janelas abertas atualizam o histórico e voltam a
acompanhar as próximas mensagens. Cópias de recuperação daquela conversa também
são liberadas pela limpeza confirmada. Se a liberação falhar, a cópia permanece
preservada. Outras conversas não são afetadas.

O diagnóstico de falha continua disponível no aviso do chat, além do anúncio,
sem substituir o conteúdo parcial recebido. A opção de continuar respeita o
perfil escolhido para a conversa. O modelo escolhido na aba só vale
para o provedor que o ofereceu. Após a atualização, abas antigas usam o modelo
do perfil até você escolher outro na barra de ferramentas.

### Compactação durante o uso de ferramentas

Se faltar espaço para receber os resultados das ferramentas, o Assistente tenta resumir as mensagens antigas da execução. O mínimo de mensagens recentes do perfil é preservado. O chat continua com o resultado da ferramenta já executada quando ele cabe, inclusive em formato paginado para ferramentas que oferecem paginação. Se o resultado tiver de ser omitido por falta de espaço, o turno termina com aviso. Uma nova compactação só volta a incluir um resumo do mesmo turno quando há também outras mensagens na faixa selecionada. O resumo da execução não altera o histórico exibido.

Para que o agente possa retomar o trabalho, o pedido de resumo orienta o modelo a distinguir o que já foi estabelecido do que falta verificar e a manter cada achado junto da referência necessária para conferi-lo, quando disponível. Agentes externos via ACP gerenciam o próprio contexto. Com esse tipo de provedor, o Assistente dispensa o resumo auxiliar e pode reduzir ou paginar os resultados das ferramentas quando necessário.

Se houver pressão de contexto, o log `tool_context_outcome` identifica a conversa, o turno e a iteração. O campo `summary_only_spans_skipped` conta quantas faixas foram ignoradas por conterem apenas resumos do turno. O registro mostra o orçamento estimado antes e depois, o número de resumos aplicados e o tempo gasto na compactação. O desfecho indica se os resultados ficaram prontos para a próxima chamada (`prepared_full` ou `prepared_reduced`), se faltou espaço (`context_exhausted`) ou se houve cancelamento (`cancelled`). Esse registro local não confirma o recebimento pelo provedor.

Para cada faixa avaliada para uma nova sumarização, `tool_context_span` identifica a iteração e a ordem da faixa. Os campos `required_gain_tokens`, `max_gain_tokens` e `freed_tokens` mostram, respectivamente, quanto faltava para o lote completo caber, o máximo que a faixa poderia liberar e o ganho aplicado, em tokens estimados. `duration_ms` mede o tempo da tentativa e `full_batch_fits` indica se o lote já cabe naquele ponto. Uma faixa com `status=no_possible_gain` foi descartada antes de chamar o modelo. No desfecho da iteração, `reduced_pages` e `reduced_page_bytes` contam as novas páginas produzidas pela redução e seus bytes de conteúdo. `reduction_diagnostics` conta resultados substituídos por um diagnóstico. Esses números descrevem a preparação local, inclusive quando o lote termina sem espaço.

### Edição do rascunho

O campo de mensagem é editável e multilinha. Ctrl+A seleciona todo o rascunho. Delete ou Backspace apaga a seleção e mantém o foco no campo. Shift com as setas seleciona texto. Seta para cima navega pelo rascunho, inclusive nas linhas quebradas automaticamente pela largura da janela. Na primeira linha, sem seleção, uma nova pressão de seta para cima leva à mensagem mais recente da conversa, mesmo depois de consultar uma página antiga. No histórico, Home e End percorrem a janela carregada. Ao alcançar uma borda, use a seta correspondente ou Page Up/Page Down para continuar na página vizinha. Ao digitar `/`, as sugestões ficam associadas ao campo. Use as setas sem modificadores para percorrê-las e Escape para fechar a lista.

### Links e troca de painel durante a leitura
Na área de leitura, clique no link ou pressione Enter com o link em foco. Pelo menu de contexto da mensagem, escolha o link no submenu **Links** e selecione **Abrir**. Endereços HTTP e HTTPS abrem no navegador padrão do sistema. Links `assistente://` abrem o destino interno. Quando a origem é o diálogo de chat do workspace, um link interno fecha esse diálogo antes de navegar. Um link web mantém o diálogo aberto. Ao trocar de painel durante a leitura, o destino volta a ficar disponível ao teclado e ao leitor de telas. Ao voltar ao painel anterior, pressione Enter na mensagem para entrar novamente no modo de leitura.
