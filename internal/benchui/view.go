package benchui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/bench"
)

const (
	// recentJobs is how many of the latest jobs the live panel lists.
	recentJobs = 12
	// percentScale turns a fraction into a progress percentage.
	percentScale = 100.0
	// unlistedHeading groups the CSVs runs.json does not mention, such as runs started from this UI.
	unlistedHeading = "Not in runs.json yet"
	// startedLayout shows when a run started, in UTC like the file names.
	startedLayout = "15:04 UTC"
	// assumedJob is a rough upper bound of one job, dispatch and queue included, for the estimate.
	assumedJob = 2 * time.Minute
	// maxSlug caps generated names, which become file names.
	maxSlug = 60
	// presetCustom takes warm-up and tries from the advanced fields.
	presetCustom = "custom"
)

// slugUnsafe matches what a generated name cannot hold.
var slugUnsafe = regexp.MustCompile(`[^a-z0-9]+`)

// preset is one choice of how careful a benchmark is.
type preset struct {
	ID          string
	Title       string
	Description string
	Warmup      int
	Runs        int
}

// presets go from a quick look to what the published results use.
var presets = []preset{
	{"quick", "Quick look", "Each job once, no warm-up. A few minutes; the numbers are rough.", 0, 1},
	{"normal", "Normal", "One warm-up, then each job three times. Enough to see a clear difference.", 1, 3},
	{"publishable", "Publishable", "Two warm-ups, then each job ten times, as the published results do. Takes a while.", 2, 10},
}

// Form is the start form's values: the defaults on first load, what was posted after an error.
type Form struct {
	Runners []string
	Version string
	Jobs    []string
	Preset  string
	Warmup  int
	Runs    int
	Name    string
}

// counts returns the warm-up and measured tries per job the chosen preset stands for.
func (f Form) counts() (warmup, runs int) {
	for _, p := range presets {
		if p.ID == f.Preset {
			return p.Warmup, p.Runs
		}
	}
	return f.Warmup, f.Runs
}

// names turns runner and job names into what the page shows.
type names struct {
	runners []bench.RunnerDef
	jobs    map[string]string
	version string
}

// runner returns the title of runner name, with the Mayfly version under test when there is one.
func (n names) runner(name string) string {
	i := slices.IndexFunc(n.runners, func(d bench.RunnerDef) bool { return d.Name == name })
	if i < 0 {
		return name
	}
	if n.runners[i].Kind == bench.KindMayfly && n.version != "" {
		return n.version
	}
	return n.runners[i].Title
}

// kind returns the kind of runner name, empty when the catalog no longer has it.
func (n names) kind(name string) string {
	for _, d := range n.runners {
		if d.Name == name {
			return d.Kind
		}
	}
	return ""
}

// job returns the title of job name.
func (n names) job(name string) string {
	if t, ok := n.jobs[name]; ok {
		return t
	}
	return name
}

// legendItem is one runner of a chart's legend.
type legendItem struct {
	Name  string
	Title string
}

// liveView is what the live panel shows: the progress, findings and chart of the current or last run.
type liveView struct {
	State
	HasRun   bool
	Started  string
	Took     string
	Percent  float64
	Failed   int
	Chart    bench.Chart
	Legend   []legendItem
	Findings []string
	Recent   []jobRow
	NowJob   string
	NowOn    string
}

// jobRow is one finished job in the live panel's list.
type jobRow struct {
	Job        string
	Runner     string
	Iteration  int
	Warmup     bool
	Conclusion string
	Total      string
	RunnerName string
	Bad        bool
}

// runnerCard is a runner of the catalog in the start form.
type runnerCard struct {
	bench.RunnerDef
	Checked bool
}

// jobCard is a job of the demo repository in the start form.
type jobCard struct {
	Job
	Checked bool
}

// jobGroup is a named set of jobs, such as the full benchmark, shown apart with a button that picks them all.
type jobGroup struct {
	Name string
	ID   string
	Jobs []jobCard
}

// groupJobs splits cards into those without a group and the groups, both in the order given.
func groupJobs(cards []jobCard) (loose []jobCard, groups []jobGroup) {
	for _, c := range cards {
		if c.Group == "" {
			loose = append(loose, c)
			continue
		}
		i := slices.IndexFunc(groups, func(g jobGroup) bool { return g.Name == c.Group })
		if i < 0 {
			groups = append(groups, jobGroup{Name: c.Group, ID: slug(c.Group)})
			i = len(groups) - 1
		}
		groups[i].Jobs = append(groups[i].Jobs, c)
	}
	return loose, groups
}

// addRunnerForm and addJobForm hold what was typed in the "add" forms, to show it again after an error.
type addRunnerForm struct {
	Title, Labels, Description, Error string
}

// addJobForm is the "add a job" form; Template is the built-in job it started from, if any.
type addJobForm struct {
	Template, Title, Description, Steps, Error string
}

