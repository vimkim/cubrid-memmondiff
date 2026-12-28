package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/vimkim/cubrid-memmondiff/internal/collect"
	"github.com/vimkim/cubrid-memmondiff/internal/diff"
	"github.com/vimkim/cubrid-memmondiff/internal/output"
	"github.com/vimkim/cubrid-memmondiff/internal/parser"
	"github.com/vimkim/cubrid-memmondiff/internal/trend"
)

const (
	ExitSuccess   = 0
	ExitDomain    = 1
	ExitUsage     = 2
	ExitInterrupt = 130
)

type usageError struct {
	code string
	msg  string
	fix  string
}

func (e *usageError) Error() string { return e.msg }

type domainError struct {
	code      string
	msg       string
	fix       string
	transient bool
}

func (e *domainError) Error() string { return e.msg }

type globalOpts struct {
	format      string
	asJSON      bool
	asPlain     bool
	color       string
	noColor     bool
	quiet       bool
	verbose     bool
	showVersion bool
}

// Execute runs the memmondiff CLI and returns a semantic exit code.
func Execute(version string, args []string, stdout, stderr io.Writer, stdoutIsTTY bool) int {
	g := &globalOpts{
		format: "table",
		color:  "auto",
	}

	rootCmd := &cobra.Command{
		Use:   "memmondiff",
		Short: "Analyze and diff CUBRID memmon memory snapshots",
		Long: `memmondiff compares CUBRID memmon snapshots, detects monotonic memory leak
trends across multiple dumps, and collects periodic memmon snapshots.

Exit codes:
  0   Success
  1   Runtime or domain failure (file error, invalid dump, SQL error)
  2   Invalid CLI usage or flags
  130 Interrupted (SIGINT / SIGTERM)`,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if g.showVersion {
				return printVersion(stdout, version, g, stdoutIsTTY)
			}
			return cmd.Help()
		},
	}

	rootCmd.SetOut(stdout)
	rootCmd.SetErr(stderr)
	rootCmd.SetArgs(args)

	pf := rootCmd.PersistentFlags()
	pf.StringVar(&g.format, "format", "table", "Output format (table, plain, json, csv, tsv)")
	pf.BoolVar(&g.asJSON, "json", false, "Shorthand for --format json")
	pf.BoolVar(&g.asPlain, "plain", false, "Shorthand for --format plain")
	pf.StringVar(&g.color, "color", "auto", "Color output (auto, always, never)")
	pf.BoolVar(&g.noColor, "no-color", false, "Disable ANSI colors")
	pf.BoolVarP(&g.quiet, "quiet", "q", false, "Suppress summary headers and diagnostics")
	pf.BoolVarP(&g.verbose, "verbose", "v", false, "Include executed SQL and extra diagnostics")
	rootCmd.Flags().BoolVar(&g.showVersion, "version", false, "Print version")

	rootCmd.AddCommand(
		newDiffCmd(g, stdout, stderr, stdoutIsTTY),
		newTrendCmd(g, stdout, stderr, stdoutIsTTY),
		newCollectCmd(g, stdout, stderr, stdoutIsTTY),
		newVersionCmd(version, g, stdout, stdoutIsTTY),
	)

	err := rootCmd.Execute()
	if err == nil {
		return ExitSuccess
	}

	mode := resolveMode(g, stdoutIsTTY, false, false)

	var ue *usageError
	if errors.As(err, &ue) {
		output.WriteError(stderr, mode, ue.code, ue.msg, ue.fix, false)
		return ExitUsage
	}

	var de *domainError
	if errors.As(err, &de) {
		output.WriteError(stderr, mode, de.code, de.msg, de.fix, de.transient)
		return ExitDomain
	}

	if errors.Is(err, context.Canceled) {
		output.WriteError(stderr, mode, "INTERRUPTED", "Operation interrupted", "", false)
		return ExitInterrupt
	}

	// Fallback for Cobra flag/arg parsing errors.
	output.WriteError(stderr, mode, "INVALID_USAGE", err.Error(), "Run `memmondiff --help` for valid flags and subcommands.", false)
	return ExitUsage
}

