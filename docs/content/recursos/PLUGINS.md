---
title: "Plugins"
weight: 24
---

# Plugins

Abra **Plugins** pelo menu principal para consultar os pacotes instalados na sua conta. A lista mostra nome, versão informada pelo autor e origem.

## Instalar um plugin local

1. Na aba **Instalados**, escolha **Instalar plugin…**. Escolha **Escolher pasta…** para selecionar a raiz do pacote ou **ZIP…** para abrir o arquivo diretamente. No formato Agent Plugins 1.0.0, ela contém `plugin.json`. Para Claude Code, Cursor ou Codex, escolha a pasta que contém `.claude-plugin`, `.cursor-plugin` ou `.codex-plugin`.
2. Confira a origem e os arquivos incluídos na prévia. O identificador SHA-256 corresponde aos nomes e ao conteúdo dos arquivos capturados. Ele permite conferir a revisão instalada.
3. Confira a ação oferecida. Para agentes ou hooks compatíveis, escolha **Confirmar e usar** ou **Só instalar**. Para programações novas ou alteradas, a prévia permite habilitá-las ou mantê-las desativadas. Nos demais casos, use **Instalar revisão**. **Cancelar** fecha a prévia.

Se sair da página antes de confirmar, selecione a origem novamente para instalar. Uma instalação já confirmada continua ao sair da página. Se você voltar enquanto ela estiver em andamento, a página aguarda o resultado e atualiza a lista. Expanda os avisos do manifesto para conferir os campos ignorados.

Uma skill com campos de definição ainda sem suporte aparece na prévia. Se a revisão for instalada, essa skill ficará indisponível para ativação. Os demais componentes compatíveis continuam disponíveis.

Se os arquivos mudarem depois da prévia, selecione a origem novamente para examinar a nova revisão. Para atualizar um pacote, selecione a mesma pasta ou arquivo ZIP. A prévia mostra o digest instalado e o novo digest. Se houver agentes ou hooks elegíveis, escolha **Confirmar e usar** ou **Só instalar**. Se a prévia pedir uma decisão sobre as programações, escolha se quer habilitá-las. Nos demais casos, confirme em **Atualizar revisão**. Se ambos forem iguais, a tela informa que essa revisão já está instalada. A prévia informa quais componentes podem ser ativados nessa atualização.

### Hooks declarados pelo plugin

Quando o pacote traz agentes ou hooks compatíveis, a prévia oferece **Confirmar e usar**. Essa ação disponibiliza os agentes para delegação na conta e autoriza os hooks no workspace indicado. Leia nos detalhes quais dados cada script recebe e se ele pode vetar ou alterar o comando. Se houver programações novas ou alteradas, a mesma decisão também as habilita quando os requisitos estiverem disponíveis. **Só instalar** permite decidir depois nos detalhes do plugin. Quando a prévia identifica uma dependência de configuração do pacote, o componente permanece indisponível. Um hook compatível pode ser autorizado mesmo quando os agentes daquele pacote ainda dependem dessa configuração. Quando a prévia oferecer jobs e outros componentes ativáveis, **Ativar só as programações** preserva a escolha dos jobs sem conceder permissões aos hooks. O Builder ainda não gera um pacote com jobs nativos e agentes ou hooks de outro formato. Se mudar de workspace antes de confirmar, reabra a prévia no workspace desejado. Se a revisão já estiver instalada, abra os detalhes do plugin nesse workspace e escolha **Gerenciar permissão do hook de shell**.

Na prévia de plugins Claude Code ou Cursor, cada evento declarado em `hooks/hooks.json` aparece com o caminho de origem. O Cursor também admite `.cursor/hooks.json`. A inspeção apenas lê o arquivo e aceita até 64 KiB, 64 eventos por arquivo e 80 bytes por nome de evento. A prévia avisa quando a declaração ultrapassa esses limites. Enquanto a execução estiver indisponível, a prévia informa a limitação e os componentes dependentes continuam bloqueados.

Em **Configurações → Permissões**, o filtro **Hooks de plugins** reúne as decisões de hooks registradas para sua conta. Desinstalar o plugin, desativá-lo ou trocar sua revisão remove as permissões e as negativas dessa instalação, inclusive as exceções por workspace. As permissões dos demais plugins e as regras de shell, rede e arquivos continuam válidas. Reinstalar a mesma versão exige um novo aceite.

O filtro de ferramenta aceita `Shell` e a expressão exata `^Shell$`. O tipo de handler pode ser omitido ou declarado como `command`. Nos detalhes de um plugin Cursor instalado, **Gerenciar permissão do hook de shell** permite ativar o script no workspace apresentado, permiti-lo em todos os seus workspaces ou bloqueá-lo naquele workspace. O script recebe os argumentos de chamadas a `run_command` de conversas autorizadas e roda com suas permissões no sistema. O workspace define quais conversas disparam o hook. O script pode acessar arquivos fora dele. Se liberar a chamada, a política de comandos ainda pode pedir confirmação ou vetar o comando.

O formato inicial usa `hooks/hooks.json` na versão 1, um evento `preToolUse` e um único handler com `matcher: "Shell"`, `failClosed: true` e `command` apontando para um script relativo, como `./hooks/check.ps1` no Windows ou `./hooks/check.sh` em sistemas com `/bin/sh`. A execução usa a cópia instalada, com a raiz do plugin como diretório de trabalho. O hook recebe JSON com `hook_event_name`, `tool_name`, `tool_input` e `tool_use_id`. Em PowerShell 5.1, leia o evento de `$input`. A resposta `{"permission":"allow"}` libera a chamada. A resposta `{"permission":"deny"}`, falha, saída inválida, saída superior a 16 KiB ou prazo de dez segundos esgotado bloqueiam o despacho.

Se a prévia indicar que um hook obrigatório está indisponível, confira o evento e o arquivo indicado antes de usar o pacote. Ao atualizar o plugin, autorize novamente os hooks que deseja usar na nova revisão.

No Windows, a permissão do plugin também depende da política de execução de scripts do Windows PowerShell 5.1. Se essa política impedir a execução do arquivo, a chamada da ferramenta fica bloqueada. O Assistente usa a política vigente.

Quando o prazo termina, o Assistente interrompe o interpretador do hook e bloqueia o comando solicitado. Processos iniciados pelo próprio script podem continuar em execução. Considere esse comportamento ao ativar um plugin que inicia programas externos.

### Avisar um plugin depois do comando

Um pacote Cursor também pode declarar o evento `postToolUse` com `matcher: "Shell"` e um script relativo. Nos detalhes do plugin, confira o script e escolha onde permitir seu uso. Essa permissão dá ao script acesso aos argumentos **e à saída** de comandos concluídos com sucesso naquele escopo.

O script recebe o ID da chamada, a duração em milissegundos e `tool_output`, uma string JSON cujo campo `content` contém o resultado apresentado pela ferramenta. Para indicar conclusão, deixe a saída vazia ou escreva `{}`. Cada observador autorizado tem dez segundos. Os demais recebem o resultado mesmo quando um deles falha. Se houver erro ou se o prazo acabar, o chat avisa que o hook falhou. O resultado do comando continua disponível e o Assistente só executa o comando uma vez.

No Claude Code, servidores MCP declarados no manifesto podem combinar arquivos JSON relativos e configurações inline. O Assistente lê primeiro `.mcp.json` e aplica as fontes em ordem. Para o mesmo nome, prevalece a última definição. Um bundle MCP ou uma fonte ausente mantém o diagnóstico de configuração pendente.

