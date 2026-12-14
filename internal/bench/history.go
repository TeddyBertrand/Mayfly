// Builds the history table: the Mayfly median of each workflow at each marked step.

package bench

import (
	"slices"
	"time"
)

// percentScale turns a fraction into a CSS width percentage.
const percentScale = 100.0

// History is the Mayfly median of each workflow at each step marked in the manifest.
type History struct {
	Steps []string
	Rows  []HistoryRow
}

// HistoryRow is one workflow across the history steps.
type HistoryRow struct {
	Workflow string
	Cells    []HistoryCell
}

// HistoryCell is one median, with its width relative to the table's largest median.
// Empty marks a step that did not run the workflow.
type HistoryCell struct {
	Median  string
	Percent float64
	Empty   bool
}

// BuildHistory tabulates the Mayfly median of each workflow at each history run, with workflows in the
// order they first appear. sums maps a run's CSV name to its summaries.
func BuildHistory(runs []Run, sums map[string][]CellSummary) History {
	type step struct{ workflow, csv string }
	var h History
	var workflows []string
	medians := map[step]time.Duration{}
	var top time.Duration
	for _, r := range runs {
		h.Steps = append(h.Steps, r.History)
		for _, s := range sums[r.CSV] {
			if s.Runner != MayflyRunner || s.Total.N == 0 {
				continue
			}
			if !slices.Contains(workflows, s.Workflow) {
				workflows = append(workflows, s.Workflow)
			}
			medians[step{s.Workflow, r.CSV}] = s.Total.Median
			top = max(top, s.Total.Median)
		}
	}
	for _, w := range workflows {
		row := HistoryRow{Workflow: w}
		for _, r := range runs {
			d, ok := medians[step{w, r.CSV}]
			if !ok {
				row.Cells = append(row.Cells, HistoryCell{Empty: true})
				continue
			}
			row.Cells = append(row.Cells, HistoryCell{Median: fmtSecs(d), Percent: round(float64(d) / float64(top) * percentScale)})
		}
		h.Rows = append(h.Rows, row)
	}
	return h
}
