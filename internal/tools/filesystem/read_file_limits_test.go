package filesystem

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"assistente/internal/tools"
)

func TestReadFileConsultsPackageOnlyThroughSelectedGrant(t *testing.T) {
	const resource = "skill-file://plugin:grant:manual:rev/guia.md"
	read := NewReadFile(t.TempDir()).WithPackageFiles(func(_ context.Context, reference string) ([]byte, error) {
		if reference != resource {
			return nil, os.ErrPermission
		}
		return []byte("primeira\nmanual-23\n"), nil
	})
	for _, tc := range []struct {
		path      string
		wantError bool
	}{{resource, false}, {resource + "/outro", true}} {
		result, err := read.Execute(context.Background(), mustJSON(t, map[string]any{"path": tc.path, "offset": 2, "limit": 1, "raw": true}))
		if err != nil || result.IsError != tc.wantError || !result.IsError && !strings.Contains(result.Content, "manual-23") {
			t.Fatalf("%s: %+v, %v", tc.path, result, err)
		}
	}
}

func TestReadFileDefaultCapsLinesAndProvidesExactResume(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "8203.txt")
	var content strings.Builder
	for i := 1; i <= 8203; i++ {
		fmt.Fprintf(&content, "linha-%04d\n", i)
	}
	if err := os.WriteFile(path, []byte(content.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := NewReadFile(dir).Execute(context.Background(), mustJSON(t, map[string]any{"path": "8203.txt"}))
	if err != nil || res.IsError {
		t.Fatalf("read_file: err=%v result=%+v", err, res)
	}
	window := res.Annotations.OutputWindow
	if window.Returned != 2000 || !window.HasMore || window.NextOffset != 2001 || window.Total != 8204 {
		t.Fatalf("janela inesperada: %+v", window)
	}
	if len(res.Content) > readModelMaxBytes {
		t.Fatalf("resultado tem %d bytes", len(res.Content))
	}
	if got := len(tools.ContentForModel(res)); got > readModelMaxBytes {
		t.Fatalf("resultado model-facing tem %d bytes", got)
	}
	next, _ := NewReadFile(dir).Execute(context.Background(), mustJSON(t, map[string]any{
		"path": "8203.txt", "offset": window.NextOffset, "limit": 1,
	}))
	if !strings.Contains(next.Content, "linha-2001") {
		t.Fatalf("retomada incorreta: %q", next.Content)
	}
}

func TestReadFileRawRejectsInvalidUTF8AfterValidPrefix(t *testing.T) {
	for _, tc := range []struct {
		name       string
		firstBytes int
	}{
		{name: "materializado", firstBytes: 9 * 1024},
		{name: "streaming", firstBytes: streamTextMinBytes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			content := append([]byte(strings.Repeat("a", tc.firstBytes)+"\n"), 0xff)
			if err := os.WriteFile(filepath.Join(dir, "invalido.txt"), content, 0o600); err != nil {
				t.Fatal(err)
			}
			result, err := NewReadFile(dir).Execute(context.Background(), mustJSON(t, map[string]any{
				"path": "invalido.txt", "offset": 2, "limit": 1, "raw": true,
			}))
			if err != nil || !result.IsError || result.Failure == nil || result.Failure.Code != "raw_invalid_utf8" {
				t.Fatalf("raw inválido não falhou explicitamente: err=%v result=%+v", err, result)
			}
		})
	}
}

