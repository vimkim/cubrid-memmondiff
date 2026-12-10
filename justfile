# memmondiff task runner. Run `just` for the menu or `just --choose` to pick a recipe.

set windows-shell := ["powershell.exe", "-NoLogo", "-Command"]

before := "./testdata/ycsb_before"
after := "./testdata/ycsb_after"

[private]
default:
    @just --list

# Install memmondiff from this checkout into $(go env GOPATH)/bin
[group('setup')]
install:
    go install ./cmd/memmondiff

# Diff the bundled YCSB snapshots (alias for run-ycsb)
[group('run')]
run: run-ycsb

# Diff the bundled YCSB before/after memmon snapshots
[group('run')]
run-ycsb: build
    ./memmondiff {{before}} {{after}}

# Show only entries that grew by at least 10000 bytes (deprecated --min flag)
[group('run')]
run-min-10000: build
    ./memmondiff --min=10000 {{before}} {{after}}

# Show only entries that grew by at least 10 bytes (deprecated --min flag)
[group('run')]
run-min-10: build
    ./memmondiff --min=10 {{before}} {{after}}

# Hide new entries and keep growth of at least 10000 bytes (deprecated flags)
[group('run')]
run-no-new: build
    ./memmondiff --no-new --min=10000 {{before}} {{after}}

# Print growth of at least 10000 bytes with comma-separated numbers
[group('run')]
pretty-print: build
    ./memmondiff --min=10000 --pretty-print {{before}} {{after}}

# Filter with a SQL WHERE clause: growth >= 10000 on existing entries
[group('run')]
run-sql-min-10000-no-new: build
    ./memmondiff --sql="diff >= 10000 AND before <> 0" {{before}} {{after}}

# Run a raw SELECT over the entries table, largest growth first
[group('run')]
run-raw-query: build
    ./memmondiff --raw-query='SELECT filename, diff, after, before FROM entries WHERE diff >= 10000 AND before <> 0 ORDER BY diff DESC' {{before}} {{after}}

# Sum the growth of existing entries that grew by at least 10000 bytes
[group('run')]
run-raw-query-filtered-total: build
    ./memmondiff --raw-query='SELECT sum(diff) FROM entries WHERE diff >= 10000 AND before <> 0 ORDER BY diff DESC' {{before}} {{after}}

# Sum the diff of every entry with a raw query
[group('run')]
run-raw-query-total: build
    ./memmondiff --raw-query='SELECT sum(diff) FROM entries' {{before}} {{after}}

# Print the CLI help
[group('run')]
help: build
    ./memmondiff --help

# Run vet and the formatting check
[group('check')]
check: vet fmt-check

# Run the golden-output tests (alias for test-ycsb)
[group('check')]
tests: test-ycsb

# Compare the YCSB diff against testdata/expected_ycsb.txt
[group('check')]
test-ycsb: build
    ./test/test_ycsb.sh

# Run go vet
[group('check')]
vet:
    go vet ./...

# Format the Go sources
[group('check')]
fmt:
    gofmt -w .

# Fail and list files that gofmt would change
[group('check')]
fmt-check:
    gofmt -l . | (! grep .)

# Build ./memmondiff for linux/amd64 (CGO is required by go-sqlite3)
[group('build')]
build:
    CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build -o memmondiff ./cmd/memmondiff

# Build the Linux and Windows release binaries
[group('build')]
build-release: build-release-linux build-release-windows

# Build memmondiff-linux-amd64
[group('build')]
build-release-linux:
    CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build -o memmondiff-linux-amd64 ./cmd/memmondiff

# Cross-build memmondiff-windows-amd64.exe with zig cc
[group('build')]
build-release-windows:
    CGO_ENABLED=1 CC="zig cc -target x86_64-windows" GOOS=windows GOARCH=amd64 go build -o memmondiff-windows-amd64.exe ./cmd/memmondiff

# Remove built binaries
[group('build')]
clean:
    rm -f memmondiff memmondiff-linux-amd64 memmondiff-windows-amd64.exe

# Regenerate the README diagram SVGs (set ARCHIFY to the archify skill directory)
[group('docs')]
readme-diagrams:
    utils/readme-diagrams.sh
