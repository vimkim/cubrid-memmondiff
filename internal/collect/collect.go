package collect

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/vimkim/cubrid-memmondiff/internal/parser"
)

// Config defines a periodic cubrid memmon collection job.
type Config struct {
	DBName       string
	OutDir       string
	CubridBin    string
	PasswordFile string
	CustomCmd    string
	Interval     time.Duration
	Duration     time.Duration
	Timeout      time.Duration
	Count        int
	DryRun       bool
	FailFast     bool
	OnTick       func(TickEvent)
}

// TickEvent describes a single completed or failed capture tick for caller diagnostics.
type TickEvent struct {
	Index      int           `json:"index"`
	File       string        `json:"file,omitempty"`
	Timestamp  time.Time     `json:"timestamp"`
	Duration   time.Duration `json:"duration_ms"`
	TotalBytes int64         `json:"total_bytes"`
	MetaBytes  int64         `json:"meta_bytes"`
	DeltaPrev  int64         `json:"delta_prev"`
	TopGrower  string        `json:"top_grower,omitempty"`
	TopDelta   int64         `json:"top_delta,omitempty"`
	Error      string        `json:"error,omitempty"`
}

// ManifestEntry records one collected snapshot in manifest.json.
type ManifestEntry struct {
	Index            int       `json:"index"`
	File             string    `json:"file"`
	Timestamp        time.Time `json:"timestamp"`
	ServerName       string    `json:"server_name,omitempty"`
	HeaderTotalBytes int64     `json:"header_total_bytes"`
	MetaInfoBytes    int64     `json:"meta_info_bytes"`
	EntriesSumBytes  int64     `json:"entries_sum_bytes"`
	DurationMS       int64     `json:"duration_ms"`
	Error            string    `json:"error,omitempty"`
}