O Cursor pode declarar os eventos de shell antes e depois da execução no mesmo arquivo. Cada evento exige a própria ativação. O Codex pode declarar seu único hook de pré-execução diretamente no manifesto ou indicar um arquivo JSON relativo ao pacote. No pacote comum, declare o hook em `extensions.com.openai.hooks` ou no manifesto de compatibilidade do Codex. Um arquivo convencional sem origem explícita permanece apenas para inspeção nesse formato. As mesmas regras de autorização e execução se aplicam.

## Ativar uma skill

Na grade de plugins instalados, selecione o pacote e pressione Enter. Os detalhes listam as skills e os servidores MCP encontrados. Para uma skill de instruções compatível, escolha **Ativar**. O identificador exibido após a ativação pode ser usado no chat como comando de barra, desde que o perfil permita a skill. Use **Desativar** para removê-la das próximas seleções. O seletor de skills de um perfil aberto acompanha essas mudanças. Ao atualizar a revisão, confira e ative os componentes desejados novamente.

A revisão preserva os arquivos do pacote. Pastas vazias, inclusive uma pasta chamada `mcp.json`, ficam fora da prévia e do diagnóstico de componentes.

A interface indica quando arquivos auxiliares ou campos de configuração exigem suporte adicional. O reconhecimento de um servidor MCP na prévia ainda não inicia uma conexão.

## Registrar um servidor MCP

Na prévia e nos detalhes do plugin, confira o endereço e o transporte. Quando a URL contém parâmetros de consulta ou o servidor exige configuração adicional, a tela mostra o endereço sem esses parâmetros e indica por que o registro está indisponível. Para servidores SSE ou Streamable HTTP compatíveis, escolha **Adicionar aos servidores MCP**. O servidor aparece na configuração de MCP da conta, onde você pode conectá-lo. O registro deixa a conexão automática desativada.

Nos detalhes do plugin, você pode remover o servidor ou mantê-lo como servidor independente. A prévia da atualização identifica os servidores afetados e aponta os editados. Ao atualizar o plugin, servidores vinculados cuja configuração continua igual são removidos. Se você editou um deles, mantenha-o como independente antes de repetir a atualização para preservar sua configuração.

Se houver uma sincronização pendente de MCP ou de jobs, um diálogo anuncia a pendência e oferece **Sincronizar agora** e **Mais tarde**. Escape também adia. Para retomar, vá à aba **Instalados** e use **Sincronizar componentes do plugin** na barra da lista. Nos detalhes do plugin, a ação também fica disponível enquanto houver pendência. O cadastro ou a remoção já foi gravado. Se o gerenciador sincronizar e a leitura da lista ou dos detalhes falhar, a tela informa que os dados exibidos precisam ser recarregados.

## Desativar ou desinstalar

Abra os detalhes do plugin e escolha **Desativar** para encerrar as ativações de skills e remover os servidores MCP vinculados. O seletor de skills de um perfil aberto reflete a remoção das ativações. O pacote e suas revisões ficam na conta. Depois de **Habilitar**, ative individualmente os componentes que deseja voltar a usar.

Escolha **Desinstalar** para remover também as revisões armazenadas. Confira o nome e a origem na confirmação. Os detalhes identificam os servidores editados pelo nome atual. Se um servidor vinculado tiver sido editado, escolha **Manter como servidor independente** nos detalhes e repita a operação. A pasta original do pacote e os servidores independentes são preservados.

Se a sincronização MCP ficar pendente após desativar ou desinstalar, o aviso reaparece ao voltar à página na mesma sessão. Use a opção de sincronizar para concluir a remoção dos servidores do gerenciador.

## Consultar uma loja local

Em **Plugins → Repositórios**, escolha **Adicionar loja…**. Em **Origem da loja**, escolha a pasta raiz da loja, o arquivo de índice local (por exemplo, `.claude-plugin/marketplace.json`), um ZIP local ou um ZIP por HTTPS. Se escolher um ZIP de loja em **Instalar plugin…**, confirme **Adicionar loja…** para cadastrá-lo sem escolher o arquivo novamente. O Assistente reconhece índices locais de Claude Code, Cursor e Codex. Na aba **Catálogo**, pesquise pelo nome, autor ou origem. Selecione uma linha e pressione Enter para conferir a prévia. A instalação pelo catálogo aceita pacotes Agent Plugins 1.0.0 e pacotes com manifesto de Claude Code, Cursor ou Codex em subpastas do repositório.

Nos detalhes do catálogo, se houver várias plataformas, o foco entra na guia selecionada. Use as setas para escolher a plataforma. Enter ou Tab leva à área de leitura da variante, com descrição em Markdown, origem, metadados e disponibilidade. O próximo Tab alcança **Revisar instalação** com o nome da plataforma quando a variante estiver disponível. Para uma variante indisponível, a área de leitura informa o motivo. A ação abre a prévia daquela plataforma. Quando só há uma variante, o diálogo abre direto na leitura. Ctrl+Tab e Ctrl+Shift+Tab (ou Ctrl+Page Down e Ctrl+Page Up) mudam de plataforma e levam o foco à leitura. Ctrl+Enter abre a prévia da plataforma selecionada. Escape fecha os detalhes e devolve o foco ao controle que os abriu.

Na prévia e nos detalhes, um MCP que depende de execução local é identificado como **stdio**. A leitura reconhece referências à pasta do pacote nos formatos de Claude Code, Cursor e Codex. O registro de um servidor remoto compatível continua disponível quando o pacote também contém um MCP local.

Para usar um servidor **stdio**, registre o componente e escolha **Conectar** no gerenciador MCP ou use-o em uma conversa. O Assistente abre a definição e os arquivos da revisão instalada. Se o servidor usar um programa externo, como Node.js, esse programa precisa estar instalado na máquina.

Na primeira conexão, confira o plugin, o servidor e os argumentos. Você pode permitir uma vez, lembrar a decisão para esse servidor e revisão ou negar. Uma atualização exige uma nova decisão. Uma negativa na política de comandos do perfil continua valendo. Se um job precisar de consentimento, a tentativa termina. Autorize a conexão no gerenciador MCP e tente o job novamente. A cópia de execução da revisão é removida ao encerrar a conexão. Declarações que dependem de variáveis ainda sem suporte aparecem como configuração pendente na prévia.

Ao entrar no **Catálogo** pelo comando de troca de guia, o foco vai para a grade de plugins assim que os resultados estão disponíveis. Se você já moveu o foco para a busca enquanto aguardava, pode continuar digitando ali.

Na grade de **Repositórios**, use as setas para escolher a loja e percorrer suas ações. A grade informa a data do último índice salvo. Ao abrir **Catálogo** ou **Repositórios**, você já pode pesquisar o índice armazenado. Com essa tela visível, o Assistente verifica lojas com consultas de mais de 15 minutos e repete a verificação periodicamente. Se uma loja estiver indisponível, a última cópia continua acessível. Escolha **Atualizar** para consultar a origem imediatamente. Pastas e índices locais são relidos do disco. Em uma pasta clonada, o Assistente lê os arquivos presentes e você controla quando fazer `git pull`. Alterações no catálogo só chegam a um plugin instalado depois que você revisa e confirma sua atualização. Se ela estiver indisponível, você pode pesquisar a cópia do índice armazenada na conta. Para examinar ou instalar um pacote, sua pasta precisa estar acessível. **Remover repositório** retira a loja do catálogo e preserva as instalações feitas a partir dela.

