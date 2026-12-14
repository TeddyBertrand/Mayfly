// Tests the page wording: sweep names, findings against GitHub's computers and run names.

package benchui

import (
	"slices"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/bench"
)

// testNames knows the three runner kinds and one job.
var testNames = names{
	runners: []bench.RunnerDef{
		{Name: "hosted", Title: "GitHub's computers", Kind: bench.KindHosted},
		{Name: "mayfly", Title: "Mayfly", Kind: bench.KindMayfly},
		{Name: "classic", Title: "Classic", Kind: bench.KindSelfHosted},
	},
	jobs: map[string]string{"go-build": "Build a Go program"},
}

// cell returns a summary of job on runner with median total seconds.
func cell(job, runner string, median int) bench.CellSummary {
	return bench.CellSummary{Cell: bench.Cell{Workflow: job, Runner: runner},
		Total: bench.Summary{N: 1, Median: time.Duration(median) * time.Second}}
}

// TestSweepNames checks how the computers a CPU sweep adds are titled and counted as Mayfly, and that a
// name merely containing "-cpu" is left alone.
func TestSweepNames(t *testing.T) {
	n := testNames
	n.version = "Mayfly 0.4.6"
	for name, want := range map[string]string{
		"mayfly-cpu2":   "Mayfly 0.4.6, 2 CPUs per job",
		"mayfly-cpu1-5": "Mayfly 0.4.6, 1.5 CPUs per job",
		"mayfly":        "Mayfly 0.4.6",
		"hosted-cpu2":   "GitHub's computers",
		"my-cpu-box":    "my-cpu-box",
	} {
		if got := n.runner(name); got != want {
			t.Errorf("runner(%q) = %q, want %q", name, got, want)
		}
	}
	if n.kind("mayfly-cpu4") != bench.KindMayfly {
		t.Error("a sweep computer should count as Mayfly")
	}
}

// TestFindings checks that GitHub's computers are the reference wherever they ran, and the wording.
func TestFindings(t *testing.T) {
	n := testNames
	n.version = "Mayfly 0.4.6"
	got := findings([]bench.CellSummary{
		cell("go-build", "mayfly", 13), cell("go-build", "hosted", 16), cell("go-build", "classic", 16),
		cell("npm-test", "mayfly", 20), cell("npm-test", "classic", 12),
		{Cell: bench.Cell{Workflow: "npm-test", Runner: "hosted"}, Failed: 3},
	}, n)
	want := []string{
		`Mayfly 0.4.6 ran "Build a Go program" in 13 s, 3 s faster than GitHub's computers (16 s).`,
		`Classic ran "Build a Go program" in 16 s, as fast as GitHub's computers.`,
		`Classic ran "npm-test" in 12 s, 8 s faster than Mayfly 0.4.6 (20 s).`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("findings =\n%q\nwant\n%q", got, want)
	}
}

// TestRunName checks a typed name wins, and the generated one includes the Mayfly version.
func TestRunName(t *testing.T) {
	catalog := bench.Catalog{Runners: testNames.runners}
	if got := runName(Form{Name: "mine", Runners: []string{"hosted"}}, catalog); got != "mine" {
		t.Errorf("typed name = %q", got)
	}
	if got := runName(Form{Runners: []string{"mayfly", "hosted"}, Version: "0.4.6"}, catalog); got != "mayfly-0-4-6-vs-hosted" {
		t.Errorf("generated name = %q", got)
	}
	if got := slug("  My Raspberry Pi (4GB)! "); got != "my-raspberry-pi-4gb" {
		t.Errorf("slug = %q", got)
	}
}

// TestEstimateCounts checks the preset counts and the GitHub minutes, which only GitHub's computers use.
func TestEstimateCounts(t *testing.T) {
	catalog := bench.Catalog{Runners: testNames.runners}
	e := newEstimate(Form{Runners: []string{"hosted", "classic"}, Jobs: []string{"a", "b"}, Preset: "publishable"}, catalog)
	if e.Jobs != 48 || e.GitHubMins != 48 || e.Minutes != 96 {
		t.Errorf("estimate = %+v", e)
	}
	e = newEstimate(Form{Runners: []string{"mayfly"}, Jobs: []string{"a"}, Preset: presetCustom, Warmup: 0, Runs: 5}, catalog)
	if e.Jobs != 5 || e.GitHubMins != 0 {
		t.Errorf("custom estimate = %+v", e)
	}
}
