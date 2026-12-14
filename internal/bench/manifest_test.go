// Tests the manifest against the committed CSVs and the problems its check reports.

package bench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// resultsDir is the repository's results directory, seen from this package.
const resultsDir = "../../bench/results"

// loadRealManifest reads the manifest committed in the repository.
func loadRealManifest(t *testing.T) Manifest {
	t.Helper()
	f, err := os.Open(filepath.Join(resultsDir, ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	m, err := ReadManifest(f)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestRealManifest checks that every CSV committed in bench/results is published or excluded.
func TestRealManifest(t *testing.T) {
	if err := loadRealManifest(t).Check(resultsDir); err != nil {
		t.Error(err)
	}
}

// TestReadManifestUnknownField checks that a misspelled key is an error rather than an empty field.
func TestReadManifestUnknownField(t *testing.T) {
	if _, err := ReadManifest(strings.NewReader(`{"sections": [{"heading": "x", "setpu": "typo"}]}`)); err == nil {
		t.Error("want an error for an unknown field")
	}
}

// TestManifestCheck checks each problem Check reports, all in one pass.
func TestManifestCheck(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.csv", "a.md", "b.csv", "c.csv", "d.csv"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := Manifest{
		Sections: []Section{{Heading: "S", Setup: "setup", Runs: []Run{
			{Name: "a", CSV: "a.csv"},
			{Name: "b", CSV: "b.csv"},
			{Name: "", CSV: "a.csv"},
			{Name: "gone", CSV: "gone.csv"},
		}}},
		Excluded: []Excluded{{CSV: "c.csv"}},
	}
	err := m.Check(dir)
	if err == nil {
		t.Fatal("want errors")
	}
	for _, want := range []string{
		"b.csv: summary",
		"a.csv: run needs a name",
		"a.csv is listed twice",
		"gone.csv: stat",
		"c.csv: excluded without a reason",
		"d.csv is neither published nor excluded",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}

// TestAnchor checks the fragments GitHub gives the benchmarks.md headings the page links to.
func TestAnchor(t *testing.T) {
	for heading, want := range map[string]string{
		"Baseline of 2026-11-25 (Azure, unoptimized Mayfly)":               "baseline-of-2026-11-25-azure-unoptimized-mayfly",
		"Worker tmpfs of 2026-11-27/28 (Azure)":                            "worker-tmpfs-of-2026-11-2728-azure",
		"Warm pool of 2026-11-26 (Azure), alone and with the worker image": "warm-pool-of-2026-11-26-azure-alone-and-with-the-worker-image",
		"What `bench_report` does":                                         "what-bench_report-does",
	} {
		if got := Anchor(heading); got != want {
			t.Errorf("Anchor(%q) = %q, want %q", heading, got, want)
		}
	}
}

// TestRealHeadings checks that every section heading exists in docs/benchmarks.md, so its link lands.
func TestRealHeadings(t *testing.T) {
	doc, err := os.ReadFile("../../docs/benchmarks.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range loadRealManifest(t).Sections {
		if !strings.Contains(string(doc), "# "+s.Heading+"\n") {
			t.Errorf("no heading %q in docs/benchmarks.md", s.Heading)
		}
	}
}
