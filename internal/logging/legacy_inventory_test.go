package logging

import (
	"crypto/sha256"
	"encoding/hex"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	// A integração do AEP-0103 altera a baseline da main em +12 formatos:
	// hotkeys controller +1, profiles controller -1, app +2, httpapi +6,
	// jobs manager +9 e profiles manager -5. Logs movidos sem mudar formato
	// se cancelam; o lifecycle unificado continua usando formatos normalizados.
	// A retenção saiu do reload síncrono: quatro formatos desse bloco foram
	// removidos. Os logs da manutenção existente continuam no jobs.Manager.
	// Provider CRUD now propagates persistence failures before publishing: three
	// obsolete creation/update/removal warning formats were removed.
	// OAuth discovery moved to oauthflow; the DCR URL/redirect diagnostic was removed.
	// Shared OAuth grants/callbacks remove 15 legacy formats, including codes and authorization URLs.
	// Legacy OAuth now propagates a sanitized persistence error instead of
	// logging the raw storage failure and reporting successful renewal.
	// O cutover MCP remove sete formatos do refresh/reautorização legado;
	// a renovação composta usa os eventos normalizados de oauthflow.
	// A retirada do transporte antigo de Client Credentials remove dois formatos.
	// A retirada física do runtime PKCE remove oito formatos: dois do manager
	// e seis do transporte/persistência antigos. O lifecycle compartilhado permanece.
	// O transporte compartilhado Bearer/Basic remove quatro formatos de captura
	// antecipada de credenciais; resolução e falhas pertencem ao CredentialTransport.
	// Reautorização MCP também cobre permissões: um formato deixa de presumir
	// expiração, mantendo os mesmos call sites e a contagem do inventário.
	// O AEP-0113 substitui sete formatos com texto livre de provedor por
	// diagnósticos estruturados e sanitizados.
	// O worker de recuperação MCP substitui os três formatos de app_mcp.go
	// por mensagens sem prefixos legados; a causa permanece sanitizada.
	// O catálogo público registra seis formatos diagnósticos novos: quatro nos
	// fluxos de reautorização/correção, um no perfil de voz e um no resumo.
	// A disponibilidade de tools registra mais três formatos por tentativa:
	// tools locais no loop agêntico, tools MCP/OpenAI e tools MCP/Anthropic.
	// A retirada do retry sem servidores remove um formato legado de listagem recuperável.
	// A criação catalogada usa a persistência compartilhada e remove o formato
	// legado de sucesso da fábrica, sem reintroduzir logging.Printf.
	// O onboarding reutiliza ProviderForm e remove os oito formatos do percurso
	// paralelo de sondagem, credencial e criação do WelcomeController.
	// A listagem TTS por catálogo elimina seis formatos normalizados da sondagem removida.
	// O lifecycle propaga falha de parcial ao terminal e remove um aviso legado.
	// AEP-0116: o loop remove três formatos [Agent] de exclusão, gravação de
	// intermediária e resultado sem ledger; falhas usam terminais canônicos e
	// diagnósticos sem prefixo legado. Nenhum logging.Printf foi introduzido.
	// AEP-0117: os stores JSON de autorizações e o bootstrap antecipado de
	// allowlists foram removidos. Falhas de consulta agora são propagadas pelo
	// repositório. A gestão unificada remove mais dez formatos dos caminhos antigos.
	// Issue #744: sondagem SSE sem suporte e standalone desabilitado passam
	// de Infof para Debugf, preservando os 688 formatos inventariados.
	// O desfecho estruturado tool_context_outcome substitui três formatos [Agent] do pre-check.
	// A recuperação de marco órfão remove dois formatos [Summary]: sem fontes novas e resumo salvo.
	expectedLegacyFormatCount  = 682
	expectedLegacyFormatDigest = "f5ee5198b4e7e76900c90e7d46c6e3beeba6a5534f58e805b4de348c67839085"
)

func inventorySources(t *testing.T, root string) (printfSites, legacyFormats []string) {
	t.Helper()
	// O Go escreve cópias instrumentadas e intermediários voláteis neste diretório.
	buildBin := filepath.Join(root, "build", "bin")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path == buildBin {
				return filepath.SkipDir
			}
			switch entry.Name() {
			case ".git", "node_modules", "dist":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		inventoryFile(t, root, path, &printfSites, &legacyFormats)
		return nil
	})
	if err != nil {
		t.Fatalf("percorrer fontes Go: %v", err)
	}

	return printfSites, legacyFormats
}

