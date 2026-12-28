package collect

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCollectDryRunRedactsPassword(t *testing.T) {
	pwFile := filepath.Join(t.TempDir(), "pw.txt")
	if err := os.WriteFile(pwFile, []byte("secret-pw\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(t.TempDir(), "out")
	res, err := Run(context.Background(), Config{
		DBName:       "demodb",
		OutDir:       outDir,
		Interval:     time.Second,
		Count:        3,
		PasswordFile: pwFile,
		DryRun:       true,
	})
	if err != nil {
		t.Fatalf("DryRun failed: %v", err)
	}
	if !res.DryRun || strings.Contains(res.CommandPreview, "secret-pw") || !strings.Contains(res.CommandPreview, "***") {
		t.Fatalf("unexpected dry run preview: %q", res.CommandPreview)
	}
	if _, err := os.Stat(outDir); !os.IsNotExist(err) {
		t.Fatalf("dry-run should not create output directory")
	}
}

func TestCollectCustomCmdWritesSnapshotsAndManifest(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "snaps")
	var ticks []TickEvent
	res, err := Run(context.Background(), Config{
		DBName:    "testdb",
		OutDir:    outDir,
		Interval:  20 * time.Millisecond,
		Count:     3,
		CustomCmd: `printf "====================cubrid memmon====================\nServer Name: %s\nTotal Memory Usage: 1000 Bytes (for meta info: 32 Bytes)\n-----------------------------------------------------\n\tFile Name | Memory Usage(Ratio)\n\tquery/leak.c:10 | 1000 Bytes(100%%)\n" "$MEMMON_DB" > "$MEMMON_OUTPUT"`,
		OnTick: func(ev TickEvent) {
			ticks = append(ticks, ev)
		},
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if res.Succeeded != 3 || res.Failed != 0 || len(res.Files) != 3 || len(ticks) != 3 {
		t.Fatalf("unexpected collect counts: %+v ticks=%d", res, len(ticks))
	}

	raw, err := os.ReadFile(res.ManifestPath)
	if err != nil {
		t.Fatalf("reading manifest: %v", err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("parsing manifest: %v", err)
	}
	if len(m.Snapshots) != 3 || m.Snapshots[0].ServerName != "testdb" {
		t.Fatalf("unexpected manifest: %+v", m)
	}
}
