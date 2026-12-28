package output

import (
	"fmt"
	"html"
	"html/template"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dustin/go-humanize"
	"github.com/vimkim/cubrid-memmondiff/internal/diff"
	"github.com/vimkim/cubrid-memmondiff/internal/store"
	"github.com/vimkim/cubrid-memmondiff/internal/trend"
)

// WriteDiffHTML writes a self-contained offline HTML report for a diff result.
func WriteDiffHTML(path string, res *diff.Result) error {
	return writeAtomicHTML(path, func(w io.Writer) error {
		return RenderDiffHTML(w, res)
	})
}

// WriteTrendHTML writes a self-contained offline HTML report for a trend result.
func WriteTrendHTML(path string, res *trend.Result) error {
	return writeAtomicHTML(path, func(w io.Writer) error {
		return RenderTrendHTML(w, res)
	})
}

func writeAtomicHTML(path string, render func(io.Writer) error) error {
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := render(f); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

type htmlDiffRow struct {
	Filename string
	Module   string
	Before   int64
	After    int64
	Diff     int64
	BeforeS  string
	AfterS   string
	DiffS    string
	PctS     string
	Status   string
}

type htmlDiffData struct {
	Title          string
	Subtitle       string
	GeneratedAt    string
	HeaderTotalS   string
	MetaInfoS      string
	EntriesSumS    string
	MatchedS       string
	Warnings       []string
	BarChartSVG    template.HTML
	ModuleChartSVG template.HTML
	Rows           []htmlDiffRow
}

// RenderDiffHTML renders the standalone offline HTML diff report to w.
func RenderDiffHTML(w io.Writer, res *diff.Result) error {
	s := res.Summary
	subtitle := fmt.Sprintf("Group: %s | Before: %s | After: %s", s.GroupBy, filepath.Base(s.BeforeSource), filepath.Base(s.AfterSource))
	if s.BeforeServer != "" || s.AfterServer != "" {
		subtitle = fmt.Sprintf("Server: %s | %s", s.AfterServer, subtitle)
	}

	headerS := "n/a"
	if s.HasHeaderTotals {
		headerS = fmt.Sprintf("%s (%s -> %s)", signedComma(s.HeaderTotalDiff), humanize.Comma(s.BeforeHeaderTotal), humanize.Comma(s.AfterHeaderTotal))
	}
	metaS := "n/a"
	if s.HasMetaInfo {
		metaS = fmt.Sprintf("%s (%s -> %s)", signedComma(s.MetaInfoDiff), humanize.Comma(s.BeforeMetaInfo), humanize.Comma(s.AfterMetaInfo))
	}

	rows := make([]htmlDiffRow, len(res.Rows))
	for i, r := range res.Rows {
		rows[i] = htmlDiffRow{
			Filename: r.Filename,
			Module:   r.Module,
			Before:   r.Before,
			After:    r.After,
			Diff:     r.Diff,
			BeforeS:  humanize.Comma(r.Before),
			AfterS:   humanize.Comma(r.After),
			DiffS:    signedComma(r.Diff),
			PctS:     formatPct(r.Pct),
			Status:   r.Status,
		}
	}

	data := htmlDiffData{
		Title:          "memmondiff diff report",
		Subtitle:       subtitle,
		GeneratedAt:    time.Now().UTC().Format("2006-01-02 15:04:05 UTC"),
		HeaderTotalS:   headerS,
		MetaInfoS:      metaS,
		EntriesSumS:    fmt.Sprintf("%s (%s -> %s)", signedComma(s.EntriesSumDiff), humanize.Comma(s.BeforeEntriesSum), humanize.Comma(s.AfterEntriesSum)),
		MatchedS:       fmt.Sprintf("%d / %d", s.MatchedRows, s.TotalRows),
		Warnings:       s.Warnings,
		BarChartSVG:    template.HTML(buildDiffBarSVG(res.Rows)),
		ModuleChartSVG: template.HTML(buildModuleBarSVG(res.Rows)),
		Rows:           rows,
	}
	return diffHTMLTmpl.Execute(w, data)
}

type htmlTrendRow struct {
	Filename  string
	Module    string
	First     int64
	Last      int64
	NetDiff   int64
	Slope     float64
	R2        float64
	LeakScore float64
	FirstS    string
	LastS     string
	NetDiffS  string
	SlopeS    string
	R2S       string
	StepsS    string
	Monotonic bool
	MonoLabel string
	SparkSVG  template.HTML
}

type htmlTrendData struct {
	Title        string
	Subtitle     string
	GeneratedAt  string
	SnapshotsS   string
	NetGrowthS   string
	MonotonicS   string
	SitesS       string
	Warnings     []string
	TimelineSVG  template.HTML
	TopSeriesSVG template.HTML
	Rows         []htmlTrendRow
}

// RenderTrendHTML renders the standalone offline HTML trend report to w.
func RenderTrendHTML(w io.Writer, res *trend.Result) error {
	first := res.Snapshots[0]
	last := res.Snapshots[len(res.Snapshots)-1]
	netVal := res.NetEntriesSum
	netLabel := fmt.Sprintf("%s (entries sum)", signedComma(netVal))
	if res.HasHeaderTotals {
		netLabel = fmt.Sprintf("%s (header total)", signedComma(res.NetHeaderTotal))
	}

	rows := make([]htmlTrendRow, len(res.Rows))
	for i, r := range res.Rows {
		monoLabel := "no"
		if r.StrictlyMonotonic {
			monoLabel = "STRICT"
		} else if r.Monotonic {
			monoLabel = "YES"
		}
		slopeStr := fmt.Sprintf("%+.1f/step", r.SlopePerStep)
		if r.SlopePerSec != nil {
			slopeStr = fmt.Sprintf("%+.1f/s", *r.SlopePerSec)
		}
		rows[i] = htmlTrendRow{
			Filename:  r.Filename,
			Module:    r.Module,
			First:     r.First,
			Last:      r.Last,
			NetDiff:   r.NetDiff,
			Slope:     r.SlopePerStep,
			R2:        r.R2,
			LeakScore: r.LeakScore,
			FirstS:    humanize.Comma(r.First),
			LastS:     humanize.Comma(r.Last),
			NetDiffS:  signedComma(r.NetDiff),
			SlopeS:    slopeStr,
			R2S:       fmt.Sprintf("%.3f", r.R2),
			StepsS:    fmt.Sprintf("%d/%d", r.StepIncreases, r.Steps),
			Monotonic: r.Monotonic,
			MonoLabel: monoLabel,
			SparkSVG:  template.HTML(buildSparklineSVG(r.Values, r.Monotonic)),
		}
	}

	data := htmlTrendData{
		Title:        "memmondiff trend leak report",
		Subtitle:     fmt.Sprintf("Group: %s | %s -> %s", res.GroupBy, first.Label, last.Label),
		GeneratedAt:  time.Now().UTC().Format("2006-01-02 15:04:05 UTC"),
		SnapshotsS:   fmt.Sprintf("%d", res.TotalSnapshots),
		NetGrowthS:   netLabel,
		MonotonicS:   fmt.Sprintf("%d / %d", res.MonotonicCount, res.TotalSites),
		SitesS:       fmt.Sprintf("%d / %d", res.MatchedSites, res.TotalSites),
		Warnings:     res.Warnings,
		TimelineSVG:  template.HTML(buildTimelineSVG(res.Snapshots, res.HasHeaderTotals)),
		TopSeriesSVG: template.HTML(buildTopSeriesSVG(res.Snapshots, res.Rows)),
		Rows:         rows,
	}
	return trendHTMLTmpl.Execute(w, data)
}

func signedComma(n int64) string {
	if n > 0 {
		return "+" + humanize.Comma(n)
	}
	return humanize.Comma(n)
}

func buildDiffBarSVG(rows []store.DiffRow) string {
	if len(rows) == 0 {
		return `<svg viewBox="0 0 600 80" width="100%" height="80"><text x="20" y="45" fill="var(--muted)" font-size="13">No matching rows to plot.</text></svg>`
	}
	sorted := make([]store.DiffRow, len(rows))
	copy(sorted, rows)
	sort.Slice(sorted, func(i, j int) bool {
		ai, aj := math.Abs(float64(sorted[i].Diff)), math.Abs(float64(sorted[j].Diff))
		if ai != aj {
			return ai > aj
		}
		return sorted[i].Filename < sorted[j].Filename
	})
	if len(sorted) > 12 {
		sorted = sorted[:12]
	}

	maxAbs := 1.0
	for _, r := range sorted {
		if v := math.Abs(float64(r.Diff)); v > maxAbs {
			maxAbs = v
		}
	}

	rowH := 26
	padTop := 16
	height := padTop + len(sorted)*rowH + 16
	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 680 %d" width="100%%" role="img" aria-label="Top allocation changes">`, height)
	for i, r := range sorted {
		y := padTop + i*rowH
		label := r.Filename
		if len(label) > 36 {
			label = "..." + label[len(label)-33:]
		}
		barW := (math.Abs(float64(r.Diff)) / maxAbs) * 260.0
		if barW < 3 && r.Diff != 0 {
			barW = 3
		}
		color := "var(--accent)"
		if r.Diff > 0 {
			color = "var(--danger)"
		} else if r.Diff < 0 {
			color = "var(--ok)"
		}
		fmt.Fprintf(&b, `<text x="8" y="%d" font-size="11" font-family="ui-monospace,monospace" fill="var(--fg)">%s</text>`, y+15, html.EscapeString(label))
		fmt.Fprintf(&b, `<rect x="275" y="%d" width="%.1f" height="16" rx="3" fill="%s"/>`, y+3, barW, color)
		fmt.Fprintf(&b, `<text x="545" y="%d" font-size="11" font-family="ui-monospace,monospace" fill="var(--muted)">%s</text>`, y+15, html.EscapeString(signedComma(r.Diff)))
	}
	b.WriteString(`</svg>`)
	return b.String()
}

func buildModuleBarSVG(rows []store.DiffRow) string {
	type modStat struct {
		name string
		diff int64
	}
	sums := map[string]int64{}
	for _, r := range rows {
		sums[r.Module] += r.Diff
	}
	list := make([]modStat, 0, len(sums))
	for k, v := range sums {
		list = append(list, modStat{name: k, diff: v})
	}
	sort.Slice(list, func(i, j int) bool {
		ai, aj := math.Abs(float64(list[i].diff)), math.Abs(float64(list[j].diff))
		if ai != aj {
			return ai > aj
		}
		return list[i].name < list[j].name
	})
	if len(list) == 0 {
		return `<svg viewBox="0 0 500 80" width="100%" height="80"><text x="20" y="45" fill="var(--muted)" font-size="13">No modules.</text></svg>`
	}
	if len(list) > 10 {
		list = list[:10]
	}
	maxAbs := 1.0
	for _, m := range list {
		if v := math.Abs(float64(m.diff)); v > maxAbs {
			maxAbs = v
		}
	}
	rowH := 26
	height := 16 + len(list)*rowH + 16
	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 520 %d" width="100%%" role="img" aria-label="Diff by module">`, height)
	for i, m := range list {
		y := 16 + i*rowH
		barW := (math.Abs(float64(m.diff)) / maxAbs) * 240.0
		if barW < 3 && m.diff != 0 {
			barW = 3
		}
		color := "var(--danger)"
		if m.diff < 0 {
			color = "var(--ok)"
		} else if m.diff == 0 {
			color = "var(--muted)"
		}
		fmt.Fprintf(&b, `<text x="8" y="%d" font-size="11" font-family="ui-monospace,monospace" fill="var(--fg)">%s</text>`, y+15, html.EscapeString(m.name))
		fmt.Fprintf(&b, `<rect x="135" y="%d" width="%.1f" height="16" rx="3" fill="%s"/>`, y+3, barW, color)
		fmt.Fprintf(&b, `<text x="385" y="%d" font-size="11" font-family="ui-monospace,monospace" fill="var(--muted)">%s</text>`, y+15, html.EscapeString(signedComma(m.diff)))
	}
	b.WriteString(`</svg>`)
	return b.String()
}

func buildTimelineSVG(snaps []store.TrendSnapshot, hasHeader bool) string {
	if len(snaps) < 2 {
		return ""
	}
	vals := make([]int64, len(snaps))
	metaVals := make([]int64, len(snaps))
	minV, maxV := int64(math.MaxInt64), int64(0)
	for i, s := range snaps {
		v := s.EntriesSumBytes
		if hasHeader {
			v = s.HeaderTotalBytes
		}
		vals[i] = v
		metaVals[i] = s.MetaInfoBytes
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	if maxV == minV {
		maxV = minV + 1
	}

	w, h := 620.0, 210.0
	padL, padR, padT, padB := 78.0, 20.0, 20.0, 34.0
	plotW := w - padL - padR
	plotH := h - padT - padB

	var pts []string
	for i, v := range vals {
		x := padL + (float64(i)/float64(len(vals)-1))*plotW
		y := padT + (1.0-float64(v-minV)/float64(maxV-minV))*plotH
		pts = append(pts, fmt.Sprintf("%.1f,%.1f", x, y))
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 %.0f %.0f" width="100%%" role="img" aria-label="Total memory over snapshots">`, w, h)
	fmt.Fprintf(&b, `<line x1="%.0f" y1="%.0f" x2="%.0f" y2="%.0f" stroke="var(--border)" stroke-width="1"/>`, padL, padT+plotH, w-padR, padT+plotH)
	fmt.Fprintf(&b, `<line x1="%.0f" y1="%.0f" x2="%.0f" y2="%.0f" stroke="var(--border)" stroke-width="1"/>`, padL, padT, padL, padT+plotH)
	fmt.Fprintf(&b, `<text x="6" y="%.0f" font-size="10" font-family="ui-monospace,monospace" fill="var(--muted)">%s</text>`, padT+8, html.EscapeString(humanize.IBytes(uint64(maxV))))
	fmt.Fprintf(&b, `<text x="6" y="%.0f" font-size="10" font-family="ui-monospace,monospace" fill="var(--muted)">%s</text>`, padT+plotH, html.EscapeString(humanize.IBytes(uint64(minV))))
	fmt.Fprintf(&b, `<polyline fill="none" stroke="var(--accent)" stroke-width="2.5" points="%s"/>`, strings.Join(pts, " "))
	for i, v := range vals {
		x := padL + (float64(i)/float64(len(vals)-1))*plotW
		y := padT + (1.0-float64(v-minV)/float64(maxV-minV))*plotH
		fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="3.5" fill="var(--accent)"><title>%s: %s</title></circle>`, x, y, html.EscapeString(snaps[i].Label), html.EscapeString(humanize.Comma(v)))
	}
	fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" font-size="10" font-family="ui-monospace,monospace" fill="var(--muted)">%s</text>`, padL, h-10, html.EscapeString(snaps[0].Label))
	fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" text-anchor="end" font-size="10" font-family="ui-monospace,monospace" fill="var(--muted)">%s</text>`, w-padR, h-10, html.EscapeString(snaps[len(snaps)-1].Label))
	b.WriteString(`</svg>`)
	return b.String()
}

func buildTopSeriesSVG(snaps []store.TrendSnapshot, rows []store.TrendSeries) string {
	if len(rows) == 0 || len(snaps) < 2 {
		return `<svg viewBox="0 0 600 80" width="100%" height="80"><text x="20" y="45" fill="var(--muted)" font-size="13">No changing sites to plot.</text></svg>`
	}
	limit := 6
	if len(rows) < limit {
		limit = len(rows)
	}
	top := rows[:limit]
	minV, maxV := int64(math.MaxInt64), int64(0)
	for _, r := range top {
		for _, v := range r.Values {
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
		}
	}
	if maxV == minV {
		maxV = minV + 1
	}

	colors := []string{"#0f766e", "#d97706", "#dc2626", "#2563eb", "#7c3aed", "#059669"}
	w, h := 620.0, 210.0
	padL, padR, padT, padB := 78.0, 20.0, 20.0, 46.0
	plotW := w - padL - padR
	plotH := h - padT - padB

	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 %.0f %.0f" width="100%%" role="img" aria-label="Top growing allocation sites">`, w, h)
	fmt.Fprintf(&b, `<line x1="%.0f" y1="%.0f" x2="%.0f" y2="%.0f" stroke="var(--border)" stroke-width="1"/>`, padL, padT+plotH, w-padR, padT+plotH)
	fmt.Fprintf(&b, `<line x1="%.0f" y1="%.0f" x2="%.0f" y2="%.0f" stroke="var(--border)" stroke-width="1"/>`, padL, padT, padL, padT+plotH)
	fmt.Fprintf(&b, `<text x="6" y="%.0f" font-size="10" font-family="ui-monospace,monospace" fill="var(--muted)">%s</text>`, padT+8, html.EscapeString(humanize.IBytes(uint64(maxV))))
	fmt.Fprintf(&b, `<text x="6" y="%.0f" font-size="10" font-family="ui-monospace,monospace" fill="var(--muted)">%s</text>`, padT+plotH, html.EscapeString(humanize.IBytes(uint64(minV))))

	for sIdx, r := range top {
		c := colors[sIdx%len(colors)]
		var pts []string
		for i, v := range r.Values {
			x := padL + (float64(i)/float64(len(r.Values)-1))*plotW
			y := padT + (1.0-float64(v-minV)/float64(maxV-minV))*plotH
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", x, y))
		}
		fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="2" points="%s"><title>%s</title></polyline>`, c, strings.Join(pts, " "), html.EscapeString(r.Filename))
		lx := padL + float64(sIdx%3)*180.0
		ly := h - 22.0 + float64(sIdx/3)*14.0
		lbl := r.Filename
		if len(lbl) > 22 {
			lbl = "..." + lbl[len(lbl)-19:]
		}
		fmt.Fprintf(&b, `<rect x="%.0f" y="%.0f" width="10" height="3" fill="%s"/>`, lx, ly-4, c)
		fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" font-size="10" font-family="ui-monospace,monospace" fill="var(--muted)">%s</text>`, lx+14, ly, html.EscapeString(lbl))
	}
	b.WriteString(`</svg>`)
	return b.String()
}

func buildSparklineSVG(values []int64, monotonic bool) string {
	if len(values) < 2 {
		return ""
	}
	minV, maxV := values[0], values[0]
	for _, v := range values[1:] {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	w, h := 84.0, 20.0
	var pts []string
	for i, v := range values {
		x := 2.0 + (float64(i)/float64(len(values)-1))*(w-4.0)
		y := h / 2.0
		if maxV > minV {
			y = 2.0 + (1.0-float64(v-minV)/float64(maxV-minV))*(h-4.0)
		}
		pts = append(pts, fmt.Sprintf("%.1f,%.1f", x, y))
	}
	stroke := "var(--muted)"
	if monotonic {
		stroke = "var(--danger)"
	} else if values[len(values)-1] > values[0] {
		stroke = "var(--accent)"
	}
	return fmt.Sprintf(`<svg viewBox="0 0 %.0f %.0f" width="84" height="20"><polyline fill="none" stroke="%s" stroke-width="1.8" points="%s"/></svg>`,
		w, h, stroke, strings.Join(pts, " "))
}

const sharedHTMLCSS = `
:root {
  --bg: #ffffff; --surface: #f8fafc; --fg: #0f172a; --muted: #64748b;
  --border: #e2e8f0; --accent: #0f766e; --danger: #dc2626; --ok: #16a34a; --warn: #d97706;
}
[data-theme="dark"] {
  --bg: #0d1117; --surface: #161b22; --fg: #f0f6fc; --muted: #8b949e;
  --border: #30363d; --accent: #2dd4bf; --danger: #f87171; --ok: #4ade80; --warn: #fbbf24;
}
* { box-sizing: border-box; }
body { margin: 0; padding: 24px; background: var(--bg); color: var(--fg); font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; line-height: 1.45; }
.wrap { max-width: 1240px; margin: 0 auto; }
header { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; margin-bottom: 20px; border-bottom: 1px solid var(--border); padding-bottom: 16px; }
h1 { margin: 0 0 6px 0; font-size: 24px; }
.sub { color: var(--muted); font-size: 13px; font-family: ui-monospace, monospace; }
button.theme { background: var(--surface); color: var(--fg); border: 1px solid var(--border); border-radius: 6px; padding: 6px 12px; cursor: pointer; font-size: 13px; }
.kpis { display: grid; grid-template-columns: repeat(auto-fit, minmax(210px, 1fr)); gap: 12px; margin-bottom: 18px; }
.card { background: var(--surface); border: 1px solid var(--border); border-radius: 8px; padding: 12px 14px; }
.card .k { font-size: 12px; color: var(--muted); text-transform: uppercase; letter-spacing: 0.04em; }
.card .v { font-size: 17px; font-weight: 600; font-family: ui-monospace, monospace; margin-top: 4px; }
.warn { background: color-mix(in srgb, var(--warn) 12%, transparent); border: 1px solid var(--warn); border-radius: 8px; padding: 10px 14px; margin-bottom: 16px; font-size: 13px; }
.charts { display: grid; grid-template-columns: repeat(auto-fit, minmax(420px, 1fr)); gap: 14px; margin-bottom: 18px; }
.panel { background: var(--surface); border: 1px solid var(--border); border-radius: 8px; padding: 12px 14px; }
.panel h2 { margin: 0 0 10px 0; font-size: 14px; color: var(--muted); font-weight: 600; }
.controls { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; margin-bottom: 12px; }
input[type="search"] { padding: 7px 10px; border: 1px solid var(--border); border-radius: 6px; background: var(--surface); color: var(--fg); min-width: 260px; font-size: 13px; }
.pill { border: 1px solid var(--border); background: var(--surface); color: var(--fg); border-radius: 999px; padding: 4px 10px; font-size: 12px; cursor: pointer; }
.pill.active { border-color: var(--accent); color: var(--accent); font-weight: 600; }
table { width: 100%; border-collapse: collapse; font-size: 13px; }
th, td { text-align: left; padding: 8px 10px; border-bottom: 1px solid var(--border); }
th { cursor: pointer; user-select: none; color: var(--muted); font-weight: 600; position: sticky; top: 0; background: var(--bg); }
td.num, th.num { text-align: right; font-family: ui-monospace, monospace; }
td.mono { font-family: ui-monospace, monospace; }
.pos { color: var(--danger); }
.neg { color: var(--ok); }
.badge { display: inline-block; padding: 1px 7px; border-radius: 999px; font-size: 11px; border: 1px solid var(--border); }
.badge.yes { border-color: var(--warn); color: var(--warn); font-weight: 600; }
`

const sharedThemeJS = `
(function() {
  const root = document.documentElement;
  if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) {
    root.setAttribute('data-theme', 'dark');
  }
  document.getElementById('theme-toggle').addEventListener('click', function() {
    root.setAttribute('data-theme', root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark');
  });
})();
`

var diffHTMLTmpl = template.Must(template.New("diff").Parse(`<!DOCTYPE html>
<html lang="en" data-theme="light">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>` + sharedHTMLCSS + `</style>
</head>
<body>
<div class="wrap">
  <header>
    <div>
      <h1>{{.Title}}</h1>
      <div class="sub">{{.Subtitle}} · Generated {{.GeneratedAt}}</div>
    </div>
    <button id="theme-toggle" class="theme" type="button">Toggle Theme</button>
  </header>
  {{if .Warnings}}<div class="warn">{{range .Warnings}}<div>{{.}}</div>{{end}}</div>{{end}}
  <div class="kpis">
    <div class="card"><div class="k">Header Total Diff</div><div class="v">{{.HeaderTotalS}}</div></div>
    <div class="card"><div class="k">Meta Info Diff</div><div class="v">{{.MetaInfoS}}</div></div>
    <div class="card"><div class="k">Entries Sum Diff</div><div class="v">{{.EntriesSumS}}</div></div>
    <div class="card"><div class="k">Matched / Total Rows</div><div class="v">{{.MatchedS}}</div></div>
  </div>
  <div class="charts">
    <div class="panel"><h2>Top Allocation Changes</h2>{{.BarChartSVG}}</div>
    <div class="panel"><h2>Diff by Module</h2>{{.ModuleChartSVG}}</div>
  </div>
  <div class="controls">
    <input id="q" type="search" placeholder="Filter by site or module...">
    <button class="pill active" data-status="all" type="button">All</button>
    <button class="pill" data-status="new" type="button">new</button>
    <button class="pill" data-status="grown" type="button">grown</button>
    <button class="pill" data-status="shrunk" type="button">shrunk</button>
    <button class="pill" data-status="removed" type="button">removed</button>
    <button class="pill" data-status="unchanged" type="button">unchanged</button>
  </div>
  <table id="tbl">
    <thead>
      <tr>
        <th data-col="0" data-type="str">Site / Key</th>
        <th data-col="1" data-type="str">Module</th>
        <th class="num" data-col="2" data-type="num">Diff (Bytes)</th>
        <th class="num" data-col="3" data-type="num">After</th>
        <th class="num" data-col="4" data-type="num">Before</th>
        <th class="num" data-col="5" data-type="str">Change</th>
        <th data-col="6" data-type="str">Status</th>
      </tr>
    </thead>
    <tbody>
      {{range .Rows}}
      <tr data-status="{{.Status}}">
        <td class="mono">{{.Filename}}</td>
        <td class="mono">{{.Module}}</td>
        <td class="num {{if gt .Diff 0}}pos{{else if lt .Diff 0}}neg{{end}}" data-val="{{.Diff}}">{{.DiffS}}</td>
        <td class="num" data-val="{{.After}}">{{.AfterS}}</td>
        <td class="num" data-val="{{.Before}}">{{.BeforeS}}</td>
        <td class="num">{{.PctS}}</td>
        <td><span class="badge">{{.Status}}</span></td>
      </tr>
      {{end}}
    </tbody>
  </table>
</div>
<script>` + sharedThemeJS + `
(function() {
  const q = document.getElementById('q');
  const tbl = document.getElementById('tbl');
  const tbody = tbl.querySelector('tbody');
  let activeStatus = 'all';
  function filterRows() {
    const term = q.value.toLowerCase();
    for (const tr of tbody.rows) {
      const txt = tr.cells[0].textContent.toLowerCase() + ' ' + tr.cells[1].textContent.toLowerCase();
      const st = tr.getAttribute('data-status');
      const ok = txt.includes(term) && (activeStatus === 'all' || st === activeStatus);
      tr.style.display = ok ? '' : 'none';
    }
  }
  q.addEventListener('input', filterRows);
  document.querySelectorAll('.pill').forEach(btn => {
    btn.addEventListener('click', () => {
      document.querySelectorAll('.pill').forEach(b => b.classList.remove('active'));
      btn.classList.add('active');
      activeStatus = btn.getAttribute('data-status');
      filterRows();
    });
  });
  let sortDir = {};
  tbl.querySelectorAll('th').forEach(th => {
    th.addEventListener('click', () => {
      const col = Number(th.getAttribute('data-col'));
      const typ = th.getAttribute('data-type');
      sortDir[col] = !sortDir[col];
      const rows = Array.from(tbody.rows);
      rows.sort((a, b) => {
        const va = typ === 'num' ? Number(a.cells[col].getAttribute('data-val') || 0) : a.cells[col].textContent;
        const vb = typ === 'num' ? Number(b.cells[col].getAttribute('data-val') || 0) : b.cells[col].textContent;
        if (va < vb) return sortDir[col] ? -1 : 1;
        if (va > vb) return sortDir[col] ? 1 : -1;
        return 0;
      });
      rows.forEach(r => tbody.appendChild(r));
    });
  });
})();
</script>
</body>
</html>
`))

var trendHTMLTmpl = template.Must(template.New("trend").Parse(`<!DOCTYPE html>
<html lang="en" data-theme="light">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>` + sharedHTMLCSS + `</style>
</head>
<body>
<div class="wrap">
  <header>
    <div>
      <h1>{{.Title}}</h1>
      <div class="sub">{{.Subtitle}} · Generated {{.GeneratedAt}}</div>
    </div>
    <button id="theme-toggle" class="theme" type="button">Toggle Theme</button>
  </header>
  {{if .Warnings}}<div class="warn">{{range .Warnings}}<div>{{.}}</div>{{end}}</div>{{end}}
  <div class="kpis">
    <div class="card"><div class="k">Snapshots</div><div class="v">{{.SnapshotsS}}</div></div>
    <div class="card"><div class="k">Net Memory Growth</div><div class="v">{{.NetGrowthS}}</div></div>
    <div class="card"><div class="k">Monotonic Suspects</div><div class="v">{{.MonotonicS}}</div></div>
    <div class="card"><div class="k">Matched / Total Sites</div><div class="v">{{.SitesS}}</div></div>
  </div>
  <div class="charts">
    <div class="panel"><h2>Total Memory Timeline</h2>{{.TimelineSVG}}</div>
    <div class="panel"><h2>Top Growing Sites</h2>{{.TopSeriesSVG}}</div>
  </div>
  <div class="controls">
    <input id="q" type="search" placeholder="Filter by site or module...">
    <label><input id="mono-only" type="checkbox"> Monotonic only</label>
  </div>
  <table id="tbl">
    <thead>
      <tr>
        <th data-col="0" data-type="str">Site / Key</th>
        <th data-col="1" data-type="str">Module</th>
        <th class="num" data-col="2" data-type="num">First</th>
        <th class="num" data-col="3" data-type="num">Last</th>
        <th class="num" data-col="4" data-type="num">Net Diff</th>
        <th class="num" data-col="5" data-type="num">Slope</th>
        <th class="num" data-col="6" data-type="num">R2</th>
        <th class="num" data-col="7" data-type="str">Inc/Steps</th>
        <th data-col="8" data-type="str">Mono</th>
        <th>Trend</th>
      </tr>
    </thead>
    <tbody>
      {{range .Rows}}
      <tr data-mono="{{.Monotonic}}">
        <td class="mono">{{.Filename}}</td>
        <td class="mono">{{.Module}}</td>
        <td class="num" data-val="{{.First}}">{{.FirstS}}</td>
        <td class="num" data-val="{{.Last}}">{{.LastS}}</td>
        <td class="num {{if gt .NetDiff 0}}pos{{else if lt .NetDiff 0}}neg{{end}}" data-val="{{.NetDiff}}">{{.NetDiffS}}</td>
        <td class="num" data-val="{{.Slope}}">{{.SlopeS}}</td>
        <td class="num" data-val="{{.R2}}">{{.R2S}}</td>
        <td class="num">{{.StepsS}}</td>
        <td><span class="badge {{if .Monotonic}}yes{{end}}">{{.MonoLabel}}</span></td>
        <td>{{.SparkSVG}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
</div>
<script>` + sharedThemeJS + `
(function() {
  const q = document.getElementById('q');
  const mono = document.getElementById('mono-only');
  const tbl = document.getElementById('tbl');
  const tbody = tbl.querySelector('tbody');
  function filterRows() {
    const term = q.value.toLowerCase();
    const onlyM = mono.checked;
    for (const tr of tbody.rows) {
      const txt = tr.cells[0].textContent.toLowerCase() + ' ' + tr.cells[1].textContent.toLowerCase();
      const isM = tr.getAttribute('data-mono') === 'true';
      tr.style.display = (txt.includes(term) && (!onlyM || isM)) ? '' : 'none';
    }
  }
  q.addEventListener('input', filterRows);
  mono.addEventListener('change', filterRows);
  let sortDir = {};
  tbl.querySelectorAll('th[data-col]').forEach(th => {
    th.addEventListener('click', () => {
      const col = Number(th.getAttribute('data-col'));
      const typ = th.getAttribute('data-type');
      sortDir[col] = !sortDir[col];
      const rows = Array.from(tbody.rows);
      rows.sort((a, b) => {
        const va = typ === 'num' ? Number(a.cells[col].getAttribute('data-val') || 0) : a.cells[col].textContent;
        const vb = typ === 'num' ? Number(b.cells[col].getAttribute('data-val') || 0) : b.cells[col].textContent;
        if (va < vb) return sortDir[col] ? -1 : 1;
        if (va > vb) return sortDir[col] ? 1 : -1;
        return 0;
      });
      rows.forEach(r => tbody.appendChild(r));
    });
  });
})();
</script>
</body>
</html>
`))