func TestInventorySkipsBuildArtifactsOnlyAtRepositoryRoot(t *testing.T) {
	root := t.TempDir()
	const source = "package sample\nimport \"assistente/internal/logging\"\nfunc sample() { logging.Printf(\"legado\") }"
	for _, dir := range []string{"build/bin/ci", "internal/build/bin"} {
		parent := filepath.Join(root, filepath.FromSlash(dir))
		if err := os.MkdirAll(parent, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(parent, "sample.go"), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	sites, _ := inventorySources(t, root)
	if len(sites) != 1 || !strings.Contains(sites[0], "internal/build/bin/sample.go") {
		t.Fatalf("fontes inventariados: %v", sites)
	}
}

// TestLegacyLoggingInventory mantém reproduzível o inventário da issue #675.
// Ele impede a reintrodução de call sites de Printf em produção e caracteriza
// os formatos que ainda dependem de normalizeLegacyMessage antes de sua
// remoção futura.
func TestLegacyLoggingInventory(t *testing.T) {
	root := repositoryRoot(t)
	printfSites, legacyFormats := inventorySources(t, root)

	sort.Strings(printfSites)
	if len(printfSites) != 0 {
		t.Fatalf("logging.Printf foi reintroduzido:\n%s", strings.Join(printfSites, "\n"))
	}

	sort.Strings(legacyFormats)
	digestBytes := sha256.Sum256([]byte(strings.Join(legacyFormats, "\n")))
	digest := hex.EncodeToString(digestBytes[:])
	t.Logf("inventário: logging.Printf=0; formatos alterados pela normalização=%d; sha256=%s",
		len(legacyFormats), digest)
	if len(legacyFormats) != expectedLegacyFormatCount || digest != expectedLegacyFormatDigest {
		t.Fatalf("inventário legado mudou; revise a migração e atualize a baseline conscientemente:\n%s",
			strings.Join(legacyFormats, "\n"))
	}
}

func TestInventoryFileDetectsPrintfInLoggingPackage(t *testing.T) {
	root := t.TempDir()
	packageDir := filepath.Join(root, "internal", "logging")
	if err := os.MkdirAll(packageDir, 0755); err != nil {
		t.Fatalf("criar pacote logging temporário: %v", err)
	}
	path := filepath.Join(packageDir, "sample.go")
	if err := os.WriteFile(path, []byte("package logging\nfunc sample() { Printf(\"mensagem\") }\n"), 0644); err != nil {
		t.Fatalf("criar fonte temporária: %v", err)
	}

	var printfSites []string
	var legacyFormats []string
	inventoryFile(t, root, path, &printfSites, &legacyFormats)

	if len(printfSites) != 1 {
		t.Fatalf("call sites de Printf = %v, want 1", printfSites)
	}
}

func TestInventoryFileIgnoresLocalPrintfWithDotImport(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sample.go")
	source := `package sample
import . "assistente/internal/logging"
func Printf(string) {}
func sample() { Printf("local") }
`
	if err := os.WriteFile(path, []byte(source), 0644); err != nil {
		t.Fatalf("criar fonte temporária: %v", err)
	}

	var printfSites []string
	var legacyFormats []string
	inventoryFile(t, root, path, &printfSites, &legacyFormats)

	if len(printfSites) != 0 {
		t.Fatalf("call local foi atribuída ao dot-import: %v", printfSites)
	}
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	current, err := os.Getwd()
	if err != nil {
		t.Fatalf("obter diretório de trabalho: %v", err)
	}
	for {
		info, statErr := os.Stat(filepath.Join(current, "go.mod"))
		if statErr == nil && !info.IsDir() {
			return current
		}
		parent := filepath.Dir(current)
		if parent == current {
			t.Fatalf("não foi possível localizar go.mod a partir de %s", current)
		}
		current = parent
	}
}

func inventoryFile(t *testing.T, root, path string, printfSites, legacyFormats *[]string) {
	t.Helper()
	ownPackage := filepath.Clean(filepath.Dir(path)) == filepath.Join(root, "internal", "logging")
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly|parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse imports de %s: %v", path, err)
	}
	aliases := make(map[string]struct{})
	dotImport := false
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || importPath != "assistente/internal/logging" {
			continue
		}
		if spec.Name == nil {
			aliases["logging"] = struct{}{}
		} else if spec.Name.Name == "." {
			dotImport = true
		} else if spec.Name.Name != "_" {
			aliases[spec.Name.Name] = struct{}{}
		}
	}
	if len(aliases) == 0 && !dotImport && !ownPackage {
		return
	}

	parseMode := parser.SkipObjectResolution
	if dotImport {
		parseMode = 0
	}
	file, err = parser.ParseFile(fset, path, nil, parseMode)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		t.Fatalf("caminho relativo de %s: %v", path, err)
	}
	relative = filepath.ToSlash(relative)

	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		method, ok := loggingMethod(call.Fun, aliases, dotImport, ownPackage)
		if !ok {
			return true
		}
		if method == "Printf" {
			position := fset.Position(call.Pos())
			*printfSites = append(*printfSites, relative+":"+
				strconv.Itoa(position.Line)+":"+strconv.Itoa(position.Column))
			return true
		}
		formatIndex, tracked := legacyFormatIndex(method)
		if !tracked || len(call.Args) <= formatIndex {
			return true
		}
		literal, ok := call.Args[formatIndex].(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			return true
		}
		format, err := strconv.Unquote(literal.Value)
		if err != nil || normalizeLegacyMessage(format) == strings.TrimSpace(format) {
			return true
		}
		componentIndex := 1
		if method == "Logf" {
			componentIndex = 2
		}
		component := literalString(call.Args, componentIndex)
		*legacyFormats = append(*legacyFormats, strings.Join([]string{
			relative, method, component, format,
		}, "|"))
		return true
	})
}

func loggingMethod(
	fun ast.Expr,
	aliases map[string]struct{},
	dotImport bool,
	ownPackage bool,
) (string, bool) {
	if ident, ok := fun.(*ast.Ident); ok {
		isLoggingMethod := ident.Name == "Printf"
		if !isLoggingMethod {
			_, isLoggingMethod = legacyFormatIndex(ident.Name)
		}
		if isLoggingMethod && (ownPackage || dotImport && ident.Obj == nil) {
			return ident.Name, true
		}
	}
	selector, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	ident, ok := selector.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	_, ok = aliases[ident.Name]
	return selector.Sel.Name, ok
}

func legacyFormatIndex(method string) (int, bool) {
	switch method {
	case "Debugf", "Infof", "Warnf", "Errorf", "Fatalf", "Print", "Println":
		return 2, true
	case "Logf":
		return 3, true
	default:
		return 0, false
	}
}

func literalString(args []ast.Expr, index int) string {
	if len(args) <= index {
		return "<dynamic>"
	}
	literal, ok := args[index].(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return "<dynamic>"
	}
	value, err := strconv.Unquote(literal.Value)
	if err != nil {
		return "<invalid>"
	}
	return value
}
