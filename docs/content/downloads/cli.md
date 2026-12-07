---
title: "CLI (Terminal)"
weight: 2
---

# Assistente CLI (`asst`)

O Assistente também funciona inteiramente via linha de comando — sem interface gráfica, sem dependências pesadas. Ideal para servidores, containers, SSH, automação e quem prefere trabalhar no terminal.

Ao sair do CLI, o Assistente cancela resumos automáticos em andamento e preserva o histórico da conversa já salvo. Você pode retomar a conversa em outra instância.

## Instalação

### Linux / macOS (uma linha)

```bash
curl -sSL https://raw.githubusercontent.com/inclunet/assistente/main/install.sh | sh
```

O script detecta seu sistema e arquitetura automaticamente, baixa o binário da última release, verifica o checksum SHA256 e instala em `/usr/local/bin` (se gravável) ou `~/.local/bin`. Use `INSTALL_DIR=/caminho` para especificar outro diretório.

### Windows (instalador do aplicativo)

O instalador Windows inclui o aplicativo e a CLI `asst`. Ambos ficam em
Program Files, e a pasta é adicionada ao PATH apenas da conta que iniciou a
instalação, mesmo se outra conta autorizar o UAC.

Abra um novo terminal após instalar para executar `asst --help` ou
`assistente .`. `assistente` sem argumentos restaura o último workspace;
se ele não permitir gravação, o aplicativo abre o workspace padrão na pasta
do usuário e avisa; o workspace anterior permanece registrado para recuperação.
Se o próprio workspace padrão também não permitir gravação, a inicialização
informa o erro em vez de abrir outro destino automaticamente.
Se a permissão mudar após a abertura, o Assistente avisa quando comandos como
criar uma aba não conseguirem salvar e orienta a escolher outro workspace ou
ajustar a pasta.
`assistente "C:\Minha pasta"` abre a pasta indicada.

Feche os comandos asst em execução antes de desinstalar. Se a CLI não puder
ser removida, o instalador pede que você feche esses comandos e tente novamente.

A desinstalação preserva entradas do PATH que já existiam antes da instalação.
Se a conta estiver desconectada ou seu perfil inacessível, ela avisa que pode
ser necessário remover manualmente a pasta instalada do PATH dessa conta.
### Windows (PowerShell, somente CLI)

```powershell
irm https://raw.githubusercontent.com/inclunet/assistente/main/install.ps1 | iex
```

Baixa o binário, instala em `~\.local\bin` e adiciona ao PATH do usuário.

### Com Go (qualquer plataforma)

Se você já tem Go instalado:

```bash
go install github.com/inclunet/assistente/cmd/asst@latest
```

O binário `asst` é instalado em `$GOPATH/bin` (geralmente já está no PATH).

### Download manual

