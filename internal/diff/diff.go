package diff

import (
	"fmt"
	"sort"
	"strings"

	"github.com/vimkim/cubrid-memmondiff/internal/parser"
	"github.com/vimkim/cubrid-memmondiff/internal/store"
)

// GroupBy controls aggregation granularity.
type GroupBy string

const (
	GroupSite   GroupBy = "site"
	GroupFile   GroupBy = "file"
	GroupModule GroupBy = "module"
)

// Options configures a two-snapshot diff.
type Options struct {
	GroupBy       GroupBy
	ChangedOnly   bool
	GrowingOnly   bool
	ShrinkingOnly bool
	ExcludeNew    bool
	MinDiff       *int64
	ModuleFilter  string
	MatchFilter   string
	SortBy        string
	SQLFilter     string
	RawQuery      string
	Top           int
}

// Summary holds snapshot header & aggregate comparison metadata.
type Summary struct {
	BeforeSource      string   `json:"before_source"`
	AfterSource       string   `json:"after_source"`
	BeforeServer      string   `json:"before_server,omitempty"`
	AfterServer       string   `json:"after_server,omitempty"`
	BeforeHeaderTotal int64    `json:"before_header_total"`
	AfterHeaderTotal  int64    `json:"after_header_total"`
	HeaderTotalDiff   int64    `json:"header_total_diff"`
	HasHeaderTotals   bool     `json:"has_header_totals"`
	BeforeMetaInfo    int64    `json:"before_meta_info"`
	AfterMetaInfo     int64    `json:"after_meta_info"`
	MetaInfoDiff      int64    `json:"meta_info_diff"`
	HasMetaInfo       bool     `json:"has_meta_info"`
	BeforeEntriesSum  int64    `json:"before_entries_sum"`
	AfterEntriesSum   int64    `json:"after_entries_sum"`
	EntriesSumDiff    int64    `json:"entries_sum_diff"`
	BeforeHeaderDelta int64    `json:"before_header_delta"`
	AfterHeaderDelta  int64    `json:"after_header_delta"`
	TotalRows         int      `json:"total_rows"`
	MatchedRows       int      `json:"matched_rows"`
	FilteredDiff      int64    `json:"filtered_diff"`
	GroupBy           GroupBy  `json:"group_by"`
	Warnings          []string `json:"warnings,omitempty"`
}

// Result is the complete output of a diff run.
type Result struct {
	Summary     Summary         `json:"summary"`
	Rows        []store.DiffRow `json:"rows,omitempty"`
	ExecutedSQL string          `json:"executed_sql,omitempty"`
	RawCols     []string        `json:"raw_columns,omitempty"`
	RawRows     [][]any         `json:"raw_rows,omitempty"`
}

// ValidateGroupBy checks whether s is a supported grouping mode.
func ValidateGroupBy(s string) (GroupBy, error) {
	switch GroupBy(s) {
	case "", GroupSite:
		return GroupSite, nil
	case GroupFile:
		return GroupFile, nil
	case GroupModule:
		return GroupModule, nil
	default:
		return "", fmt.Errorf("invalid --group-by %q: expected site, file, or module", s)
	}
}

