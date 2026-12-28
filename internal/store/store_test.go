package store

import "testing"

func TestOpenDiffDBAndQueryRaw(t *testing.T) {
	pct := 50.0
	db, err := OpenDiffDB([]DiffRow{
		{
			Filename: "storage/heap.c:10",
			Module:   "storage",
			File:     "storage/heap.c",
			Line:     10,
			Before:   100,
			After:    150,
			Diff:     50,
			Pct:      &pct,
			Status:   "grown",
		},
	}, DiffSummary{
		BeforeSource:      "before",
		AfterSource:       "after",
		BeforeHeaderTotal: 100,
		AfterHeaderTotal:  150,
		HeaderTotalDiff:   50,
		BeforeEntriesSum:  100,
		AfterEntriesSum:   150,
		EntriesSumDiff:    50,
	})
	if err != nil {
		t.Fatalf("OpenDiffDB failed: %v", err)
	}
	defer db.Close()

	cols, rows, err := QueryRaw(db, "SELECT filename, diff, status FROM entries")
	if err != nil {
		t.Fatalf("QueryRaw failed: %v", err)
	}
	if len(cols) != 3 || len(rows) != 1 || rows[0][0] != "storage/heap.c:10" || rows[0][2] != "grown" {
		t.Fatalf("unexpected query result: cols=%v rows=%v", cols, rows)
	}

	if _, _, err := QueryRaw(db, "SELECT bad_col FROM entries"); err == nil {
		t.Fatal("expected error for invalid SQL query")
	}
}

func TestOpenTrendDBAndQueryRaw(t *testing.T) {
	db, err := OpenTrendDB([]TrendSnapshot{
		{Index: 0, Label: "s1", Source: "s1", EntriesSumBytes: 100},
		{Index: 1, Label: "s2", Source: "s2", EntriesSumBytes: 300, DeltaPrev: 200, DeltaFirst: 200},
	}, []TrendSeries{
		{
			Filename:          "query/vacuum.c:100",
			Module:            "query",
			File:              "query/vacuum.c",
			Line:              100,
			First:             100,
			Last:              300,
			Min:               100,
			Max:               300,
			NetDiff:           200,
			PeakDiff:          200,
			StepIncreases:     1,
			StepNonDecreasing: 1,
			Steps:             1,
			Monotonic:         true,
			StrictlyMonotonic: true,
			SlopePerStep:      200,
			R2:                1.0,
			LeakScore:         200,
			Values:            []int64{100, 300},
		},
	})
	if err != nil {
		t.Fatalf("OpenTrendDB failed: %v", err)
	}
	defer db.Close()

	_, rows, err := QueryRaw(db, "SELECT COUNT(*) FROM samples")
	if err != nil {
		t.Fatalf("QueryRaw samples failed: %v", err)
	}
	if len(rows) != 1 || rows[0][0] != int64(2) {
		t.Fatalf("unexpected samples count: %v", rows)
	}
}
