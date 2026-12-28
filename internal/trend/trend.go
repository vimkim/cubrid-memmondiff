package trend

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/vimkim/cubrid-memmondiff/internal/diff"
	"github.com/vimkim/cubrid-memmondiff/internal/parser"
	"github.com/vimkim/cubrid-memmondiff/internal/store"
)

// Options configures multi-snapshot trend analysis.
type Options struct {
	GroupBy             diff.GroupBy
	IncludeAll          bool
	MonotonicOnly       bool
	StrictMonotonicOnly bool
	MinGrowth           *int64
	MinR2               *float64
	ModuleFilter        string
	MatchFilter         string
	SortBy              string
	SQLFilter           string
	RawQuery            string
	Top                 int
}

// Result holds the complete multi-snapshot leak trend report.
type Result struct {
	Snapshots       []store.TrendSnapshot `json:"snapshots"`
	Rows            []store.TrendSeries   `json:"rows,omitempty"`
	TotalSnapshots  int                   `json:"total_snapshots"`
	TotalSites      int                   `json:"total_sites"`
	MatchedSites    int                   `json:"matched_sites"`
	MonotonicCount  int                   `json:"monotonic_count"`
	NetHeaderTotal  int64                 `json:"net_header_total_diff"`
	NetEntriesSum   int64                 `json:"net_entries_sum_diff"`
	HasHeaderTotals bool                  `json:"has_header_totals"`
	HasTimeAxis     bool                  `json:"has_time_axis"`
	GroupBy         diff.GroupBy          `json:"group_by"`
	Warnings        []string              `json:"warnings,omitempty"`
	ExecutedSQL     string                `json:"executed_sql,omitempty"`
	RawCols         []string              `json:"raw_columns,omitempty"`
	RawRows         [][]any               `json:"raw_rows,omitempty"`
}

type manifestFile struct {
	Snapshots []manifestEntry `json:"snapshots"`
}

type manifestEntry struct {
	Index     int       `json:"index"`
	File      string    `json:"file"`
	Timestamp time.Time `json:"timestamp"`
	Error     string    `json:"error"`
}

// LoadSnapshots resolves 2+ snapshot files from file paths or a collection directory.
func LoadSnapshots(paths []string) ([]*parser.Snapshot, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("at least two snapshot files or one directory are required")
	}

	var snaps []*parser.Snapshot
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf("stat %q: %w", p, err)
		}
		if info.IsDir() {
			dirSnaps, err := loadDirectorySnapshots(p)
			if err != nil {
				return nil, err
			}
			snaps = append(snaps, dirSnaps...)
			continue
		}
		snap, err := parser.ParseFile(p)
		if err != nil {
			return nil, err
		}
		snaps = append(snaps, snap)
	}

	if len(snaps) < 2 {
		return nil, fmt.Errorf("trend requires at least 2 snapshots (got %d)", len(snaps))
	}
	return snaps, nil
}

