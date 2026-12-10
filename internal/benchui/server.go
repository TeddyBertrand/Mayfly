// The benchmark UI's HTTP server: pages, live updates and the host and origin checks.

package benchui

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/bench"
	"github.com/TeddyBertrand/Mayfly/internal/github"
	"github.com/TeddyBertrand/Mayfly/internal/logkey"
)

const (
	// sseEvent names the event that carries the live panel; the page swaps it in with sse-swap.
	sseEvent = "live"
	// loopbackName is the host name accepted next to the listen address.
	loopbackName = "localhost"
	// githubWait bounds the GitHub and Docker calls one page load makes.
	githubWait = 10 * time.Second
	// versionsTTL is how long the list of Mayfly releases is kept.
	versionsTTL = 10 * time.Minute
)

//go:embed templates/*.tmpl
var templateFS embed.FS

//go:embed static/*.js
var staticFS embed.FS

// templates holds every page and fragment; html/template escapes each value it inserts.
var templates = template.Must(template.New("").Funcs(template.FuncMap{"inc": inc, "has": slices.Contains[[]string], "slug": slug}).
	ParseFS(templateFS, "templates/*.tmpl"))

// inc turns a zero-based iteration into the one-based number the page shows.
func inc(n int) int {
	return n + 1
}

// Options configures a Server.
type Options struct {
	// Dir holds the results; CatalogPath the runner catalog.
	Dir         string
	CatalogPath string
	// Base holds the run settings the form does not change: repository, ref, polling, and the host tag used
	// with the usual Mayfly.
	Base bench.Config
	// Defaults fills the form on first load.
	Defaults Form
	// Hosts are the host:port values browsers reach the UI at; any other Host header is refused.
	Hosts []string
	// API reads releases and runners; Jobs lists and saves the benchmark workflows.
	API        RepoAPI
	Jobs       *JobStore
	MayflyRepo string
	// Mayfly switches versions and settings; nil when the UI has no access to Docker.
	Mayfly *Mayfly
	// Probe reads Mayfly's metrics and worker memory during bursts; nil records burst times only.
	Probe  *Probe
	Now    func() time.Time
	Logger *slog.Logger
}

// Server serves the UI of one Manager.
type Server struct {
	m   *Manager
	o   Options
	mux *http.ServeMux

	// catalogMu serializes changes to the runner catalog file.
	catalogMu sync.Mutex

	versionsMu sync.Mutex
	versions   []string
	fetched    time.Time
}

// NewServer returns the UI for m.
func NewServer(m *Manager, o Options) (*Server, error) {
	if len(o.Hosts) == 0 {
		return nil, errors.New("no allowed host")
	}
	s := &Server{m: m, o: o, mux: http.NewServeMux()}
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	s.mux.HandleFunc("GET /{$}", s.home)
	s.mux.HandleFunc("POST /runs", s.start)
	s.mux.HandleFunc("POST /stop", s.stop)
	s.mux.HandleFunc("POST /estimate", s.estimate)
	s.mux.HandleFunc("POST /runners", s.addRunner)
	s.mux.HandleFunc("POST /jobs", s.addJob)
	s.mux.HandleFunc("GET /jobs/template", s.jobTemplate)
	s.mux.HandleFunc("GET /checks", s.checks)
	s.mux.HandleFunc("GET /events", s.events)
	s.mux.HandleFunc("GET /past/{csv}", s.past)
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	return s, nil
}

// LoopbackHosts returns the hosts a browser on this machine uses for a server listening on the loopback addr:
// addr itself and localhost with the same port.
func LoopbackHosts(addr string) ([]string, error) {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	return []string{addr, net.JoinHostPort(loopbackName, port)}, nil
}

// ServeHTTP refuses requests addressed to another host or posted from another site, then routes them.
// The Host check stops DNS rebinding; the Origin check stops cross-site requests from spending the token.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !slices.Contains(s.o.Hosts, r.Host) {
		s.o.Logger.Warn("request refused", logkey.Host, r.Host, logkey.Reason, "host")
		http.Error(w, "unknown host", http.StatusMisdirectedRequest)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		origin := r.Header.Get("Origin")
		if (origin != "" && origin != "http://"+r.Host) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			s.o.Logger.Warn("request refused", logkey.Origin, origin, logkey.Reason, "origin")
			http.Error(w, "cross-site request", http.StatusForbidden)
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// home renders the page with the default form.
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	s.renderHome(w, r, http.StatusOK, startView{Form: s.o.Defaults})
}