// estimate is the summary shown above the Start button.
type estimate struct {
	Jobs       int
	Minutes    int
	GitHubMins int
	Missing    string
}

// startView is the start form with everything it offers.
type startView struct {
	Form      Form
	Runners   []runnerCard
	Jobs      []jobCard
	Groups    []jobGroup
	JobsError string
	Versions  []string
	VersNote  string
	CanSwitch bool
	Presets   []preset
	Templates []Template
	Error     string
	AddRunner addRunnerForm
	AddJob    addJobForm
	Estimate  estimate
}

// pastGroup is a section of runs.json, or the CSVs it does not list, with links to each run.
type pastGroup struct {
	Heading string
	Setup   string
	Runs    []pastRun
}

// pastRun is one CSV of the results directory.
type pastRun struct {
	Name string
	CSV  string
}

// homeView is the whole home page.
type homeView struct {
	Live    liveView
	Start   startView
	History bench.History
	Past    []pastGroup
}

// pastView is the page of one past run.
type pastView struct {
	Heading  string
	Setup    string
	Name     string
	CSV      string
	Jobs     int
	Failed   int
	Chart    bench.Chart
	Legend   []legendItem
	Findings []string
}

// newLiveView computes the live panel from a state snapshot.
func newLiveView(s State, n names) liveView {
	n.version = s.Label
	v := liveView{State: s, HasRun: s.CSV != "", Started: s.StartedAt.UTC().Format(startedLayout)}
	if !s.Running && !s.EndedAt.IsZero() {
		v.Took = s.EndedAt.Sub(s.StartedAt).Truncate(time.Second).String()
	}
	if s.Total > 0 {
		v.Percent = float64(s.Done) / float64(s.Total) * percentScale
	}
	if s.Current != nil {
		v.NowJob, v.NowOn = n.job(s.Current.Workflow), n.runner(s.Current.Runner)
	}
	sums := bench.Summaries(s.Records)
	for _, c := range sums {
		v.Failed += c.Failed
	}
	v.Chart, v.Legend, v.Findings = bench.NewChart(sums), legend(sums, n), findings(sums, n)
	for i := len(s.Records) - 1; i >= 0 && len(v.Recent) < recentJobs; i-- {
		r := s.Records[i]
		row := jobRow{Job: n.job(r.Workflow), Runner: n.runner(r.Runner), Iteration: r.Iteration + 1, Warmup: r.Warmup,
			Conclusion: r.Conclusion, RunnerName: r.RunnerName, Bad: r.Conclusion != bench.ConclusionSuccess}
		if !row.Bad {
			row.Total = seconds(r.Total)
		}
		v.Recent = append(v.Recent, row)
	}
	return v
}

// legend lists the runners of sums once each, in order of appearance.
func legend(sums []bench.CellSummary, n names) []legendItem {
	var out []legendItem
	for _, c := range sums {
		if !slices.ContainsFunc(out, func(l legendItem) bool { return l.Name == c.Runner }) {
			out = append(out, legendItem{Name: c.Runner, Title: n.runner(c.Runner)})
		}
	}
	return out
}

// findings says, for each job, how every runner compares with the reference: GitHub's computers when they ran
// it, else the first runner. Cells without a successful measured job are skipped.
func findings(sums []bench.CellSummary, n names) []string {
	var jobs []string
	byJob := map[string][]bench.CellSummary{}
	for _, c := range sums {
		if c.Total.N == 0 {
			continue
		}
		if _, ok := byJob[c.Workflow]; !ok {
			jobs = append(jobs, c.Workflow)
		}
		byJob[c.Workflow] = append(byJob[c.Workflow], c)
	}
	var out []string
	for _, job := range jobs {
		cells := byJob[job]
		ref := cells[0]
		if i := slices.IndexFunc(cells, func(c bench.CellSummary) bool { return n.kind(c.Runner) == bench.KindHosted }); i >= 0 {
			ref = cells[i]
		}
		for _, c := range cells {
			if c.Runner == ref.Runner {
				continue
			}
			out = append(out, compare(n.runner(c.Runner), n.job(job), c.Total.Median, n.runner(ref.Runner), ref.Total.Median))
		}
	}
	return out
}

// compare writes one finding as a sentence, rounding to whole seconds.
func compare(runner, job string, took time.Duration, ref string, refTook time.Duration) string {
	diff := took.Round(time.Second) - refTook.Round(time.Second)
	switch {
	case diff < 0:
		return fmt.Sprintf("%s ran %q in %s, %s faster than %s (%s).", runner, job, seconds(took), seconds(-diff), ref, seconds(refTook))
	case diff > 0:
		return fmt.Sprintf("%s ran %q in %s, %s slower than %s (%s).", runner, job, seconds(took), seconds(diff), ref, seconds(refTook))
	}
	return fmt.Sprintf("%s ran %q in %s, as fast as %s.", runner, job, seconds(took), ref)
}