func resolveMode(g *globalOpts, stdoutIsTTY, pretty, human bool) output.Mode {
	fmtName := strings.ToLower(strings.TrimSpace(g.format))
	if g.asJSON {
		fmtName = "json"
	} else if g.asPlain {
		fmtName = "plain"
	}
	if fmtName == "" {
		fmtName = "table"
	}

	return output.Mode{
		Format:      fmtName,
		UseColor:    shouldUseColor(fmtName, g.color, g.noColor, stdoutIsTTY),
		PrettyPrint: pretty,
		Human:       human,
		Quiet:       g.quiet,
		Verbose:     g.verbose,
	}
}

func validateGlobalFormat(g *globalOpts) (string, error) {
	if g.asJSON && g.asPlain {
		return "", &usageError{
			code: "CONFLICTING_FLAGS",
			msg:  "--json and --plain cannot both be set",
			fix:  "Choose either --json or --plain.",
		}
	}
	f := g.format
	if g.asJSON {
		f = "json"
	} else if g.asPlain {
		f = "plain"
	}
	norm, err := output.ValidateFormat(f)
	if err != nil {
		return "", &usageError{code: "INVALID_FORMAT", msg: err.Error(), fix: "Use one of: table, plain, json, csv, tsv."}
	}
	return norm, nil
}

func shouldUseColor(formatName, colorOpt string, noColorFlag, stdoutIsTTY bool) bool {
	if formatName != "table" || noColorFlag {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(colorOpt)) {
	case "never":
		return false
	case "always":
		return true
	}
	if fc, ok := os.LookupEnv("FORCE_COLOR"); ok {
		switch strings.ToLower(strings.TrimSpace(fc)) {
		case "", "1", "2", "3", "true":
			return true
		default:
			return false
		}
	}
	if nc := os.Getenv("NO_COLOR"); nc != "" {
		return false
	}
	if _, ok := os.LookupEnv("NODE_DISABLE_COLORS"); ok {
		return false
	}
	if strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return false
	}
	return stdoutIsTTY
}

