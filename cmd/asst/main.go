package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	cliadapter "assistente/adapters/cli"
	"assistente/internal/app"
	"assistente/internal/database"
	"assistente/internal/wailsapi"

	"github.com/spf13/cobra"
	gormlogger "gorm.io/gorm/logger"
)

// AppVersion é injetado via ldflags no build.
var AppVersion = "dev"

var (
	verbose    bool
	rootApp    *app.App
	cliEmitter *cliadapter.EmitterAdapter
	rootCancel context.CancelFunc
)

var rootCmd = &cobra.Command{
	Use:   "asst",
	Short: "Assistente pessoal via terminal",
	Long:  "Interface CLI para o assistente pessoal — chat com LLMs, gerenciamento de perfis e configurações.",
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		// Comandos anotados com skipInit não precisam do app (version, completion)
		if cmd.Annotations["skipInit"] == "true" {
			return nil
		}

		// SIGINT é tratado pelo chat para cancelar a geração mantendo o REPL.
		ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM)
		rootCancel = cancel

		if verbose {
			enableVerboseLogs(os.Stderr)
		}

		group := cmd
		for group.Parent() != nil && group.Parent().Parent() != nil {
			group = group.Parent()
		}
		needsProviders := group == chatCmd || cmd == providersModelsCmd
		sharedSession := needsProviders || group == historyCmd
		switch {
		case sharedSession:
			rootApp = app.NewConversationCLIApp()
		case group == commandsCmd:
			rootApp = app.NewCommandCLIApp()
		default:
			rootApp = app.NewApp()
		}

		cliEmitter = cliadapter.NewEmitterAdapter(
			cliadapter.WithVerbose(verbose),
		)
		app.SetLLMCatalogAPI(rootApp, wailsapi.NewLLMCatalog())

		// O nível de log do GORM precisa ser configurado antes do startup,
		// pois o database.Init() ocorre durante a inicialização do app.
		if !verbose {
			database.SetLogLevel(gormlogger.Silent)
		}

		if err := rootApp.StartupWithAdapters(ctx,
			cliEmitter,
			cliadapter.WindowAdapter{},
			cliadapter.DialogAdapter{},
		); err != nil {
			cancel()
			rootCancel = nil
			rootApp = nil
			cliEmitter = nil
			return fmt.Errorf("falha ao inicializar aplicação: %w", err)
		}

		// Silencia logs padrão após startup bem-sucedido
		// para manter visíveis eventuais erros de inicialização.
		if !verbose {
			silenceDefaultLogs()
		}

		if sharedSession {
			return app.RestoreConversationCLISession(rootApp, needsProviders)
		}
		return nil
	},
	PersistentPostRun: func(cmd *cobra.Command, args []string) {
		cleanupRootApp()
	},
}

// Cobra não chama PersistentPostRun quando RunE falha. Recusas de comandos
// também precisam drenar executores e liberar a instância antes de sair.
func cleanupRootApp() {
	if rootApp != nil {
		rootApp.Shutdown()
		rootApp = nil
	}
	if rootCancel != nil {
		rootCancel()
		rootCancel = nil
	}
	cliEmitter = nil
}

func executeCLI(cmd *cobra.Command) error {
	defer cleanupRootApp()
	return cmd.Execute()
}

func init() {
	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "Exibe eventos detalhados no stderr")

	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(chatCmd)
	rootCmd.AddCommand(profilesCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(completionCmd)
	rootCmd.AddCommand(setupCmd)
	rootCmd.AddCommand(providersCmd)
	rootCmd.AddCommand(credentialsCmd)
	rootCmd.AddCommand(mcpCmd)
	rootCmd.AddCommand(historyCmd)
	rootCmd.AddCommand(dataCmd)
	rootCmd.AddCommand(toolsCmd)
	rootCmd.AddCommand(commandsCmd)
}

func silenceDefaultLogs() {
	log.SetOutput(io.Discard)
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func enableVerboseLogs(w io.Writer) {
	if w == nil {
		w = os.Stderr
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug})))
}

var versionCmd = &cobra.Command{
	Use:         "version",
	Short:       "Exibe a versão do assistente",
	Annotations: map[string]string{"skipInit": "true"},
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Printf("asst %s\n", AppVersion)
	},
}

var completionCmd = &cobra.Command{
	Use:   "completion [bash|zsh|fish|powershell]",
	Short: "Gera script de auto-complete para o shell",
	Long: `Gera script de auto-complete para o shell especificado.

Exemplos:
  # Bash (adicione ao ~/.bashrc):
  asst completion bash > /etc/bash_completion.d/asst

  # Zsh (adicione ao ~/.zshrc):
  asst completion zsh > "${fpath[1]}/_asst"

  # Fish:
  asst completion fish > ~/.config/fish/completions/asst.fish

  # PowerShell (adicione ao $PROFILE):
  asst completion powershell | Out-String | Invoke-Expression`,
	Annotations:           map[string]string{"skipInit": "true"},
	DisableFlagsInUseLine: true,
	ValidArgs:             []string{"bash", "zsh", "fish", "powershell"},
	Args:                  cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
	RunE: func(cmd *cobra.Command, args []string) error {
		switch args[0] {
		case "bash":
			return rootCmd.GenBashCompletion(os.Stdout)
		case "zsh":
			return rootCmd.GenZshCompletion(os.Stdout)
		case "fish":
			return rootCmd.GenFishCompletion(os.Stdout, true)
		case "powershell":
			return rootCmd.GenPowerShellCompletionWithDesc(os.Stdout)
		default:
			return fmt.Errorf("shell não suportado: %s", args[0])
		}
	},
}

func main() {
	if err := executeCLI(rootCmd); err != nil {
		os.Exit(1)
	}
}
