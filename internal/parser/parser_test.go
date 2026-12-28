package parser

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestParseYCSBFixture(t *testing.T) {
	snap, err := ParseFile(filepath.Join("..", "..", "testdata", "ycsb_before"))
	if err != nil {
		t.Fatalf("ParseFile failed: %v", err)
	}
	if snap.ServerName != "ycsb" {
		t.Fatalf("ServerName = %q, want ycsb", snap.ServerName)
	}
	if !snap.HasHeaderTotal || snap.HeaderTotalBytes != 2551048200 {
		t.Fatalf("HeaderTotalBytes = %d (%v), want 2551048200", snap.HeaderTotalBytes, snap.HasHeaderTotal)
	}
	if !snap.HasMetaInfo || snap.MetaInfoBytes != 794512 {
		t.Fatalf("MetaInfoBytes = %d (%v), want 794512", snap.MetaInfoBytes, snap.HasMetaInfo)
	}
	if len(snap.Entries) == 0 {
		t.Fatal("expected parsed entries")
	}
	entry, ok := snap.Entries["storage/page_buffer.c:4939"]
	if !ok {
		t.Fatal("missing storage/page_buffer.c:4939")
	}
	if entry.Module != "storage" || entry.File != "storage/page_buffer.c" || entry.Line != 4939 || entry.Bytes != 1075843056 || entry.RatioPct != 42 {
		t.Fatalf("unexpected entry: %+v", entry)
	}
}

func TestParseFinalizeDumpFormatAndDuplicates(t *testing.T) {
	raw := `====================cubrid memmon====================
Server Name: testdb
Total Memory Usage(Bytes): 1000

Total Metainfo Memory Usage(Bytes): 64

-----------------------------------------------------
	File Name                                                                                            |      Memory Usage(Ratio)
	base/memory_wrapper.cpp:61                                                                           |               536(  0%)
	base/memory_wrapper.cpp:61                                                                           |               100(  0%)
	no_slash_site.c:12                                                                                   |               364( 36%)
-----------------------------------------------------
`
	snap, err := ParseReader(strings.NewReader(raw), "finalize_dump.txt")
	if err != nil {
		t.Fatalf("ParseReader failed: %v", err)
	}
	if snap.HeaderTotalBytes != 1000 || snap.MetaInfoBytes != 64 {
		t.Fatalf("headers mismatch: total=%d meta=%d", snap.HeaderTotalBytes, snap.MetaInfoBytes)
	}
	if snap.DuplicateSites != 1 {
		t.Fatalf("DuplicateSites = %d, want 1", snap.DuplicateSites)
	}
	if got := snap.Entries["base/memory_wrapper.cpp:61"].Bytes; got != 636 {
		t.Fatalf("accumulated duplicate bytes = %d, want 636", got)
	}
	if got := snap.Entries["no_slash_site.c:12"]; got.Module != "." || got.File != "no_slash_site.c" || got.Line != 12 {
		t.Fatalf("unexpected site parse: %+v", got)
	}
	if snap.EntriesSumBytes != 1000 {
		t.Fatalf("EntriesSumBytes = %d, want 1000", snap.EntriesSumBytes)
	}
}

func TestParseInvalidInput(t *testing.T) {
	if _, err := ParseReader(strings.NewReader("hello world\nnot a dump\n"), "bad.txt"); err == nil {
		t.Fatal("expected error for non-memmon input")
	}
}

func TestInferTimestampFromName(t *testing.T) {
	ts, ok := InferTimestampFromName("/tmp/0003_20261228T153045Z.memmon")
	if !ok {
		t.Fatal("expected timestamp match")
	}
	if ts.Format("2006-01-02 15:04:05") != "2026-12-28 15:30:45" {
		t.Fatalf("unexpected timestamp: %v", ts)
	}
}