Quando vários índices da mesma loja apontam para o mesmo nome e pasta, o catálogo mostra uma linha. Escolha **Ver detalhes do plugin** para ler a descrição, autoria e condições de cada formato. Na toolbar ou no menu de contexto da linha, **Instalar** apresenta as plataformas declaradas. Escolha uma delas para revisar o pacote antes de confirmar a instalação. Plugins de lojas ou pastas diferentes mantêm linhas próprias.

A pesquisa abrange todas as entradas. Percorra o catálogo com a roda do mouse ou as setas. Use os comandos **Próxima região** e **Região anterior** da paleta ou os atalhos configurados para alternar entre a barra e a grade. Dentro da grade, Page Down e Page Up avançam ou recuam dez linhas. Ctrl+Home leva ao primeiro resultado e Ctrl+End ao último resultado da pesquisa. Na loja Claude, um caminho com `./` parte da raiz; nomes simples usam o `metadata.pluginRoot`. Uma entrada na própria raiz continua visível para consulta. Restrições de produto do Codex ficam indicadas como política da loja. Pacotes de instruções admitem autenticação no primeiro uso; quando há exigência de autenticação para um servidor MCP, a prévia informa a limitação do adaptador.

Para plugins Codex com hooks, consulte a lista de eventos na prévia. O Assistente identifica os eventos declarados no manifesto ou no arquivo convencional e indica quando o pacote depende de um evento que exige o runtime de origem.

Para instalar uma extensão Gemini CLI, selecione a pasta ou o ZIP com `gemini-extension.json`. A prévia identifica skills e servidores remotos que usam `httpUrl` (HTTP Streamable) ou `url` (SSE). Se a extensão exigir uma política, configuração ou contexto global sem equivalente, os detalhes indicam o requisito pendente.

Para instalar um pacote legado do GitHub Copilot CLI, escolha a pasta ou o ZIP que contém `.plugin/plugin.json`, `plugin.json` legado sem schema ou `.github/plugin/plugin.json`. A prévia reconhece as skills em `skills/` e os servidores MCP compatíveis em `.mcp.json` ou `.github/mcp.json`. Agentes em `agents/*.agent.md` com descrição e instruções portáveis podem ser ativados para delegação. A lista de ferramentas admite leitura e busca por nome ou conteúdo, uma lista vazia desliga as ferramentas e a omissão herda as permitidas pelo perfil.

Em pacotes Cursor, ative o agente nos detalhes da instalação. O Assistente procura em `agents/` ou, se o manifesto indicar `agents`, nos arquivos e pastas escolhidos pelo autor. `readonly: true` limita a delegação à leitura e busca permitidas pelo perfil. Um agente que exige execução em segundo plano ou modelo específico exibe o campo pendente na prévia.

Em pacotes Claude Code, a prévia e os detalhes mostram os arquivos Markdown da pasta `agents/`, inclusive em subpastas. O arquivo de agente pode ter até 32 KiB. Uma definição compatível contém nome, descrição e instruções. A prévia mostra as instruções e quais ferramentas o agente solicita. Com `model: inherit`, a conversa do agente mantém o provedor e o modelo do turno que a criou, inclusive ao reabrir o histórico. Nesta etapa, o adaptador aceita as ferramentas Claude Code `Read` e `Grep`, uma lista vazia ou a omissão da lista para herdar o perfil. Campos desconhecidos impedem a ativação. Nos detalhes do plugin instalado, selecione **Ativar** e use o identificador exibido no argumento `agent` da ferramenta `subagent`. Ao desativar, atualizar ou remover o plugin, você pode continuar a conversa antiga com o histórico preservado. Ela mantém as instruções originais e responde sem ferramentas. As instruções da nova revisão não substituem as da conversa. Para usar as ferramentas da revisão atual, ative o agente e inicie uma nova delegação.

## Usar uma skill com comandos do Claude Code

A prévia e os detalhes identificam skills que pedem execução de comandos. Ao invocar pela barra ou usar a skill como base do turno, cada comando usa a autorização de shell da conta. Uma regra de aprovação permite executar o comando imediatamente. Uma regra de negação interrompe a invocação. Quando a regra pede confirmação, o Assistente aguarda sua decisão. As opções permanentes seguem o mesmo fluxo dos demais comandos. Se a skill perder a ativação enquanto você decide, o comando é interrompido.

A ferramenta `load_skill` entrega ao modelo o texto da definição, com os comandos literais. A execução automática das diretivas ocorre na preparação da base ou na invocação pela barra.

A compatibilidade depende dos recursos usados pelo pacote. Os detalhes indicam requisitos que impedem a ativação, como a combinação de scripts auxiliares com comandos embutidos ou restrições de execução que o Assistente ainda não consegue aplicar.

## Adicionar uma loja remota

Para uma loja publicada em Git, escolha **URL HTTPS do repositório Git** e informe a URL de clone. Por exemplo, use `https://git.example.com/equipe/plugins.git`. O Assistente consulta a branch padrão e procura os índices Claude Code, Cursor e Codex na raiz do repositório. Use o endereço de clone fornecido pelo repositório mesmo quando a loja também oferecer um site navegável. Em uma loja privada, marque o uso da credencial do host. Uma prévia exige o commit do catálogo consultado. Se a branch mudou, atualize a loja antes de preparar a instalação.

Em **Plugins → Repositórios → Adicionar loja…**, selecione a origem HTTPS e informe o endereço de um arquivo ZIP que contenha o índice da loja e os pacotes. Os arquivos podem estar na raiz ou dentro da pasta que alguns serviços Git acrescentam ao gerar o ZIP. Para uma loja privada, selecione a opção de usar a credencial cadastrada para aquele host e porta. Use uma credencial HTTP do tipo Bearer, Basic ou cabeçalhos personalizados. Entradas de configuração OAuth exigem um fluxo próprio e não servem como credencial direta da loja. Guarde a credencial no cofre da conta. O acesso a destinos de rede privada segue a mesma autorização das ferramentas de rede. Ao lembrar uma autorização por host sem porta explícita, a regra de rede cobre as portas 80 e 443. Para restringi-la a 443, informe a porta na URL. O nome DNS informado identifica a origem HTTP, inclusive o ponto final de um domínio absoluto. Lojas públicas são consultadas sem credenciais. Remover uma loja cancela as consultas em andamento. A URL deve estar livre de senha e parâmetros de consulta.

Escolha **Adicionar loja por URL**. Uma mudança no arquivo exige **Atualizar** antes de abrir uma nova prévia ou instalar. Se a consulta falhar, o catálogo continua mostrando o último índice válido. Para arquivos hospedados em outro domínio, informe diretamente o endereço HTTPS do domínio que entrega o ZIP e escolha a credencial correspondente.

## Criar uma lista a partir de um modelo

Abra os detalhes de um plugin instalado que forneça um modelo de lista de tarefas. Escolha **Criar lista a partir de** e o nome do modelo. A nova lista fica em **Listas de tarefas**, com os estados de workflow e as tarefas iniciais que o autor incluiu. Se a criação for confirmada enquanto você estiver fora da página, criar outra lista ao voltar inicia um novo pedido. Enquanto o resultado estiver incerto, tentar novamente reutiliza o pedido anterior. Se o slug do modelo já estiver em uso nessa conta, a cópia recebe o primeiro sufixo livre a partir de `-2`. Se a confirmação falhar, você pode tentar novamente na mesma sessão, inclusive depois de sair da página. Ao atingir o limite de listas da conta, exclua uma lista antes de criar outra. Suas notas e seu progresso continuam disponíveis quando você atualiza, desativa ou desinstala o plugin.

