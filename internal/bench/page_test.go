package bench

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeLoad returns a loader that serves the given records per CSV name.
func fakeLoad(byCSV map[string][]Record) func(string) ([]Record, error) {
	return func(csv string) ([]Record, error) {
		recs, ok := byCSV[csv]
		if !ok {
			return nil, errors.New("not found")
		}
		return recs, nil
	}
}

// TestBuildPage checks links, job counts, the runner legend and the history columns.
func TestBuildPage(t *testing.T) {
	m := Manifest{Sections: []Section{
		{Heading: "Base (old)", Setup: "s1", Runs: []Run{{Name: "a", CSV: "base.csv", History: "baseline"}}},
		{Heading: "New", Setup: "s2", Runs: []Run{{Name: "a", CSV: "new.csv", History: "new"}, {Name: "b", CSV: "other.csv"}}},
	}}
	load := fakeLoad(map[string][]Record{
		"base.csv":  {rec("go", "mayfly", 80, false, "success"), rec("go", "hosted", 40, false, "success")},
		"new.csv":   {rec("go", "mayfly", 40, false, "success"), rec("py", "mayfly", 20, false, "success"), rec("py", "classic", 9, false, "failure")},
		"other.csv": {rec("go", "mayfly", 1, false, "success")},
	})
	p, err := BuildPage(m, load, Links{Results: "https://x/results/", Docs: "https://x/bench.md"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Sections[0].DocURL != "https://x/bench.md#base-old" {
		t.Errorf("doc url = %q", p.Sections[0].DocURL)
	}
	run := p.Sections[1].Runs[0]
	if run.CSVURL != "https://x/results/new.csv" || run.SummaryURL != "https://x/results/new.md" || run.Jobs != 3 || run.Failed != 1 {
		t.Errorf("run = %+v, want links to new.csv/new.md, 3 jobs, 1 failed", run)
	}
	if want := []string{"mayfly", "hosted", "classic"}; !reflect.DeepEqual(p.Runners, want) {
		t.Errorf("runners = %v, want %v", p.Runners, want)
	}
	want := History{
		Steps: []string{"baseline", "new"},
		Rows: []HistoryRow{
			{Workflow: "go", Cells: []HistoryCell{{Median: "80s", Percent: 100}, {Median: "40s", Percent: 50}}},
			{Workflow: "py", Cells: []HistoryCell{{Empty: true}, {Median: "20s", Percent: 25}}},
		},
	}
	if !reflect.DeepEqual(p.History, want) {
		t.Errorf("history = %+v, want %+v", p.History, want)
	}
}

// TestBuildPageLoadError checks that a CSV that cannot be read stops the build with its name.
func TestBuildPageLoadError(t *testing.T) {
	m := Manifest{Sections: []Section{{Heading: "S", Setup: "s", Runs: []Run{{Name: "a", CSV: "missing.csv"}}}}}
	if _, err := BuildPage(m, fakeLoad(nil), Links{}); err == nil || !strings.Contains(err.Error(), "missing.csv") {
		t.Errorf("err = %v, want one naming missing.csv", err)
	}
}

// TestWritePageEscapes checks that text from the manifest and CSVs cannot inject markup.
func TestWritePageEscapes(t *testing.T) {
	m := Manifest{Sections: []Section{{Heading: "S", Setup: "<script>alert(1)</script>", Runs: []Run{{Name: "a", CSV: "a.csv"}}}}}
	p, err := BuildPage(m, fakeLoad(map[string][]Record{"a.csv": {rec("<b>go</b>", "mayfly", 10, false, "success")}}), Links{})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := WritePage(&buf, p); err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); strings.Contains(out, "<script>alert") || strings.Contains(out, "<b>go</b>") {
		t.Error("page contains unescaped manifest or CSV text")
	}
}

// TestRealHistory checks the history built from the committed CSVs against the table
// "What M5 changed, step by step" in docs/benchmarks.md.
func TestRealHistory(t *testing.T) {
	m := loadRealManifest(t)
	load := func(csv string) ([]Record, error) {
		f, err := os.Open(filepath.Join(resultsDir, csv))
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		return ReadRecords(f)
	}
	p, err := BuildPage(m, load, Links{})
	if err != nil {
		t.Fatal(err)
	}
	medians := map[string][]string{}
	for _, r := range p.History.Rows {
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
