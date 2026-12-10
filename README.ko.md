<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/readme/hero-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="./assets/readme/hero-light.svg">
    <img src="./assets/readme/hero-light.svg" width="100%" alt="memmondiff: CUBRID memmon 덤프 두 개를 비교하고 결과를 SQL로 거르는 Go CLI">
  </picture>
</p>

<p align="center"><a href="./README.md">English</a> · <strong>한국어</strong></p>

memmondiff는 CUBRID memmon 덤프 두 개를 비교해 할당 위치(`file.c:line`)마다 메모리가 얼마나 늘거나 줄었는지 출력합니다. 결과는 SQL `WHERE` 절로 거르고 정렬할 수 있고 직접 쓴 SQL 쿼리를 실행할 수도 있습니다.

## 동작 방식

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/readme/how-it-works-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="./assets/readme/how-it-works-light.svg">
    <img src="./assets/readme/how-it-works-light.svg" width="100%" alt="memmondiff 데이터 흐름: memmon 덤프 두 개, diff 계산, 인메모리 SQLite 테이블, --sql 필터 또는 --raw-query, 표준 출력">
  </picture>
</p>

memmondiff는 두 덤프에서 `File Name | Memory Usage` 행을 읽고 할당 위치마다 `after - before`를 계산합니다. after 덤프에만 있는 위치는 새 항목(new)으로 셉니다. 계산한 행은 인메모리 SQLite 테이블 `entries`에 들어갑니다. 기본 모드에서는 이 테이블에 `--sql` 조건을 붙여 조회하고 diff 순으로 정렬합니다. `--raw-query`를 주면 그 SQL을 그대로 실행하고 결과를 가공 없이 출력합니다.

## 빠른 시작

최신 릴리스에서 Linux 바이너리를 받아 덤프 두 개를 비교합니다.

```bash
wget https://github.com/vimkim/cubrid-memmondiff/releases/latest/download/memmondiff-linux-amd64
chmod +x memmondiff-linux-amd64
./memmondiff-linux-amd64 before.txt after.txt
```

릴리스에는 `memmondiff-windows-amd64.exe`도 있습니다. 클론해서 직접 빌드하려면 Go, go-sqlite3용 C 컴파일러, `just`가 필요합니다.

```bash
git clone https://github.com/vimkim/cubrid-memmondiff && cd cubrid-memmondiff
just run-ycsb    # build ./memmondiff and diff the bundled YCSB snapshots
just --choose    # pick any other recipe from a menu
```

Go만으로 설치하려면 다음을 실행합니다. go-sqlite3용 C 컴파일러는 이 경우에도 필요합니다.

```bash
go install github.com/vimkim/cubrid-memmondiff@latest
```

`go install`과 `just install`은 모두 바이너리를 `$(go env GOPATH)/bin`에 `cubrid-memmondiff`라는 이름으로 설치합니다. Go가 모듈 경로를 따라 이름을 정하기 때문입니다. `just build`와 릴리스 파일은 `memmondiff`라는 이름을 그대로 씁니다.

## 사용법

```text
memmondiff [flags] <before_file> <after_file>
```

| 플래그 | 기본값 | 동작 |
|---|---|---|
| `--sql` | 없음 | `entries` 테이블에 적용할 SQL `WHERE` 절 |
| `--raw-query` | 없음 | 실험 기능. `entries`에 임의의 SQL을 실행하고 행을 파이프 문자로 구분해 출력 |
| `--pretty-print` | 꺼짐 | 숫자에 천 단위 쉼표를 넣어 출력 |
| `--color` | `auto` | `auto`, `always`, `never`. 증가는 빨강, 감소는 초록, `(new)`는 노랑 |
| `--min` | 제한 없음 | 사용 중단 예정. diff가 이 값보다 작은 항목을 숨김. `--sql "diff >= N"`을 쓰세요 |
| `--no-new` | 꺼짐 | 사용 중단 예정. before 덤프에 없던 항목을 숨김. `--sql "before <> 0"`을 쓰세요 |
| `--sort` | `diff` | 사용 중단 예정. `diff`(큰 값 먼저) 또는 `filename` 순으로 정렬 |

예시:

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

`testdata/`에 들어 있는 스냅샷으로 `--sql "diff >= 1000000"`을 실행한 결과입니다.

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

각 행은 `위치 | diff (= after - before) 상태` 형식입니다. 상태는 `(new)`, `(removed)`, `(unchanged)` 중 하나입니다. `# Total Diff`는 두 덤프의 모든 위치를 더한 값이라서 `--sql`, `--min`, `--no-new`로 숨긴 행도 포함합니다.

`--raw-query`와 `--sql`은 아래 테이블을 조회합니다. 스키마는 릴리스마다 바뀔 수 있습니다.

```sql
CREATE TABLE entries (
    filename TEXT,
    diff INTEGER,
    after INTEGER,
    before INTEGER
)
```

### 스크린샷

Linux에서 기본 모드:

![Linux 터미널에서 본 memmondiff 기본 출력](https://github.com/user-attachments/assets/9c6e3654-c8cb-4cbe-8233-cc8ff3638e9b)

raw query 모드:

![터미널에서 본 memmondiff raw query 모드 출력](https://github.com/user-attachments/assets/e39c537a-941b-46c7-afc1-a2a33c3e1da6)

## 개발

```bash
just build             # build ./memmondiff for linux/amd64 with CGO
just tests             # compare the YCSB diff with testdata/expected_ycsb.txt
just check             # go vet and gofmt check
just build-release     # memmondiff-linux-amd64 and memmondiff-windows-amd64.exe
just readme-diagrams   # regenerate assets/readme/how-it-works-*.svg
```

go-sqlite3에 CGO가 필요해서 `just build-release`는 Windows 바이너리를 `zig cc`로 크로스 컴파일합니다. `v*` 태그를 푸시하면 `.github/workflows/release.yml`이 두 바이너리를 빌드해 GitHub 릴리스에 올립니다. `just readme-diagrams`는 `assets/readme/source/how-it-works.json`을 읽습니다. Node.js와 archify 스킬이 있어야 실행됩니다. 스킬이 `~/.claude/skills/archify`에 없으면 `ARCHIFY`를 지정하세요.

## 라이선스

아직 저장소에 라이선스 파일이 없습니다.