Se outro plugin já usa o mesmo modelo na conta, os detalhes identificam quem o usa. Confirme para criar sua própria lista com esse modelo. Cada lista mantém suas tarefas, notas e progresso. Quando outro plugin usa uma definição diferente com o mesmo slug, a criação pelo novo modelo fica pendente. Remover um plugin preserva as listas já criadas e o modelo em uso pelos demais.


## Conferir jobs incluídos no pacote

A prévia identifica o nome do job, a ferramenta solicitada e os tipos de acionador. Os jobs em YAML também podem declarar eventos e atalhos. Para definições com webhook, a prévia e o editor preservam o caminho configurado. O agendador atual não oferece um endpoint para dispará-lo. Uma definição inválida ou um acionador incompatível aparece com diagnóstico nos detalhes. A confirmação de instalação permite preparar as programações e escolher em lote se devem começar habilitadas.

## Conferir perfis incluídos no pacote

Perfis equivalentes podem ser usados por mais de um plugin. Nos detalhes, confirme o vínculo com o perfil existente. No chat, o seletor mostra uma entrada para o grupo. Se as origens concederem acessos diferentes, escolha qual usar naquela conversa. Cada instalação continua dependendo das skills que você ativou nela.

A prévia e os detalhes identificam os perfis de conversa fornecidos pelo plugin. Nos detalhes do plugin instalado, escolha **Ativar** no perfil desejado. Abra o seletor **Perfil** na barra da conversa e escolha seu nome. O perfil mantém a configuração de chat, voz e transcrição definida pelo autor. Abra **Conferir configuração do perfil** para verificar os provedores, a lista de comandos e a seleção de skills e ferramentas. Perfis que selecionam uma skill pelo identificador específico de outra instalação precisam retirar essa referência antes de gerar o pacote. Se o perfil indicar uma lista de comandos específica, ela também precisa existir na conta de destino. Cada provedor indicado pelo slug precisa estar cadastrado na sua conta antes da ativação. Se ele vier no mesmo pacote, cadastre primeiro o provedor. A escolha explícita `$default` acompanha o provedor padrão da sua conta. A ativação vale para sua conta. Se o plugin for atualizado, desativado ou removido, a aba que usava o perfil precisará de uma nova seleção.

## Preparar um job no Assistente

A prévia mostra a ferramenta e os acionadores de cada job. Escolha **Confirmar e ativar as programações** ou **Confirmar com as programações desativadas**. As duas opções preparam os jobs disponíveis. Se faltar um pipeline, uma ferramenta ou uma autorização de perfil, a página identifica o job que precisa de atenção. Resolva o requisito e use **Preparar job** nos detalhes, ou habilite o job já preparado no editor de Jobs. Revise as entradas e os horários no editor antes de habilitá-lo. Preparar a mesma definição novamente mantém o mesmo job da conta. O editor oferece um link de volta à instalação de origem. Testar a ferramenta no editor ou repetir uma execução pelo histórico exige que o job e a revisão continuem ativos.

Quando dois plugins preparam a mesma definição, os dois abrem o mesmo job. Para manter o agendamento se o plugin de origem sair, abra os detalhes da outra instalação e autorize a continuidade enquanto o job estiver habilitado. Sem essa decisão, remover ou atualizar a origem pausa a programação. As execuções anteriores continuam disponíveis no histórico. Você pode retirar a autorização nos mesmos detalhes.


Se o job delega para um perfil incluído no mesmo plugin, ative esse perfil antes de preparar o job. A instalação usa o acesso concedido na sua conta. Ao exportar esse job para um colega, o Builder inclui na prévia a definição do perfil ativado. O colega concede os acessos na própria conta. Se desativar e reativar o perfil, abra o job no editor, selecione novamente o perfil e autorize a nova ativação. O histórico continua no mesmo job.


A prévia informa a frequência de cada acionador e o limite de execuções por hora, inclusive quando vale o padrão do destino. Ao montar o pacote, o builder conserva os identificadores portáveis de jobs e gera uma chave para cada nome incompatível com arquivos do pacote. A chave se mantém ao repetir a mesma seleção. Se outro job selecionado passar a usar essa chave, confira a nova identificação na prévia.

Ao atualizar, uma programação com a mesma definição, a mesma ferramenta e os vínculos ainda válidos conserva o histórico e o estado habilitado ou desabilitado. A prévia oferece a decisão em lote para as programações novas ou alteradas. Desativar ou remover o plugin interrompe novos disparos da origem conforme as autorizações de continuidade. O Assistente conserva o registro do job e seu histórico. Reativar o plugin exige preparar a definição outra vez. Se a alteração for salva e o agendador ficar indisponível, use a ação de sincronização na página Plugins para repetir a atualização da sessão.

No editor de Jobs, escolha **Criar cópia independente** para preservar a versão salva na mesma conta. A cópia começa desativada, usa um histórico novo e exige suas próprias autorizações. As alterações ainda em edição ficam no job original. A ação continua disponível após a remoção do plugin. Se a confirmação de uma cópia falhar, repetir o pedido na mesma sessão, sem reiniciar o aplicativo, recupera o resultado original. Depois de reiniciar ou trocar de sessão, confira a lista de Jobs antes de solicitar outra cópia. Se você já excluiu essa cópia, ela continua excluída.

## Provedores em pacotes

Para distribuir um perfil que usa sua conta ChatGPT, selecione o perfil no builder. Ele leva apenas o slug do provedor. No destino, abra os detalhes do plugin. Se o slug for usado apenas para chat e estiver ausente, escolha **Criar uma conexão ChatGPT local**, conecte sua própria conta e volte aos detalhes para ativar o perfil. O provedor criado por essa ação fica disponível na conta mesmo após remover o plugin.

Em **Plugins → Meus plugins → Novo plugin**, marque o slug do provedor na seção **Provedores**. Você pode criar um pacote contendo somente esse recurso. Confira o endereço antes de salvar. Para um agente local, confira também o executável e cada argumento. Os argumentos literais ficam visíveis no arquivo distribuído. Credenciais e a aprovação de envio por HTTP pertencem à conta de destino. Nesta etapa o builder recusa a exportação de uma conta ChatGPT ou de um agente ACP com ambiente explícito, inclusive vínculos de variáveis ao cofre. Para gerar o pacote com os demais componentes, desmarque esse provedor.

Na conta de destino, abra os detalhes do plugin instalado e escolha **Cadastrar** ao lado do provedor. Confira o endereço ou o comando apresentado e confirme. O Assistente cria o provedor com o slug do pacote. Se a conta já tiver o mesmo slug e a mesma definição portável, a prévia e os detalhes mostram **Já disponível nesta conta**. Os perfis podem usar esse cadastro pelo slug. Se a definição for diferente, a tela informa a colisão. Se o provedor já estiver vinculado e a configuração da conta passar a diferir da definição do pacote, a prévia e os detalhes indicam essa diferença. Sincronizar o provedor recarrega o cadastro da conta. A inspeção preserva os dados locais. Para registrar que a instalação depende desse provedor, abra os detalhes e confirme **Usar o cadastro existente**. O provedor continua com as mesmas credenciais e a mesma origem. Se outro plugin criou esse cadastro e ambos fornecem a mesma definição, abra os detalhes do plugin consumidor e escolha **Tornar este plugin a fonte**. Confira a origem atual, a nova origem e os consumidores antes de confirmar. A antiga fonte passa a usar o cadastro como consumidora. O Assistente mantém o endereço, as credenciais e as configurações da conta. Se os vínculos mudarem enquanto a decisão estiver aberta, reabra os detalhes para conferir a mudança.

