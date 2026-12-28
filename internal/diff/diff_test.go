package diff

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/vimkim/cubrid-memmondiff/internal/parser"
)

func TestCompareYCSBFixtures(t *testing.T) {
	before, err := parser.ParseFile(filepath.Join("..", "..", "testdata", "ycsb_before"))
	if err != nil {
		t.Fatalf("parse before: %v", err)
	}
	after, err := parser.ParseFile(filepath.Join("..", "..", "testdata", "ycsb_after"))
	if err != nil {
		t.Fatalf("parse after: %v", err)
	}

	res, err := Compare(before, after, Options{GroupBy: GroupSite, SortBy: "diff"})
	if err != nil {
		t.Fatalf("Compare failed: %v", err)
	}
	if res.Summary.HeaderTotalDiff != 2574597720-2551048200 {
		t.Fatalf("HeaderTotalDiff = %d, want 23549520", res.Summary.HeaderTotalDiff)
	}
	if res.Summary.MetaInfoDiff != 934544-794512 {
		t.Fatalf("MetaInfoDiff = %d, want 140032", res.Summary.MetaInfoDiff)
	}
	if res.Summary.EntriesSumDiff != 23349520 {
		t.Fatalf("EntriesSumDiff = %d, want 23349520", res.Summary.EntriesSumDiff)
	}
	if len(res.Summary.Warnings) == 0 {
		t.Fatal("expected header-vs-entries discrepancy warning on YCSB fixture")
	}
	if len(res.Rows) == 0 || res.Rows[0].Filename != "query/vacuum.c:3608" || res.Rows[0].Status != "new" {
		t.Fatalf("unexpected top row: %+v", res.Rows[:1])
	}
}

func TestCompareGroupByModuleAndFilters(t *testing.T) {
	bRaw := `Server Name: db1
Total Memory Usage: 300 Bytes (for meta info: 10 Bytes)
	storage/a.c:1 | 100 Bytes( 33%)
	storage/b.c:2 | 200 Bytes( 66%)
`
	aRaw := `Server Name: db2
Total Memory Usage: 550 Bytes (for meta info: 20 Bytes)
	storage/a.c:1 | 250 Bytes( 45%)
	storage/b.c:2 | 150 Bytes( 27%)
	query/c.c:3   | 150 Bytes( 27%)
`
	before, err := parser.ParseReader(strings.NewReader(bRaw), "b")
	if err != nil {
		t.Fatal(err)
	}
	after, err := parser.ParseReader(strings.NewReader(aRaw), "a")
	if err != nil {
		t.Fatal(err)
	}

	res, err := Compare(before, after, Options{GroupBy: GroupModule, GrowingOnly: true})
	if err != nil {
		t.Fatalf("Compare failed: %v", err)
	}
	if len(res.Rows) != 2 {
		t.Fatalf("expected 2 growing modules, got %d (%+v)", len(res.Rows), res.Rows)
	}
	if res.Rows[0].Filename != "query" || res.Rows[0].Diff != 150 || res.Rows[0].Status != "new" {
		t.Fatalf("unexpected top module: %+v", res.Rows[0])
	}
	if res.Rows[1].Filename != "storage" || res.Rows[1].Diff != 100 || res.Rows[1].Status != "grown" {
		t.Fatalf("unexpected second module: %+v", res.Rows[1])
	}
	if len(res.Summary.Warnings) == 0 || !strings.Contains(res.Summary.Warnings[0], "server name mismatch") {
		t.Fatalf("expected server mismatch warning, got %v", res.Summary.Warnings)
	}
}

func TestCompareRawQuery(t *testing.T) {
	before, _ := parser.ParseFile(filepath.Join("..", "..", "testdata", "ycsb_before"))
	after, _ := parser.ParseFile(filepath.Join("..", "..", "testdata", "ycsb_after"))
	res, err := Compare(before, after, Options{
		RawQuery: "SELECT SUM(diff) AS s FROM entries WHERE diff >= 1000000",
	})
	if err != nil {
		t.Fatalf("Compare raw query failed: %v", err)
	}
	if len(res.RawCols) != 1 || res.RawCols[0] != "s" || len(res.RawRows) != 1 {
		t.Fatalf("unexpected raw result: cols=%v rows=%v", res.RawCols, res.RawRows)
	}
}
