package contextrules

import (
	"errors"
	"testing"
)

func TestCursorFileRules(t *testing.T) {
	for _, globs := range []string{"src/**/*.tsx,docs/*.md", "[\"src/**/*.tsx\", \"docs/*.md\"]"} {
		r, err := ParseCursor("acessibilidade", []byte("---\r\nglobs: "+globs+"\r\nalwaysApply: false\r\n---\r\nUse os componentes nativos."))
		if err != nil || r.Instructions != "Use os componentes nativos." {
			t.Fatalf("regra = %+v, erro = %v", r, err)
		}
		for file, want := range map[string]bool{"src/App.tsx": true, "src/components/Grid.tsx": true, "docs/index.md": true, "docs/guias/use.md": false, "src/App.go": false, "../src/App.tsx": false} {
			if got := matches(r, file); got != want {
				t.Errorf("%q: corresponde = %t, esperado %t", file, got, want)
			}
		}
	}
	for header, want := range map[string]error{"alwaysApply: true\nglobs: '**/*.ts'": ErrUnsupported, "description: contexto": ErrUnsupported, "globs: ['**/*.ts', 1]": ErrInvalid, "globs: '../fora/**'": ErrInvalid, "globs: 'src/[x'": ErrInvalid} {
		if _, err := ParseCursor("regra", []byte("---\n"+header+"\n---\nTexto")); !errors.Is(err, want) {
			t.Errorf("cabeçalho %q: erro = %v, esperado %v", header, err, want)
		}
	}
}