Quando as definições podem ser comparadas, a prévia e os detalhes listam os campos que diferem entre o cadastro e o pacote. As opções do editor aparecem com seus rótulos, como **Modelo Padrão**. Quando um campo não tem rótulo traduzido, a tela mostra o identificador desse campo no arquivo de configuração, como `timeout`.

Configure a credencial da conta em **Provedores** antes de usar um serviço que exija autenticação.

Se uma skill local tiver o mesmo slug, as mesmas instruções e os mesmos arquivos de apoio do pacote, você pode confirmar o uso da cópia local com as permissões que ela já tem. Se um arquivo for alterado, acrescentado, movido ou removido, os detalhes indicam conflito antes da confirmação. Se a skill já estiver vinculada, o vínculo fica pendente. Ao usar o vínculo, o perfil lê os arquivos de apoio da revisão instalada enquanto a cópia local continuar equivalente. Você pode desativá-lo. Desinstalar o plugin conserva o arquivo local.

Se dois plugins oferecem a mesma skill e uma delas já está ativa, escolha **Usar a skill existente** nos detalhes da segunda instalação. Os dois usam o mesmo comando de barra. Cada instalação pode ser desativada separadamente. Uma diferença na definição mantém a nova ativação pendente.

Se o plugin oferece um servidor MCP que já existe na conta, confira o transporte e o endereço nos detalhes. **Usar o servidor existente** associa o cadastro ao plugin. A confirmação mantém a conexão como está. Se as configurações divergirem ou houver vários candidatos, o componente fica pendente. Desvincular um servidor compartilhado o mantém no gerenciador de MCP.

Se o pacote traz um perfil e a definição do provedor que ele usa, registre esse provedor ou confirme o uso do cadastro equivalente antes de ativar o perfil. Se uma edição local tornar as configurações diferentes, o perfil fica indisponível até a dependência voltar a ser atendida. Você pode desativá-lo nos detalhes do plugin. Um perfil que só indica o slug de um provedor externo pode usar diretamente o cadastro da conta.


## Gerar um pacote com o builder

Abra **Plugins → Meus plugins → Novo plugin**. Se uma pasta de skills ou perfis estiver inacessível, o formulário avisa e mantém os recursos das outras pastas disponíveis. Você pode selecioná-las e revisar o pacote normalmente. Na lista, use F6 para alternar entre a barra e a grade. Abra um plugin com Enter ou escolha **Novo plugin** (Ctrl+N). No editor, use as setas na barra de abas para alternar entre **Geral**, os tipos de recurso e **Conteúdo do pacote**. **Salvar plugin** guarda a composição na sua conta, mesmo vazia. Para gerar um ZIP, use **Exportar ZIP** na barra, na linha ou no menu de contexto de **Meus plugins**. Confira os arquivos na prévia e escolha onde salvar. No editor, a aba **Conteúdo do pacote** oferece o mesmo fluxo. O nome de um projeto pode conter espaços e acentos. A prévia mostra o identificador que será usado no manifesto e no ZIP. Em **Servidores MCP**, a grade lista os servidores da conta. Percorra as linhas para ouvir se o servidor pode entrar no ZIP e o motivo de uma indisponibilidade. A inclusão em lote seleciona os servidores exportáveis. A exportação preserva o endpoint. Servidores HTTP e SSE com Bearer ou Basic indicam que a autenticação ocorre no destino. Ao conectar pelo chat do desktop, se faltar uma credencial, o formulário do Assistente permite salvá-la no cofre da conta. Se já existir uma conexão compatível com o mesmo endereço, você pode confirmar seu reaproveitamento. Se o endereço for idêntico e a configuração divergir, o Assistente mantém sua conexão e mostra a diferença mesmo que o plugin dê outro nome ao servidor. Você pode instalar o restante do plugin.

Os comandos **Próxima aba de Plugins** e **Aba anterior de Plugins** percorrem as abas da página e do editor aberto. Seus atalhos podem ser alterados na Central de Comandos. Informe um identificador de pacote e, se quiser, sua versão. O builder preenche automaticamente a versão do formato da extensão nativa (`version: 1`). Marque as skills de instrução que deseja incluir. O builder preserva o SKILL.md original e os arquivos da pasta da skill (documentação, scripts, modelos e imagens), inclusive em subpastas. Confira esses arquivos na prévia. Uma skill com documentação pode ser exportada mesmo quando sua ativação pelo Assistente fica pendente no destino. A prévia identifica arquivos binários pelo nome. O builder ignora .git e recusa links simbólicos. Cada arquivo de skill pode ocupar até 1 MiB. O ZIP preserva o conteúdo dos scripts; a execução direta que depende do bit executável Unix exige configurar essa permissão no destino. Se uma skill impedir a geração, **Revisar as skills selecionadas** leva à grade para ajustar o rascunho e tentar novamente. Selecione os perfis para incluir apenas nome, descrição, temperatura, top-p e limite de tokens. Marque as listas que deseja distribuir como modelos e informe uma chave estável para cada uma. Para incluir tarefas iniciais, marque a opção da lista correspondente. O modelo conserva título, descrição, visualização, política de validação e workflow da lista. Cada definição YAML de job pode ocupar até 8 MiB no pacote. Um modelo de lista pode incluir até 2.048 tarefas iniciais, dentro do limite de 1 MiB do modelo. Quando você inclui tarefas, o pacote também contém títulos, descrições, códigos, links e hierarquia. Notas pessoais, responsáveis, conclusão e histórico ficam na sua conta.

Marque os jobs que deseja distribuir. O builder inclui a definição YAML do job, com os argumentos literais, os acionadores, as condições, o mapeamento de saída e a política de erros. Antes de publicar, confira os argumentos. Tudo que você escrever diretamente neles ficará disponível para quem receber o pacote. Para distribuir um job que usa credenciais, escreva referências ao cofre. O builder copia a referência sem consultar seu valor.

Se o job usa um pipeline, crie ou escolha no destino um pipeline com o mesmo slug antes de preparar o job. A preparação cria um job desativado.

Ao entrar na aba de conteúdo, o builder prepara a prévia automaticamente. A coluna **Arquivo do pacote** mostra os caminhos que entrarão no ZIP, inclusive manifestos e arquivos de apoio. Para ler um arquivo, use Enter na linha. **Salvar ZIP** fica disponível assim que a prévia está pronta. Alterar a seleção prepara uma nova revisão ao voltar à aba. Se um recurso mudou desde a prévia, revise novamente. Se a gravação falhar, escolha outro destino em **Salvar ZIP** para tentar de novo com a mesma prévia. Para instalar o arquivo em outra conta, abra **Instalar plugin… → ZIP…** no gerenciador de Plugins. Para publicar a revisão em um repositório de plugins baseado em pastas, extraia o ZIP e coloque a pasta do pacote no local indicado pelo índice.