func newDiffCmd(g *globalOpts, stdout, stderr io.Writer, stdoutIsTTY bool) *cobra.Command {
	var (
		groupBy     string
		changed     bool
		growing     bool
		shrinking   bool
		minDiff     int64
		hasMinDiff  bool
		excludeNew  bool
		module      string
		match       string
		sortBy      string
		top         int
		human       bool
		prettyPrint bool
		sqlFilter   string
		rawQuery    string
		htmlOut     string
	)

	cmd := &cobra.Command{
		Use:   "diff [flags] <before_file> <after_file>",
		Short: "Compare two CUBRID memmon snapshots",
		Example: `  memmondiff diff before.memmon after.memmon
  memmondiff diff --group-by module --changed --human before.memmon after.memmon
  memmondiff diff --sql "diff >= 1000000" --html diff.html before.memmon after.memmon`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 2 {
				return &usageError{
					code: "INVALID_ARGS",
					msg:  fmt.Sprintf("diff requires exactly 2 file arguments (got %d)", len(args)),
					fix:  "Usage: memmondiff diff [flags] <before_file> <after_file>",
				}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := validateGlobalFormat(g); err != nil {
				return err
			}
			if cmd.Flags().Changed("min-diff") {
				hasMinDiff = true
			}
			gb, err := diff.ValidateGroupBy(groupBy)
			if err != nil {
				return &usageError{code: "INVALID_GROUP_BY", msg: err.Error(), fix: "Use --group-by site, file, or module."}
			}

			before, err := parser.ParseFile(args[0])
			if err != nil {
				return &domainError{code: "PARSE_BEFORE_FAILED", msg: fmt.Sprintf("reading before file: %v", err), fix: "Check the file path and ensure it contains cubrid memmon output."}
			}
			after, err := parser.ParseFile(args[1])
			if err != nil {
				return &domainError{code: "PARSE_AFTER_FAILED", msg: fmt.Sprintf("reading after file: %v", err), fix: "Check the file path and ensure it contains cubrid memmon output."}
			}

			var minPtr *int64
			if hasMinDiff {
				minPtr = &minDiff
			}
			opts := diff.Options{
				GroupBy:       gb,
				ChangedOnly:   changed,
				GrowingOnly:   growing,
				ShrinkingOnly: shrinking,
				ExcludeNew:    excludeNew,
				MinDiff:       minPtr,
				ModuleFilter:  module,
				MatchFilter:   match,
				SortBy:        sortBy,
				SQLFilter:     sqlFilter,
				RawQuery:      rawQuery,
				Top:           top,
			}
			res, err := diff.Compare(before, after, opts)
			if err != nil {
				if strings.HasPrefix(err.Error(), "invalid --") || strings.Contains(err.Error(), "cannot both be set") {
					return &usageError{code: "INVALID_FLAG", msg: err.Error()}
				}
				return &domainError{code: "DIFF_QUERY_FAILED", msg: err.Error(), fix: "Verify SQL syntax against the `entries` table schema."}
			}

			mode := resolveMode(g, stdoutIsTTY, prettyPrint, human)
			if htmlOut != "" {
				if err := output.WriteDiffHTML(htmlOut, res); err != nil {
					return &domainError{code: "HTML_WRITE_FAILED", msg: fmt.Sprintf("writing HTML report: %v", err)}
				}
				if !mode.Quiet && mode.Format != "json" {
					fmt.Fprintf(stderr, "Wrote HTML report: %s\n", htmlOut)
				}
			}

			return output.RenderDiff(stdout, stderr, res, mode)
		},
	}

	f := cmd.Flags()
	f.StringVar(&groupBy, "group-by", "site", "Aggregation level (site, file, module)")
	f.BoolVar(&changed, "changed", false, "Only show entries with non-zero diff")
	f.BoolVar(&growing, "growing", false, "Only show entries with positive diff")
	f.BoolVar(&shrinking, "shrinking", false, "Only show entries with negative diff")
	f.Int64Var(&minDiff, "min-diff", 0, "Minimum byte diff to include")
	f.BoolVar(&excludeNew, "exclude-new", false, "Exclude entries absent from before snapshot")
	f.StringVar(&module, "module", "", "Filter to a specific module (e.g., storage, query)")
	f.StringVar(&match, "match", "", "Filter entries whose name contains substring")
	f.StringVar(&sortBy, "sort", "diff", "Sort order (diff, abs-diff, after, before, filename)")
	f.IntVar(&top, "top", 0, "Limit output to top N rows (0 = unlimited)")
	f.BoolVar(&human, "human", false, "Format byte sizes with IEC units (KiB, MiB, GiB)")
	f.BoolVar(&prettyPrint, "pretty-print", false, "Format integers with comma separators")
	f.StringVar(&sqlFilter, "sql", "", "SQL WHERE clause over `entries` table")
	f.StringVar(&rawQuery, "raw-query", "", "Execute raw SQL SELECT against `entries` / `summary`")
	f.StringVar(&htmlOut, "html", "", "Write standalone offline HTML report to path")

	return cmd
}

