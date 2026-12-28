<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/readme/hero-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="./assets/readme/hero-light.svg">
    <img src="./assets/readme/hero-light.svg" width="100%" alt="memmondiff: pure-Go CLI to diff, trend, and collect CUBRID memmon dumps">
  </picture>
</p>

<p align="center"><strong>English</strong> · <a href="./README.ko.md">한국어</a></p>

memmondiff is a zero-CGO Go CLI for analyzing CUBRID `cubrid memmon` dumps. It compares two snapshots (`diff`), detects monotonic memory leak candidates across N snapshots (`trend`), runs periodic snapshot capture (`collect`), queries results with embedded pure-Go SQLite (`modernc.org/sqlite`), and writes self-contained offline HTML reports.

## How it works

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/readme/how-it-works-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="./assets/readme/how-it-works-light.svg">
    <img src="./assets/readme/how-it-works-light.svg" width="100%" alt="memmondiff data flow: collect or snapshot inputs, header and site parser, diff or trend engine backed by pure-Go SQLite, and structured stdout or offline HTML output">
  </picture>
</p>

memmondiff parses both standard `cubrid memmon` dumps and debug `finalize_dump.txt` files, extracting `Server Name`, `Total Memory Usage`, `for meta info`, and per-site (`module/file.c:line`) rows. The `diff` and `trend` engines load parsed rows into an in-memory SQLite database so built-in filter flags and `--sql` / `--raw-query` run over the same schema, then render aligned tables, `--plain`, `--json`, `--csv`, `--tsv`, or standalone `--html` reports.

## Quickstart