Binários pré-compilados para todas as plataformas estão disponíveis na [página de releases do GitHub](https://github.com/inclunet/assistente/releases):

| Plataforma | Arquivo |
|-----------|---------|
| Linux x64 | `asst-linux-amd64` |
| Linux ARM64 | `asst-linux-arm64` |
| macOS Intel | `asst-darwin-amd64` |
| macOS Apple Silicon | `asst-darwin-arm64` |
| Windows x64 | `asst-windows-amd64.exe` |

Após baixar, dê permissão de execução (Linux/macOS: `chmod +x asst-*`) e mova para um diretório no PATH.

## Usar a conversa do desktop

Com a conta conectada no Assistente e o cofre desbloqueado, liste as conversas
recentes e continue uma delas com o perfil desejado:

```bash
asst history list --limit 10
asst chat --conversation ID --profile PERFIL "Sua mensagem"
```

Execute os dois comandos com o mesmo usuário do sistema e o mesmo banco do
desktop. O uso simultâneo do mesmo banco pela CLI e pelo desktop é experimental.
O processo da CLI precisa conseguir ler a chave do cofre no chaveiro do sistema.
O bloqueio da janela do desktop e a disponibilidade dessa chave para outro
processo são estados distintos. Para encerrar a sessão compartilhada, saia da conta.

`history show ID` exibe a conversa e `history delete ID` a exclui do histórico
da conta, inclusive no desktop. A CLI valida a sessão salva a cada operação. Se ela expirou ou foi
encerrada, entre novamente no Assistente. Se a validação falhar enquanto o
desktop renova a sessão, repita o comando após a renovação. Se mudar de conta no desktop
ou se as permissões da conta mudarem durante um chat, reabra a CLI. A consulta de histórico e o chat
não iniciam outra execução dos jobs agendados. O chat usa o último catálogo
local válido para aplicar os parâmetros do modelo, inclusive quando o cache
está desatualizado. Se o perfil usa o provedor padrão e nenhum estiver marcado,
o chat escolhe o primeiro provedor elegível por ID no cadastro atual da conta,
como o desktop. A escolha pela CLI
preserva as configurações salvas. Durante um chat, o padrão pode mudar para outro
provedor já carregado. Se o cadastro do provedor escolhido foi criado, alterado
ou removido depois da abertura, reabra a CLI para carregar a configuração e
as credenciais correspondentes.

## Configuração inicial

Na primeira execução, use o wizard de setup:

```bash
asst setup
```

Ele guia você por:
1. **Senha mestre** — protege suas API keys (criptografia local)
2. **Chave de recuperação** — gerada automaticamente (anote em lugar seguro)
3. **Conta local** — cria a primeira conta ou autentica uma existente; quando possível, restaura a sessão salva
4. **Provedor de IA** — escolha um perfil compatível do catálogo ou configuração manual
5. **API key** — entrada com caracteres ocultos no terminal
6. **Teste de conexão e modelo** — uma única listagem consulta o servidor; informe o ID exato, inclusive aliases de proxies

Os presets usados por `asst setup` e `asst providers add` dependem do catálogo
público ou de uma cópia válida em cache. Os dois comandos usam o mesmo formulário
de terminal, com links de cadastro e obtenção de chave e as políticas dos campos
publicadas no catálogo. Sem catálogo, você pode solicitar uma atualização ou
seguir com **Configuração manual**, informando URL, formato e autenticação.
Perfis sem suporte no runtime não aparecem como opções disponíveis.

No desktop, a configuração inicial usa o mesmo formulário de provedores das
configurações, com perfis do catálogo, links de cadastro/chave e seleção de
modelo. A configuração manual permanece disponível sem catálogo. Cancelar essa
etapa preserva o cofre já preparado; na próxima entrada é possível retomá-la.

Endpoints personalizados também podem ser cadastrados diretamente pelo CLI.
Antes de enviar credenciais por HTTP remoto, o terminal pede autorização para
a URL exata. Recusar cancela o cadastro antes da sondagem. A chave só é salva
junto com a conexão, após concluir o formulário. Uma falha de listagem permite
continuar com um modelo manual mediante confirmação explícita.

O modelo confirmado é salvo na própria conexão. `asst providers add` preserva
o provedor padrão existente e os perfis de conversa; a primeira conexão vira
padrão automaticamente. `asst setup` define a nova conexão como padrão e ajusta
o perfil ativo para usar esse provedor e seu modelo padrão. Os demais perfis
permanecem inalterados.

## Comandos disponíveis

### Catálogo de comandos e acionadores

```powershell
asst commands list
asst commands describe workspace.list
```

A saída é JSON e inclui `executable` e `unavailable_reason`. O grupo restaura
a sessão local já salva pelo aplicativo; sem sessão válida ou cofre
desbloqueado, falha fechado. Não passe senhas ou tokens em argumentos.
Use o mesmo diretório de dados e feche a outra instância do Assistente antes
de iniciar a CLI: a exclusão de instância do executor também vale no terminal.

**No catálogo atual, nenhum dos 149 comandos declara suporte à origem CLI.**
Listar e descrever já estão disponíveis; comandos de workspace, editor, foco
e decisões continuam indisponíveis. A CLI não controla a janela aberta e não
oferece `--yes` ou confirmação textual para contornar essa restrição.

O protocolo de execução, reservado aos comandos que declararem suporte à CLI,
é:

```text
asst commands execute <ID_DO_COMANDO> --arguments '{}'
asst commands status --request-id <ID_DEVOLVIDO>
asst commands retry <ID_DO_COMANDO> --request-id <ID_DEVOLVIDO> --arguments '{}'
```

`execute` gera e devolve `request_id`; não aceita um ID escolhido pelo caller.
`retry` exige uma solicitação existente da mesma sessão e origem, com o mesmo
comando e argumentos. Reapresentar o ID consulta o resultado existente, sem
repetir o efeito. Um ID inexistente, de outra sessão ou de outra origem é
recusado. A consulta não devolve argumentos, segredos ou o resultado bruto
persistido. Erros retornam código de saída diferente de zero; quando há ID
da solicitação, o JSON o preserva.

Este grupo não inicializa automaticamente hotkeys nativas nem Stream Deck.
Também não reativa jobs, canais, conexões automáticas MCP, monitor LLM ou
servidor HTTP ao restaurar a sessão. Os serviços comuns de autenticação,
catálogo e executor continuam sendo os mesmos do aplicativo.
No estado atual, o runtime exige observação válida da sessão do Windows.
Em plataformas sem esse observador, permanece indisponível; os demais grupos
da CLI conservam seus próprios contratos de plataforma. A inicialização
aguarda até cinco segundos pela publicação autenticada, sem presumir que o
SO ou o cofre estejam desbloqueados.
Consulte também [Comandos e acionadores](../../recursos/COMANDOS/).

### Chat

```bash
# Mensagem única
asst chat "Explique o que é Kubernetes"

# Modo REPL (conversa contínua)
asst chat

# Via pipe
echo "Resuma este texto" | asst chat

# Com perfil específico
asst chat --profile coder "Revise este código"
```

Ctrl+C cancela a geração em andamento.

### Providers

```bash
asst providers list              # Lista providers com status
asst providers add               # Wizard interativo
asst providers test <id>         # Testa conexão
asst providers models <id>       # Lista modelos disponíveis
asst providers models <id> --json # Inclui metadados conhecidos do catálogo
asst providers default <id>      # Define padrão
asst providers remove <id>       # Remove
```

A listagem de modelos usa a sessão local salva pelo Assistente e as credenciais da conta. Com `--json`, o catálogo vai para a saída padrão, que pode ser redirecionada para um arquivo. Se a sessão tiver expirado, entre novamente no aplicativo.

### Perfis

```bash
asst profiles list                                    # Lista perfis
asst profiles show <slug>                             # Detalhes
asst profiles activate <slug>                         # Ativa perfil
asst profiles create --name "Coder" --model gpt-4o    # Cria
asst profiles edit <slug> --temperature 0.3           # Edita
asst profiles duplicate <slug>                        # Duplica
asst profiles delete <slug>                           # Remove
```

### Credenciais

```bash
asst credentials list                                         # Lista (mascarado)
asst credentials set api.openai.com --value "sk-..."          # Cria/atualiza
echo "sk-..." | asst credentials set api.openai.com           # Via pipe
asst credentials remove api.openai.com                        # Remove
```

### MCP (Model Context Protocol)

```bash
asst mcp list                                              # Lista servidores
asst mcp add filesystem --command npx --args "..."         # Adiciona
asst mcp connect <slug>                                     # Conecta
asst mcp disconnect <slug>                                  # Desconecta
asst mcp tools <slug>                                       # Lista tools
asst mcp remove <slug>                                      # Remove
```

### Histórico

```bash
asst history list                     # Conversas recentes
asst history list --search "docker"   # Busca full-text
asst history show <id>                # Exibe mensagens
asst history delete <id>              # Remove conversa
```

`history show` percorre o histórico em páginas, usando a mesma ordem de mensagens
e segmentos fornecida pelo backend ao chat. Também inclui threads ligadas às
falas intermediárias de uma resposta. Falas distintas são separadas por uma
linha em branco; fragmentos da mesma fala permanecem unidos. Se uma alteração persistida ocorrer
entre páginas, o comando informa que o histórico mudou: execute-o novamente para
refazer a leitura. Conteúdo já impresso antes do aviso pode estar incompleto.
A leitura não congela uma resposta que ainda está sendo recebida por streaming.

### Ferramentas e configuração

```bash
asst tools list            # Lista ferramentas (built-in + MCP)
asst config show           # Visão geral da configuração
asst config providers      # Providers configurados
asst config model gpt-4o   # Altera modelo ativo
asst version               # Versão instalada
```

### Auto-complete

```bash
# Bash
asst completion bash > /etc/bash_completion.d/asst

# Zsh
asst completion zsh > "${fpath[1]}/_asst"

# Fish
asst completion fish > ~/.config/fish/completions/asst.fish

# PowerShell
asst completion powershell | Out-String | Invoke-Expression
```

## Diferenças em relação ao app desktop

O CLI compartilha o mesmo banco de dados, credenciais e perfis do app desktop. A diferença é o que **não** faz sentido no terminal:

- TTS/STT (áudio)
- Editor de texto rico
- Kanban / task lists visuais
- Temas e aparência
- Workspace e abas

Tudo que envolve dados e configuração funciona igualmente nos dois modos.