func newTrendCmd(g *globalOpts, stdout, stderr io.Writer, stdoutIsTTY bool) *cobra.Command {
	var (
		groupBy      string
		includeAll   bool
		monotonic    bool
		strictMono   bool
		minGrowth    int64
		hasMinGrowth bool
		minR2        float64
		hasMinR2     bool
		module       string
		match        string
		sortBy       string
		top          int
		human        bool
		prettyPrint  bool
		sqlFilter    string
		rawQuery     string
		htmlOut      string
	)

	cmd := &cobra.Command{
		Use:   "trend [flags] <snapshot_or_dir> [snapshot...]",
		Short: "Analyze memory leak trends across multiple memmon snapshots",
		Example: `  memmondiff trend ./memmon_demodb/
  memmondiff trend --monotonic --min-growth 65536 --html leak.html mm_*.memmon
  memmondiff trend --raw-query "SELECT filename, net_diff, r2 FROM trends WHERE monotonic=1" ./memmon_demodb/`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) < 1 {
				return &usageError{
					code: "INVALID_ARGS",
					msg:  "trend requires at least 1 directory or 2 snapshot files",
					fix:  "Usage: memmondiff trend [flags] <dir | file1 file2 ...>",
				}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := validateGlobalFormat(g); err != nil {
				return err
			}
			if cmd.Flags().Changed("min-growth") {
				hasMinGrowth = true
			}
			if cmd.Flags().Changed("min-r2") {
				hasMinR2 = true
			}
			gb, err := diff.ValidateGroupBy(groupBy)
			if err != nil {
				return &usageError{code: "INVALID_GROUP_BY", msg: err.Error(), fix: "Use --group-by site, file, or module."}
			}

			snaps, err := trend.LoadSnapshots(args)
			if err != nil {
				return &domainError{code: "LOAD_SNAPSHOTS_FAILED", msg: err.Error(), fix: "Provide a directory containing >=2 memmon dumps or >=2 file paths."}
			}

			var minGrowthPtr *int64
			if hasMinGrowth {
				minGrowthPtr = &minGrowth
			}
			var minR2Ptr *float64
			if hasMinR2 {
				minR2Ptr = &minR2
			}
			res, err := trend.Analyze(snaps, trend.Options{
				GroupBy:             gb,
				IncludeAll:          includeAll,
				MonotonicOnly:       monotonic,
				StrictMonotonicOnly: strictMono,
				MinGrowth:           minGrowthPtr,
				MinR2:               minR2Ptr,
				ModuleFilter:        module,
				MatchFilter:         match,
				SortBy:              sortBy,
				SQLFilter:           sqlFilter,
				RawQuery:            rawQuery,
				Top:                 top,
			})
			if err != nil {
				if strings.HasPrefix(err.Error(), "invalid --") {
					return &usageError{code: "INVALID_FLAG", msg: err.Error()}
				}
				return &domainError{code: "TREND_QUERY_FAILED", msg: err.Error(), fix: "Verify SQL syntax against `trends`, `snapshots`, and `samples`."}
			}

			mode := resolveMode(g, stdoutIsTTY, prettyPrint, human)
			if htmlOut != "" {
				if err := output.WriteTrendHTML(htmlOut, res); err != nil {
					return &domainError{code: "HTML_WRITE_FAILED", msg: fmt.Sprintf("writing HTML report: %v", err)}
				}
				if !mode.Quiet && mode.Format != "json" {
					fmt.Fprintf(stderr, "Wrote HTML report: %s\n", htmlOut)
				}
			}
			return output.RenderTrend(stdout, stderr, res, mode)
		},
	}

	f := cmd.Flags()
	f.StringVar(&groupBy, "group-by", "site", "Aggregation level (site, file, module)")
	f.BoolVar(&includeAll, "all", false, "Include static sites with zero change across all snapshots")
	f.BoolVar(&monotonic, "monotonic", false, "Only show sites that never shrank and grew overall")
	f.BoolVar(&strictMono, "strict-monotonic", false, "Only show sites that grew on every single step")
	f.Int64Var(&minGrowth, "min-growth", 0, "Minimum net byte growth from first to last snapshot")
	f.Float64Var(&minR2, "min-r2", 0, "Minimum linear regression R^2 (0.0 to 1.0)")
	f.StringVar(&module, "module", "", "Filter to a specific module")
	f.StringVar(&match, "match", "", "Filter sites whose name contains substring")
	f.StringVar(&sortBy, "sort", "net-diff", "Sort order (net-diff, leak-score, slope, r2, last, filename)")
	f.IntVar(&top, "top", 0, "Limit output to top N rows (0 = unlimited)")
	f.BoolVar(&human, "human", false, "Format byte sizes with IEC units")
	f.BoolVar(&prettyPrint, "pretty-print", false, "Format integers with comma separators")
	f.StringVar(&sqlFilter, "sql", "", "SQL WHERE clause over `trends` table")
	f.StringVar(&rawQuery, "raw-query", "", "Execute raw SQL SELECT against `trends` / `snapshots` / `samples`")
	f.StringVar(&htmlOut, "html", "", "Write standalone offline HTML leak report to path")

	return cmd
}