Se o catálogo de perfis de plugins estiver indisponível, o seletor da conversa avisa e oferece os perfis locais. Reabra o seletor para consultar o catálogo novamente. Se a lista local também falhar, use **Tentar novamente** no seletor.

A confirmação de troca de fonte identifica o provedor por nome e slug. Cancelar devolve o foco ao botão. Ao concluir, o foco volta ao título dos componentes. Se a prévia vencer, reabra os detalhes para conferir novamente as origens e os consumidores.

Quando a nova revisão inclui o provedor que o plugin forneceu, a prévia de atualização lista as conversas com sessão ACP salva. Se a revisão retirar o componente, o cadastro permanece na conta. As conversas vinculadas aparecem na decisão de desinstalação. Se você desinstalar o plugin, essas conversas mantêm o provedor na sua conta. Depois que a sessão é encerrada e seu vínculo é apagado, guardar as mensagens da conversa já não exige manter o provedor.

Atualizar o pacote preserva a configuração local dos provedores já cadastrados. Na prévia e nos detalhes, o Assistente indica se a mudança veio do pacote, da conta ou de ambos, comparando as duas definições com a que foi aceita no vínculo. Se a revisão aceita não tiver os dados para essa comparação, a tela informa apenas que as configurações diferem. Mesmo que a nova revisão retire o componente do catálogo, seu provedor continua na lista apresentada ao desinstalar.

Ao desinstalar um plugin com provedores cadastrados, confira os slugs no diálogo. **Desinstalar e desvincular provedores** conserva esses cadastros na sua conta e os perfis podem continuar usando-os. **Desinstalar e remover provedores** exclui apenas os cadastros identificados como exclusivos. O diálogo identifica quais permanecem na conta, inclusive os reutilizados de outro cadastro e os usados por outros plugins ou perfis locais identificados. Se a leitura dos perfis estiver incompleta, os cadastros são preservados. **Cancelar** mantém o plugin e os provedores.

Ao ativar um perfil que usa uma skill do próprio pacote, ative ou vincule primeiro a skill nesta instalação. Se você desativar a skill depois, o perfil fica indisponível até que suas dependências sejam atendidas novamente. Se a skill mudar enquanto o Assistente prepara uma mensagem, ele interrompe o turno. Abra os detalhes do plugin para conferir o vínculo antes de tentar novamente.

Um perfil que já estava ativo antes do compartilhamento continua usando sua seleção original de skills. Nos detalhes do plugin, um aviso identifica essa situação quando o pacote inclui uma skill de mesmo nome.

Se você já confirmou **Usar o cadastro existente**, atualizar o plugin mantém essa escolha quando a definição do provedor continua igual à que você aceitou e à que está na conta. Você pode instalar uma atualização que muda outras partes do plugin sem confirmar o mesmo provedor outra vez.

Ao atualizar um plugin, use **Comparar** na prévia para ler as duas definições do provedor e conferir quem o utiliza. Você pode selecionar a substituição ou manter o cadastro atual. Até confirmar **Atualizar**, é possível desfazer cada escolha. Cancelar preserva a instalação e todos os provedores. Se a atualização for salva e um provedor precisar de sincronização, abra os detalhes da instalação indicada e use a ação de sincronizar desse provedor. A ação continua disponível se uma revisão posterior retirar o provedor do pacote.

Se o plugin que forneceu o provedor trouxer uma definição diferente, você pode manter o cadastro atual ou abrir **Substituir** nos detalhes da instalação. Use as áreas de leitura para percorrer a configuração atual, a proposta do pacote e quem usa o provedor antes de confirmar. As conversas com modelo herdado aparecem separadas das conversas com sessão ACP. Uma sessão ACP salva precisa de um provedor ACP. Uma conversa de agente que herdou o modelo continua dependendo do endereço original. Nesse caso, a prévia informa que o endereço será mantido. Você pode atualizar os demais componentes e, se remover o plugin, o provedor usado pela conversa permanece na conta.

Se a substituição for salva, mas o provedor ficar indisponível no aplicativo, escolha **Sincronizar** nos detalhes para carregar a configuração já salva.

### Arquivos da skill na conversa

Ao ativar uma skill compatível, você permite consultar o README, os modelos e os demais arquivos incluídos na pasta dessa skill. Na conversa, o Assistente lê o arquivo quando precisa dele. A desativação ou troca de revisão invalida o acesso anterior. A leitura usa os formatos aceitos pela ferramenta de leitura do Assistente. Executar scripts ou acessar arquivos externos continua seguindo as permissões da conta. Confira na prévia se a skill exige recursos adicionais para a ativação.

### Uso pelo teclado

Ao entrar em Plugins, o foco vai para a grade de instalados. Se ela estiver vazia, o foco vai para instalar um plugin. Use F6 para alternar entre as áreas da página. Nas grades, use as setas para percorrer linhas e Shift+F10 para abrir as ações da linha. A barra de ferramentas também oferece ações para a linha em foco.

Em **Instalados**, Ctrl+N inicia a instalação. Em **Lojas**, abre o cadastro com foco na origem. Em **Meus plugins**, Ctrl+N abre um projeto com o foco no nome. Nas abas de recursos, filtre a grade e use Espaço para marcar ou desmarcar a linha. A primeira célula informa o nome do recurso e se ele está incluído no plugin. Use a seta para a direita para ler o nome e a descrição, quando disponível. Para provedores, a grade mostra o tipo. A pesquisa aceita nome, identificador e descrição. Os botões de seleção em lote incluem ou retiram apenas os itens exibidos pelo filtro. Na aba Geral você também pode descrever o plugin. A descrição acompanha o pacote exportado e aparece nas grades de projetos, catálogo e instalados quando fornecida. Ao incluir uma lista de tarefas, você também pode editar sua chave e escolher se as tarefas entram no pacote.

Ao confirmar a criação de uma lista a partir de um modelo compartilhado, o foco volta ao botão de criação quando a operação termina. Se o botão sair da tela, o título Componentes recebe o foco. Se você navegar para outro controle enquanto aguarda, o foco permanece nele.

Os comandos de próxima aba e aba anterior levam o foco ao conteúdo da aba escolhida, inclusive no editor de projetos. Dentro da lista de abas, use as setas para percorrer os nomes e Enter para entrar no painel. Se a lista ainda estiver carregando, o foco fica no painel e passa à grade quando ela estiver pronta. Você pode usar a busca durante a espera e continuar digitando quando os resultados chegarem. Nas abas de recursos com itens, a entrada é a célula de seleção da grade.

### Distribuir um servidor MCP local

Em **Meus plugins**, abra o projeto e selecione o servidor na aba **MCP**. Escolha **Escolher pasta de distribuição** para esse servidor. Inclua nessa pasta o programa ou script e os arquivos necessários para executá-lo. Um interpretador como Node deve estar disponível no computador de destino. O projeto guarda a seleção dos servidores. Ao reabrir o editor para exportar, escolha as pastas novamente.

Um servidor remoto com OAuth pode usar o identificador público do cliente no pacote. A autorização é feita na conta de destino. Ao conectar pela conversa ou pelo gerenciador, o Assistente abre o fluxo de login quando necessário. Um plugin pode reutilizar uma conexão compatível que já existe na conta. Se o pacote não especificar a porta de retorno do login, o Assistente pode aproveitar a conexão com a porta que foi escolhida durante a autenticação. Ao exportar uma conexão com porta registrada como fixa, o pacote preserva essa porta.

