package bench

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"slices"
	"time"
)

// percentScale turns a fraction into a CSS width percentage.
const percentScale = 100.0

//go:embed page.html.tmpl
var pageSource string

// pageTemplate is parsed once; html/template escapes every value it inserts, names and setups included.
var pageTemplate = template.Must(template.New("page").Parse(pageSource))

// Links holds the URLs the page points to: the directory of result files and the benchmarks write-up.
type Links struct {
	Results string
	Docs    string
}

// Page is everything the results page shows, computed before the template runs.
type Page struct {
	Docs     string
	Runners  []string
	History  History
	Sections []PageSection
	Excluded []Excluded
}

// PageSection is one benchmark of the write-up with a chart per run.
type PageSection struct {
	Heading string
	Setup   string
	DocURL  string
	Runs    []PageRun
}

// PageRun is one CSV: its links, how many measured jobs it holds and its chart.
type PageRun struct {
	Name       string
	CSVURL     string
	SummaryURL string
	Jobs       int
	Failed     int
	Chart      Chart
}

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

// BuildPage reads every run of the manifest through load and computes the page.
func BuildPage(m Manifest, load func(csv string) ([]Record, error), links Links) (Page, error) {
	p := Page{Docs: links.Docs, Excluded: m.Excluded}
	sums := map[string][]CellSummary{}
	for _, s := range m.Sections {
		ps := PageSection{Heading: s.Heading, Setup: s.Setup, DocURL: links.Docs + "#" + Anchor(s.Heading)}
		for _, r := range s.Runs {
			recs, err := load(r.CSV)
			if err != nil {
				return Page{}, fmt.Errorf("%s: %w", r.CSV, err)
			}
			cs := Summaries(recs)
			sums[r.CSV] = cs
			pr := PageRun{Name: r.Name, CSVURL: links.Results + r.CSV, SummaryURL: links.Results + SummaryFile(r.CSV), Chart: NewChart(cs)}
			for _, c := range cs {
				pr.Jobs += c.Total.N + c.Failed
				pr.Failed += c.Failed
				if !slices.Contains(p.Runners, c.Runner) {
					p.Runners = append(p.Runners, c.Runner)
				}
			}
			ps.Runs = append(ps.Runs, pr)
		}
		p.Sections = append(p.Sections, ps)
	}
	p.History = buildHistory(m.HistoryRuns(), sums)
	return p, nil
}

// buildHistory tabulates the Mayfly median of each workflow at each history run,
// with workflows in the order they first appear.
func buildHistory(runs []Run, sums map[string][]CellSummary) History {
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

// WritePage renders the page as one self-contained HTML document.
func WritePage(w io.Writer, p Page) error {
	return pageTemplate.Execute(w, p)
}
