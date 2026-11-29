package filesystem

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"assistente/internal/tools"
)

// SearchFiles busca arquivos por padrão glob no disco.
type SearchFiles struct {
	workDir string
}

type searchFileMatch struct {
	display string
	path    string
	isDir   bool
}

// NewSearchFiles cria uma nova instância de SearchFiles.
func NewSearchFiles(workDir string) *SearchFiles {
	return &SearchFiles{workDir: workDir}
}

func (t *SearchFiles) Name() string { return "search_files" }

// CatalogMetadata declara os metadados de catálogo da tool (AEP-0077, Fase 1).
func (t *SearchFiles) CatalogMetadata() tools.CatalogMetadata {
	return tools.CatalogMetadata{Category: "filesystem", Class: "read_context", Package: "coding_readonly", Risk: "read"}
}

func (t *SearchFiles) Description() string {
	return "Find file paths by glob pattern without reading their contents; non-recursive patterns can also match directories. Use when a path is unknown or you need files by name or extension; use **/ for recursive file matching (for example, **/*_test.go). Do not use to search text inside files (use grep_search), read a known file (use read_file), or browse one directory level (use list_directory). Recursive searches walk the tree and cost more; narrow path and max_results when possible. Risk: read-only."
}

func (t *SearchFiles) Parameters() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"pattern": {
				"type": "string",
				"description": "Glob matched against path names, for example '*.go' in one directory or '**/*.go' recursively. Match the full path relative to the base directory. Use separate searches for alternatives; {foo,bar} is unsupported. Recursive patterns return files only; non-recursive patterns may also match directories. This does not search file contents."
			},
			"path": {
				"type": "string",
				"description": "Base directory to search, absolute or relative to the working directory; defaults to the working directory."
			},
			"max_results": {
				"type": "integer",
				"description": "Maximum number of matching paths to return; defaults to 100. Lower values reduce output and traversal cost."
			}
		},
		"required": ["pattern"],
		"additionalProperties": false
	}`)
}

type searchFilesArgs struct {
	Pattern    string `json:"pattern"`
	Path       string `json:"path"`
	MaxResults *int   `json:"max_results,omitempty"`
}

const defaultMaxResults = 100

func (t *SearchFiles) Execute(ctx context.Context, args json.RawMessage) (out tools.ToolResult, runErr error) {
	var a searchFilesArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return tools.ToolResult{Content: "Erro ao parsear argumentos: " + err.Error(), IsError: true}, nil
	}

	if a.Pattern == "" {
		return tools.ToolResult{Content: "Parâmetro 'pattern' é obrigatório", IsError: true}, nil
	}

	isRecursive := strings.Contains(a.Pattern, "**/") || strings.Contains(a.Pattern, "**\\")
	// filepath.Match interpreta chaves literalmente. Oriente antes de percorrer o disco.
	if hasSearchAlternatives(a.Pattern, !isRecursive && filepath.Separator != '\\') {
		return tools.ToolResult{Content: "Alternativas entre chaves não são suportadas. Faça uma busca por alternativa, por exemplo **/*mid* e **/*H1*.", IsError: true}, nil
	}
	// Diretório base
	basePath := a.Path
	if basePath == "" {
		basePath = "."
	}

	fullBase, err := resolveFilePath(ctx, basePath, t.workDir)
	if err != nil {
		return tools.ToolResult{Content: err.Error(), IsError: true}, nil
	}

	// Valida segurança
	if err := validatePathWithPolicy(ctx, fullBase, t.workDir, ToolPolicy(), "search"); err != nil {
		return tools.ToolResult{Content: err.Error(), IsError: true}, nil
	}

	ctx, finish := startSearchBudget(ctx)
	defer finish(&out, &runErr)
	// Verifica se diretório existe
	if info, err := os.Stat(fullBase); err != nil || !info.IsDir() {
		return tools.ToolResult{Content: fmt.Sprintf("Diretório não encontrado: %s", basePath), IsError: true}, nil
	}

	maxResults := defaultMaxResults
	if a.MaxResults != nil && *a.MaxResults > 0 {
		maxResults = *a.MaxResults
	}

	var matches []searchFileMatch
	truncated := false
	skippedBySkill := 0

	if isRecursive {
		normalized := strings.ReplaceAll(a.Pattern, "\\", "/")
		if filepath.VolumeName(a.Pattern) != "" || strings.HasPrefix(normalized, "/") || strings.HasSuffix(normalized, "/") {
			return tools.ToolResult{Content: "Use um padrão de arquivo relativo; informe o diretório base em path.", IsError: true}, nil
		}
		segments := strings.Split(normalized, "/")
		segments = slices.DeleteFunc(segments, func(s string) bool { return s == "." || s == "" })
		for _, segment := range segments {
			if _, err := path.Match(segment, ""); err != nil {
				return tools.ToolResult{Content: fmt.Sprintf("Padrão glob inválido: %v", err), IsError: true}, nil
			}
		}

		err = filepath.WalkDir(fullBase, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil // Ignora erros de permissão
			}

			// Verifica contexto para permitir cancelamento
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}

			// Pula diretórios que devem ser ignorados
			if d.IsDir() && shouldSkipDir(d.Name()) {
				return filepath.SkipDir
			}

			// Link apontando para fora do sandbox: não vazar nomes externos.
			// Vem antes do skill para a entrada não ser contada em
			// skippedBySkill e anunciada no cabeçalho — omissão por sandbox é
			// silenciosa (AEP-0092 D-Q7).
			if walkEntryEscapesSandbox(ctx, path, d.Type(), t.workDir) {
				return nil
			}

			// Enforcement por skill: não vazar nomes fora do escopo
			if err := validateSkillFilesystemAllowlist(ctx, path, t.workDir, "search"); err != nil {
				skippedBySkill++
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}

			if d.IsDir() {
				return nil
			}

			// Toolcalling: não vazar nomes de arquivos sensíveis
			if ToolPolicy().BlockSensitive && isSensitiveEntry(path, d.Type()) {
				return nil
			}

			// Calcula caminho relativo
			relPath, err := filepath.Rel(fullBase, path)
			if err != nil {
				return nil
			}
			// Normaliza para / para match consistente
			relPath = filepath.ToSlash(relPath)

			if matchesSearchPath(segments, relPath) {
				if len(matches) >= maxResults {
					truncated = true
					return filepath.SkipAll
				}

				info, _ := d.Info()
				size := int64(0)
				if info != nil {
					size = info.Size()
				}
				matches = append(matches, searchFileMatch{display: fmt.Sprintf("  %s (%s)", relPath, formatSize(size)), path: path})
			}

			return nil
		})
	} else {
		// Busca não-recursiva: usa filepath.Glob no diretório base
		globPattern := filepath.Join(fullBase, a.Pattern)
		globMatches, err := filepath.Glob(globPattern)
		if err != nil {
			return tools.ToolResult{Content: fmt.Sprintf("Padrão glob inválido: %v", err), IsError: true}, nil
		}

		for _, match := range globMatches {
			if ctx.Err() != nil {
				return tools.ToolResult{IsError: true, Content: "Busca cancelada"}, nil
			}
			// Link apontando para fora do sandbox: não vazar nomes externos
			if pathEscapesSandbox(ctx, match, t.workDir) {
				continue
			}

			// Toolcalling: não vazar nomes de arquivos sensíveis
			if ToolPolicy().BlockSensitive && isSensitiveFileResolved(match) {
				continue
			}
			if err := validateSkillFilesystemAllowlist(ctx, match, t.workDir, "search"); err != nil {
				skippedBySkill++
				continue
			}

			relPath, _ := filepath.Rel(fullBase, match)
			if relPath == "" {
				relPath = match
			}

			info, err := os.Stat(match)
			if err != nil {
				continue
			}
			if len(matches) >= maxResults {
				truncated = true
				break
			}

			prefix := "[FILE]"
			sizeStr := formatSize(info.Size())
			if info.IsDir() {
				prefix = "[DIR] "
				sizeStr = ""
			}

			if sizeStr != "" {
				matches = append(matches, searchFileMatch{display: fmt.Sprintf("  %s %s (%s)", prefix, filepath.ToSlash(relPath), sizeStr), path: match, isDir: info.IsDir()})
			} else {
				matches = append(matches, searchFileMatch{display: fmt.Sprintf("  %s %s/", prefix, filepath.ToSlash(relPath)), path: match, isDir: info.IsDir()})
			}
		}
	}

	if err != nil && ctx.Err() != nil {
		return tools.ToolResult{Content: "Busca cancelada pelo usuário", IsError: true}, nil
	}

	if len(matches) == 0 {
		return tools.ToolResult{
			Content:  fmt.Sprintf("Nenhum arquivo encontrado com o padrão '%s' em '%s'", a.Pattern, basePath),
			Metadata: searchFilesMetadata(nil, false, skippedBySkill),
		}, nil
	}

	header := fmt.Sprintf("Busca: '%s' em '%s' — %d resultado(s)\n", a.Pattern, basePath, len(matches))
	if skippedBySkill > 0 {
		header += fmt.Sprintf("(%d caminho(s) omitido(s) por permissões do skill)\n", skippedBySkill)
	}

	display := make([]string, 0, len(matches))
	for _, item := range matches {
		display = append(display, item.display)
	}
	result := tools.ToolResult{Content: header + strings.Join(display, "\n"), Metadata: searchFilesMetadata(matches, truncated, skippedBySkill)}
	if truncated {
		result.Annotations = &tools.ResultAnnotations{OutputWindow: &tools.OutputWindowAnnotation{
			HasMore: true, Unit: "results", Offset: 0, Returned: len(matches),
		}}
	}
	return result, nil
}

func searchFilesMetadata(matches []searchFileMatch, truncated bool, skippedBySkill int) map[string]any {
	items := make([]tools.SearchResultItem, 0, len(matches))
	for _, match := range matches {
		if match.isDir {
			items = append(items, tools.SearchResultItem{Kind: "text", Title: filepath.Base(match.path), Snippet: "directory"})
			continue
		}
		items = append(items, tools.SearchResultItem{
			Kind: "file", Title: filepath.Base(match.path),
			Target: &tools.SearchResultTarget{Kind: "file", Path: match.path},
		})
	}
	return map[string]any{
		"results": len(matches), "truncated": truncated, "skipped_by_skill": skippedBySkill,
		tools.SearchResultPresentationMetadataKey: tools.SearchResultPresentation{Version: 1, Total: len(items), Truncated: truncated, Items: items},
	}
}

// Chaves e vírgulas dentro de classes, como [{] e [}], são literais.
func hasSearchAlternatives(pattern string, allowEscape bool) bool {
	depth, commaDepth := 0, 0
	inClass, escaped := false, false
	for _, ch := range pattern {
		if escaped {
			escaped = false
			continue
		}
		if allowEscape && ch == '\\' {
			escaped = true
			continue
		}
		if inClass {
			inClass = ch != ']'
			continue
		}
		switch ch {
		case '[':
			inClass = true
		case '{':
			depth++
		case ',':
			if depth > 0 {
				commaDepth = depth
			}
		case '}':
			if depth > 0 {
				if depth == commaDepth {
					return true
				}
				depth--
			}
		}
	}
	return false
}

// matchesSearchPath compara componentes inteiros. O último ** pode absorver
// mais um diretório quando o sufixo não casar, sem recursão nem expansão.
func matchesSearchPath(pattern []string, rel string) bool {
	parts := strings.Split(rel, "/")
	i, j := 0, 0
	star, consumed := -1, 0
	for j < len(parts) {
		if i < len(pattern) {
			if pattern[i] == "**" {
				star, consumed = i, j
				i++
				continue
			}
			if ok, _ := path.Match(pattern[i], parts[j]); ok {
				i++
				j++
				continue
			}
		}
		if star < 0 {
			return false
		}
		consumed++
		i, j = star+1, consumed
	}
	for i < len(pattern) && pattern[i] == "**" {
		i++
	}
	return i == len(pattern)
}
