<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/readme/hero-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="./assets/readme/hero-light.svg">
    <img src="./assets/readme/hero-light.svg" width="100%" alt="memmondiff: CUBRID memmon 덤프 비교, 추세 분석, 주기적 수집을 지원하는 순수 Go CLI">
  </picture>
</p>

<p align="center"><a href="./README.md">English</a> · <strong>한국어</strong></p>

memmondiff는 CUBRID `cubrid memmon` 덤프를 분석하는 순수 Go(`CGO_ENABLED=0`) CLI입니다. 두 스냅샷 비교(`diff`), 다중 스냅샷 누수 추세 분석(`trend`), 주기적 스냅샷 수집(`collect`), 내장 순수 Go SQLite(`modernc.org/sqlite`) 필터링, 그리고 JIRA 첨부용 오프라인 단일 HTML 리포트 생성을 지원합니다.

## 동작 방식

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/readme/how-it-works-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="./assets/readme/how-it-works-light.svg">
    <img src="./assets/readme/how-it-works-light.svg" width="100%" alt="memmondiff 데이터 흐름: 수집 또는 덤프 입력, 헤더 및 사이트 파서, 순수 Go SQLite 기반 diff 및 trend 분석 엔진, 구조화된 stdout 또는 오프라인 HTML 출력">
  </picture>
</p>

memmondiff는 일반 `cubrid memmon` 출력과 디버그 종료 덤프(`finalize_dump.txt`)를 모두 파싱해 `Server Name`, `Total Memory Usage`, `for meta info`, 할당 위치(`module/file.c:line`) 행을 추출합니다. `diff`와 `trend` 엔진은 파싱 결과를 인메모리 SQLite에 적재해 기본 플래그 필터와 `--sql` / `--raw-query`가 같은 스키마를 조회하도록 처리하며, 정렬된 표나 `--plain`, `--json`, `--csv`, `--tsv`, 독립 실행형 `--html` 리포트로 출력합니다.

## 빠른 시작

