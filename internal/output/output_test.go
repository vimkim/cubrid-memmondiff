package output

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vimkim/cubrid-memmondiff/internal/diff"
	"github.com/vimkim/cubrid-memmondiff/internal/parser"
	"github.com/vimkim/cubrid-memmondiff/internal/trend"
)

func TestRenderDiffJSONAndPlain(t *testing.T) {
	before, err := parser.ParseFile(filepath.Join("..", "..", "testdata", "ycsb_before"))
	if err != nil {
		t.Fatal(err)
	}
	after, err := parser.ParseFile(filepath.Join("..", "..", "testdata", "ycsb_after"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := diff.Compare(before, after, diff.Options{Top: 3})
	if err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if err := RenderDiff(&out, &errBuf, res, Mode{Format: "json"}); err != nil {
		t.Fatalf("RenderDiff json failed: %v", err)
	}
	var env JSONSuccess
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("invalid json output: %v", err)
	}
	if !env.OK || env.Command != "diff" || env.SchemaVersion != 1 {
		t.Fatalf("unexpected envelope: %+v", env)
	}

	out.Reset()
	errBuf.Reset()
	if err := RenderDiff(&out, &errBuf, res, Mode{Format: "plain"}); err != nil {
		t.Fatalf("RenderDiff plain failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 plain lines, got %d", len(lines))
	}
	if !strings.Contains(errBuf.String(), "Warning:") {
		t.Fatalf("expected warning on stderr, got %q", errBuf.String())
	}
}

func TestWriteOfflineHTMLNoExternalURLs(t *testing.T) {
	before, _ := parser.ParseFile(filepath.Join("..", "..", "testdata", "ycsb_before"))
	after, _ := parser.ParseFile(filepath.Join("..", "..", "testdata", "ycsb_after"))
	dRes, err := diff.Compare(before, after, diff.Options{Top: 10})
	if err != nil {
		t.Fatal(err)
	}
	diffHTML := filepath.Join(t.TempDir(), "diff.html")
	if err := WriteDiffHTML(diffHTML, dRes); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(diffHTML)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "http://") || strings.Contains(text, "https://") {
		t.Fatalf("diff HTML must be completely offline without external URLs")
	}
	if !strings.Contains(text, "<svg") || !strings.Contains(text, "query/vacuum.c:3608") {
		t.Fatalf("diff HTML missing expected SVG or row data")
	}

	tRes, err := trend.Analyze([]*parser.Snapshot{before, after}, trend.Options{Top: 10})
	if err != nil {
		t.Fatal(err)
	}
	trendHTML := filepath.Join(t.TempDir(), "trend.html")
	if err := WriteTrendHTML(trendHTML, tRes); err != nil {
		t.Fatal(err)
	}
	tRaw, err := os.ReadFile(trendHTML)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(tRaw), "http://") || strings.Contains(string(tRaw), "https://") {
		t.Fatalf("trend HTML must be completely offline without external URLs")
	}
}
