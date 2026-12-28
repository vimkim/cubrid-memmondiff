package store

import (
	"database/sql"
	"fmt"
	"strings"

	_ "modernc.org/sqlite"
)

// DiffRow mirrors one diff record stored in SQLite table `entries`.
type DiffRow struct {
	Filename string   `json:"filename"`
	Module   string   `json:"module"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Before   int64    `json:"before"`
	After    int64    `json:"after"`
	Diff     int64    `json:"diff"`
	Pct      *float64 `json:"pct"`
	Status   string   `json:"status"`
}

// DiffSummary mirrors the diff metadata stored in SQLite table `summary`.
type DiffSummary struct {
	BeforeSource      string `json:"before_source"`
	AfterSource       string `json:"after_source"`
	BeforeServer      string `json:"before_server,omitempty"`
	AfterServer       string `json:"after_server,omitempty"`
	BeforeHeaderTotal int64  `json:"before_header_total"`
	AfterHeaderTotal  int64  `json:"after_header_total"`
	HeaderTotalDiff   int64  `json:"header_total_diff"`
	BeforeMetaInfo    int64  `json:"before_meta_info"`
	AfterMetaInfo     int64  `json:"after_meta_info"`
	MetaInfoDiff      int64  `json:"meta_info_diff"`
	BeforeEntriesSum  int64  `json:"before_entries_sum"`
	AfterEntriesSum   int64  `json:"after_entries_sum"`
	EntriesSumDiff    int64  `json:"entries_sum_diff"`
}

// TrendSnapshot mirrors a snapshot point stored in SQLite table `snapshots`.
type TrendSnapshot struct {
	Index            int    `json:"index"`
	Label            string `json:"label"`
	Source           string `json:"source"`
	ServerName       string `json:"server_name,omitempty"`
	TimestampUTC     string `json:"timestamp_utc,omitempty"`
	HeaderTotalBytes int64  `json:"header_total_bytes"`
	MetaInfoBytes    int64  `json:"meta_info_bytes"`
	EntriesSumBytes  int64  `json:"entries_sum_bytes"`
	DeltaPrev        int64  `json:"delta_prev"`
	DeltaFirst       int64  `json:"delta_first"`
}

// TrendSeries mirrors a site/file/module time-series stored in SQLite table `trends`.
type TrendSeries struct {
	Filename          string   `json:"filename"`
	Module            string   `json:"module"`
	File              string   `json:"file"`
	Line              int      `json:"line"`
	First             int64    `json:"first"`
	Last              int64    `json:"last"`
	Min               int64    `json:"min"`
	Max               int64    `json:"max"`
	NetDiff           int64    `json:"net_diff"`
	PeakDiff          int64    `json:"peak_diff"`
	Pct               *float64 `json:"pct"`
	StepIncreases     int      `json:"step_increases"`
	StepDecreases     int      `json:"step_decreases"`
	StepNonDecreasing int      `json:"step_non_decreasing"`
	Steps             int      `json:"steps"`
	Monotonic         bool     `json:"monotonic"`
	StrictlyMonotonic bool     `json:"strictly_monotonic"`
	SlopePerStep      float64  `json:"slope_per_step"`
	SlopePerSec       *float64 `json:"slope_per_sec,omitempty"`
	R2                float64  `json:"r2"`
	LeakScore         float64  `json:"leak_score"`
	Values            []int64  `json:"values"`
}

// OpenDiffDB creates an in-memory SQLite database populated with `entries` and `summary`.
func OpenDiffDB(rows []DiffRow, sum DiffSummary) (*sql.DB, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}

	tx, err := db.Begin()
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`
		CREATE TABLE entries (
			filename TEXT NOT NULL,
			module   TEXT NOT NULL,
			file     TEXT NOT NULL,
			line     INTEGER NOT NULL,
			before   INTEGER NOT NULL,
			after    INTEGER NOT NULL,
			diff     INTEGER NOT NULL,
			pct      REAL,
			status   TEXT NOT NULL
		);
		CREATE TABLE summary (
			before_source       TEXT NOT NULL,
			after_source        TEXT NOT NULL,
			before_server       TEXT NOT NULL,
			after_server        TEXT NOT NULL,
			before_header_total INTEGER NOT NULL,
			after_header_total  INTEGER NOT NULL,
			header_total_diff   INTEGER NOT NULL,
			before_meta_info    INTEGER NOT NULL,
			after_meta_info     INTEGER NOT NULL,
			meta_info_diff      INTEGER NOT NULL,
			before_entries_sum  INTEGER NOT NULL,
			after_entries_sum   INTEGER NOT NULL,
			entries_sum_diff    INTEGER NOT NULL
		);
	`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	stmt, err := tx.Prepare(`INSERT INTO entries (filename, module, file, line, before, after, diff, pct, status) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	defer stmt.Close()

	for _, r := range rows {
		var pct any
		if r.Pct != nil {
			pct = *r.Pct
		}
		if _, err := stmt.Exec(r.Filename, r.Module, r.File, r.Line, r.Before, r.After, r.Diff, pct, r.Status); err != nil {
			_ = db.Close()
			return nil, err
		}
	}

	_, err = tx.Exec(`INSERT INTO summary VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sum.BeforeSource, sum.AfterSource, sum.BeforeServer, sum.AfterServer,
		sum.BeforeHeaderTotal, sum.AfterHeaderTotal, sum.HeaderTotalDiff,
		sum.BeforeMetaInfo, sum.AfterMetaInfo, sum.MetaInfoDiff,
		sum.BeforeEntriesSum, sum.AfterEntriesSum, sum.EntriesSumDiff,
	)
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// OpenTrendDB creates an in-memory SQLite database populated with `snapshots`, `samples`, and `trends`.
func OpenTrendDB(snaps []TrendSnapshot, rows []TrendSeries) (*sql.DB, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}

	tx, err := db.Begin()
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.Exec(`
		CREATE TABLE snapshots (
			snapshot_idx       INTEGER PRIMARY KEY,
			label              TEXT NOT NULL,
			source             TEXT NOT NULL,
			server_name        TEXT NOT NULL,
			timestamp_utc      TEXT NOT NULL,
			header_total_bytes INTEGER NOT NULL,
			meta_info_bytes    INTEGER NOT NULL,
			entries_sum_bytes  INTEGER NOT NULL,
			delta_prev         INTEGER NOT NULL,
			delta_first        INTEGER NOT NULL
		);
		CREATE TABLE samples (
			snapshot_idx INTEGER NOT NULL,
			filename     TEXT NOT NULL,
			module       TEXT NOT NULL,
			file         TEXT NOT NULL,
			line         INTEGER NOT NULL,
			bytes        INTEGER NOT NULL
		);
		CREATE TABLE trends (
			filename            TEXT NOT NULL,
			module              TEXT NOT NULL,
			file                TEXT NOT NULL,
			line                INTEGER NOT NULL,
			first               INTEGER NOT NULL,
			last                INTEGER NOT NULL,
			min                 INTEGER NOT NULL,
			max                 INTEGER NOT NULL,
			net_diff            INTEGER NOT NULL,
			peak_diff           INTEGER NOT NULL,
			pct                 REAL,
			step_increases      INTEGER NOT NULL,
			step_decreases      INTEGER NOT NULL,
			step_non_decreasing INTEGER NOT NULL,
			steps               INTEGER NOT NULL,
			monotonic           INTEGER NOT NULL,
			strictly_monotonic  INTEGER NOT NULL,
			slope_per_step      REAL NOT NULL,
			slope_per_sec       REAL,
			r2                  REAL NOT NULL,
			leak_score          REAL NOT NULL
		);
		CREATE INDEX idx_samples_site ON samples (filename, snapshot_idx);
	`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	snapStmt, err := tx.Prepare(`INSERT INTO snapshots VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	defer snapStmt.Close()
	for _, s := range snaps {
		if _, err := snapStmt.Exec(s.Index, s.Label, s.Source, s.ServerName, s.TimestampUTC,
			s.HeaderTotalBytes, s.MetaInfoBytes, s.EntriesSumBytes, s.DeltaPrev, s.DeltaFirst); err != nil {
			_ = db.Close()
			return nil, err
		}
	}

	trendStmt, err := tx.Prepare(`INSERT INTO trends VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	defer trendStmt.Close()

	sampleStmt, err := tx.Prepare(`INSERT INTO samples VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	defer sampleStmt.Close()

	for _, r := range rows {
		var pct any
		if r.Pct != nil {
			pct = *r.Pct
		}
		var slopeSec any
		if r.SlopePerSec != nil {
			slopeSec = *r.SlopePerSec
		}
		mono := 0
		if r.Monotonic {
			mono = 1
		}
		strict := 0
		if r.StrictlyMonotonic {
			strict = 1
		}
		if _, err := trendStmt.Exec(
			r.Filename, r.Module, r.File, r.Line,
			r.First, r.Last, r.Min, r.Max, r.NetDiff, r.PeakDiff, pct,
			r.StepIncreases, r.StepDecreases, r.StepNonDecreasing, r.Steps,
			mono, strict, r.SlopePerStep, slopeSec, r.R2, r.LeakScore,
		); err != nil {
			_ = db.Close()
			return nil, err
		}
		for idx, val := range r.Values {
			if _, err := sampleStmt.Exec(idx, r.Filename, r.Module, r.File, r.Line, val); err != nil {
				_ = db.Close()
				return nil, err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// QueryRaw executes a raw SQL query against an open in-memory database and returns columns and string/native values.
func QueryRaw(db *sql.DB, query string) ([]string, [][]any, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil, fmt.Errorf("raw query must not be empty")
	}

	rows, err := db.Query(q)
	if err != nil {
		return nil, nil, fmt.Errorf("executing query: %w", err)
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, fmt.Errorf("reading columns: %w", err)
	}

	result := make([][]any, 0)
	for rows.Next() {
		rawVals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range rawVals {
			ptrs[i] = &rawVals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, nil, fmt.Errorf("scanning row: %w", err)
		}
		row := make([]any, len(cols))
		for i, v := range rawVals {
			if b, ok := v.([]byte); ok {
				row[i] = string(b)
			} else {
				row[i] = v
			}
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return cols, result, nil
}