// renderHome renders the home page around sv, which carries the form values and any error to show again.
func (s *Server) renderHome(w http.ResponseWriter, r *http.Request, status int, sv startView) {
	ctx, cancel := context.WithTimeout(r.Context(), githubWait)
	defer cancel()
	catalog, err := bench.LoadCatalog(s.o.CatalogPath)
	if err != nil {
		s.fail(w, err)
		return
	}
	jobs, jobsErr := s.o.Jobs.List(ctx)
	if jobsErr != nil {
		s.o.Logger.Warn("list jobs failed", logkey.Err, jobsErr)
		sv.JobsError = "The list of jobs could not be read from GitHub: " + jobsErr.Error()
	}
	for _, d := range catalog.Runners {
		sv.Runners = append(sv.Runners, runnerCard{RunnerDef: d, Checked: slices.Contains(sv.Form.Runners, d.Name)})
	}
	cards := make([]jobCard, 0, len(jobs))
	for _, j := range jobs {
		cards = append(cards, jobCard{Job: j, Checked: slices.Contains(sv.Form.Jobs, j.Name)})
	}
	sv.Jobs, sv.Groups = groupJobs(cards)
	sv.CanSwitch = s.o.Mayfly != nil
	if sv.CanSwitch {
		if sv.Versions, err = s.releases(ctx); err != nil {
			s.o.Logger.Warn("list releases failed", logkey.Err, err)
			sv.VersNote = "The list of Mayfly versions could not be read from GitHub."
		}
	}
	sv.Presets = presets
	sv.CPUChoices, sv.WorkerChoices, sv.BurstChoices = cpuChoices, workerChoices, burstChoices
	if sv.Templates, err = Templates(); err != nil {
		s.fail(w, err)
		return
	}
	sv.Estimate = newEstimate(sv.Form, catalog)

	m, err := readManifest(s.o.Dir)
	if err != nil {
		s.fail(w, err)
		return
	}
	v := homeView{Live: newLiveView(s.m.Snapshot(), s.names(ctx, catalog)), Start: sv}
	if v.History, err = buildHistory(s.o.Dir, m); err != nil {
		s.fail(w, err)
		return
	}
	if v.Past, err = listPast(s.o.Dir, m); err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, status, "home", v)
}

// start starts a run from the posted form and returns to the home page, or shows the form again with the error.
func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	form, err := parseForm(r)
	if err == nil {
		err = s.startRun(form)
	}
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrBusy) {
			status = http.StatusConflict
		}
		s.renderHome(w, r, status, startView{Form: form, Error: err.Error()})
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// startRun checks the form against the catalog, builds the run and its Mayfly setup, and starts it.
func (s *Server) startRun(form Form) error {
	catalog, err := bench.LoadCatalog(s.o.CatalogPath)
	if err != nil {
		return err
	}
	if est := newEstimate(form, catalog); est.Missing != "" {
		return errors.New(est.Missing)
	}
	for _, j := range form.Jobs {
		if !jobNamePattern.MatchString(j) {
			return fmt.Errorf("unknown job %q", j)
		}
	}
	stages, labels, err := form.stages(catalog)
	if err != nil {
		return err
	}
	cfg := s.o.Base
	cfg.Workflows, cfg.Runners, cfg.Labels, cfg.Burst = form.Jobs, runners(stages), labels, form.Burst
	cfg.Warmup, cfg.Runs = form.counts()
	plan := Plan{Probe: s.o.Probe}
	if form.Version != "" {
		plan.Mayfly = "Mayfly " + form.Version
	}
	for _, st := range stages {
		ps := Stage{Runners: st.Runners, Tagged: st.Tagged}
		if st.Target.Changes() && len(st.Tagged) > 0 {
			if s.o.Mayfly == nil {
				return errors.New("this page cannot change Mayfly: it has no access to Docker. Keep \"your usual Mayfly\" and its settings")
			}
			target := st.Target
			ps.Label = target.String()
			ps.Prepare = func(ctx context.Context, say func(string)) (string, error) {
				return s.o.Mayfly.Prepare(ctx, target, say)
			}
			plan.Restore = s.o.Mayfly.Restore
		}
		plan.Stages = append(plan.Stages, ps)
	}
	name := runName(form, catalog)
	if name == "" {
		return errors.New("give the run a name made of letters or digits")
	}
	return s.m.Start(name, cfg, plan)
}