// Manifest is written atomically to <OutDir>/manifest.json after every tick.
type Manifest struct {
	DBName          string          `json:"db_name"`
	OutDir          string          `json:"out_dir"`
	IntervalSeconds float64         `json:"interval_seconds"`
	StartedAt       time.Time       `json:"started_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
	CommandPreview  string          `json:"command_preview"`
	Snapshots       []ManifestEntry `json:"snapshots"`
}

// Result summarizes the completed or dry-run collection run.
type Result struct {
	DryRun         bool     `json:"dry_run"`
	DBName         string   `json:"db_name"`
	OutDir         string   `json:"out_dir"`
	ManifestPath   string   `json:"manifest_path"`
	CommandPreview string   `json:"command_preview"`
	Succeeded      int      `json:"succeeded"`
	Failed         int      `json:"failed"`
	Files          []string `json:"files,omitempty"`
	Manifest       Manifest `json:"manifest"`
}

// Run executes periodic memmon capture until Count, Duration, or ctx cancellation.
func Run(ctx context.Context, cfg Config) (*Result, error) {
	if strings.TrimSpace(cfg.DBName) == "" {
		return nil, fmt.Errorf("database name is required")
	}
	if cfg.Interval <= 0 {
		return nil, fmt.Errorf("--interval must be > 0")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.CubridBin == "" {
		cfg.CubridBin = "cubrid"
	}
	if cfg.OutDir == "" {
		cfg.OutDir = fmt.Sprintf("./memmon_%s_%s", cfg.DBName, time.Now().UTC().Format("20060102T150405Z"))
	}

	password, err := resolvePassword(cfg.PasswordFile)
	if err != nil {
		return nil, err
	}

	preview := commandPreview(cfg, password != "")
	manifestPath := filepath.Join(cfg.OutDir, "manifest.json")

	if cfg.DryRun {
		return &Result{
			DryRun:         true,
			DBName:         cfg.DBName,
			OutDir:         cfg.OutDir,
			ManifestPath:   manifestPath,
			CommandPreview: preview,
		}, nil
	}

	if err := os.MkdirAll(cfg.OutDir, 0o755); err != nil {
		return nil, fmt.Errorf("creating output directory %q: %w", cfg.OutDir, err)
	}

	startedAt := time.Now().UTC()
	manifest := Manifest{
		DBName:          cfg.DBName,
		OutDir:          cfg.OutDir,
		IntervalSeconds: cfg.Interval.Seconds(),
		StartedAt:       startedAt,
		UpdatedAt:       startedAt,
		CommandPreview:  preview,
		Snapshots:       make([]ManifestEntry, 0),
	}

	var deadline time.Time
	if cfg.Duration > 0 {
		deadline = startedAt.Add(cfg.Duration)
	}

	var prevSnap *parser.Snapshot
	var succeeded, failed int
	var files []string

	captureTick := func(index int) error {
		tickStart := time.Now().UTC()
		tmpPath := filepath.Join(cfg.OutDir, fmt.Sprintf(".%04d_%s.tmp", index, tickStart.Format("20060102T150405Z")))
		finalName := fmt.Sprintf("%04d_%s.memmon", index, tickStart.Format("20060102T150405Z"))
		finalPath := filepath.Join(cfg.OutDir, finalName)

		execCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
		err := runCaptureCommand(execCtx, cfg, password, tmpPath)
		cancel()

		elapsed := time.Since(tickStart)
		if err != nil {
			_ = os.Remove(tmpPath)
			failed++
			entry := ManifestEntry{
				Index:      index,
				Timestamp:  tickStart,
				DurationMS: elapsed.Milliseconds(),
				Error:      err.Error(),
			}
			manifest.Snapshots = append(manifest.Snapshots, entry)
			manifest.UpdatedAt = time.Now().UTC()
			_ = writeManifestAtomic(manifestPath, manifest)
			if cfg.OnTick != nil {
				cfg.OnTick(TickEvent{Index: index, Timestamp: tickStart, Duration: elapsed, Error: err.Error()})
			}
			if cfg.FailFast {
				return err
			}
			return nil
		}

		snap, parseErr := parser.ParseFile(tmpPath)
		if parseErr != nil {
			_ = os.Remove(tmpPath)
			failed++
			msg := fmt.Sprintf("invalid memmon output: %v", parseErr)
			manifest.Snapshots = append(manifest.Snapshots, ManifestEntry{
				Index:      index,
				Timestamp:  tickStart,
				DurationMS: elapsed.Milliseconds(),
				Error:      msg,
			})
			manifest.UpdatedAt = time.Now().UTC()
			_ = writeManifestAtomic(manifestPath, manifest)
			if cfg.OnTick != nil {
				cfg.OnTick(TickEvent{Index: index, Timestamp: tickStart, Duration: elapsed, Error: msg})
			}
			if cfg.FailFast {
				return fmt.Errorf("%s", msg)
			}
			return nil
		}

		if err := os.Rename(tmpPath, finalPath); err != nil {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("committing snapshot %q: %w", finalPath, err)
		}

		succeeded++
		files = append(files, finalPath)

		var deltaPrev int64
		var topGrower string
		var topDelta int64
		if prevSnap != nil {
			deltaPrev = effectiveTotal(snap) - effectiveTotal(prevSnap)
			topGrower, topDelta = biggestGrower(prevSnap, snap)
		}
		prevSnap = snap

		manifest.Snapshots = append(manifest.Snapshots, ManifestEntry{
			Index:            index,
			File:             finalName,
			Timestamp:        tickStart,
			ServerName:       snap.ServerName,
			HeaderTotalBytes: snap.HeaderTotalBytes,
			MetaInfoBytes:    snap.MetaInfoBytes,
			EntriesSumBytes:  snap.EntriesSumBytes,
			DurationMS:       elapsed.Milliseconds(),
		})
		manifest.UpdatedAt = time.Now().UTC()
		if err := writeManifestAtomic(manifestPath, manifest); err != nil {
			return err
		}

		if cfg.OnTick != nil {
			cfg.OnTick(TickEvent{
				Index:      index,
				File:       finalName,
				Timestamp:  tickStart,
				Duration:   elapsed,
				TotalBytes: effectiveTotal(snap),
				MetaBytes:  snap.MetaInfoBytes,
				DeltaPrev:  deltaPrev,
				TopGrower:  topGrower,
				TopDelta:   topDelta,
			})
		}
		return nil
	}

	// Capture first tick immediately.
	idx := 1
	if err := captureTick(idx); err != nil {
		return buildResult(cfg, manifestPath, preview, succeeded, failed, files, manifest), err
	}

	if cfg.Count > 0 && idx >= cfg.Count {
		return buildResult(cfg, manifestPath, preview, succeeded, failed, files, manifest), nil
	}

	ticker := time.NewTicker(cfg.Interval)
	defer ticker.Stop()

	for {
		if !deadline.IsZero() && !time.Now().UTC().Before(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return buildResult(cfg, manifestPath, preview, succeeded, failed, files, manifest), ctx.Err()
		case <-ticker.C:
			if !deadline.IsZero() && time.Now().UTC().After(deadline) {
				return buildResult(cfg, manifestPath, preview, succeeded, failed, files, manifest), nil
			}
			idx++
			if err := captureTick(idx); err != nil {
				return buildResult(cfg, manifestPath, preview, succeeded, failed, files, manifest), err
			}
			if cfg.Count > 0 && idx >= cfg.Count {
				return buildResult(cfg, manifestPath, preview, succeeded, failed, files, manifest), nil
			}
		}
	}

	return buildResult(cfg, manifestPath, preview, succeeded, failed, files, manifest), nil
}

func buildResult(cfg Config, manifestPath, preview string, succeeded, failed int, files []string, manifest Manifest) *Result {
	return &Result{
		DryRun:         false,
		DBName:         cfg.DBName,
		OutDir:         cfg.OutDir,
		ManifestPath:   manifestPath,
		CommandPreview: preview,
		Succeeded:      succeeded,
		Failed:         failed,
		Files:          files,
		Manifest:       manifest,
	}
}

func resolvePassword(passwordFile string) (string, error) {
	if strings.TrimSpace(passwordFile) != "" {
		data, err := os.ReadFile(passwordFile)
		if err != nil {
			return "", fmt.Errorf("reading --password-file %q: %w", passwordFile, err)
		}
		return strings.TrimRight(string(data), "\r\n"), nil
	}
	if v := os.Getenv("MEMMONDIFF_DBA_PASSWORD"); v != "" {
		return v, nil
	}
	return "", nil
}

func commandPreview(cfg Config, hasPassword bool) string {
	if strings.TrimSpace(cfg.CustomCmd) != "" {
		return cfg.CustomCmd
	}
	if hasPassword {
		return fmt.Sprintf("%s memmon -o <snapshot> -p *** %s", cfg.CubridBin, cfg.DBName)
	}
	return fmt.Sprintf("%s memmon -o <snapshot> %s", cfg.CubridBin, cfg.DBName)
}

func runCaptureCommand(ctx context.Context, cfg Config, password, outputPath string) error {
	var cmd *exec.Cmd
	if strings.TrimSpace(cfg.CustomCmd) != "" {
		expanded := strings.ReplaceAll(cfg.CustomCmd, "{output}", outputPath)
		expanded = strings.ReplaceAll(expanded, "{db}", cfg.DBName)
		cmd = exec.CommandContext(ctx, "sh", "-c", expanded)
		cmd.Env = append(os.Environ(),
			"MEMMON_OUTPUT="+outputPath,
			"MEMMON_DB="+cfg.DBName,
		)
	} else {
		args := []string{"memmon", "-o", outputPath}
		if password != "" {
			args = append(args, "-p", password)
		}
		args = append(args, cfg.DBName)
		cmd = exec.CommandContext(ctx, cfg.CubridBin, args...)
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

func writeManifestAtomic(path string, m Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func effectiveTotal(s *parser.Snapshot) int64 {
	if s.HasHeaderTotal {
		return s.HeaderTotalBytes
	}
	return s.EntriesSumBytes
}

func biggestGrower(before, after *parser.Snapshot) (string, int64) {
	var bestSite string
	var bestDelta int64
	for site, ae := range after.Entries {
		delta := ae.Bytes - before.Entries[site].Bytes
		if delta > bestDelta {
			bestDelta = delta
			bestSite = site
		}
	}
	return bestSite, bestDelta
}