func TestReadFileNormalMaterializedValidatesOnlySelectedUTF8(t *testing.T) {
	dir := t.TempDir()
	content := append([]byte(strings.Repeat("a", 9*1024)+"\n"), 0xff)
	if err := os.WriteFile(filepath.Join(dir, "normal-invalido.txt"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	tool := NewReadFile(dir)
	valid, err := tool.Execute(context.Background(), mustJSON(t, map[string]any{
		"path": "normal-invalido.txt", "offset": 1, "limit": 1,
	}))
	if err != nil || valid.IsError || !strings.Contains(valid.Content, strings.Repeat("a", 100)) {
		t.Fatalf("linha válida foi afetada por bytes posteriores: err=%v result=%+v", err, valid)
	}
	invalid, err := tool.Execute(context.Background(), mustJSON(t, map[string]any{
		"path": "normal-invalido.txt", "offset": 2, "limit": 1,
	}))
	if err != nil || !invalid.IsError || invalid.Failure == nil ||
		invalid.Failure.Code != "text_invalid_utf8" {
		t.Fatalf("linha inválida não falhou explicitamente: err=%v result=%+v", err, invalid)
	}
}

func TestReadFileRawMaterializedRejectsNULOnlyInsideSelectedRange(t *testing.T) {
	content := string([]byte{'o', 'k', '\n', 'x', 0, 'y'})
	first, one := 1, 1
	valid := formatReadResult(
		context.Background(), "nul.txt", content, int64(len(content)),
		&first, &one, true, map[string]any{}, nil,
	)
	if valid.IsError || valid.Content != "ok\n" {
		t.Fatalf("NUL posterior afetou recorte válido: result=%+v", valid)
	}
	second := 2
	invalid := formatReadResult(
		context.Background(), "nul.txt", content, int64(len(content)),
		&second, &one, true, map[string]any{}, nil,
	)
	if !invalid.IsError || invalid.Failure == nil ||
		invalid.Failure.Code != "raw_invalid_utf8" {
		t.Fatalf("NUL selecionado não falhou explicitamente: result=%+v", invalid)
	}
}

func TestReadFileRawStreamingIgnoresInvalidUTF8OutsideRequestedRange(t *testing.T) {
	dir := t.TempDir()
	first := strings.Repeat("a", 10*1024)
	padding := strings.Repeat("b\n", streamTextMinBytes/2)
	content := append([]byte(first+"\n"), 0xff)
	content = append(content, []byte("\n"+padding+"final")...)
	if err := os.WriteFile(filepath.Join(dir, "misto.txt"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	tool := NewReadFile(dir)
	for _, args := range []map[string]any{
		{"path": "misto.txt", "offset": 1, "limit": 1, "raw": true},
		{"path": "misto.txt", "offset": -1, "limit": 1, "raw": true},
	} {
		result, err := tool.Execute(context.Background(), mustJSON(t, args))
		if err != nil || result.IsError || !result.RawExact {
			t.Fatalf("byte inválido fora do recorte afetou raw válido: args=%v err=%v result=%+v", args, err, result)
		}
	}
}

func TestReadFileRawStreamingStopsBeforeHugeBinaryTail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cauda-enorme.txt")
	prefix := "ok\n" + strings.Repeat("padding\n", 2_000)
	if err := os.WriteFile(path, []byte(prefix), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, int64(len(prefix))+maxStreamLineBytes+1); err != nil {
		t.Fatal(err)
	}

	result, err := NewReadFile(dir).Execute(context.Background(), mustJSON(t, map[string]any{
		"path": "cauda-enorme.txt", "offset": 1, "limit": 1, "raw": true,
	}))
	if err != nil || result.IsError || !result.RawExact || result.Content != "ok\n" {
		t.Fatalf("cauda fora do recorte afetou raw válido: err=%v result=%+v", err, result)
	}
}

func TestReadFileByteCapPrecedesLineCap(t *testing.T) {
	dir := t.TempDir()
	var content strings.Builder
	for i := 0; i < 1000; i++ {
		content.WriteString(strings.Repeat("x", 200))
		content.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dir, "wide.txt"), []byte(content.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	res, _ := NewReadFile(dir).Execute(context.Background(), mustJSON(t, map[string]any{"path": "wide.txt"}))
	if len(res.Content) > readModelMaxBytes {
		t.Fatalf("limite de bytes excedido: %d", len(res.Content))
	}
	if res.Annotations == nil || res.Annotations.OutputWindow == nil ||
		!res.Annotations.OutputWindow.HasMore || res.Annotations.OutputWindow.Returned >= readModelMaxLines {
		t.Fatalf("limite por bytes não observado: %+v", res.Annotations)
	}
	window := res.Annotations.OutputWindow
	next, _ := NewReadFile(dir).Execute(context.Background(), mustJSON(t, map[string]any{
		"path": "wide.txt", "offset": window.NextOffset, "limit": 1,
	}))
	want := fmt.Sprintf("%6d|", window.NextOffset)
	if !strings.Contains(next.Content, want) {
		t.Fatalf("retomada após limite de bytes incorreta: want %q em %q", want, next.Content)
	}
}

func TestReadFileRawSmallIsExactAndLargeFailsWithoutPartial(t *testing.T) {
	dir := t.TempDir()
	exact := strings.Repeat("um\r\ndois\r\ntrês\r\n", 64)
	if err := os.WriteFile(filepath.Join(dir, "small.txt"), []byte(exact), 0o600); err != nil {
		t.Fatal(err)
	}
	small, _ := NewReadFile(dir).Execute(context.Background(), mustJSON(t, map[string]any{"path": "small.txt", "raw": true}))
	if small.Content != exact || small.Annotations != nil || !small.RawExact {
		t.Fatalf("raw não exato: %#v", small)
	}

	failure, _ := tools.ContentForModelWithinLimit(context.Background(), small, 300, false)
	if !strings.Contains(failure, "offset e limit") || !strings.Contains(failure, "budget de contexto 300") {
		t.Fatal(failure)
	}
	large := strings.Repeat("linha suficientemente larga\n", 3000)
	if err := os.WriteFile(filepath.Join(dir, "large.txt"), []byte(large), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _ := NewReadFile(dir).Execute(context.Background(), mustJSON(t, map[string]any{"path": "large.txt", "raw": true}))
	if !got.IsError || got.Failure == nil || got.Failure.Code != "raw_result_too_large" {
		t.Fatalf("raw grande deveria falhar: %+v", got)
	}
	if strings.Contains(got.Content, strings.Repeat("linha suficientemente larga\n", 10)) {
		t.Fatal("erro raw contém conteúdo parcial")
	}
}

func TestReadFileRawPagesPreserveSeparators(t *testing.T) {
	dir := t.TempDir()
	original := "a\r\nb\nc"
	if err := os.WriteFile(filepath.Join(dir, "pages.txt"), []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	tool := NewReadFile(dir)
	var joined strings.Builder
	for offset := 1; offset <= 3; offset++ {
		page, _ := tool.Execute(context.Background(), mustJSON(t, map[string]any{
			"path": "pages.txt", "raw": true, "offset": offset, "limit": 1,
		}))
		if page.IsError {
			t.Fatalf("página %d falhou: %+v", offset, page)
		}
		joined.WriteString(page.Content)
	}
	if joined.String() != original {
		t.Fatalf("páginas raw alteraram separadores: got=%q want=%q", joined.String(), original)
	}
}

func TestFormatReadRawPreservesProjectionWithoutModelEnvelope(t *testing.T) {
	annotations := &tools.ResultAnnotations{DocumentProjection: &tools.DocumentProjectionAnnotation{
		Source: "manual.pdf", Format: "pdf", ReadOnly: true,
	}}
	result := formatReadResult(context.Background(), "manual.pdf", "texto", 5, nil, nil, true, map[string]any{}, annotations)
	if result.Annotations == nil || result.Annotations.DocumentProjection == nil {
		t.Fatal("raw perdeu proveniência da projeção")
	}
	if got := tools.ContentForModel(result); got != "texto" {
		t.Fatalf("raw recebeu envelope model-facing: %q", got)
	}
}

func TestFormatReadUsesEffectiveEnvelopeForSmallExecutorBudget(t *testing.T) {
	ctx := tools.WithMaxResultSize(context.Background(), 400)
	result := formatReadResult(ctx, "a.txt", "curta", 5, nil, nil, false, map[string]any{}, nil)
	if result.IsError {
		t.Fatalf("linha curta que cabe foi rejeitada: %+v", result)
	}
	if got := len(tools.ContentForModel(result)); got > 400 {
		t.Fatalf("resultado excedeu budget efetivo: %d", got)
	}
}

func TestFormatReadHugeLimitDoesNotOverflow(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	result := formatReadResult(context.Background(), "a.txt", "a\nb", 3, intPtr(1), &maxInt, false, map[string]any{}, nil)
	if result.IsError || !strings.Contains(result.Content, "a") {
		t.Fatalf("limit máximo transbordou: %+v", result)
	}
}

func TestReadFileEnvelopeDoesNotPolluteContent(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\nb\nc"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, _ := NewReadFile(dir).Execute(context.Background(), mustJSON(t, map[string]any{"path": "a.txt", "limit": 1}))
	if strings.Contains(strings.ToUpper(res.Content), "TRUNCAD") {
		t.Fatalf("aviso contaminou corpo: %q", res.Content)
	}
	model := tools.ContentForModel(res)
	if !strings.Contains(model, `"has_more":true`) || !strings.Contains(model, `"next_offset":2`) {
		t.Fatalf("envelope ausente: %q", model)
	}
}

func TestReadFileStreamingHonorsCancellation(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cancel.txt"), []byte(strings.Repeat("linha\n", 10_000)), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, _ := NewReadFile(dir).Execute(ctx, mustJSON(t, map[string]any{"path": "cancel.txt"}))
	if !res.IsError || !strings.Contains(strings.ToLower(res.Content), "cancel") {
		t.Fatalf("cancelamento ignorado: %+v", res)
	}
}

func TestReadFileRawRejectsMoreThanTwoThousandShortLines(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "many.txt"), []byte(strings.Repeat("x\n", 2100)), 0o600); err != nil {
		t.Fatal(err)
	}
	res, _ := NewReadFile(dir).Execute(context.Background(), mustJSON(t, map[string]any{
		"path": "many.txt", "raw": true,
	}))
	if !res.IsError || res.Failure == nil || res.Failure.Code != "raw_result_too_large" {
		t.Fatalf("raw com linhas demais deveria falhar: %+v", res)
	}
}
