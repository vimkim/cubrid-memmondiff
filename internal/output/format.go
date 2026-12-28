package output

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/dustin/go-humanize"
	"github.com/vimkim/cubrid-memmondiff/internal/collect"
	"github.com/vimkim/cubrid-memmondiff/internal/diff"
	"github.com/vimkim/cubrid-memmondiff/internal/trend"
)

const (
	ansiRed    = "\033[31m"
	ansiGreen  = "\033[32m"
	ansiYellow = "\033[33m"
	ansiCyan   = "\033[36m"
	ansiBold   = "\033[1m"
	ansiDim    = "\033[2m"
	ansiReset  = "\033[0m"
)

// Mode controls formatting, ANSI colors, and verbosity.
type Mode struct {
	Format      string // table, plain, json, csv, tsv
	UseColor    bool
	PrettyPrint bool
	Human       bool
	Quiet       bool
	Verbose     bool
}

// JSONSuccess is the standard machine-readable success envelope.
type JSONSuccess struct {
	OK            bool   `json:"ok"`
	SchemaVersion int    `json:"schema_version"`
	Command       string `json:"command"`
	Data          any    `json:"data"`
}

// ErrorBody describes a structured CLI error.
type ErrorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Fix       string `json:"fix,omitempty"`
	Transient bool   `json:"transient"`
}

// JSONError is the standard machine-readable error envelope written to stderr.
type JSONError struct {
	OK    bool      `json:"ok"`
	Error ErrorBody `json:"error"`
}

// ValidateFormat checks whether f is a supported output format.
func ValidateFormat(f string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(f)) {
	case "", "table":
		return "table", nil
	case "plain":
		return "plain", nil
	case "json":
		return "json", nil
	case "csv":
		return "csv", nil
	case "tsv":
		return "tsv", nil
	default:
		return "", fmt.Errorf("invalid --format %q: expected table, plain, json, csv, or tsv", f)
	}
}

// WriteError writes an error to stderr in either JSON envelope or human format.
func WriteError(errW io.Writer, mode Mode, code, message, fix string, transient bool) {
	if mode.Format == "json" {
		env := JSONError{
			OK: false,
			Error: ErrorBody{
				Code:      code,
				Message:   message,
				Fix:       fix,
				Transient: transient,
			},
		}
		enc := json.NewEncoder(errW)
		_ = enc.Encode(env)
		return
	}
	fmt.Fprintf(errW, "Error: %s - %s\n", code, message)
	if fix != "" {
		fmt.Fprintf(errW, "Fix: %s\n", fix)
	}
}

// FormatBytes formats a byte count according to Mode.
func FormatBytes(n int64, mode Mode) string {
	if mode.Human {
		if n < 0 {
			if n == math.MinInt64 {
				return "-8.0 EiB"
			}
			return "-" + humanize.IBytes(uint64(-n))
		}
		return humanize.IBytes(uint64(n))
	}
	if mode.PrettyPrint {
		return humanize.Comma(n)
	}
	return strconv.FormatInt(n, 10)
}

// FormatSignedBytes formats a signed byte delta with explicit + for positive values.
func FormatSignedBytes(n int64, mode Mode) string {
	if n > 0 {
		return "+" + FormatBytes(n, mode)
	}
	return FormatBytes(n, mode)
}

func formatPct(p *float64) string {
	if p == nil {
		return "new"
	}
	return fmt.Sprintf("%+.1f%%", *p)
}

func formatPctCSV(p *float64) string {
	if p == nil {
		return ""
	}
	return fmt.Sprintf("%.2f", *p)
}

// RenderDiff renders a diff.Result to outW (and diagnostics/warnings to errW).
func RenderDiff(outW, errW io.Writer, res *diff.Result, mode Mode) error {
	if !mode.Quiet && mode.Format != "json" {
		for _, w := range res.Summary.Warnings {
			fmt.Fprintf(errW, "Warning: %s\n", w)
		}
	}

	if len(res.RawCols) > 0 {
		return RenderRaw(outW, "diff", res.RawCols, res.RawRows, mode)
	}

	switch mode.Format {
	case "json":
		return writeJSON(outW, "diff", res)
	case "plain":
		for _, r := range res.Rows {
			fmt.Fprintf(outW, "%s\t%s\t%d\t%d\t%d\t%s\t%s\n",
				r.Filename, r.Module, r.Before, r.After, r.Diff, formatPctCSV(r.Pct), r.Status)
		}
		return nil
	case "csv", "tsv":
		return writeDiffDelimited(outW, res, mode.Format == "tsv")
	default:
		return writeDiffTable(outW, res, mode)
	}
}

