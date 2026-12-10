<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/readme/hero-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="./assets/readme/hero-light.svg">
    <img src="./assets/readme/hero-light.svg" width="100%" alt="memmondiff: a Go CLI that diffs two CUBRID memmon dumps and filters the result with SQL">
  </picture>
</p>

<p align="center"><strong>English</strong> · <a href="./README.ko.md">한국어</a></p>

memmondiff compares two CUBRID memmon dumps and prints how much memory each allocation site (`file.c:line`) gained or lost. You can filter and sort the result with a SQL `WHERE` clause or run your own SQL query.

## How it works

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/readme/how-it-works-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="./assets/readme/how-it-works-light.svg">
    <img src="./assets/readme/how-it-works-light.svg" width="100%" alt="memmondiff data flow: two memmon dumps, diff entries, an in-memory SQLite table, then a --sql filter or a --raw-query, then stdout">
  </picture>
</p>

memmondiff reads the `File Name | Memory Usage` rows of both dumps and computes `after - before` for every allocation site. Sites that exist only in the after dump count as new. The rows go into an in-memory SQLite table named `entries`. By default memmondiff selects from that table with your `--sql` clause and sorts by diff. `--raw-query` runs your SQL instead and prints the raw result set.

## Quickstart

Download the Linux binary from the latest release and compare two dumps:

```bash
wget https://github.com/vimkim/cubrid-memmondiff/releases/latest/download/memmondiff-linux-amd64
chmod +x memmondiff-linux-amd64
./memmondiff-linux-amd64 before.txt after.txt
```

The release also ships `memmondiff-windows-amd64.exe`. To build from a clone instead, you need Go, a C compiler for go-sqlite3, and `just`:

```bash
git clone https://github.com/vimkim/cubrid-memmondiff && cd cubrid-memmondiff
just run-ycsb    # build ./memmondiff and diff the bundled YCSB snapshots
just --choose    # pick any other recipe from a menu
```

To install with Go alone (a C compiler is still required for go-sqlite3):

```bash
go install github.com/vimkim/cubrid-memmondiff@latest
```

`go install` and `just install` both put the binary in `$(go env GOPATH)/bin` as `cubrid-memmondiff`, because Go names it after the module path. `just build` and the release assets keep the `memmondiff` name.

## Usage

```text
memmondiff [flags] <before_file> <after_file>
```

| Flag | Default | Effect |
|---|---|---|
| `--sql` | none | SQL `WHERE` clause applied to the `entries` table |
| `--raw-query` | none | Experimental. Runs any SQL against `entries` and prints pipe-separated rows |
| `--pretty-print` | off | Prints numbers with comma separators |
| `--color` | `auto` | `auto`, `always`, or `never`. Growth is red, shrinkage is green, `(new)` is yellow |
| `--min` | no limit | Deprecated. Hides entries whose diff is below the value. Use `--sql "diff >= N"` |
| `--no-new` | off | Deprecated. Hides entries absent from the before dump. Use `--sql "before <> 0"` |
| `--sort` | `diff` | Deprecated. Sorts by `diff` (largest first) or `filename` |

Examples:

```bash
# Every allocation site, largest growth first
memmondiff before.txt after.txt

# Sites that grew by at least 1 MB
memmondiff --sql "diff >= 1000000" before.txt after.txt

# Heap-related sites that changed, with comma separators
memmondiff --pretty-print --sql "filename LIKE '%heap%' AND diff <> 0" before.txt after.txt

# Sum the growth of sites that grew by at least 10000 bytes
memmondiff --raw-query "SELECT SUM(diff) FROM entries WHERE diff >= 10000" before.txt after.txt
```

Output of `--sql "diff >= 1000000"` on the bundled snapshots in `testdata/`:

```text
Query: SELECT filename, diff, after, before FROM entries WHERE diff >= 1000000 ORDER BY diff DESC
query/vacuum.c:3608                                |      5899320 (=     5899320 -           0) (new)
transaction/log_tran_table.c:3334                  |      4929600 (=     4929600 -           0) (new)
transaction/log_compress.c:206                     |      3400504 (=     3400504 -           0) (new)
query/vacuum.c:3589                                |      2881080 (=     2881080 -           0) (new)
base/memory_alloc.c:467                            |      2576096 (=     2598800 -       22704) 
transaction/log_append.cpp:1806                    |      1421464 (=     1421464 -           0) (new)

# Total Diff: 23349520
```

Each row reads `site | diff (= after - before) status`. The status is `(new)`, `(removed)`, or `(unchanged)`. `# Total Diff` sums every site in both dumps, including rows that `--sql`, `--min`, or `--no-new` hide.

`--raw-query` and `--sql` read this table. The schema may change between releases.

```sql
CREATE TABLE entries (
    filename TEXT,
    diff INTEGER,
    after INTEGER,
    before INTEGER
)
```

### Screenshots

Default mode on Linux:

![memmondiff default output in a Linux terminal](https://github.com/user-attachments/assets/9c6e3654-c8cb-4cbe-8233-cc8ff3638e9b)

Raw query mode:

![memmondiff raw query mode output in a terminal](https://github.com/user-attachments/assets/e39c537a-941b-46c7-afc1-a2a33c3e1da6)

## Development

```bash
just build             # build ./memmondiff for linux/amd64 with CGO
just tests             # compare the YCSB diff with testdata/expected_ycsb.txt
just check             # go vet and gofmt check
just build-release     # memmondiff-linux-amd64 and memmondiff-windows-amd64.exe
just readme-diagrams   # regenerate assets/readme/how-it-works-*.svg
```

`just build-release` cross-compiles the Windows binary with `zig cc`, because go-sqlite3 needs CGO. Pushing a `v*` tag runs `.github/workflows/release.yml`, which builds both binaries and attaches them to a GitHub release. `just readme-diagrams` reads `assets/readme/source/how-it-works.json` and needs Node.js and the archify skill. Set `ARCHIFY` if the skill is not in `~/.claude/skills/archify`.

## License

The repository does not include a license file yet.