Ao remover o último plugin que usa uma conexão OAuth criada por um plugin, escolha **Manter conexões** para continuar usando-a na conta ou **Remover conexões e acesso local** para apagar o cadastro e a autorização guardada no cofre do Assistente. Para revogar o acesso também no serviço externo, use a ação de revogação do serviço. A mesma escolha aparece se desativar ou atualizar o pacote retirar seu último vínculo com a conexão. Uma conexão que já pertencia à conta é preservada.

Na aba de conteúdo, a grade lista os recursos selecionados. Use as ações da linha para remover um recurso do projeto em edição. Confira a nova prévia antes de exportar; salvar o projeto conserva a seleção alterada. Na mesma aba, confira a declaração e os arquivos antes de baixar o ZIP. A exportação relê a pasta e pede uma nova prévia se os arquivos mudaram. O pacote usa caminhos relativos. Servidores configurados com credenciais ou variáveis de ambiente locais exigem configuração própria no destino.

### Dados gravados por um servidor MCP do plugin

O servidor recebe em `PLUGIN_DATA` uma pasta persistente da conta. Um índice ou banco de dados gravado nessa pasta sobrevive à desconexão, à atualização e à desativação do plugin. O servidor também pode usar `${PLUGIN_DATA}` nos argumentos e como diretório de trabalho. A pasta da revisão continua temporária. Ao desconectar, o servidor pode concluir as gravações antes que o Assistente remova essa cópia. O encerramento normal da leitura da saída faz parte da desconexão.

Ao desinstalar, o Assistente preserva os dados enquanto houver outro plugin consumidor. Na última desinstalação, **Manter dados** permite que uma reinstalação da mesma origem, plugin e componente recupere os arquivos. **Apagar dados** exclui a pasta depois de encerrar a conexão. **Cancelar** mantém a instalação. Uma mudança nos consumidores enquanto o diálogo estiver aberto exige rever a operação.

### Formatos no mesmo ZIP

O Builder usa uma única seleção e conserva cada arquivo de skill em um só lugar. Para seleções de skills de instrução e MCP HTTP ou SSE sem autenticação, inclui no ZIP o manifesto Agent Plugins e o manifesto do Claude Code. Cada leitor usa sua configuração de MCP. A prévia indica os manifestos gerados. Se a seleção for portável, o nome usar letras minúsculas, números ou hífens e a versão estiver preenchida, o Builder inclui também `gemini-extension.json` quando couber no ZIP. O Gemini CLI lê as mesmas skills e os servidores MCP remotos por HTTP Streamable ou SSE. Se os arquivos extras ultrapassarem o limite de entradas ou de tamanho do pacote, o Builder preserva a exportação com o manifesto Agent Plugins. Um pacote misto também pode conter listas, perfis, jobs e provedores. Esses arquivos seguem no ZIP e somente o Assistente interpreta suas definições. A grade identifica esses recursos quando há dois manifestos. Uma seleção exclusivamente nativa usa o manifesto Agent Plugins. Um MCP local ou autenticado, ou uma skill que exige interpretação específica, também conserva a exportação padrão quando ela é possível. A prévia continua informando um erro se a seleção já for incompatível com esse formato ou exceder seus limites. Para MCP local, a configuração Agent Plugins inclui a pasta de trabalho e os arquivos selecionados. O CI consulta o catálogo do Codex com esse pacote. A execução nos clientes externos permanece em validação.

#### Conferir a descoberta no Cursor

No GitHub Actions, abra uma execução de **Compatibilidade do ZIP do Builder** e baixe o artefato **plugin-manual**. Dentro dele está o arquivo `plugin.zip` produzido pelo Builder. Use uma instalação de teste do Cursor. Antes da importação, confirme em **Customize** que não há outro plugin `manual` e use uma pasta `manual` nova e vazia. Extraia o conteúdo de `plugin.zip` em `~/.cursor/plugins/local/manual/`, com `plugin.json` diretamente nessa pasta. Recarregue a janela e abra **Customize**. A política da sua organização precisa permitir a importação de plugins locais.