[최신 릴리스](https://github.com/vimkim/cubrid-memmondiff/releases/latest)에서 정적 바이너리(`linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64`, `windows-amd64.exe`)를 내려받아 바로 실행합니다.

```bash
wget https://github.com/vimkim/cubrid-memmondiff/releases/latest/download/memmondiff-linux-amd64
chmod +x memmondiff-linux-amd64
./memmondiff-linux-amd64 diff --human --changed before.memmon after.memmon
```

C 컴파일러 없이 Go만으로 직접 설치할 수도 있습니다.

```bash
go install github.com/vimkim/cubrid-memmondiff/cmd/memmondiff@latest
```

로컬 저장소에서는 `just --choose`나 내장 YCSB / 추세 분석 레시피를 바로 실행할 수 있습니다.

```bash
git clone https://github.com/vimkim/cubrid-memmondiff && cd cubrid-memmondiff
just run-diff     # compare testdata/ycsb_before and testdata/ycsb_after
just run-trend    # detect monotonic leaks in testdata/trend/
just --choose     # pick any recipe from the menu
```

## 사용법

### `diff` — 두 스냅샷 비교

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

`diff`는 `Header Total`, `Meta Info`, `Entries Sum`을 함께 비교하며, `Header Total != Entries Sum` 불일치나 서버 이름 불일치가 있으면 `stderr`로 경고를 출력합니다.

### `trend` — 다중 스냅샷 누수 추세 분석

```bash
# Analyze a collected directory (reads manifest.json or natural-sorted filenames)
memmondiff trend --human --sort leak-score ./memmon_demodb/

# Focus on monotonic growth suspects (>= 64 KiB, R^2 >= 0.85)
memmondiff trend --monotonic --min-growth 65536 --min-r2 0.85 --html leak.html mm_*.memmon

# Aggregate by module or run a custom SQL query across snapshots/samples/trends
memmondiff trend --group-by module ./snaps/
memmondiff trend --raw-query "SELECT filename, net_diff, r2 FROM trends WHERE monotonic = 1 ORDER BY leak_score DESC" ./snaps/
```

각 할당 위치(`site`, `file`, `module`)마다 `First`, `Last`, `Min`, `Max`, `NetDiff`, `StepIncreases`, `StepDecreases`, `Monotonic` (`StepDecreases == 0 && NetDiff > 0`), `StrictlyMonotonic`, OLS `Slope` 및 `R2`, `LeakScore`, 스파크라인을 계산합니다.

### `collect` — `cubrid memmon` 주기적 수집

```bash
# Collect 10 snapshots every 30s and automatically analyze + export HTML
memmondiff collect --db demodb --interval 30s --count 10 --out ./snaps --analyze --html leak.html

# Preview command without executing (DBA password is read via --password-file or MEMMONDIFF_DBA_PASSWORD)
memmondiff collect --db demodb --interval 1m --duration 30m --password-file ~/.cubrid_dba_pw --dry-run
```

`collect`는 각 스냅샷을 원자적(`0001_<UTC>.memmon`)으로 저장하고 `<out>/manifest.json`을 갱신합니다. 틱마다 총량 증감과 최대 증가 항목을 `stderr`에 출력하며 `SIGINT`/`SIGTERM` 종료 시 수집된 결과를 보존합니다.

### 전역 플래그와 종료 코드

| 플래그 | 기본값 | 동작 |
|---|---|---|
| `--format` | `table` | `table`, `plain`, `json`, `csv`, `tsv` |
| `--json` / `--plain` | 꺼짐 | `--format json` / `--format plain` 단축 플래그 |
| `--color` | `auto` | `auto`, `always`, `never` (`NO_COLOR`, `FORCE_COLOR`, `TERM=dumb` 준수) |
| `--no-color` | 꺼짐 | ANSI 색상 출력 끄기 |
| `-q, --quiet` | 꺼짐 | 요약 헤더와 경고 진단 메시지 숨기기 |
| `-v, --verbose` | 꺼짐 | `table` 출력에 실행된 SQL 표시 |

종료 코드: `0` 성공, `1` 런타임/도메인 오류(파일 오류, 잘못된 덤프, SQL 오류), `2` 잘못된 CLI 인자 또는 플래그, `130` 스냅샷 수집 전 인터럽트 종료.

### SQLite 테이블 (`--sql`, `--raw-query`)

`diff` 테이블:

```sql
CREATE TABLE entries (
    filename TEXT, module TEXT, file TEXT, line INTEGER,
    before INTEGER, after INTEGER, diff INTEGER, pct REAL, status TEXT
);
CREATE TABLE summary (...);
```

`trend` 테이블:

```sql
CREATE TABLE snapshots (snapshot_idx INTEGER PRIMARY KEY, label TEXT, source TEXT, server_name TEXT, timestamp_utc TEXT, header_total_bytes INTEGER, meta_info_bytes INTEGER, entries_sum_bytes INTEGER, delta_prev INTEGER, delta_first INTEGER);
CREATE TABLE samples   (snapshot_idx INTEGER, filename TEXT, module TEXT, file TEXT, line INTEGER, bytes INTEGER);
CREATE TABLE trends    (filename TEXT, module TEXT, file TEXT, line INTEGER, first INTEGER, last INTEGER, min INTEGER, max INTEGER, net_diff INTEGER, peak_diff INTEGER, pct REAL, step_increases INTEGER, step_decreases INTEGER, step_non_decreasing INTEGER, steps INTEGER, monotonic INTEGER, strictly_monotonic INTEGER, slope_per_step REAL, slope_per_sec REAL, r2 REAL, leak_score REAL);
```

### v0.1.x에서 업그레이드

v0.2.0부터는 명시적 서브커맨드(`diff`, `trend`, `collect`, `version`)를 사용하며 구 `--min`, `--no-new`, 최상위 위치 인자 방식은 제거되었습니다.

- `memmondiff before after` -> `memmondiff diff before after`
- `--min=N` -> `--min-diff=N`
- `--no-new` -> `--exclude-new`

## 개발

```bash
just build             # build static ./memmondiff (CGO_ENABLED=0)
just tests             # go test -race ./... + golden YCSB diff check
just check             # go vet and gofmt check
just build-release     # static binaries for linux/darwin/windows
just readme-diagrams   # regenerate assets/readme/how-it-works-*.svg
```

`v*` 태그를 푸시하면 `.github/workflows/release.yml`이 Linux(`amd64`/`arm64`), macOS(`amd64`/`arm64`), Windows(`amd64`) 정적 바이너리와 `SHA256SUMS.txt`를 GitHub 릴리스에 올립니다.

## 라이선스

아직 저장소에 라이선스 파일이 없습니다.