// stop asks the running benchmark to stop and returns to the home page.
func (s *Server) stop(w http.ResponseWriter, r *http.Request) {
	s.m.Stop()
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// estimate renders the summary above the Start button for the posted form; the page asks on every change.
func (s *Server) estimate(w http.ResponseWriter, r *http.Request) {
	form, _ := parseForm(r)
	catalog, err := bench.LoadCatalog(s.o.CatalogPath)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, http.StatusOK, "estimate", newEstimate(form, catalog))
}

// addRunner adds a self-hosted runner type to the catalog from the posted title and labels.
func (s *Server) addRunner(w http.ResponseWriter, r *http.Request) {
	in := addRunnerForm{Title: strings.TrimSpace(r.FormValue("title")), Labels: r.FormValue("labels"),
		Description: strings.TrimSpace(r.FormValue("description"))}
	d := bench.RunnerDef{Name: slug(in.Title), Title: in.Title, Description: in.Description,
		Labels: strings.FieldsFunc(in.Labels, func(c rune) bool { return c == ',' || c == ' ' }), Kind: bench.KindSelfHosted}
	s.catalogMu.Lock()
	catalog, err := bench.LoadCatalog(s.o.CatalogPath)
	if err == nil {
		if err = catalog.Add(d); err == nil {
			err = catalog.Save(s.o.CatalogPath)
		}
	}
	s.catalogMu.Unlock()
	if err != nil {
		in.Error = err.Error()
		s.renderHome(w, r, http.StatusBadRequest, startView{Form: s.o.Defaults, AddRunner: in})
		return
	}
	s.o.Logger.Info("runner type added", logkey.Runner, d.Name)
	http.Redirect(w, r, "/#runners", http.StatusSeeOther)
}

// addJob saves the posted steps as a new benchmark workflow in the demo repository.
func (s *Server) addJob(w http.ResponseWriter, r *http.Request) {
	in := addJobForm{Template: r.FormValue("template"), Title: strings.TrimSpace(r.FormValue("title")),
		Description: strings.TrimSpace(r.FormValue("description")), Steps: r.FormValue("steps")}
	ctx, cancel := context.WithTimeout(r.Context(), githubWait)
	defer cancel()
	name := slug(in.Title)
	if err := s.o.Jobs.Save(ctx, name, in.Title, in.Description, in.Steps); err != nil {
		in.Error = err.Error()
		s.renderHome(w, r, http.StatusBadRequest, startView{Form: s.o.Defaults, AddJob: in})
		return
	}
	s.o.Logger.Info("job added", logkey.Workflow, name)
	http.Redirect(w, r, "/#jobs", http.StatusSeeOther)
}

// jobTemplate renders the "add a job" fields filled from the chosen built-in job, or empty for pasting.
func (s *Server) jobTemplate(w http.ResponseWriter, r *http.Request) {
	tpls, err := Templates()
	if err != nil {
		s.fail(w, err)
		return
	}
	in := addJobForm{}
	if i := slices.IndexFunc(tpls, func(t Template) bool { return t.ID == r.FormValue("template") }); i >= 0 {
		t := tpls[i]
		in = addJobForm{Template: t.ID, Title: t.Title, Description: t.Description, Steps: t.Steps}
	}
	s.render(w, http.StatusOK, "job-fields", in)
}

// check is one line of the readiness list.
type check struct {
	OK   bool
	Text string
}

// checks renders whether the token works, which Mayfly gets jobs, and whether each self-hosted runner is online.
func (s *Server) checks(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), githubWait)
	defer cancel()
	var out []check
	if _, err := s.o.Jobs.List(ctx); err != nil {
		out = append(out, check{Text: "Cannot read the jobs from GitHub (" + err.Error() + "). Check the token this page was started with."})
	} else {
		out = append(out, check{OK: true, Text: "Connected to GitHub."})
	}
	out = append(out, s.mayflyCheck(ctx))
	catalog, err := bench.LoadCatalog(s.o.CatalogPath)
	if err != nil {
		s.fail(w, err)
		return
	}
	out = append(out, s.runnerChecks(ctx, catalog)...)
	s.render(w, http.StatusOK, "checks", out)
}