func writeDiffDelimited(w io.Writer, res *diff.Result, tsv bool) error {
	cw := csv.NewWriter(w)
	if tsv {
		cw.Comma = '\t'
	}
	if err := cw.Write([]string{"filename", "module", "file", "line", "before", "after", "diff", "pct", "status"}); err != nil {
		return err
	}
	for _, r := range res.Rows {
		if err := cw.Write([]string{
			r.Filename,
			r.Module,
			r.File,
			strconv.Itoa(r.Line),
			strconv.FormatInt(r.Before, 10),
			strconv.FormatInt(r.After, 10),
			strconv.FormatInt(r.Diff, 10),
			formatPctCSV(r.Pct),
			r.Status,
		}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func writeDiffTable(w io.Writer, res *diff.Result, mode Mode) error {
	s := res.Summary
	if !mode.Quiet {
		if s.BeforeServer != "" || s.AfterServer != "" {
			if s.BeforeServer == s.AfterServer {
				fmt.Fprintf(w, "Server: %s | Group: %s\n", s.BeforeServer, s.GroupBy)
			} else {
				fmt.Fprintf(w, "Server: %s -> %s | Group: %s\n", s.BeforeServer, s.AfterServer, s.GroupBy)
			}
		} else {
			fmt.Fprintf(w, "Group: %s\n", s.GroupBy)
		}
		if s.HasHeaderTotals {
			fmt.Fprintf(w, "Header Total: %s -> %s (%s)\n",
				FormatBytes(s.BeforeHeaderTotal, mode),
				FormatBytes(s.AfterHeaderTotal, mode),
				colorizeSigned(FormatSignedBytes(s.HeaderTotalDiff, mode), s.HeaderTotalDiff, mode),
			)
		}
		if s.HasMetaInfo {
			fmt.Fprintf(w, "Meta Info:    %s -> %s (%s)\n",
				FormatBytes(s.BeforeMetaInfo, mode),
				FormatBytes(s.AfterMetaInfo, mode),
				colorizeSigned(FormatSignedBytes(s.MetaInfoDiff, mode), s.MetaInfoDiff, mode),
			)
		}
		fmt.Fprintf(w, "Entries Sum:  %s -> %s (%s)\n",
			FormatBytes(s.BeforeEntriesSum, mode),
			FormatBytes(s.AfterEntriesSum, mode),
			colorizeSigned(FormatSignedBytes(s.EntriesSumDiff, mode), s.EntriesSumDiff, mode),
		)
		if mode.Verbose && res.ExecutedSQL != "" {
			fmt.Fprintf(w, "SQL: %s\n", res.ExecutedSQL)
		}
		fmt.Fprintln(w)
	}

	nameWidth := len("Site / Key")
	if nameWidth < 28 {
		nameWidth = 28
	}
	for _, r := range res.Rows {
		if len(r.Filename) > nameWidth {
			nameWidth = len(r.Filename)
		}
	}

	type renderedRow struct {
		name   string
		diff   string
		after  string
		before string
		pct    string
		status string
		raw    diffValue
	}
	rendered := make([]renderedRow, len(res.Rows))
	wDiff, wAfter, wBefore, wPct := len("Diff"), len("After"), len("Before"), len("Change")
	for i, r := range res.Rows {
		dStr := FormatSignedBytes(r.Diff, mode)
		aStr := FormatBytes(r.After, mode)
		bStr := FormatBytes(r.Before, mode)
		pStr := formatPct(r.Pct)
		if len(dStr) > wDiff {
			wDiff = len(dStr)
		}
		if len(aStr) > wAfter {
			wAfter = len(aStr)
		}
		if len(bStr) > wBefore {
			wBefore = len(bStr)
		}
		if len(pStr) > wPct {
			wPct = len(pStr)
		}
		rendered[i] = renderedRow{
			name:   r.Filename,
			diff:   dStr,
			after:  aStr,
			before: bStr,
			pct:    pStr,
			status: r.Status,
			raw:    diffValue{diff: r.Diff, status: r.Status},
		}
	}

	fmt.Fprintf(w, "%-*s | %*s | %*s | %*s | %*s | %s\n",
		nameWidth, "Site / Key", wDiff, "Diff", wAfter, "After", wBefore, "Before", wPct, "Change", "Status")
	fmt.Fprintf(w, "%s-+-%s-+-%s-+-%s-+-%s-+-%s\n",
		strings.Repeat("-", nameWidth),
		strings.Repeat("-", wDiff),
		strings.Repeat("-", wAfter),
		strings.Repeat("-", wBefore),
		strings.Repeat("-", wPct),
		strings.Repeat("-", 9),
	)

	for _, rr := range rendered {
		dPadded := fmt.Sprintf("%*s", wDiff, rr.diff)
		dCol := colorizeSigned(dPadded, rr.raw.diff, mode)
		statusCol := colorizeStatus(rr.status, mode)
		fmt.Fprintf(w, "%-*s | %s | %*s | %*s | %*s | %s\n",
			nameWidth, rr.name, dCol, wAfter, rr.after, wBefore, rr.before, wPct, rr.pct, statusCol)
	}

	if !mode.Quiet {
		fmt.Fprintf(w, "\nMatched: %d / %d", s.MatchedRows, s.TotalRows)
		if s.MatchedRows < s.TotalRows {
			fmt.Fprintf(w, " | Filtered Diff: %s", colorizeSigned(FormatSignedBytes(s.FilteredDiff, mode), s.FilteredDiff, mode))
		}
		fmt.Fprintf(w, " | Total Entries Diff: %s\n", colorizeSigned(FormatSignedBytes(s.EntriesSumDiff, mode), s.EntriesSumDiff, mode))
	}
	return nil
}

type diffValue struct {
	diff   int64
	status string
}

// RenderTrend renders a trend.Result to outW (and warnings to errW).
func RenderTrend(outW, errW io.Writer, res *trend.Result, mode Mode) error {
	if !mode.Quiet && mode.Format != "json" {
		for _, w := range res.Warnings {
			fmt.Fprintf(errW, "Warning: %s\n", w)
		}
	}

	if len(res.RawCols) > 0 {
		return RenderRaw(outW, "trend", res.RawCols, res.RawRows, mode)
	}

	switch mode.Format {
	case "json":
		return writeJSON(outW, "trend", res)
	case "plain":
		for _, r := range res.Rows {
			mono := "false"
			if r.Monotonic {
				mono = "true"
			}
			fmt.Fprintf(outW, "%s\t%s\t%d\t%d\t%d\t%.2f\t%.4f\t%d/%d\t%s\t%.1f\n",
				r.Filename, r.Module, r.First, r.Last, r.NetDiff, r.SlopePerStep, r.R2,
				r.StepIncreases, r.Steps, mono, r.LeakScore)
		}
		return nil
	case "csv", "tsv":
		return writeTrendDelimited(outW, res, mode.Format == "tsv")
	default:
		return writeTrendTable(outW, res, mode)
	}
}

func writeTrendDelimited(w io.Writer, res *trend.Result, tsv bool) error {
	cw := csv.NewWriter(w)
	if tsv {
		cw.Comma = '\t'
	}
	header := []string{
		"filename", "module", "file", "line", "first", "last", "min", "max",
		"net_diff", "peak_diff", "pct", "step_increases", "step_decreases", "steps",
		"monotonic", "strictly_monotonic", "slope_per_step", "slope_per_sec", "r2", "leak_score",
	}
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, r := range res.Rows {
		slopeSec := ""
		if r.SlopePerSec != nil {
			slopeSec = fmt.Sprintf("%.4f", *r.SlopePerSec)
		}
		if err := cw.Write([]string{
			r.Filename,
			r.Module,
			r.File,
			strconv.Itoa(r.Line),
			strconv.FormatInt(r.First, 10),
			strconv.FormatInt(r.Last, 10),
			strconv.FormatInt(r.Min, 10),
			strconv.FormatInt(r.Max, 10),
			strconv.FormatInt(r.NetDiff, 10),
			strconv.FormatInt(r.PeakDiff, 10),
			formatPctCSV(r.Pct),
			strconv.Itoa(r.StepIncreases),
			strconv.Itoa(r.StepDecreases),
			strconv.Itoa(r.Steps),
			strconv.FormatBool(r.Monotonic),
			strconv.FormatBool(r.StrictlyMonotonic),
			fmt.Sprintf("%.2f", r.SlopePerStep),
			slopeSec,
			fmt.Sprintf("%.4f", r.R2),
			fmt.Sprintf("%.2f", r.LeakScore),
		}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func writeTrendTable(w io.Writer, res *trend.Result, mode Mode) error {
	if !mode.Quiet {
		first := res.Snapshots[0]
		last := res.Snapshots[len(res.Snapshots)-1]
		fmt.Fprintf(w, "Snapshots: %d (%s -> %s) | Group: %s\n",
			res.TotalSnapshots, first.Label, last.Label, res.GroupBy)
		if res.HasHeaderTotals {
			fmt.Fprintf(w, "Net Header Total: %s -> %s (%s)\n",
				FormatBytes(first.HeaderTotalBytes, mode),
				FormatBytes(last.HeaderTotalBytes, mode),
				colorizeSigned(FormatSignedBytes(res.NetHeaderTotal, mode), res.NetHeaderTotal, mode),
			)
		}
		fmt.Fprintf(w, "Net Entries Sum:  %s -> %s (%s) | Monotonic sites: %d / %d\n",
			FormatBytes(first.EntriesSumBytes, mode),
			FormatBytes(last.EntriesSumBytes, mode),
			colorizeSigned(FormatSignedBytes(res.NetEntriesSum, mode), res.NetEntriesSum, mode),
			res.MonotonicCount,
			res.TotalSites,
		)
		if mode.Verbose && res.ExecutedSQL != "" {
			fmt.Fprintf(w, "SQL: %s\n", res.ExecutedSQL)
		}
		fmt.Fprintln(w)
	}

	nameWidth := len("Site / Key")
	if nameWidth < 28 {
		nameWidth = 28
	}
	for _, r := range res.Rows {
		if len(r.Filename) > nameWidth {
			nameWidth = len(r.Filename)
		}
	}

	type tRow struct {
		name  string
		first string
		last  string
		net   string
		slope string
		r2    string
		inc   string
		mono  string
		spark string
		raw   int64
		isM   bool
	}
	rendered := make([]tRow, len(res.Rows))
	wFirst, wLast, wNet, wSlope, wR2, wInc := len("First"), len("Last"), len("Net Diff"), len("Slope/step"), len("R2"), len("Inc/Steps")
	for i, r := range res.Rows {
		fStr := FormatBytes(r.First, mode)
		lStr := FormatBytes(r.Last, mode)
		nStr := FormatSignedBytes(r.NetDiff, mode)
		slStr := fmt.Sprintf("%+.1f", r.SlopePerStep)
		if r.SlopePerSec != nil {
			slStr = fmt.Sprintf("%+.1f/s", *r.SlopePerSec)
		}
		r2Str := fmt.Sprintf("%.2f", r.R2)
		incStr := fmt.Sprintf("%d/%d", r.StepIncreases, r.Steps)
		monoStr := "no"
		if r.StrictlyMonotonic {
			monoStr = "STRICT"
		} else if r.Monotonic {
			monoStr = "YES"
		}
		sp := Sparkline(r.Values)

		if len(fStr) > wFirst {
			wFirst = len(fStr)
		}
		if len(lStr) > wLast {
			wLast = len(lStr)
		}
		if len(nStr) > wNet {
			wNet = len(nStr)
		}
		if len(slStr) > wSlope {
			wSlope = len(slStr)
		}
		if len(r2Str) > wR2 {
			wR2 = len(r2Str)
		}
		if len(incStr) > wInc {
			wInc = len(incStr)
		}

		rendered[i] = tRow{
			name:  r.Filename,
			first: fStr,
			last:  lStr,
			net:   nStr,
			slope: slStr,
			r2:    r2Str,
			inc:   incStr,
			mono:  monoStr,
			spark: sp,
			raw:   r.NetDiff,
			isM:   r.Monotonic,
		}
	}

	fmt.Fprintf(w, "%-*s | %*s | %*s | %*s | %*s | %*s | %*s | %-6s | %s\n",
		nameWidth, "Site / Key", wFirst, "First", wLast, "Last", wNet, "Net Diff",
		wSlope, "Slope/step", wR2, "R2", wInc, "Inc/Steps", "Mono", "Trend")
	fmt.Fprintf(w, "%s-+-%s-+-%s-+-%s-+-%s-+-%s-+-%s-+-%s-+-%s\n",
		strings.Repeat("-", nameWidth),
		strings.Repeat("-", wFirst),
		strings.Repeat("-", wLast),
		strings.Repeat("-", wNet),
		strings.Repeat("-", wSlope),
		strings.Repeat("-", wR2),
		strings.Repeat("-", wInc),
		strings.Repeat("-", 6),
		strings.Repeat("-", max(5, res.TotalSnapshots)),
	)

	for _, rr := range rendered {
		netPadded := fmt.Sprintf("%*s", wNet, rr.net)
		netCol := colorizeSigned(netPadded, rr.raw, mode)
		monoPadded := fmt.Sprintf("%-6s", rr.mono)
		if mode.UseColor && rr.isM {
			monoPadded = ansiYellow + monoPadded + ansiReset
		}
		fmt.Fprintf(w, "%-*s | %*s | %*s | %s | %*s | %*s | %*s | %s | %s\n",
			nameWidth, rr.name, wFirst, rr.first, wLast, rr.last, netCol,
			wSlope, rr.slope, wR2, rr.r2, wInc, rr.inc, monoPadded, rr.spark)
	}

	if !mode.Quiet {
		fmt.Fprintf(w, "\nMatched: %d / %d sites | Monotonic growth suspects: %d\n",
			res.MatchedSites, res.TotalSites, res.MonotonicCount)
	}
	return nil
}

// RenderCollect renders a collect.Result to outW.
func RenderCollect(outW io.Writer, res *collect.Result, mode Mode) error {
	switch mode.Format {
	case "json":
		return writeJSON(outW, "collect", res)
	case "plain":
		for _, f := range res.Files {
			fmt.Fprintln(outW, f)
		}
		return nil
	case "csv", "tsv":
		cw := csv.NewWriter(outW)
		if mode.Format == "tsv" {
			cw.Comma = '\t'
		}
		_ = cw.Write([]string{"index", "file", "timestamp", "header_total_bytes", "meta_info_bytes", "entries_sum_bytes", "error"})
		for _, e := range res.Manifest.Snapshots {
			_ = cw.Write([]string{
				strconv.Itoa(e.Index),
				e.File,
				e.Timestamp.Format("2006-01-02T15:04:05Z"),
				strconv.FormatInt(e.HeaderTotalBytes, 10),
				strconv.FormatInt(e.MetaInfoBytes, 10),
				strconv.FormatInt(e.EntriesSumBytes, 10),
				e.Error,
			})
		}
		cw.Flush()
		return cw.Error()
	default:
		if res.DryRun {
			fmt.Fprintf(outW, "Dry run: db=%s out=%s\n", res.DBName, res.OutDir)
			fmt.Fprintf(outW, "Command: %s\n", res.CommandPreview)
			fmt.Fprintf(outW, "Manifest: %s\n", res.ManifestPath)
			return nil
		}
		fmt.Fprintf(outW, "Collected %d snapshot(s) (%d failed) into %s\n", res.Succeeded, res.Failed, res.OutDir)
		fmt.Fprintf(outW, "Manifest: %s\n", res.ManifestPath)
		if len(res.Files) >= 2 {
			fmt.Fprintf(outW, "Next: memmondiff trend %s\n", res.OutDir)
		}
		return nil
	}
}

// RenderRaw renders an arbitrary SQL query result set in the requested output format.
func RenderRaw(outW io.Writer, command string, cols []string, rows [][]any, mode Mode) error {
	switch mode.Format {
	case "json":
		return writeJSON(outW, command, map[string]any{
			"columns": cols,
			"rows":    rows,
		})
	case "plain":
		for _, r := range rows {
			strs := make([]string, len(r))
			for i, v := range r {
				strs[i] = rawValString(v)
			}
			fmt.Fprintln(outW, strings.Join(strs, "\t"))
		}
		return nil
	case "csv", "tsv":
		cw := csv.NewWriter(outW)
		if mode.Format == "tsv" {
			cw.Comma = '\t'
		}
		if err := cw.Write(cols); err != nil {
			return err
		}
		for _, r := range rows {
			strs := make([]string, len(r))
			for i, v := range r {
				strs[i] = rawValString(v)
			}
			if err := cw.Write(strs); err != nil {
				return err
			}
		}
		cw.Flush()
		return cw.Error()
	default:
		widths := make([]int, len(cols))
		for i, c := range cols {
			widths[i] = len(c)
		}
		strRows := make([][]string, len(rows))
		for rIdx, r := range rows {
			strRows[rIdx] = make([]string, len(cols))
			for cIdx, v := range r {
				s := rawValString(v)
				strRows[rIdx][cIdx] = s
				if len(s) > widths[cIdx] {
					widths[cIdx] = len(s)
				}
			}
		}
		for i, c := range cols {
			if i > 0 {
				fmt.Fprint(outW, " | ")
			}
			fmt.Fprintf(outW, "%-*s", widths[i], c)
		}
		fmt.Fprintln(outW)
		for i, w := range widths {
			if i > 0 {
				fmt.Fprint(outW, "-+-")
			}
			fmt.Fprint(outW, strings.Repeat("-", w))
		}
		fmt.Fprintln(outW)
		for _, r := range strRows {
			for i, s := range r {
				if i > 0 {
					fmt.Fprint(outW, " | ")
				}
				fmt.Fprintf(outW, "%-*s", widths[i], s)
			}
			fmt.Fprintln(outW)
		}
		return nil
	}
}

// Sparkline renders a compact Unicode sparkline for a slice of int64 values.
func Sparkline(values []int64) string {
	if len(values) == 0 {
		return ""
	}
	blocks := []rune("▁▂▃▄▅▆▇█")
	minV, maxV := values[0], values[0]
	for _, v := range values[1:] {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	if maxV == minV {
		if maxV == 0 {
			return strings.Repeat("▁", len(values))
		}
		return strings.Repeat("▄", len(values))
	}
	var b strings.Builder
	span := float64(maxV - minV)
	for _, v := range values {
		idx := int(math.Round((float64(v-minV) / span) * float64(len(blocks)-1)))
		if idx < 0 {
			idx = 0
		}
		if idx >= len(blocks) {
			idx = len(blocks) - 1
		}
		b.WriteRune(blocks[idx])
	}
	return b.String()
}

func rawValString(v any) string {
	if v == nil {
		return "NULL"
	}
	return fmt.Sprint(v)
}

func writeJSON(w io.Writer, command string, data any) error {
	env := JSONSuccess{
		OK:            true,
		SchemaVersion: 1,
		Command:       command,
		Data:          data,
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(env)
}

func colorizeSigned(s string, val int64, mode Mode) string {
	if !mode.UseColor {
		return s
	}
	switch {
	case val > 0:
		return ansiRed + s + ansiReset
	case val < 0:
		return ansiGreen + s + ansiReset
	default:
		return s
	}
}

func colorizeStatus(status string, mode Mode) string {
	if !mode.UseColor {
		return status
	}
	switch status {
	case "new":
		return ansiYellow + status + ansiReset
	case "grown":
		return ansiRed + status + ansiReset
	case "shrunk", "removed":
		return ansiGreen + status + ansiReset
	default:
		return ansiDim + status + ansiReset
	}
}
