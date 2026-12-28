package parser

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Entry represents a single allocation site row in a CUBRID memmon dump.
type Entry struct {
	Site     string `json:"site"`
	Module   string `json:"module"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Bytes    int64  `json:"bytes"`
	RatioPct int    `json:"ratio_pct"`
}

// Snapshot represents one parsed CUBRID memmon output or finalize_dump.txt file.
type Snapshot struct {
	Source           string           `json:"source"`
	Label            string           `json:"label"`
	ServerName       string           `json:"server_name,omitempty"`
	Timestamp        time.Time        `json:"timestamp,omitempty"`
	HasTimestamp     bool             `json:"has_timestamp"`
	HeaderTotalBytes int64            `json:"header_total_bytes"`
	HasHeaderTotal   bool             `json:"has_header_total"`
	MetaInfoBytes    int64            `json:"meta_info_bytes"`
	HasMetaInfo      bool             `json:"has_meta_info"`
	EntriesSumBytes  int64            `json:"entries_sum_bytes"`
	DuplicateSites   int              `json:"duplicate_sites,omitempty"`
	Entries          map[string]Entry `json:"entries"`
	Order            []string         `json:"order"`
}

var (
	reStandardTotal = regexp.MustCompile(`^Total Memory Usage:\s*(\d+)\s*Bytes(?:\s*\(for meta info:\s*(\d+)\s*Bytes\))?`)
	reDebugTotal    = regexp.MustCompile(`^Total Memory Usage\(Bytes\):\s*(\d+)`)
	reDebugMeta     = regexp.MustCompile(`^Total Metainfo Memory Usage\(Bytes\):\s*(\d+)`)
	reRatio         = regexp.MustCompile(`\(\s*(\d+)\s*%\)`)
	reTSUTC         = regexp.MustCompile(`(\d{8}T\d{6}Z)`)
	reTSLocal       = regexp.MustCompile(`(\d{8}_\d{6})`)
)

// ParseFile reads and parses a memmon dump file from disk.
func ParseFile(path string) (*Snapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	snap, err := ParseReader(f, path)
	if err != nil {
		return nil, err
	}
	snap.Label = filepath.Base(path)

	if ts, ok := InferTimestampFromName(path); ok {
		snap.Timestamp = ts
		snap.HasTimestamp = true
	} else if info, err := f.Stat(); err == nil {
		snap.Timestamp = info.ModTime().UTC()
		snap.HasTimestamp = true
	}
	return snap, nil
}

// ParseReader parses memmon output from an io.Reader.
func ParseReader(r io.Reader, source string) (*Snapshot, error) {
	snap := &Snapshot{
		Source:  source,
		Label:   filepath.Base(source),
		Entries: make(map[string]Entry),
		Order:   make([]string, 0),
	}

	var sawMemmonHeader bool
	scanner := bufio.NewScanner(r)
	// Support unusually long symbol/site lines safely.
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		if strings.Contains(line, "cubrid memmon") {
			sawMemmonHeader = true
			continue
		}
		if strings.HasPrefix(line, "Server Name:") {
			sawMemmonHeader = true
			snap.ServerName = strings.TrimSpace(strings.TrimPrefix(line, "Server Name:"))
			continue
		}
		if m := reStandardTotal.FindStringSubmatch(line); m != nil {
			sawMemmonHeader = true
			if v, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				snap.HeaderTotalBytes = v
				snap.HasHeaderTotal = true
			}
			if m[2] != "" {
				if mv, err := strconv.ParseInt(m[2], 10, 64); err == nil {
					snap.MetaInfoBytes = mv
					snap.HasMetaInfo = true
				}
			}
			continue
		}
		if m := reDebugTotal.FindStringSubmatch(line); m != nil {
			sawMemmonHeader = true
			if v, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				snap.HeaderTotalBytes = v
				snap.HasHeaderTotal = true
			}
			continue
		}
		if m := reDebugMeta.FindStringSubmatch(line); m != nil {
			sawMemmonHeader = true
			if mv, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				snap.MetaInfoBytes = mv
				snap.HasMetaInfo = true
			}
			continue
		}

		if !strings.Contains(line, "|") || strings.Contains(line, "File Name") {
			continue
		}

		parts := strings.Split(line, "|")
		if len(parts) != 2 {
			continue
		}
		site := strings.TrimSpace(parts[0])
		right := strings.TrimSpace(parts[1])
		if site == "" || right == "" {
			continue
		}

		usage, ratio, ok := parseUsageAndRatio(right)
		if !ok {
			continue
		}

		mod, file, lineNum := ParseSite(site)
		snap.EntriesSumBytes += usage

		if existing, exists := snap.Entries[site]; exists {
			existing.Bytes += usage
			existing.RatioPct += ratio
			snap.Entries[site] = existing
			snap.DuplicateSites++
			continue
		}

		snap.Entries[site] = Entry{
			Site:     site,
			Module:   mod,
			File:     file,
			Line:     lineNum,
			Bytes:    usage,
			RatioPct: ratio,
		}
		snap.Order = append(snap.Order, site)
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if !sawMemmonHeader && len(snap.Entries) == 0 {
		return nil, fmt.Errorf("input %q does not look like a valid cubrid memmon dump", source)
	}
	return snap, nil
}

func parseUsageAndRatio(s string) (int64, int, bool) {
	// Extract leading digits before space or '(' (handles "1075843056 Bytes( 42%)" and "536( 0%)").
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, 0, false
	}
	usage, err := strconv.ParseInt(s[:end], 10, 64)
	if err != nil {
		return 0, 0, false
	}

	var ratio int
	if m := reRatio.FindStringSubmatch(s[end:]); m != nil {
		if r, err := strconv.Atoi(m[1]); err == nil {
			ratio = r
		}
	}
	return usage, ratio, true
}

// ParseSite splits "storage/page_buffer.c:4939" into module="storage", file="storage/page_buffer.c", line=4939.
func ParseSite(site string) (module string, file string, line int) {
	file = site
	if idx := strings.LastIndex(site, ":"); idx > 0 && idx < len(site)-1 {
		if n, err := strconv.Atoi(site[idx+1:]); err == nil {
			file = site[:idx]
			line = n
		}
	}
	if slash := strings.Index(file, "/"); slash > 0 {
		module = file[:slash]
	} else {
		module = "."
	}
	return module, file, line
}

// InferTimestampFromName parses a UTC or local timestamp embedded in a filename.
func InferTimestampFromName(name string) (time.Time, bool) {
	base := filepath.Base(name)
	if m := reTSUTC.FindStringSubmatch(base); m != nil {
		if t, err := time.Parse("20060102T150405Z", m[1]); err == nil {
			return t.UTC(), true
		}
	}
	if m := reTSLocal.FindStringSubmatch(base); m != nil {
		if t, err := time.Parse("20060102_150405", m[1]); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}