// mayflyCheck says which Mayfly receives jobs right now.
func (s *Server) mayflyCheck(ctx context.Context) check {
	if s.o.Mayfly == nil {
		return check{Text: "This page has no access to Docker, so it cannot check Mayfly or switch its version."}
	}
	active, err := s.o.Mayfly.Active(ctx)
	switch {
	case err != nil:
		return check{Text: "Cannot ask Docker about Mayfly: " + err.Error()}
	case active == activeNone:
		return check{Text: "Mayfly is not set up on this machine: run `make compose-dev` once."}
	case active == activeStopped:
		return check{Text: "Your usual Mayfly is stopped. Start it with `docker compose up -d`, or pick a version below and this page starts it."}
	}
	return check{OK: true, Text: "Mayfly jobs go to " + active + "."}
}

// runnerChecks says, for each self-hosted runner type, whether a runner with its labels is online.
func (s *Server) runnerChecks(ctx context.Context, catalog bench.Catalog) []check {
	var defs []bench.RunnerDef
	for _, d := range catalog.Runners {
		if d.Kind == bench.KindSelfHosted {
			defs = append(defs, d)
		}
	}
	if len(defs) == 0 {
		return nil
	}
	runners, err := s.o.API.RepoRunners(ctx, s.o.Base.Repo)
	var apiErr *github.APIError
	if errors.As(err, &apiErr) && (apiErr.Status == http.StatusForbidden || apiErr.Status == http.StatusNotFound) {
		return []check{{Text: "Cannot see the repository's self-hosted runners: the token needs admin access to " + s.o.Base.Repo + "."}}
	}
	if err != nil {
		return []check{{Text: "Cannot list the self-hosted runners: " + err.Error()}}
	}
	var out []check
	for _, d := range defs {
		online := 0
		for _, r := range runners {
			if r.Status == "online" && !slices.ContainsFunc(d.Labels, func(l string) bool { return !slices.Contains(r.Labels, l) }) {
				online++
			}
		}
		if online > 0 {
			out = append(out, check{OK: true, Text: fmt.Sprintf("%s: %d online.", d.Title, online)})
		} else {
			out = append(out, check{Text: fmt.Sprintf("%s: none online with the labels %s. Its jobs would wait until one starts.", d.Title, strings.Join(d.Labels, ", "))})
		}
	}
	return out
}

// releases returns the Mayfly versions that have an image, newest first, cached for versionsTTL.
func (s *Server) releases(ctx context.Context) ([]string, error) {
	s.versionsMu.Lock()
	defer s.versionsMu.Unlock()
	if s.versions != nil && s.o.Now().Sub(s.fetched) < versionsTTL {
		return s.versions, nil
	}
	tags, err := s.o.API.Releases(ctx, s.o.MayflyRepo)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, t := range tags {
		if v, ok := parseVersion(t); ok && !less(v, oldestImage) {
			out = append(out, strings.TrimPrefix(t, "v"))
		}
	}
	s.versions, s.fetched = out, s.o.Now()
	return out, nil
}

// names returns the titles to show for runners and jobs; job titles are left out when GitHub cannot be read.
func (s *Server) names(ctx context.Context, catalog bench.Catalog) names {
	n := names{runners: catalog.Runners, jobs: map[string]string{}}
	if jobs, err := s.o.Jobs.List(ctx); err == nil {
		for _, j := range jobs {
			n.jobs[j.Name] = j.Title
		}
	}
	return n
}

// liveNames is names for the event stream, which has no page load to bound its calls.
func (s *Server) liveNames(ctx context.Context) names {
	catalog, err := bench.LoadCatalog(s.o.CatalogPath)
	if err != nil {
		s.o.Logger.Warn("read runner catalog failed", logkey.Err, err)
	}
	ctx, cancel := context.WithTimeout(ctx, githubWait)
	defer cancel()
	return s.names(ctx, catalog)
}