// seconds shows d in whole seconds, e.g. "13 s".
func seconds(d time.Duration) string {
	return fmt.Sprintf("%d s", int(d.Round(time.Second).Seconds()))
}

// newEstimate counts the jobs a form starts and roughly how long they take and how many GitHub minutes they use.
// GitHub bills each job rounded up to the minute, so assumedJob is counted whole.
func newEstimate(f Form, catalog bench.Catalog) estimate {
	switch {
	case len(f.Runners) == 0 && len(f.Jobs) == 0:
		return estimate{Missing: "Pick at least one computer and one job."}
	case len(f.Runners) == 0:
		return estimate{Missing: "Pick at least one computer to compare."}
	case len(f.Jobs) == 0:
		return estimate{Missing: "Pick at least one job."}
	}
	warmup, runs := f.counts()
	perRunner := len(f.Jobs) * (warmup + runs)
	e := estimate{Jobs: perRunner * len(f.Runners)}
	e.Minutes = int((time.Duration(e.Jobs) * assumedJob).Minutes())
	for _, r := range f.Runners {
		if d, ok := catalog.Find(r); ok && d.Kind == bench.KindHosted {
			e.GitHubMins += perRunner * int(assumedJob.Minutes())
		}
	}
	return e
}

// runName returns the posted name, or one made from the compared runners, such as mayfly-0-4-6-vs-hosted.
func runName(f Form, catalog bench.Catalog) string {
	if f.Name != "" {
		return f.Name
	}
	parts := make([]string, 0, len(f.Runners))
	for _, r := range f.Runners {
		if d, ok := catalog.Find(r); ok && d.Kind == bench.KindMayfly && f.Version != "" {
			r += "-" + f.Version
		}
		parts = append(parts, r)
	}
	return slug(strings.Join(parts, "-vs-"))
}

// slug turns free text into lowercase words joined by single dashes, at most maxSlug long.
func slug(s string) string {
	s = strings.Trim(slugUnsafe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > maxSlug {
		s = strings.TrimRight(s[:maxSlug], "-")
	}
	return s
}

// readManifest reads runs.json from dir; a missing file is an empty manifest, so every CSV shows as unlisted.
func readManifest(dir string) (bench.Manifest, error) {
	f, err := os.Open(filepath.Join(dir, bench.ManifestFile))
	if errors.Is(err, fs.ErrNotExist) {
		return bench.Manifest{}, nil
	}
	if err != nil {
		return bench.Manifest{}, err
	}
	defer func() { _ = f.Close() }()
	return bench.ReadManifest(f)
}

// listPast groups the CSVs of dir by their runs.json section, then lists the others newest first.
// Excluded CSVs are left out, as everywhere else.
func listPast(dir string, m bench.Manifest) ([]pastGroup, error) {
	csvs, err := csvFiles(dir)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	var groups []pastGroup
	for _, s := range m.Sections {
		g := pastGroup{Heading: s.Heading, Setup: s.Setup}
		for _, r := range s.Runs {
			known[r.CSV] = true
			if slices.Contains(csvs, r.CSV) {
				g.Runs = append(g.Runs, pastRun{Name: r.Name, CSV: r.CSV})
			}
		}
		if len(g.Runs) > 0 {
			groups = append(groups, g)
		}
	}
	for _, e := range m.Excluded {
		known[e.CSV] = true
	}
	other := pastGroup{Heading: unlistedHeading}
	for _, c := range slices.Backward(csvs) {
		if !known[c] {
			other.Runs = append(other.Runs, pastRun{Name: strings.TrimSuffix(c, csvExt), CSV: c})
		}
	}
	if len(other.Runs) > 0 {
		groups = append([]pastGroup{other}, groups...)
	}
	return groups, nil
}

// csvFiles returns the names of the CSV files in dir, sorted.
func csvFiles(dir string) ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*"+csvExt))
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(paths))
	for _, p := range paths {
		names = append(names, filepath.Base(p))
	}
	slices.Sort(names)
	return names, nil
}

// readRecords reads the records of the CSV name in dir.
func readRecords(dir, name string) ([]bench.Record, error) {
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	recs, err := bench.ReadRecords(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return recs, nil
}

// buildHistory reads the history runs of m and tabulates them.
func buildHistory(dir string, m bench.Manifest) (bench.History, error) {
	runs := m.HistoryRuns()
	sums := map[string][]bench.CellSummary{}
	for _, r := range runs {
		recs, err := readRecords(dir, r.CSV)
		if err != nil {
			return bench.History{}, err
		}
		sums[r.CSV] = bench.Summaries(recs)
	}
	return bench.BuildHistory(runs, sums), nil
}
