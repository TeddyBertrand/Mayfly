// Builds what the benchmark pages show: the start form, estimates, findings and past runs.

package benchui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
	// cpuSuffix names the computer a CPU sweep adds per value, e.g. mayfly-cpu2.
	cpuSuffix = "-cpu"
	// noValue stands for a number that could not be measured.
	noValue = "—"
	// restartCost is the time the estimate adds for each restart of Mayfly in a CPU sweep.
	restartCost = time.Minute
)

var (
	// cpuChoices are the CPUs-per-job values offered for a sweep.
	cpuChoices = []string{"1", "2", "4", "8"}
	// workerChoices are the jobs-at-once settings offered; 0 keeps the usual one.
	workerChoices = []int{0, 1, 2, 4, 8, 16}
	// burstChoices are the burst sizes offered; 1 sends one job at a time.
	burstChoices = []int{1, 5, 10, 20}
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
	// CPUs are the CPUs-per-job values of a sweep; each becomes its own Mayfly computer. Empty keeps the usual.
	CPUs []string
	// Workers is how many jobs Mayfly runs at once; 0 keeps the usual setting.
	Workers int
	// Burst is how many copies of each job are sent at once; 1 sends one at a time.
	Burst  int
	Jobs   []string
	Preset string
	Warmup int
	Runs   int
	Name   string
}

// stage is one Mayfly setting of a run and the runner types measured under it.
type stage struct {
	Target  Target
	Runners []string
	Tagged  []string
}

// stages splits f's runners into one stage per CPU value, adding a computer per Mayfly runner and value
// (mayfly-cpu2) with the Mayfly runner's labels; other runners go with the first stage. Without a sweep it
// returns one stage. It also returns the labels of every runner, added ones included.
func (f Form) stages(catalog bench.Catalog) ([]stage, map[string][]string, error) {
	labels, err := catalog.Labels(f.Runners)
	if err != nil {
		return nil, nil, err
	}
	var others, mayflys []string
	for _, r := range f.Runners {
		if d, _ := catalog.Find(r); d.Kind == bench.KindMayfly {
			mayflys = append(mayflys, r)
		} else {
			others = append(others, r)
		}
	}
	if len(f.CPUs) == 0 || len(mayflys) == 0 {
		return []stage{{Target: Target{Version: f.Version, Workers: f.Workers}, Runners: f.Runners, Tagged: mayflys}}, labels, nil
	}
	out := make([]stage, 0, len(f.CPUs))
	for i, cpus := range f.CPUs {
		if !cpuPattern.MatchString(cpus) {
			return nil, nil, fmt.Errorf("%q is not a number of CPUs such as 2 or 1.5", cpus)
		}
		st := stage{Target: Target{Version: f.Version, CPUs: cpus, Workers: f.Workers}}
		if i == 0 {
			st.Runners = slices.Clone(others)
		}
		for _, m := range mayflys {
			name := m + cpuSuffix + slug(cpus)
			labels[name] = labels[m]
			st.Runners, st.Tagged = append(st.Runners, name), append(st.Tagged, name)
		}
		out = append(out, st)
	}
	return out, labels, nil
}

// runners returns every runner type of stages, in order.
func runners(stages []stage) []string {
	var out []string
	for _, st := range stages {
		out = append(out, st.Runners...)
	}
	return out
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
	base, cpus := splitSweep(name)
	i := slices.IndexFunc(n.runners, func(d bench.RunnerDef) bool { return d.Name == base })
	if i < 0 {
		return name
	}
	title := n.runners[i].Title
	if n.runners[i].Kind == bench.KindMayfly && n.version != "" {
		title = n.version
	}
	if cpus != "" && n.runners[i].Kind == bench.KindMayfly {
		title += ", " + cpus + " CPUs per job"
	}
	return title
}

// kind returns the kind of runner name, a sweep's computer counting as its Mayfly runner; empty when the
// catalog no longer has it.
func (n names) kind(name string) string {
	base, _ := splitSweep(name)
	for _, d := range n.runners {
		if d.Name == base {
			return d.Kind
		}
	}
	return ""
}