// Compare computes the diff between before and after snapshots and evaluates SQL/flag filters.
func Compare(before, after *parser.Snapshot, opts Options) (*Result, error) {
	if before == nil || after == nil {
		return nil, fmt.Errorf("both before and after snapshots are required")
	}
	groupBy, err := ValidateGroupBy(string(opts.GroupBy))
	if err != nil {
		return nil, err
	}
	if opts.GrowingOnly && opts.ShrinkingOnly {
		return nil, fmt.Errorf("--growing and --shrinking cannot both be set")
	}
	if opts.Top < 0 {
		return nil, fmt.Errorf("--top must be >= 0")
	}

	bAgg := aggregateSnapshot(before, groupBy)
	aAgg := aggregateSnapshot(after, groupBy)

	keys := make([]string, 0, len(bAgg)+len(aAgg))
	seen := make(map[string]struct{}, len(bAgg)+len(aAgg))
	for k := range bAgg {
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	for k := range aAgg {
		if _, ok := seen[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	allRows := make([]store.DiffRow, 0, len(keys))
	for _, k := range keys {
		bItem, inB := bAgg[k]
		aItem, inA := aAgg[k]
		beforeBytes := bItem.bytes
		afterBytes := aItem.bytes
		diffVal := afterBytes - beforeBytes

		mod := aItem.module
		file := aItem.file
		line := aItem.line
		if !inA {
			mod = bItem.module
			file = bItem.file
			line = bItem.line
		}

		status := classifyStatus(inB, inA, beforeBytes, afterBytes, diffVal)
		pct := computePct(beforeBytes, afterBytes, diffVal)

		allRows = append(allRows, store.DiffRow{
			Filename: k,
			Module:   mod,
			File:     file,
			Line:     line,
			Before:   beforeBytes,
			After:    afterBytes,
			Diff:     diffVal,
			Pct:      pct,
			Status:   status,
		})
	}

	sum := buildSummary(before, after, groupBy, len(allRows))
	storeSum := store.DiffSummary{
		BeforeSource:      sum.BeforeSource,
		AfterSource:       sum.AfterSource,
		BeforeServer:      sum.BeforeServer,
		AfterServer:       sum.AfterServer,
		BeforeHeaderTotal: sum.BeforeHeaderTotal,
		AfterHeaderTotal:  sum.AfterHeaderTotal,
		HeaderTotalDiff:   sum.HeaderTotalDiff,
		BeforeMetaInfo:    sum.BeforeMetaInfo,
		AfterMetaInfo:     sum.AfterMetaInfo,
		MetaInfoDiff:      sum.MetaInfoDiff,
		BeforeEntriesSum:  sum.BeforeEntriesSum,
		AfterEntriesSum:   sum.AfterEntriesSum,
		EntriesSumDiff:    sum.EntriesSumDiff,
	}

	db, err := store.OpenDiffDB(allRows, storeSum)
	if err != nil {
		return nil, fmt.Errorf("opening in-memory sqlite store: %w", err)
	}
	defer db.Close()

	res := &Result{Summary: sum}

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
	if opts.ChangedOnly {
		conds = append(conds, "diff <> 0")
	}
	if opts.GrowingOnly {
		conds = append(conds, "diff > 0")
	}
	if opts.ShrinkingOnly {
		conds = append(conds, "diff < 0")
	}
	if opts.ExcludeNew {
		conds = append(conds, "before <> 0")
	}
	if opts.MinDiff != nil {
		conds = append(conds, "diff >= ?")
		args = append(args, *opts.MinDiff)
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

	query := "SELECT filename, module, file, line, before, after, diff, pct, status FROM entries"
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
		return nil, fmt.Errorf("executing diff query: %w", err)
	}
	defer rows.Close()

	matched := make([]store.DiffRow, 0)
	var filteredSum int64
	for rows.Next() {
		var r store.DiffRow
		var pctVal *float64
		if err := rows.Scan(&r.Filename, &r.Module, &r.File, &r.Line, &r.Before, &r.After, &r.Diff, &pctVal, &r.Status); err != nil {
			return nil, fmt.Errorf("scanning diff row: %w", err)
		}
		r.Pct = pctVal
		filteredSum += r.Diff
		matched = append(matched, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	res.Rows = matched
	res.Summary.MatchedRows = len(matched)
	res.Summary.FilteredDiff = filteredSum
	res.ExecutedSQL = query
	return res, nil
}

type aggItem struct {
	module string
	file   string
	line   int
	bytes  int64
}

func aggregateSnapshot(snap *parser.Snapshot, groupBy GroupBy) map[string]aggItem {
	out := make(map[string]aggItem, len(snap.Entries))
	for _, site := range snap.Order {
		e := snap.Entries[site]
		var key, file string
		var line int
		switch groupBy {
		case GroupFile:
			key = e.File
			file = e.File
		case GroupModule:
			key = e.Module
			file = e.Module
		default:
			key = e.Site
			file = e.File
			line = e.Line
		}
		cur := out[key]
		cur.module = e.Module
		cur.file = file
		cur.line = line
		cur.bytes += e.Bytes
		out[key] = cur
	}
	return out
}

func classifyStatus(inBefore, inAfter bool, beforeBytes, afterBytes, diffVal int64) string {
	switch {
	case (!inBefore || beforeBytes == 0) && afterBytes > 0:
		return "new"
	case inBefore && (!inAfter || afterBytes == 0) && beforeBytes > 0:
		return "removed"
	case diffVal > 0:
		return "grown"
	case diffVal < 0:
		return "shrunk"
	default:
		return "unchanged"
	}
}

func computePct(beforeBytes, afterBytes, diffVal int64) *float64 {
	if beforeBytes == 0 {
		if afterBytes == 0 {
			z := 0.0
			return &z
		}
		return nil
	}
	v := (float64(diffVal) / float64(beforeBytes)) * 100.0
	return &v
}

func buildSummary(before, after *parser.Snapshot, groupBy GroupBy, totalRows int) Summary {
	s := Summary{
		BeforeSource:      before.Source,
		AfterSource:       after.Source,
		BeforeServer:      before.ServerName,
		AfterServer:       after.ServerName,
		BeforeHeaderTotal: before.HeaderTotalBytes,
		AfterHeaderTotal:  after.HeaderTotalBytes,
		HeaderTotalDiff:   after.HeaderTotalBytes - before.HeaderTotalBytes,
		HasHeaderTotals:   before.HasHeaderTotal && after.HasHeaderTotal,
		BeforeMetaInfo:    before.MetaInfoBytes,
		AfterMetaInfo:     after.MetaInfoBytes,
		MetaInfoDiff:      after.MetaInfoBytes - before.MetaInfoBytes,
		HasMetaInfo:       before.HasMetaInfo && after.HasMetaInfo,
		BeforeEntriesSum:  before.EntriesSumBytes,
		AfterEntriesSum:   after.EntriesSumBytes,
		EntriesSumDiff:    after.EntriesSumBytes - before.EntriesSumBytes,
		TotalRows:         totalRows,
		GroupBy:           groupBy,
	}
	if before.HasHeaderTotal {
		s.BeforeHeaderDelta = before.HeaderTotalBytes - before.EntriesSumBytes
		if s.BeforeHeaderDelta != 0 {
			s.Warnings = append(s.Warnings, fmt.Sprintf(
				"before header Total (%d) differs from entries sum (%d) by %+d bytes",
				before.HeaderTotalBytes, before.EntriesSumBytes, s.BeforeHeaderDelta,
			))
		}
	}
	if after.HasHeaderTotal {
		s.AfterHeaderDelta = after.HeaderTotalBytes - after.EntriesSumBytes
		if s.AfterHeaderDelta != 0 {
			s.Warnings = append(s.Warnings, fmt.Sprintf(
				"after header Total (%d) differs from entries sum (%d) by %+d bytes",
				after.HeaderTotalBytes, after.EntriesSumBytes, s.AfterHeaderDelta,
			))
		}
	}
	if before.ServerName != "" && after.ServerName != "" && before.ServerName != after.ServerName {
		s.Warnings = append(s.Warnings, fmt.Sprintf(
			"server name mismatch: before=%q after=%q",
			before.ServerName, after.ServerName,
		))
	}
	return s
}

func orderByClause(sortBy string) (string, error) {
	switch sortBy {
	case "", "diff":
		return "diff DESC, filename ASC", nil
	case "abs-diff":
		return "ABS(diff) DESC, filename ASC", nil
	case "after":
		return "after DESC, filename ASC", nil
	case "before":
		return "before DESC, filename ASC", nil
	case "filename", "name":
		return "filename ASC", nil
	default:
		return "", fmt.Errorf("invalid --sort %q: expected diff, abs-diff, after, before, or filename", sortBy)
	}
}