Confira se aparece um plugin `manual`, com uma skill `manual` e um servidor MCP `aux`. O servidor da amostra aponta para um endereço ilustrativo. Este procedimento verifica o que o cliente descobre. Para registrar o resultado, inclua a versão do Cursor, o run de onde veio o ZIP e os componentes encontrados. [Instalação local no Cursor](https://cursor.com/docs/plugins)

### Agentes declarados pelo Claude Code

Ao instalar um plugin do Claude Code, a prévia mostra os agentes que o manifesto lista, inclusive os que estão fora da pasta padrão. Quando o autor omite a lista, o Assistente procura os arquivos Markdown em `agents/`. Escolha o agente nos detalhes para ativá-lo. Se faltar o arquivo, uma ferramenta ou uma variável de caminho do Claude Code, os detalhes indicam o requisito antes da ativação.

### Quando um servidor MCP já existe

Ao recuperar a sincronização da conta, o Assistente encerra a conexão de um servidor stdio local se o comando, a ordem dos argumentos ou o ambiente tiverem mudado. Reconecte pelo gerenciador MCP para iniciar o programa com a configuração salva. Alterar apenas o nome preserva a conexão aberta.

Se um servidor equivalente já estiver cadastrado na conta, você pode confirmar o uso da conexão existente. Se a configuração for diferente, a prévia e os detalhes indicam diferenças identificadas no transporte, no endereço ou no método de autenticação e mostram os plugins vinculados ao cadastro, os jobs ligados a suas ferramentas pelo catálogo e os perfis que selecionam essas ferramentas. Acesso genérico ao catálogo não conta como dependência. Se houver vários candidatos, o Assistente informa a ambiguidade. Nesses casos, o servidor atual continua em uso e o componente do novo plugin fica pendente.

Se a única diferença for o transporte SSE ou HTTP Streamable, abra os detalhes do plugin instalado e escolha **Alterar transporte**. Confira o servidor, o endereço e o transporte atual e proposto. Essa ação encerra a conexão atual. Para usar as ferramentas, reconecte pelo gerenciador MCP. O cadastro e a autenticação permanecem os mesmos. A ação exige uma verificação completa e fica indisponível se outro plugin, job ou perfil fizer referência explícita ao servidor.

Se um plugin propuser outro endereço ou uma nova configuração OAuth para uma conexão OAuth compatível, escolha **Autenticar a nova conexão** nos detalhes. A conexão atual continua disponível enquanto você entra no serviço. O Assistente troca a autorização local somente depois do login e da nova conferência das dependências. Cancelar ou deixar o login expirar mantém o cadastro anterior. A troca não revoga a autorização no serviço externo.

### Lojas do GitHub Copilot CLI

O Assistente lê o primeiro índice disponível em `marketplace.json`, `.plugin/marketplace.json` ou `.github/plugin/marketplace.json`, nessa ordem. Se o repositório também publicar índices do Claude Code, Cursor ou Codex, eles continuam disponíveis no mesmo catálogo. Entradas com caminhos relativos usam a revisão da loja. Fontes Git externas usam HTTPS e são consultadas sem a credencial da loja. A prévia usa o commit indicado em `sha`, a branch ou tag em `ref`, ou a revisão padrão quando ambos são omitidos. Se a revisão pedida estiver indisponível, a prévia falha. Para publicar um pacote em uma subpasta, use `git-subdir` com `path` no Claude Code ou `path` na fonte `github` ou `url` no Copilot CLI. Quando o servidor Git oferece filtros, o Assistente busca a árvore da subpasta e seus arquivos. O limite de 32 MiB é compartilhado por todas as respostas de objetos da consulta. Em servidores sem suporte à busca seletiva, a revisão completa precisa caber nesse limite. Se o servidor recusar a busca por SHA e o índice indicar uma branch ou tag, o Assistente pode procurar o commit em até 16 níveis de histórico dessa referência. Só o SHA publicado pode ser instalado. A instalação confere novamente o conteúdo aceito.

Na primeira atualização de uma loja remota após a mudança do leitor de índices, o Assistente relê o conteúdo para descobrir os novos catálogos, mesmo quando o ZIP ou o commit Git é o mesmo. As atualizações seguintes voltam a aproveitar o cache.

### Comandos ajustados por um plugin Codex

Ao ativar um hook `PreToolUse` de Bash, você permite que seu script examine, vete ou altere o comando. O Assistente reconhece um único handler `command` em configuração inline ou em um arquivo JSON do pacote (por padrão, `hooks/hooks.json`), com script relativo da revisão instalada. A regra normal do shell decide sobre o comando final. Quando houver uma pergunta, confira esse comando no diálogo. O diretório, o terminal e o prazo pedidos originalmente são preservados.

Com vários hooks Codex, cada um examina o comando recebido do anterior. O Assistente processa primeiro as concessões do workspace, depois as globais, em ordem de identificador dentro de cada escopo. Um veto interrompe a sequência. Os hooks Cursor de veto e a autorização nativa recebem o comando resultante.

### Incluir uma regra de contexto

Em **Meus plugins**, abra o projeto e escolha **Regras de contexto**. A grade apresenta as regras pessoais e as criadas no projeto atual, com seus padrões de arquivo. Selecione as regras desejadas e abra a guia de conteúdo para conferir o arquivo `.mdc` ou remover a seleção. Na conta de destino, ative a regra em **Configurações → Regras de contexto**.

Um pacote composto exclusivamente por regras inclui o manifesto Cursor. Para distribuir regras junto com outros tipos de recurso, use a variante Assistente do pacote.

Uma regra em `.cursor/rules/` do projeto com `alwaysApply: true` aparece como **Todos os turnos deste projeto**. Ela se aplica inclusive quando você conversa sem mencionar um arquivo. Você pode desativá-la na mesma grade.

Skills do Claude Code com comandos inline também podem trazer documentos `.md`, `.markdown` ou `.txt`. Ao usar a skill, o modelo recebe referências para pedir a leitura desses documentos da revisão instalada quando necessário. A política normal de shell continua valendo para cada comando.

### Compartilhar agentes e hooks instalados

No editor de **Meus plugins**, abra **Agentes e hooks** e selecione os componentes desejados. A grade identifica o plugin de origem. A aba de conteúdo mostra todos os arquivos das revisões selecionadas. Isso inclui arquivos de outros componentes do mesmo plugin. Só os componentes escolhidos são oferecidos para ativação. Confira essa lista antes de salvar o ZIP. Se a instalação de origem mudar de revisão, abra a grade pelo aviso, remova a seleção anterior e escolha a revisão desejada. Quem o instalar pode usar a confirmação da prévia para ativar as definições compatíveis. Os hooks usam o workspace apresentado nessa confirmação. A loja original e as permissões da conta de quem exportou não são necessárias. Os agentes Claude Code compatíveis também são declarados no manifesto Claude quando disponível. Para agentes do Cursor e do Copilot CLI, confira o destino na linha do agente. No Copilot, a exportação preserva a posição dos arquivos de apoio em relação à pasta do agente. Agentes com o mesmo nome de arquivo, mesmo que estejam em subpastas diferentes, ou revisões cujos arquivos de apoio não possam ser combinados sem conflito, podem ficar disponíveis somente no Assistente. O Cursor também verifica as skills e os MCP da raiz. Uma seleção com MCP que exige configuração específica ou com skill incompatível pode ficar disponível somente no Assistente para esse cliente.

Para instalar os hooks no Codex, extraia o ZIP e aponte a instalação para a pasta `codex/`. No Assistente, instale o ZIP inteiro.

Para hooks compatíveis do Cursor e do Codex, o ZIP inclui um inicializador. Ele inicia o script na pasta da revisão original para que o hook encontre seus arquivos de apoio. O computador de destino precisa do interpretador do script, e a ativação segue as regras do cliente. Na prévia, confira os formatos incluídos e o destino de cada componente antes de compartilhar.

## Consultar pela conversa

Com a ferramenta `plugin` habilitada no perfil, peça “liste meus plugins” ou “mostre os componentes deste plugin”. A consulta usa a conta da conversa e a revisão da instalação.

A ferramenta `plugin` também pesquisa o catálogo por nome ou descrição e prepara a prévia de uma variante, pasta ou ZIP. Peça para instalar, atualizar a partir da origem cadastrada, habilitar, desativar ou remover um plugin. A conversa apresenta a revisão antes de confirmar. Se houver programações novas, você pode ativá-las nessa decisão. **Confirmar e usar** ativa também os agentes e os hooks compatíveis da revisão. Quando houver hooks, a conversa precisa estar vinculada ao workspace indicado. O resultado identifica programações que ainda precisam de configuração. Cancelar preserva a instalação anterior. Ao atualizar, você pode pedir para comparar e substituir um provedor identificado na prévia. Sem essa escolha, o cadastro atual é preservado.

Para gerir um componente, indique a instalação e o nome do recurso. Skills, agentes e perfis podem ser ativados na conta. Para hooks, a decisão identifica o workspace da conversa. Servidores MCP podem ser cadastrados sem iniciar a conexão. A conversa também permite cadastrar o provedor, preparar um job ou criar uma lista a partir de um modelo. Ao preparar um job, a resposta informa o slug e se a programação está habilitada. Um job novo começa desativado e um job compartilhado conserva seu estado. As decisões avançadas de substituição de recursos conflitantes continuam disponíveis nos detalhes em Plugins.

No histórico e nos anúncios do leitor de telas, o Assistente identifica quando acessa os plugins, o editor de plugins ou as lojas.

Com `plugin_repository` habilitada, peça para listar as lojas, conferir uma delas, atualizar seu catálogo ou adicionar uma origem Git, HTTPS, pasta, índice ou ZIP. A confirmação de cadastro e remoção identifica a origem. Remover a loja preserva os pacotes já instalados.

Com `plugin_builder` habilitada no perfil, você pode criar e editar pela conversa os mesmos projetos da grade **Meus plugins**. Para alterar um projeto, a ferramenta consulta a revisão salva. A prévia informa os caminhos que entrarão no ZIP e o digest da seleção.

Peça “gere o ZIP para eu baixar” para receber o link **Salvar como** da revisão do projeto. Para gravar diretamente em uma pasta autorizada, indique um caminho terminado em `.zip`. Se o projeto ou o pacote mudou desde a prévia, gere uma nova prévia. Na tela, você também pode exportar um rascunho sem precisar salvá-lo.

Nos canais, a consulta ao inventário usa a conta do canal e o contato autorizado. Para provedores e servidores MCP, o estado indica cadastro. Para jobs, indica preparação. A conexão e a execução têm estado próprio.
