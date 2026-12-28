package trend

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vimkim/cubrid-memmondiff/internal/diff"
	"github.com/vimkim/cubrid-memmondiff/internal/parser"
)

func TestAnalyzeMonotonicAndOscillating(t *testing.T) {
	dumps := []string{
		`Server Name: demodb
Total Memory Usage: 1300 Bytes (for meta info: 64 Bytes)
	query/leak.c:10    | 100 Bytes(  8%)
	storage/noise.c:20 | 1000 Bytes( 77%)
	base/static.c:30   | 200 Bytes( 15%)
`,
		`Server Name: demodb
Total Memory Usage: 1500 Bytes (for meta info: 64 Bytes)
	query/leak.c:10    | 200 Bytes( 13%)
	storage/noise.c:20 | 1100 Bytes( 73%)
	base/static.c:30   | 200 Bytes( 13%)
`,
		`Server Name: demodb
Total Memory Usage: 1550 Bytes (for meta info: 64 Bytes)
	query/leak.c:10    | 300 Bytes( 19%)
	storage/noise.c:20 | 1050 Bytes( 68%)
	base/static.c:30   | 200 Bytes( 13%)
`,
		`Server Name: demodb
Total Memory Usage: 1850 Bytes (for meta info: 64 Bytes)
	query/leak.c:10    | 400 Bytes( 22%)
	storage/noise.c:20 | 1250 Bytes( 68%)
	base/static.c:30   | 200 Bytes( 11%)
`,
	}
	snaps := make([]*parser.Snapshot, len(dumps))
	for i, d := range dumps {
		s, err := parser.ParseReader(strings.NewReader(d), "s")
		if err != nil {
			t.Fatal(err)
		}
		snaps[i] = s
	}

	res, err := Analyze(snaps, Options{GroupBy: diff.GroupSite, SortBy: "leak-score"})
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	// Static base/static.c:30 should be hidden by default.
	if len(res.Rows) != 2 {
		t.Fatalf("expected 2 non-static rows, got %d (%+v)", len(res.Rows), res.Rows)
	}
	if res.MonotonicCount != 1 {
		t.Fatalf("MonotonicCount = %d, want 1", res.MonotonicCount)
	}
	top := res.Rows[0]
	if top.Filename != "query/leak.c:10" || !top.Monotonic || !top.StrictlyMonotonic || math.Abs(top.R2-1.0) > 1e-6 || math.Abs(top.SlopePerStep-100) > 1e-6 {
		t.Fatalf("unexpected top monotonic row: %+v", top)
	}

	// Verify monotonic-only filter.
	monoRes, err := Analyze(snaps, Options{MonotonicOnly: true})
	if err != nil {
		t.Fatalf("Analyze monotonic-only failed: %v", err)
	}
	if len(monoRes.Rows) != 1 || monoRes.Rows[0].Filename != "query/leak.c:10" {
		t.Fatalf("unexpected monotonic-only rows: %+v", monoRes.Rows)
	}
}

func TestLoadDirectoryNaturalOrderAndManifest(t *testing.T) {
	dir := t.TempDir()
	sample := func(total int) string {
		return "Server Name: db\nTotal Memory Usage: " + string(rune('0'+total)) + " Bytes\n\ta/b.c:1 | 10 Bytes(100%)\n"
	}
	_ = sample
	for _, name := range []string{"mm_10.log", "mm_2.log", "mm_1.log", "report.html"} {
		body := "Server Name: db\nTotal Memory Usage: 100 Bytes\n\ta/b.c:1 | 100 Bytes(100%)\n"
		if name == "mm_2.log" {
			body = "Server Name: db\nTotal Memory Usage: 200 Bytes\n\ta/b.c:1 | 200 Bytes(100%)\n"
		} else if name == "mm_10.log" {
			body = "Server Name: db\nTotal Memory Usage: 300 Bytes\n\ta/b.c:1 | 300 Bytes(100%)\n"
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	snaps, err := LoadSnapshots([]string{dir})
	if err != nil {
		t.Fatalf("LoadSnapshots failed: %v", err)
	}
	if len(snaps) != 3 {
		t.Fatalf("expected 3 snaps (ignoring html), got %d", len(snaps))
	}
	if snaps[0].Label != "mm_1.log" || snaps[1].Label != "mm_2.log" || snaps[2].Label != "mm_10.log" {
		t.Fatalf("natural sort failed: %s, %s, %s", snaps[0].Label, snaps[1].Label, snaps[2].Label)
	}
}