Download a static binary from the [latest release](https://github.com/vimkim/cubrid-memmondiff/releases/latest) (`linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64`, `windows-amd64.exe`):

```bash
wget https://github.com/vimkim/cubrid-memmondiff/releases/latest/download/memmondiff-linux-amd64
chmod +x memmondiff-linux-amd64
./memmondiff-linux-amd64 diff --human --changed before.memmon after.memmon
```

Or install directly with Go (no C compiler required):

```bash
go install github.com/vimkim/cubrid-memmondiff/cmd/memmondiff@latest
```

From a local clone, run `just --choose` or the bundled YCSB / trend recipes:

```bash
git clone https://github.com/vimkim/cubrid-memmondiff && cd cubrid-memmondiff
just run-diff     # compare testdata/ycsb_before and testdata/ycsb_after
just run-trend    # detect monotonic leaks in testdata/trend/
just --choose     # pick any recipe from the menu
```

## Usage

### `diff` — compare two snapshots

```bash
# Default site-level diff
memmondiff diff before.memmon after.memmon

# Module-level summary of changed sites in IEC units
memmondiff diff --group-by module --changed --human before.memmon after.memmon

# Filter with SQL WHERE and export an offline HTML report for JIRA
memmondiff diff --sql "diff >= 1000000 AND before <> 0" --html diff.html before.memmon after.memmon

# Machine-readable JSON or tab-separated plain output
memmondiff diff --json before.memmon after.memmon | jq '.data.summary'
memmondiff diff --plain --growing before.memmon after.memmon
```

`diff` compares `Header Total`, `Meta Info`, and `Entries Sum`, and warns on `stderr` if `Header Total != Entries Sum` or server names mismatch.

### `trend` — detect leak trends across multiple snapshots

```bash
# Analyze a collected directory (reads manifest.json or natural-sorted filenames)
memmondiff trend --human --sort leak-score ./memmon_demodb/

# Focus on monotonic growth suspects (>= 64 KiB, R^2 >= 0.85)
memmondiff trend --monotonic --min-growth 65536 --min-r2 0.85 --html leak.html mm_*.memmon

# Aggregate by module or run a custom SQL query across snapshots/samples/trends
memmondiff trend --group-by module ./snaps/
memmondiff trend --raw-query "SELECT filename, net_diff, r2 FROM trends WHERE monotonic = 1 ORDER BY leak_score DESC" ./snaps/
```

For each allocation site (`site`, `file`, or `module`), `trend` computes `First`, `Last`, `Min`, `Max`, `NetDiff`, `StepIncreases`, `StepDecreases`, `Monotonic` (`StepDecreases == 0 && NetDiff > 0`), `StrictlyMonotonic`, OLS `Slope` & `R2`, `LeakScore`, and a compact sparkline.

### `collect` — periodic `cubrid memmon` capture

```bash
# Collect 10 snapshots every 30s and automatically analyze + export HTML
memmondiff collect --db demodb --interval 30s --count 10 --out ./snaps --analyze --html leak.html

# Preview command without executing (DBA password is read via --password-file or MEMMONDIFF_DBA_PASSWORD)
memmondiff collect --db demodb --interval 1m --duration 30m --password-file ~/.cubrid_dba_pw --dry-run
```

`collect` writes snapshots atomically (`0001_<UTC>.memmon`), maintains `<out>/manifest.json`, logs per-tick deltas and the biggest grower to `stderr`, and handles `SIGINT`/`SIGTERM` cleanly.

### Global flags and exit codes

| Flag | Default | Effect |
|---|---|---|
| `--format` | `table` | `table`, `plain`, `json`, `csv`, or `tsv` |
| `--json` / `--plain` | off | Shorthand for `--format json` / `--format plain` |
| `--color` | `auto` | `auto`, `always`, or `never` (respects `NO_COLOR`, `FORCE_COLOR`, `TERM=dumb`) |
| `--no-color` | off | Disable ANSI color sequences |
| `-q, --quiet` | off | Suppress summary headers and diagnostics |
| `-v, --verbose` | off | Include executed SQL in `table` output |

Exit codes: `0` success, `1` runtime/domain failure (file error, invalid dump, SQL error), `2` invalid CLI usage or flags, `130` interrupted before capturing any snapshot.

### SQLite tables (`--sql` and `--raw-query`)

`diff` exposes:

```sql
CREATE TABLE entries (
    filename TEXT, module TEXT, file TEXT, line INTEGER,
    before INTEGER, after INTEGER, diff INTEGER, pct REAL, status TEXT
);
CREATE TABLE summary (...);
```

`trend` exposes:

```sql
CREATE TABLE snapshots (snapshot_idx INTEGER PRIMARY KEY, label TEXT, source TEXT, server_name TEXT, timestamp_utc TEXT, header_total_bytes INTEGER, meta_info_bytes INTEGER, entries_sum_bytes INTEGER, delta_prev INTEGER, delta_first INTEGER);
CREATE TABLE samples   (snapshot_idx INTEGER, filename TEXT, module TEXT, file TEXT, line INTEGER, bytes INTEGER);
CREATE TABLE trends    (filename TEXT, module TEXT, file TEXT, line INTEGER, first INTEGER, last INTEGER, min INTEGER, max INTEGER, net_diff INTEGER, peak_diff INTEGER, pct REAL, step_increases INTEGER, step_decreases INTEGER, step_non_decreasing INTEGER, steps INTEGER, monotonic INTEGER, strictly_monotonic INTEGER, slope_per_step REAL, slope_per_sec REAL, r2 REAL, leak_score REAL);
```

### Upgrading from v0.1.x

v0.2.0 moves to explicit subcommands (`diff`, `trend`, `collect`, `version`) and drops `--min`, `--no-new`, and top-level positional syntax:

- `memmondiff before after` -> `memmondiff diff before after`
- `--min=N` -> `--min-diff=N`
- `--no-new` -> `--exclude-new`

## Development

```bash
just build             # build static ./memmondiff (CGO_ENABLED=0)
just tests             # go test -race ./... + golden YCSB diff check
just check             # go vet and gofmt check
just build-release     # static binaries for linux/darwin/windows
just readme-diagrams   # regenerate assets/readme/how-it-works-*.svg
```

Pushing a `v*` tag runs `.github/workflows/release.yml` and attaches binaries for Linux (`amd64`/`arm64`), macOS (`amd64`/`arm64`), Windows (`amd64`), and `SHA256SUMS.txt` to the GitHub release.

## License

The repository does not include a license file yet.