func loadDirectorySnapshots(dir string) ([]*parser.Snapshot, error) {
	manifestPath := filepath.Join(dir, "manifest.json")
	if data, err := os.ReadFile(manifestPath); err == nil {
		var m manifestFile
		if err := json.Unmarshal(data, &m); err == nil && len(m.Snapshots) > 0 {
			snaps := make([]*parser.Snapshot, 0, len(m.Snapshots))
			for _, e := range m.Snapshots {
				if e.Error != "" || e.File == "" {
					continue
				}
				full := filepath.Join(dir, e.File)
				snap, err := parser.ParseFile(full)
				if err != nil {
					return nil, err
				}
				if !e.Timestamp.IsZero() {
					snap.Timestamp = e.Timestamp.UTC()
					snap.HasTimestamp = true
				}
				snaps = append(snaps, snap)
			}
			return snaps, nil
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext == ".json" || ext == ".html" || ext == ".csv" || ext == ".tsv" || ext == ".tmp" {
			continue
		}
		files = append(files, filepath.Join(dir, name))
	}
	sort.Slice(files, func(i, j int) bool {
		return naturalLess(filepath.Base(files[i]), filepath.Base(files[j]))
	})

	snaps := make([]*parser.Snapshot, 0, len(files))
	for _, f := range files {
		snap, err := parser.ParseFile(f)
		if err != nil {
			return nil, err
		}
		snaps = append(snaps, snap)
	}
	return snaps, nil
}

// Analyze computes trend statistics across ordered snapshots.
func Analyze(snaps []*parser.Snapshot, opts Options) (*Result, error) {
	if len(snaps) < 2 {
		return nil, fmt.Errorf("trend requires at least 2 snapshots (got %d)", len(snaps))
	}
	groupBy, err := diff.ValidateGroupBy(string(opts.GroupBy))
	if err != nil {
		return nil, err
	}
	if opts.Top < 0 {
		return nil, fmt.Errorf("--top must be >= 0")
	}

	k := len(snaps)
	hasAllHeaderTotals := true
	hasTimeAxis := true
	for i, s := range snaps {
		if !s.HasHeaderTotal {
			hasAllHeaderTotals = false
		}
		if !s.HasTimestamp || (i > 0 && !s.Timestamp.After(snaps[i-1].Timestamp)) {
			hasTimeAxis = false
		}
	}

	// Build snapshot timeline points.
	points := make([]store.TrendSnapshot, k)
	var warnings []string
	firstServer := ""
	for i, s := range snaps {
		if firstServer == "" && s.ServerName != "" {
			firstServer = s.ServerName
		} else if firstServer != "" && s.ServerName != "" && s.ServerName != firstServer {
			warnings = append(warnings, fmt.Sprintf("snapshot %d (%s) server name %q differs from %q", i+1, s.Label, s.ServerName, firstServer))
		}
		if s.HasHeaderTotal && s.HeaderTotalBytes != s.EntriesSumBytes {
			warnings = append(warnings, fmt.Sprintf("snapshot %d (%s) header Total (%d) differs from entries sum (%d) by %+d bytes",
				i+1, s.Label, s.HeaderTotalBytes, s.EntriesSumBytes, s.HeaderTotalBytes-s.EntriesSumBytes))
		}

		var deltaPrev, deltaFirst int64
		if hasAllHeaderTotals {
			if i > 0 {
				deltaPrev = s.HeaderTotalBytes - snaps[i-1].HeaderTotalBytes
			}
			deltaFirst = s.HeaderTotalBytes - snaps[0].HeaderTotalBytes
		} else {
			if i > 0 {
				deltaPrev = s.EntriesSumBytes - snaps[i-1].EntriesSumBytes
			}
			deltaFirst = s.EntriesSumBytes - snaps[0].EntriesSumBytes
		}

		tsUTC := ""
		if s.HasTimestamp {
			tsUTC = s.Timestamp.UTC().Format(time.RFC3339)
		}
		points[i] = store.TrendSnapshot{
			Index:            i,
			Label:            s.Label,
			Source:           s.Source,
			ServerName:       s.ServerName,
			TimestampUTC:     tsUTC,
			HeaderTotalBytes: s.HeaderTotalBytes,
			MetaInfoBytes:    s.MetaInfoBytes,
			EntriesSumBytes:  s.EntriesSumBytes,
			DeltaPrev:        deltaPrev,
			DeltaFirst:       deltaFirst,
		}
	}

	// Aggregate per snapshot by groupBy.
	type aggMeta struct {
		module string
		file   string
		line   int
	}
	metaMap := make(map[string]aggMeta)
	perSnap := make([]map[string]int64, k)
	for i, s := range snaps {
		m := make(map[string]int64, len(s.Entries))
		for _, site := range s.Order {
			e := s.Entries[site]
			var key, file string
			var line int
			switch groupBy {
			case diff.GroupFile:
				key = e.File
				file = e.File
			case diff.GroupModule:
				key = e.Module
				file = e.Module
			default:
				key = e.Site
				file = e.File
				line = e.Line
			}
			m[key] += e.Bytes
			if _, exists := metaMap[key]; !exists {
				metaMap[key] = aggMeta{module: e.Module, file: file, line: line}
			}
		}
		perSnap[i] = m
	}

	keys := make([]string, 0, len(metaMap))
	for key := range metaMap {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var timeSecs []float64
	if hasTimeAxis {
		timeSecs = make([]float64, k)
		t0 := snaps[0].Timestamp
		for i, s := range snaps {
			timeSecs[i] = s.Timestamp.Sub(t0).Seconds()
		}
	}

	allSeries := make([]store.TrendSeries, 0, len(keys))
	seriesByName := make(map[string][]int64, len(keys))
	monotonicCount := 0

	for _, key := range keys {
		values := make([]int64, k)
		for i := 0; i < k; i++ {
			values[i] = perSnap[i][key]
		}
		meta := metaMap[key]
		row := computeSeries(key, meta.module, meta.file, meta.line, values, timeSecs)
		if row.Monotonic {
			monotonicCount++
		}
		allSeries = append(allSeries, row)
		seriesByName[key] = values
	}

	db, err := store.OpenTrendDB(points, allSeries)
	if err != nil {
		return nil, fmt.Errorf("opening in-memory sqlite trend store: %w", err)
	}
	defer db.Close()

	res := &Result{
		Snapshots:       points,
		TotalSnapshots:  k,
		TotalSites:      len(allSeries),
		MonotonicCount:  monotonicCount,
		NetHeaderTotal:  snaps[k-1].HeaderTotalBytes - snaps[0].HeaderTotalBytes,
		NetEntriesSum:   snaps[k-1].EntriesSumBytes - snaps[0].EntriesSumBytes,
		HasHeaderTotals: hasAllHeaderTotals,
		HasTimeAxis:     hasTimeAxis,
		GroupBy:         groupBy,
		Warnings:        warnings,
	}

	if strings.TrimSpace(opts.RawQuery) != "" {
		cols, rows, err := store.QueryRaw(db, opts.RawQuery)
		if err != nil {
			return nil, err
		}
		res.ExecutedSQL = strings.TrimSpace(opts.RawQuery)
		res.RawCols = cols
		res.RawRows = rows
		return res, nil
	}

	orderClause, err := orderByClause(opts.SortBy)
	if err != nil {
		return nil, err
	}

	var conds []string
	var args []any
	if !opts.IncludeAll && strings.TrimSpace(opts.SQLFilter) == "" && !opts.MonotonicOnly && !opts.StrictMonotonicOnly {
		conds = append(conds, "(net_diff <> 0 OR min <> max)")
	}
	if opts.MonotonicOnly {
		conds = append(conds, "monotonic = 1")
	}
	if opts.StrictMonotonicOnly {
		conds = append(conds, "strictly_monotonic = 1")
	}
	if opts.MinGrowth != nil {
		conds = append(conds, "net_diff >= ?")
		args = append(args, *opts.MinGrowth)
	}
	if opts.MinR2 != nil {
		conds = append(conds, "r2 >= ?")
		args = append(args, *opts.MinR2)
	}
	if opts.ModuleFilter != "" {
		conds = append(conds, "module = ?")
		args = append(args, opts.ModuleFilter)
	}
	if opts.MatchFilter != "" {
		conds = append(conds, "filename LIKE ?")
		args = append(args, "%"+opts.MatchFilter+"%")
	}
	if sqlWhere := strings.TrimSpace(opts.SQLFilter); sqlWhere != "" {
		conds = append(conds, "("+sqlWhere+")")
	}

	query := `SELECT filename, module, file, line, first, last, min, max, net_diff, peak_diff, pct,
		step_increases, step_decreases, step_non_decreasing, steps, monotonic, strictly_monotonic,
		slope_per_step, slope_per_sec, r2, leak_score FROM trends`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY " + orderClause
	if opts.Top > 0 {
		query += " LIMIT ?"
		args = append(args, opts.Top)
	}

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("executing trend query: %w", err)
	}
	defer rows.Close()

	matched := make([]store.TrendSeries, 0)
	for rows.Next() {
		var r store.TrendSeries
		var mono, strict int
		if err := rows.Scan(
			&r.Filename, &r.Module, &r.File, &r.Line,
			&r.First, &r.Last, &r.Min, &r.Max, &r.NetDiff, &r.PeakDiff, &r.Pct,
			&r.StepIncreases, &r.StepDecreases, &r.StepNonDecreasing, &r.Steps,
			&mono, &strict, &r.SlopePerStep, &r.SlopePerSec, &r.R2, &r.LeakScore,
		); err != nil {
			return nil, fmt.Errorf("scanning trend row: %w", err)
		}
		r.Monotonic = mono == 1
		r.StrictlyMonotonic = strict == 1
		r.Values = seriesByName[r.Filename]
		matched = append(matched, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	res.Rows = matched
	res.MatchedSites = len(matched)
	res.ExecutedSQL = query
	return res, nil
}

func computeSeries(filename, module, file string, line int, values []int64, timeSecs []float64) store.TrendSeries {
	k := len(values)
	first := values[0]
	last := values[k-1]
	minVal, maxVal := first, first
	var inc, dec, nonDec int

	for i, v := range values {
		if v < minVal {
			minVal = v
		}
		if v > maxVal {
			maxVal = v
		}
		if i > 0 {
			prev := values[i-1]
			if v > prev {
				inc++
				nonDec++
			} else if v < prev {
				dec++
			} else {
				nonDec++
			}
		}
	}

	netDiff := last - first
	peakDiff := maxVal - first
	steps := k - 1
	monotonic := dec == 0 && netDiff > 0
	strictlyMonotonic := inc == steps

	var pct *float64
	if first == 0 {
		if last == 0 {
			z := 0.0
			pct = &z
		}
	} else {
		p := (float64(netDiff) / float64(first)) * 100.0
		pct = &p
	}

	xSteps := make([]float64, k)
	for i := range xSteps {
		xSteps[i] = float64(i)
	}
	slopeStep, r2 := olsRegression(xSteps, values)

	var slopeSec *float64
	if len(timeSecs) == k {
		s, _ := olsRegression(timeSecs, values)
		slopeSec = &s
	}

	var leakScore float64
	if netDiff > 0 && steps > 0 {
		leakScore = float64(netDiff) * (0.5 + 0.5*r2) * (float64(nonDec) / float64(steps))
	}

	return store.TrendSeries{
		Filename:          filename,
		Module:            module,
		File:              file,
		Line:              line,
		First:             first,
		Last:              last,
		Min:               minVal,
		Max:               maxVal,
		NetDiff:           netDiff,
		PeakDiff:          peakDiff,
		Pct:               pct,
		StepIncreases:     inc,
		StepDecreases:     dec,
		StepNonDecreasing: nonDec,
		Steps:             steps,
		Monotonic:         monotonic,
		StrictlyMonotonic: strictlyMonotonic,
		SlopePerStep:      slopeStep,
		SlopePerSec:       slopeSec,
		R2:                r2,
		LeakScore:         leakScore,
		Values:            values,
	}
}

func olsRegression(xs []float64, ys []int64) (slope float64, r2 float64) {
	n := float64(len(xs))
	if len(xs) < 2 || len(xs) != len(ys) {
		return 0, 0
	}
	var sumX, sumY float64
	for i := range xs {
		sumX += xs[i]
		sumY += float64(ys[i])
	}
	meanX := sumX / n
	meanY := sumY / n

	var ssXX, ssXY, ssYY float64
	for i := range xs {
		dx := xs[i] - meanX
		dy := float64(ys[i]) - meanY
		ssXX += dx * dx
		ssXY += dx * dy
		ssYY += dy * dy
	}
	if ssXX == 0 {
		return 0, 0
	}
	slope = ssXY / ssXX
	intercept := meanY - slope*meanX

	if ssYY == 0 {
		return slope, 0
	}
	var ssRes float64
	for i := range xs {
		pred := intercept + slope*xs[i]
		err := float64(ys[i]) - pred
		ssRes += err * err
	}
	r2 = 1.0 - (ssRes / ssYY)
	if math.IsNaN(r2) || r2 < 0 {
		r2 = 0
	} else if r2 > 1 {
		r2 = 1
	}
	return slope, r2
}

func orderByClause(sortBy string) (string, error) {
	switch sortBy {
	case "", "net-diff":
		return "net_diff DESC, leak_score DESC, filename ASC", nil
	case "leak-score":
		return "leak_score DESC, net_diff DESC, filename ASC", nil
	case "slope":
		return "slope_per_step DESC, net_diff DESC, filename ASC", nil
	case "r2":
		return "r2 DESC, net_diff DESC, filename ASC", nil
	case "last":
		return "last DESC, filename ASC", nil
	case "filename", "name":
		return "filename ASC", nil
	default:
		return "", fmt.Errorf("invalid --sort %q: expected net-diff, leak-score, slope, r2, last, or filename", sortBy)
	}
}

func naturalLess(a, b string) bool {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		ra, rb := rune(a[ia]), rune(b[ib])
		if unicode.IsDigit(ra) && unicode.IsDigit(rb) {
			ja := ia
			for ja < len(a) && unicode.IsDigit(rune(a[ja])) {
				ja++
			}
			jb := ib
			for jb < len(b) && unicode.IsDigit(rune(b[jb])) {
				jb++
			}
			na, _ := strconv.Atoi(a[ia:ja])
			nb, _ := strconv.Atoi(b[ib:jb])
			if na != nb {
				return na < nb
			}
			if ja-ia != jb-ib {
				return (ja - ia) < (jb - ib)
			}
			ia, ib = ja, jb
			continue
		}
		if a[ia] != b[ib] {
			return a[ia] < b[ib]
		}
		ia++
		ib++
	}
	return len(a) < len(b)
}