// splitSweep splits a computer a CPU sweep added, mayfly-cpu1-5, into its runner and CPU value, mayfly and
// 1.5; other names come back whole with no CPU value.
func splitSweep(name string) (base, cpus string) {
	i := strings.LastIndex(name, cpuSuffix)
	if i < 0 {
		return name, ""
	}
	v := strings.ReplaceAll(name[i+len(cpuSuffix):], "-", ".")
	if !cpuPattern.MatchString(v) {
		return name, ""
	}
	return name[:i], v
}

// burstRow is one burst in the live panel, with unknown Mayfly counts shown as a dash.
type burstRow struct {
	Job, Runner                    string
	Iteration                      int
	Warmup                         bool
	Sent, Succeeded                int
	MeanWait, LongestWait, Slowest string
	Hits, Misses, ColdBoots        string
	PeakMemory                     string
}

// newBurstRow formats b with the titles of n.
func newBurstRow(b Burst, n names) burstRow {
	count := func(v int) string {
		if v == unknown {
			return noValue
		}
		return strconv.Itoa(v)
	}
	mem := noValue
	if b.PeakMemory > 0 {
		mem = strconv.FormatUint(b.PeakMB(), 10) + " MB"
	}
	return burstRow{Job: n.job(b.Workflow), Runner: n.runner(b.Runner), Iteration: b.Iteration + 1, Warmup: b.Warmup,
		Sent: b.Size, Succeeded: b.Succeeded, MeanWait: seconds(b.MeanQueue), LongestWait: seconds(b.MaxQueue),
		Slowest: seconds(b.MaxTotal), Hits: count(b.Hits), Misses: count(b.Misses), ColdBoots: count(b.ColdBoots), PeakMemory: mem}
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
	// BurstRows lists the bursts, latest first.
	BurstRows []burstRow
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
	// CPUChoices, WorkerChoices and BurstChoices are the options of the pressure tests.
	CPUChoices    []string
	WorkerChoices []int
	BurstChoices  []int
	Presets       []preset
	Templates     []Template
	Error         string
	AddRunner     addRunnerForm
	AddJob        addJobForm
	Estimate      estimate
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
	n.version = s.Mayfly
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
	for i := len(s.Bursts) - 1; i >= 0; i-- {
		v.BurstRows = append(v.BurstRows, newBurstRow(s.Bursts[i], n))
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
	// A burst's copies run side by side, so it lasts about one job when the runners are free.
	perRunner := len(f.Jobs) * (warmup + runs)
	burst := max(f.Burst, 1)
	var e estimate
	sweeps := 0
	for _, r := range f.Runners {
		d, _ := catalog.Find(r)
		copies := 1
		if d.Kind == bench.KindMayfly {
			copies = max(len(f.CPUs), 1)
			sweeps += len(f.CPUs)
		}
		e.Jobs += perRunner * copies * burst
		e.Minutes += int((time.Duration(perRunner*copies) * assumedJob).Minutes())
		if d.Kind == bench.KindHosted {
			e.GitHubMins += perRunner * burst * int(assumedJob.Minutes())
		}
	}
	e.Minutes += sweeps * int(restartCost.Minutes())
	return e
}

// runName returns the posted name, or one made from the compared runners, such as mayfly-0-4-6-vs-hosted.
func runName(f Form, catalog bench.Catalog) string {
	if f.Name != "" {
		return f.Name
	}
	parts := make([]string, 0, len(f.Runners))
	for _, r := range f.Runners {
		if d, ok := catalog.Find(r); ok && d.Kind == bench.KindMayfly {
			if f.Version != "" {
				r += "-" + f.Version
			}
			if len(f.CPUs) > 0 {
				r += "-cpus-" + strings.Join(f.CPUs, "-")
			}
		}
		parts = append(parts, r)
	}
	name := strings.Join(parts, "-vs-")
	if f.Burst > 1 {
		name += "-burst-" + strconv.Itoa(f.Burst)
	}
	return slug(name)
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
		if name := filepath.Base(p); !bench.IsSideFile(name) {
			names = append(names, name)
		}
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