// events streams the live panel as Server-Sent Events after each state change, until the browser disconnects.
// Nothing is sent on connect: the page already holds the current panel.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	changed, unsubscribe := s.m.Subscribe()
	defer unsubscribe()
	if err := rc.Flush(); err != nil {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		}
		var buf bytes.Buffer
		if err := templates.ExecuteTemplate(&buf, "live", newLiveView(s.m.Snapshot(), s.liveNames(r.Context()))); err != nil {
			s.o.Logger.Error("render live panel failed", logkey.Err, err)
			return
		}
		if err := writeEvent(w, sseEvent, buf.String()); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

// writeEvent writes one SSE event; every line of data gets its own "data:" field, as the format requires.
func writeEvent(w http.ResponseWriter, event, data string) error {
	var b strings.Builder
	b.WriteString("event: " + event + "\n")
	for _, line := range strings.Split(data, "\n") {
		b.WriteString("data: " + line + "\n")
	}
	b.WriteString("\n")
	_, err := w.Write([]byte(b.String()))
	return err
}

// past renders one CSV of the results directory, with its runs.json setup when listed there.
func (s *Server) past(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("csv")
	csvs, err := csvFiles(s.o.Dir)
	if err != nil {
		s.fail(w, err)
		return
	}
	// Only names listed from the directory are opened, so a crafted path cannot reach other files.
	if !slices.Contains(csvs, name) {
		http.NotFound(w, r)
		return
	}
	recs, err := readRecords(s.o.Dir, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	v := pastView{CSV: name, Name: strings.TrimSuffix(name, csvExt), Heading: unlistedHeading}
	if m, err := readManifest(s.o.Dir); err == nil {
		for _, sec := range m.Sections {
			for _, run := range sec.Runs {
				if run.CSV == name {
					v.Heading, v.Setup, v.Name = sec.Heading, sec.Setup, run.Name
				}
			}
		}
	}
	sums := bench.Summaries(recs)
	for _, c := range sums {
		v.Jobs += c.Total.N + c.Failed
		v.Failed += c.Failed
	}
	n := s.liveNames(r.Context())
	v.Chart, v.Legend, v.Findings = bench.NewChart(sums), legend(sums, n), findings(sums, n)
	s.render(w, http.StatusOK, "past", v)
}

// parseForm reads the start form. The values are returned even on error, so the form can be shown again.
func parseForm(r *http.Request) (Form, error) {
	if err := r.ParseForm(); err != nil {
		return Form{}, err
	}
	f := Form{
		Runners: r.PostForm["runner"],
		Jobs:    r.PostForm["job"],
		Version: strings.TrimSpace(r.PostFormValue("version")),
		CPUs:    r.PostForm["cpus"],
		Preset:  r.PostFormValue("preset"),
		Name:    strings.TrimSpace(r.PostFormValue("name")),
		Burst:   1,
	}
	var errs []error
	if v := r.PostFormValue("workers"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || !slices.Contains(workerChoices, n) {
			errs = append(errs, fmt.Errorf("jobs at once must be one of %v", workerChoices[1:]))
		}
		f.Workers = n
	}
	if v := r.PostFormValue("burst"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || !slices.Contains(burstChoices, n) {
			errs = append(errs, fmt.Errorf("jobs sent together must be one of %v", burstChoices))
		}
		f.Burst = n
	}
	if f.Preset != presetCustom {
		return f, errors.Join(errs...)
	}
	var err error
	if f.Warmup, err = strconv.Atoi(r.PostFormValue("warmup")); err != nil || f.Warmup < 0 {
		errs = append(errs, errors.New("warm-ups must be a number, 0 or more"))
	}
	if f.Runs, err = strconv.Atoi(r.PostFormValue("runs")); err != nil || f.Runs < 1 {
		errs = append(errs, errors.New("tries must be a number, 1 or more"))
	}
	return f, errors.Join(errs...)
}

// render executes the named template into a buffer first, so a template error never sends half a page.
func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := templates.ExecuteTemplate(&buf, name, data); err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// fail logs err and answers with a generic 500.
func (s *Server) fail(w http.ResponseWriter, err error) {
	s.o.Logger.Error("request failed", logkey.Err, err)
	http.Error(w, "internal error, see the server log", http.StatusInternalServerError)
}