func newCollectCmd(g *globalOpts, stdout, stderr io.Writer, stdoutIsTTY bool) *cobra.Command {
	var (
		dbName       string
		interval     time.Duration
		count        int
		duration     time.Duration
		outDir       string
		cubridBin    string
		passwordFile string
		customCmd    string
		timeout      time.Duration
		analyze      bool
		htmlOut      string
		dryRun       bool
		failFast     bool
	)

	cmd := &cobra.Command{
		Use:   "collect [flags] [db_name]",
		Short: "Periodically collect cubrid memmon snapshots",
		Example: `  memmondiff collect --db demodb --interval 30s --count 10 --out ./snaps --analyze
  memmondiff collect --db demodb --interval 1m --duration 30m --html report.html`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 1 {
				return &usageError{
					code: "INVALID_ARGS",
					msg:  fmt.Sprintf("collect accepts at most 1 positional database name (got %d)", len(args)),
					fix:  "Usage: memmondiff collect --db <name> [flags]",
				}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := validateGlobalFormat(g); err != nil {
				return err
			}
			if dbName == "" && len(args) == 1 {
				dbName = args[0]
			}
			if dbName == "" {
				return &usageError{
					code: "MISSING_DB",
					msg:  "database name is required via --db or positional argument",
					fix:  "Pass --db <database_name>.",
				}
			}
			if count == 0 && duration == 0 && !dryRun {
				// Allow infinite collection until Ctrl-C, just validate interval.
			}

			mode := resolveMode(g, stdoutIsTTY, false, false)

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			cfg := collect.Config{
				DBName:       dbName,
				OutDir:       outDir,
				CubridBin:    cubridBin,
				PasswordFile: passwordFile,
				CustomCmd:    customCmd,
				Interval:     interval,
				Duration:     duration,
				Timeout:      timeout,
				Count:        count,
				DryRun:       dryRun,
				FailFast:     failFast,
				OnTick: func(ev collect.TickEvent) {
					if mode.Quiet || mode.Format == "json" {
						return
					}
					if ev.Error != "" {
						fmt.Fprintf(stderr, "[%04d] %s ERROR: %s\n", ev.Index, ev.Timestamp.Format("15:04:05Z"), ev.Error)
						return
					}
					if ev.TopGrower != "" && ev.TopDelta > 0 {
						fmt.Fprintf(stderr, "[%04d] %s saved %s (total=%d, delta=%+d, top=%s %+d)\n",
							ev.Index, ev.Timestamp.Format("15:04:05Z"), ev.File, ev.TotalBytes, ev.DeltaPrev, ev.TopGrower, ev.TopDelta)
						return
					}
					fmt.Fprintf(stderr, "[%04d] %s saved %s (total=%d, delta=%+d)\n",
						ev.Index, ev.Timestamp.Format("15:04:05Z"), ev.File, ev.TotalBytes, ev.DeltaPrev)
				},
			}

			res, err := collect.Run(ctx, cfg)
			if err != nil {
				if errors.Is(err, context.Canceled) && res != nil && res.Succeeded > 0 {
					// Graceful interruption after capturing snapshots: still emit result/analysis, then return 130 only if 0 snapshots.
				} else if errors.Is(err, context.Canceled) {
					return err
				} else {
					return &domainError{code: "COLLECT_FAILED", msg: err.Error(), fix: "Verify database status, enable_memory_monitoring=y, and --cubrid-bin."}
				}
			}

			if err := output.RenderCollect(stdout, res, mode); err != nil {
				return &domainError{code: "OUTPUT_FAILED", msg: err.Error()}
			}

			if (analyze || htmlOut != "") && len(res.Files) >= 2 {
				snaps, loadErr := trend.LoadSnapshots(res.Files)
				if loadErr != nil {
					return &domainError{code: "ANALYZE_FAILED", msg: loadErr.Error()}
				}
				tRes, tErr := trend.Analyze(snaps, trend.Options{GroupBy: diff.GroupSite, SortBy: "leak-score"})
				if tErr != nil {
					return &domainError{code: "ANALYZE_FAILED", msg: tErr.Error()}
				}
				if htmlOut != "" {
					if wErr := output.WriteTrendHTML(htmlOut, tRes); wErr != nil {
						return &domainError{code: "HTML_WRITE_FAILED", msg: wErr.Error()}
					}
					if !mode.Quiet && mode.Format != "json" {
						fmt.Fprintf(stderr, "Wrote HTML report: %s\n", htmlOut)
					}
				}
				if analyze && mode.Format != "json" {
					fmt.Fprintln(stdout)
					return output.RenderTrend(stdout, stderr, tRes, mode)
				}
			}
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&dbName, "db", "", "Target CUBRID database name")
	f.DurationVar(&interval, "interval", 60*time.Second, "Collection interval (e.g., 10s, 1m)")
	f.IntVar(&count, "count", 0, "Number of snapshots to capture (0 = unlimited until --duration or Ctrl-C)")
	f.DurationVar(&duration, "duration", 0, "Maximum collection duration (e.g., 10m)")
	f.StringVar(&outDir, "out", "", "Output directory (default: ./memmon_<db>_<timestamp>)")
	f.StringVar(&cubridBin, "cubrid-bin", "cubrid", "Path to cubrid CLI binary")
	f.StringVar(&passwordFile, "password-file", "", "File containing DBA password (or set MEMMONDIFF_DBA_PASSWORD)")
	f.StringVar(&customCmd, "cmd", "", "Custom capture shell command using $MEMMON_OUTPUT and $MEMMON_DB")
	f.DurationVar(&timeout, "timeout", 30*time.Second, "Per-snapshot command timeout")
	f.BoolVar(&analyze, "analyze", false, "Run trend analysis automatically when collection finishes")
	f.StringVar(&htmlOut, "html", "", "Write standalone offline HTML trend report when collection finishes")
	f.BoolVar(&dryRun, "dry-run", false, "Preview planned collection command and paths without executing")
	f.BoolVar(&failFast, "fail-fast", false, "Stop immediately on first capture failure")

	return cmd
}

func newVersionCmd(version string, g *globalOpts, stdout io.Writer, stdoutIsTTY bool) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print memmondiff version",
		RunE: func(_ *cobra.Command, _ []string) error {
			if _, err := validateGlobalFormat(g); err != nil {
				return err
			}
			return printVersion(stdout, version, g, stdoutIsTTY)
		},
	}
}

func printVersion(stdout io.Writer, version string, g *globalOpts, stdoutIsTTY bool) error {
	mode := resolveMode(g, stdoutIsTTY, false, false)
	if mode.Format == "json" {
		return output.RenderRaw(stdout, "version", []string{"version"}, [][]any{{version}}, mode)
	}
	fmt.Fprintf(stdout, "memmondiff %s\n", version)
	return nil
}
