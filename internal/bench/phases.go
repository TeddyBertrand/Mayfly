// Groups a job's steps into phases by name and writes the time each phase took.

package bench

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// phase is a kind of work a step does.
type phase int

// The phases, in the order of the table's columns.
const (
	phaseSetup phase = iota
	phaseDeps
	phaseCompile
	phaseTests
	phaseOther
	phaseCount
)

// phaseRules maps step names to phases; the first match wins, and a name that matches none is "other".
// Order matters: "Compile tests" and "Build tests" compile, they do not run tests.
var phaseRules = []struct {
	phase phase
	name  *regexp.Regexp
}{
	{phaseOther, regexp.MustCompile(`(?i)^(set up job|complete job|post |rb-probe)`)},
	{phaseCompile, regexp.MustCompile(`(?i)^(build|compile)\b`)},
	{phaseTests, regexp.MustCompile(`(?i)\b(tests?|pytest)\b`)},
	{phaseDeps, regexp.MustCompile(`(?i)(download dependencies|install dependencies|install deps|install playwright|install linux build|pnpm install|npm ci|uv sync|^install$)`)},
	{phaseSetup, regexp.MustCompile(`(?i)(set ?up|check ?out|toolchain|install (pnpm|node)|cache|checkpoint)`)},
}

// phaseOf returns the phase of the step called name.
func phaseOf(name string) phase {
	for _, r := range phaseRules {
		if r.name.MatchString(name) {
			return r.phase
		}
	}
	return phaseOther
}

// PhaseSummary is one cell's median time per phase over its counted runs that have steps.
type PhaseSummary struct {
	Cell
	N      int
	Phases [phaseCount]time.Duration
	// Steps is the median time of all steps together, queue excluded.
	Steps time.Duration
}

// CompileShare returns the compile phase as a fraction of the time all steps took.
func (s PhaseSummary) CompileShare() float64 {
	if s.Steps == 0 {
		return 0
	}
	return float64(s.Phases[phaseCompile]) / float64(s.Steps)
}

// PhaseSummaries summarizes the steps of recs by cell, in the order cells first appear.
// Cells without a counted run with steps are left out.
func PhaseSummaries(recs []Record) []PhaseSummary {
	var order []Cell
	phases := map[Cell]*[phaseCount][]time.Duration{}
	totals := map[Cell][]time.Duration{}
	for _, r := range recs {
		if !r.Counts() || len(r.Steps) == 0 {
			continue
		}
		c := Cell{r.Workflow, r.Runner}
		if _, ok := phases[c]; !ok {
			order = append(order, c)
			phases[c] = &[phaseCount][]time.Duration{}
		}
		var sum [phaseCount]time.Duration
		var total time.Duration
		for _, s := range r.Steps {
			sum[phaseOf(s.Name)] += s.Duration
			total += s.Duration
		}
		for p, d := range sum {
			phases[c][p] = append(phases[c][p], d)
		}
		totals[c] = append(totals[c], total)
	}
	out := make([]PhaseSummary, 0, len(order))
	for _, c := range order {
		s := PhaseSummary{Cell: c, N: len(totals[c]), Steps: Summarize(totals[c]).Median}
		for p, ds := range phases[c] {
			s.Phases[p] = Summarize(ds).Median
		}
		out = append(out, s)
	}
	return out
}

// WritePhases writes the phase table of recs as Markdown; records without steps write nothing.
func WritePhases(w io.Writer, recs []Record) error {
	sums := PhaseSummaries(recs)
	if len(sums) == 0 {
		return nil
	}
	lines := []string{
		"", "Median time per step phase, queue excluded. A test step that also compiles counts as tests.", "",
		"| workflow | runner | n | setup and toolchains | dependencies | compile | tests | other | all steps | compile share |",
		"|---|---|---|---|---|---|---|---|---|---|",
	}
	for _, s := range sums {
		cells := []string{s.Workflow, s.Runner, fmt.Sprint(s.N)}
		for _, d := range s.Phases {
			cells = append(cells, fmtSecs(d))
		}
		cells = append(cells, fmtSecs(s.Steps), fmt.Sprintf("%.0f%%", s.CompileShare()*percent))
		lines = append(lines, "| "+strings.Join(cells, " | ")+" |")
	}
	_, err := fmt.Fprintln(w, strings.Join(lines, "\n"))
	return err
}
