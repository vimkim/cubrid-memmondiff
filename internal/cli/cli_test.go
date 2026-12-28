package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIExitCodesAndFormats(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := Execute("v0.2.0-test", []string{"version"}, &out, &errBuf, false)
	if code != ExitSuccess || strings.TrimSpace(out.String()) != "memmondiff v0.2.0-test" {
		t.Fatalf("unexpected version output: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = Execute("v0.2.0-test", []string{"diff", "--json", "only_one_arg"}, &out, &errBuf, false)
	if code != ExitUsage || out.Len() != 0 {
		t.Fatalf("expected usage error code 2 and empty stdout, got code=%d stdout=%q stderr=%q", code, out.String(), errBuf.String())
	}
	var errEnv map[string]any
	if err := json.Unmarshal(errBuf.Bytes(), &errEnv); err != nil || errEnv["ok"] != false {
		t.Fatalf("expected structured JSON error on stderr, got %q (%v)", errBuf.String(), err)
	}

	out.Reset()
	errBuf.Reset()
	code = Execute("v0.2.0-test", []string{"diff", "--json", "/no/such/a", "/no/such/b"}, &out, &errBuf, false)
	if code != ExitDomain || out.Len() != 0 {
		t.Fatalf("expected domain error code 1 and empty stdout, got code=%d stdout=%q stderr=%q", code, out.String(), errBuf.String())
	}
}

func TestCLIDiffAndTrendHTML(t *testing.T) {
	tmp := t.TempDir()
	diffHTML := filepath.Join(tmp, "diff.html")
	var out, errBuf bytes.Buffer
	code := Execute("v0.2.0-test", []string{
		"diff", "--group-by", "module", "--changed", "--html", diffHTML,
		filepath.Join("..", "..", "testdata", "ycsb_before"),
		filepath.Join("..", "..", "testdata", "ycsb_after"),
	}, &out, &errBuf, false)
	if code != ExitSuccess {
		t.Fatalf("diff failed code=%d stderr=%s", code, errBuf.String())
	}
	if _, err := os.Stat(diffHTML); err != nil {
		t.Fatalf("missing diff HTML: %v", err)
	}
	if strings.Contains(out.String(), "\033[") {
		t.Fatalf("non-TTY stdout must not contain ANSI escape codes")
	}

	out.Reset()
	errBuf.Reset()
	code = Execute("v0.2.0-test", []string{
		"collect", "--db", "demodb", "--count", "2", "--interval", "1s", "--dry-run", "--json",
	}, &out, &errBuf, false)
	if code != ExitSuccess {
		t.Fatalf("collect dry-run failed code=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), `"dry_run": true`) {
		t.Fatalf("expected dry_run json output, got %s", out.String())
	}
}
