# memmondiff task runner. Run `just` for the menu or `just --choose` to pick a recipe.

set windows-shell := ["powershell.exe", "-NoLogo", "-Command"]

before := "./testdata/ycsb_before"
after := "./testdata/ycsb_after"
trend_dir := "./testdata/trend"

[private]
default:
    @just --list

# Install memmondiff from this checkout into $(go env GOPATH)/bin
[group('setup')]
install:
    CGO_ENABLED=0 go install ./cmd/memmondiff

# Diff the bundled YCSB snapshots
[group('run')]
run-diff: build
    ./memmondiff diff --human --changed {{before}} {{after}}

# Diff the bundled YCSB snapshots aggregated by module
[group('run')]
run-diff-module: build
    ./memmondiff diff --group-by module --human --changed {{before}} {{after}}

# Analyze leak trends across the bundled 4-snapshot series
[group('run')]
run-trend: build
    ./memmondiff trend --human --sort leak-score {{trend_dir}}

# Preview periodic collection in dry-run mode
[group('run')]
run-collect-dry: build
    ./memmondiff collect --db demodb --interval 30s --count 5 --dry-run

# Generate offline HTML reports for YCSB diff and trend fixtures in /tmp
[group('run')]
run-html: build
    ./memmondiff diff --html /tmp/memmondiff-ycsb-diff.html {{before}} {{after}} >/dev/null
    ./memmondiff trend --html /tmp/memmondiff-trend.html {{trend_dir}} >/dev/null
    @echo "Wrote /tmp/memmondiff-ycsb-diff.html and /tmp/memmondiff-trend.html"

# Print the CLI help
[group('run')]
help: build
    ./memmondiff --help

# Run vet and gofmt check
[group('check')]
check: vet fmt-check

# Run unit tests with race detector
[group('check')]
test:
    go test -race ./...

# Run unit tests and the golden-output YCSB diff check
[group('check')]
tests: test test-ycsb

# Compare the YCSB diff against testdata/expected_ycsb.txt
[group('check')]
test-ycsb: build
    ./test/test_ycsb.sh

# Run go vet
[group('check')]
vet:
    go vet ./...

# Format all Go sources
[group('check')]
fmt:
    gofmt -w .

# Fail and list files that gofmt would change
[group('check')]
fmt-check:
    gofmt -l . | (! grep .)

# Build ./memmondiff as a static pure-Go binary
[group('build')]
build:
    CGO_ENABLED=0 go build -o memmondiff ./cmd/memmondiff

# Build static release binaries for Linux, macOS, and Windows
[group('build')]
build-release: build-release-linux build-release-darwin build-release-windows

# Build Linux amd64 and arm64 binaries
[group('build')]
build-release-linux:
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o memmondiff-linux-amd64 ./cmd/memmondiff
    CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="-s -w" -o memmondiff-linux-arm64 ./cmd/memmondiff

# Build macOS amd64 and arm64 binaries
[group('build')]
build-release-darwin:
    CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -ldflags="-s -w" -o memmondiff-darwin-amd64 ./cmd/memmondiff
    CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags="-s -w" -o memmondiff-darwin-arm64 ./cmd/memmondiff

# Build Windows amd64 binary (pure-Go, no CGO/Zig required)
[group('build')]
build-release-windows:
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags="-s -w" -o memmondiff-windows-amd64.exe ./cmd/memmondiff

# Remove built binaries
[group('build')]
clean:
    rm -f memmondiff memmondiff-linux-* memmondiff-darwin-* memmondiff-windows-* SHA256SUMS.txt

# Regenerate the README diagram SVGs (set ARCHIFY to the archify skill directory)
[group('docs')]
readme-diagrams:
    utils/readme-diagrams.sh
