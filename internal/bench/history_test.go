// Tests the history table's columns, workflow order, empty steps and relative widths.

package bench

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestBuildHistory checks the columns, workflow order, empty steps and relative widths.
func TestBuildHistory(t *testing.T) {
	runs := []Run{{CSV: "base.csv", History: "baseline"}, {CSV: "new.csv", History: "new"}}
	sums := map[string][]CellSummary{
		"base.csv": Summaries([]Record{rec("go", "mayfly", 80, false, "success"), rec("go", "hosted", 40, false, "success")}),
		"new.csv":  Summaries([]Record{rec("go", "mayfly", 40, false, "success"), rec("py", "mayfly", 20, false, "success")}),
	}
	want := History{
		Steps: []string{"baseline", "new"},
		Rows: []HistoryRow{
			{Workflow: "go", Cells: []HistoryCell{{Median: "80s", Percent: 100}, {Median: "40s", Percent: 50}}},
			{Workflow: "py", Cells: []HistoryCell{{Empty: true}, {Median: "20s", Percent: 25}}},
		},
	}
	if got := BuildHistory(runs, sums); !reflect.DeepEqual(got, want) {
		t.Errorf("history = %+v, want %+v", got, want)
	}
}

// TestRealHistory checks the history built from the committed CSVs against the table
// "What M5 changed, step by step" in docs/benchmarks.md.
func TestRealHistory(t *testing.T) {
	runs := loadRealManifest(t).HistoryRuns()
	sums := map[string][]CellSummary{}
	for _, r := range runs {
		f, err := os.Open(filepath.Join(resultsDir, r.CSV))
		if err != nil {
			t.Fatal(err)
		}
		recs, err := ReadRecords(f)
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		sums[r.CSV] = Summaries(recs)
	}
	medians := map[string][]string{}
	for _, r := range BuildHistory(runs, sums).Rows {
		for _, c := range r.Cells {
			medians[r.Workflow] = append(medians[r.Workflow], c.Median)
		}
	}
	want := map[string][]string{
		"go-build":        {"85s", "45s", "", "46s"},
		"npm-test":        {"31s", "13s", "", "13s"},
		"go-build-cached": {"", "", "13s", "13s"},
		"npm-test-cached": {"", "", "12s", "13s"},
	}
	if !reflect.DeepEqual(medians, want) {
		t.Errorf("history medians = %v, want %v", medians, want)
	}
}
