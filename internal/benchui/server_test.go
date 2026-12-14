// Tests the benchmark UI server: its host and origin guard, pages and forms.

package benchui

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/bench"
	"github.com/TeddyBertrand/Mayfly/internal/github"
)

// testAddr is the address the test server pretends to listen on; requests carry it as their Host.
const testAddr = "127.0.0.1:8090"

// csvHead is the header bench writes.
const csvHead = "dispatched_at,workflow,runner,iteration,warmup,run_id,job_id,runner_name,conclusion,queue_s,first_step_s,total_s\n"

// testCatalog has one runner of each kind.
const testCatalog = `{"runners": [
	{"name": "hosted", "title": "GitHub's computers", "description": "VMs", "labels": ["ubuntu-24.04"], "kind": "hosted"},
	{"name": "mayfly", "title": "Mayfly", "description": "containers", "labels": ["self-hosted", "mayfly"], "kind": "mayfly"},
	{"name": "classic", "title": "Classic runner", "description": "one box", "labels": ["self-hosted", "classic"], "kind": "self-hosted"}]}`

// testServer is a server over a temp results dir, with its manager, fake repository and catalog path.
type testServer struct {
	*Server
	m       *Manager
	repo    *fakeRepo
	catalog string
}

// newTestServer returns a server over a results dir holding one listed and one unlisted CSV.
// mayfly is the version switch, nil for a server without Docker.
func newTestServer(t *testing.T, run RunFunc, mayfly *Mayfly) testServer {
	t.Helper()
	m, dir := newTestManager(t, run)
	files := map[string]string{
		"2026-11-25-base.csv": csvHead + "2026-11-25T10:00:00Z,go-build,mayfly,0,false,1,2,m,success,2,5,85\n",
		"2026-11-25-base.md":  "summary",
		"2026-12-01-new.csv":  csvHead + "2026-12-01T10:00:00Z,go-build,hosted,0,false,3,4,h,success,2,5,40\n",
		"runs.json":           `{"sections": [{"heading": "Baseline", "setup": "one small VM", "runs": [{"name": "a", "csv": "2026-11-25-base.csv", "history": "baseline"}]}]}`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	catalog := filepath.Join(t.TempDir(), bench.RunnersFile)
	if err := os.WriteFile(catalog, []byte(testCatalog), 0o600); err != nil {
		t.Fatal(err)
	}
	hosts, err := LoopbackHosts(testAddr)
	if err != nil {
		t.Fatal(err)
	}
	repo := newFakeRepo()
	repo.releases = []string{"v1.0.0", "v0.4.6", "v0.1.0"}
	repo.runners = []github.RunnerStatus{{Name: "classic-1", Status: "online", Labels: []string{"self-hosted", "classic"}}}
	s, err := NewServer(m, Options{
		Dir: dir, CatalogPath: catalog, Base: bench.Config{Repo: "o/demo"}, Hosts: hosts,
		Defaults: Form{Runners: []string{"hosted", "mayfly"}, Jobs: []string{"npm-test"}, Preset: "quick"},
		API:      repo, Jobs: NewJobStore(repo, "o/demo", "main", time.Now), MayflyRepo: "o/mayfly", Mayfly: mayfly,
		Now: time.Now, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return testServer{Server: s, m: m, repo: repo, catalog: catalog}
}

// do sends a request to s with the given host and headers and returns the recorded response.
func do(s http.Handler, method, target, host string, form url.Values, headers map[string]string) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	r := httptest.NewRequest(method, target, body)
	r.Host = host
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

// startForm returns a valid start form for name: one job on GitHub's computers, quick.
func startForm(name string) url.Values {
	return url.Values{"name": {name}, "job": {"npm-test"}, "runner": {"hosted"}, "preset": {"quick"}}
}

// TestGuard checks the Host and Origin checks that keep other sites away from the token.
func TestGuard(t *testing.T) {
	s := newTestServer(t, scripted(nil, nil), nil)
	tests := []struct {
		name    string
		method  string
		host    string
		headers map[string]string
		want    int
	}{
		{"rebound host", http.MethodGet, "evil.example:8090", nil, http.StatusMisdirectedRequest},
		{"localhost name", http.MethodGet, "localhost:8090", nil, http.StatusOK},
		{"cross-site post", http.MethodPost, testAddr, map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"fetch metadata", http.MethodPost, testAddr, map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"same-origin post", http.MethodPost, testAddr, map[string]string{"Origin": "http://" + testAddr}, http.StatusSeeOther},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var form url.Values
			target := "/"
			if tt.method == http.MethodPost {
				form, target = startForm("g-"+strings.ReplaceAll(tt.name, " ", "-")), "/runs"
			}
			if w := do(s, tt.method, target, tt.host, form, tt.headers); w.Code != tt.want {
				t.Errorf("status = %d, want %d", w.Code, tt.want)
			}
			s.m.Wait()
		})
	}
}

// TestLoopbackHosts checks the hosts derived from a loopback listen address, and that a server needs one.
func TestLoopbackHosts(t *testing.T) {
	got, err := LoopbackHosts("127.0.0.1:3004")
	if err != nil || len(got) != 2 || got[0] != "127.0.0.1:3004" || got[1] != "localhost:3004" {
		t.Errorf("hosts = %v, err = %v", got, err)
	}
	if _, err := LoopbackHosts("no-port"); err == nil {
		t.Error("want an error for an address without a port")
	}
	m, _ := newTestManager(t, nil)
	if _, err := NewServer(m, Options{}); err == nil {
		t.Error("want an error without allowed hosts")
	}
}

// TestHome checks the three questions, the estimate, the history table and both groups of past runs.
func TestHome(t *testing.T) {
	s := newTestServer(t, nil, nil)
	body := do(s, http.MethodGet, "/", testAddr, nil, nil).Body.String()
	for _, want := range []string{
		`name="runner" value="hosted" checked`, `name="runner" value="classic" >`, "GitHub&#39;s computers",
		`name="job" value="npm-test" checked`, "Run JavaScript tests",
		`name="preset" value="quick" checked`, "<b>2 jobs</b>",
		"Install Python data packages", "<th>baseline</th>", "85s", "Not in runs.json yet",
		`href="/past/2026-12-01-new.csv"`, "one small VM", `sse-connect="/events"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("home lacks %q", want)
		}
	}
	if strings.Contains(body, `name="version"`) {
		t.Error("version picker shown without Docker access")
	}
}

// TestHomeGroups checks that grouped jobs get their own section and a button that picks them.
func TestHomeGroups(t *testing.T) {
	s := newTestServer(t, nil, nil)
	for _, name := range []string{"flask", "vue"} {
		s.repo.files[".github/workflows/cibench-"+name+".yml"] = "# mayfly-bench-title: Test " + name +
			"\n# mayfly-bench-group: Full benchmark\nname: x\n"
	}
	body := do(s, http.MethodGet, "/", testAddr, nil, nil).Body.String()
	for _, want := range []string{"<h3>Full benchmark</h3>", "Pick only these 2", `pickGroup(this.form, &#34;full-benchmark&#34;)`,
		`value="cibench-flask" data-group="full-benchmark"`, `value="npm-test" checked`} {
		if !strings.Contains(body, want) {
			t.Errorf("home lacks %q", want)
		}
	}
}

// TestHomeVersions checks that the version picker lists releases with an image, once Docker is reachable.
func TestHomeVersions(t *testing.T) {
	s := newTestServer(t, nil, newTestMayfly(t, newFakeDocker(), http.StatusMethodNotAllowed))
	body := do(s, http.MethodGet, "/", testAddr, nil, nil).Body.String()
	for _, want := range []string{`<option value="1.0.0" >Mayfly 1.0.0</option>`, `<option value="0.4.6" >Mayfly 0.4.6</option>`} {
		if !strings.Contains(body, want) {
			t.Errorf("home lacks %q", want)
		}
	}
	if strings.Contains(body, "Mayfly 0.1.0") {
		t.Error("0.1.0 has no image but is offered")
	}
}

// TestStartErrors checks that a bad form is shown again with its values and the error, and a busy server says so.
func TestStartErrors(t *testing.T) {
	s := newTestServer(t, scripted(nil, make(chan struct{})), nil)
	for name, tc := range map[string]struct {
		form url.Values
		want string
	}{
		"nothing picked":  {url.Values{"preset": {"quick"}}, "Pick at least one computer and one job"},
		"unknown runner":  {url.Values{"runner": {"gone"}, "job": {"npm-test"}, "preset": {"quick"}}, "not in runners.json"},
		"bad custom runs": {url.Values{"runner": {"hosted"}, "job": {"npm-test"}, "preset": {"custom"}, "warmup": {"0"}, "runs": {"0"}}, "tries must be"},
		"no docker":       {url.Values{"runner": {"mayfly"}, "job": {"npm-test"}, "preset": {"quick"}, "version": {"0.4.6"}}, "no access to Docker"},
	} {
		t.Run(name, func(t *testing.T) {
			w := do(s, http.MethodPost, "/runs", testAddr, tc.form, nil)
			if body := w.Body.String(); w.Code != http.StatusBadRequest || !strings.Contains(body, tc.want) {
				t.Errorf("status %d, body lacks %q", w.Code, tc.want)
			}
		})
	}
	if w := do(s, http.MethodPost, "/runs", testAddr, startForm("a"), nil); w.Code != http.StatusSeeOther {
		t.Fatalf("start: status %d", w.Code)
	}
	if w := do(s, http.MethodPost, "/runs", testAddr, startForm("b"), nil); w.Code != http.StatusConflict {
		t.Errorf("busy: status %d, want 409", w.Code)
	}
	if w := do(s, http.MethodPost, "/stop", testAddr, url.Values{}, nil); w.Code != http.StatusSeeOther {
		t.Errorf("stop: status %d", w.Code)
	}
	s.m.Wait()
	if s.m.Snapshot().Err != runStopped {
		t.Errorf("state after stop = %+v", s.m.Snapshot())
	}
}

// TestStartWithVersion checks a run on a chosen Mayfly version: the generated name, the label, the host tag,
// the counts of the preset, and that the usual Mayfly is back afterwards.
func TestStartWithVersion(t *testing.T) {
	var got bench.Config
	run := func(_ context.Context, cfg bench.Config, _ Hooks, _ func(bench.Record) error) error {
		got = cfg
		return nil
	}
	d := newFakeDocker()
	s := newTestServer(t, run, newTestMayfly(t, d, http.StatusMethodNotAllowed))
	form := url.Values{"runner": {"mayfly", "hosted"}, "job": {"npm-test"}, "preset": {"normal"}, "version": {"0.4.6"}}
	if w := do(s, http.MethodPost, "/runs", testAddr, form, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("start: status %d: %s", w.Code, w.Body)
	}
	s.m.Wait()
	st := s.m.Snapshot()
	if st.Err != "" || st.Name != "mayfly-0-4-6-vs-hosted" || st.Label != "Mayfly 0.4.6" {
		t.Errorf("state = %+v", st)
	}
	if got.HostTag != benchHostTag || got.Warmup != 1 || got.Runs != 3 || len(got.Labels["mayfly"]) != 2 {
		t.Errorf("run config = %+v", got)
	}
	if _, found := d.containers[targetName]; found || !d.containers["mayfly-mayfly-1"].Running {
		t.Error("usual Mayfly not restored")
	}
}

// TestStartSweepAndBurst checks a CPU sweep with a burst: one stage per CPU value, other runners in the first,
// the added computers carrying Mayfly's labels, the burst size and settings passed on, and the generated name.
func TestStartSweepAndBurst(t *testing.T) {
	var got []bench.Config
	run := func(_ context.Context, cfg bench.Config, _ Hooks, _ func(bench.Record) error) error {
		got = append(got, cfg)
		return nil
	}
	d := newFakeDocker()
	s := newTestServer(t, run, newTestMayfly(t, d, http.StatusMethodNotAllowed))
	form := url.Values{"runner": {"mayfly", "hosted"}, "job": {"npm-test"}, "preset": {"quick"},
		"cpus": {"1", "2"}, "workers": {"4"}, "burst": {"5"}}
	if w := do(s, http.MethodPost, "/runs", testAddr, form, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("start: status %d: %s", w.Code, w.Body)
	}
	s.m.Wait()
	st := s.m.Snapshot()
	if st.Err != "" || st.Name != "mayfly-cpus-1-2-vs-hosted-burst-5" || st.Stages != 2 || st.Label != "your usual Mayfly, 2 CPUs per job, 4 jobs at once" {
		t.Errorf("state = %+v", st)
	}
	if len(got) != 2 || !slices.Equal(got[0].Runners, []string{"hosted", "mayfly-cpu1"}) || !slices.Equal(got[1].Runners, []string{"mayfly-cpu2"}) ||
		!slices.Equal(got[1].HostTagged, []string{"mayfly-cpu2"}) || got[1].Burst != 5 || len(got[0].Labels["mayfly-cpu1"]) != 2 {
		t.Fatalf("stage configs = %+v", got)
	}
	if !slices.Contains(d.specs[targetName].Env, "MAYFLY_WORKER_CPUS=2") || !slices.Contains(d.specs[targetName].Env, "MAYFLY_WORKERS=4") {
		t.Errorf("last copy env = %v", d.specs[targetName].Env)
	}

	form.Set("burst", "7")
	if w := do(s, http.MethodPost, "/runs", testAddr, form, nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "sent together") {
		t.Errorf("bad burst: status %d: %s", w.Code, w.Body)
	}
}

// TestEstimate checks the summary the page asks for on every change.
func TestEstimate(t *testing.T) {
	s := newTestServer(t, nil, nil)
	form := url.Values{"runner": {"hosted", "mayfly"}, "job": {"npm-test"}, "preset": {"normal"}}
	body := do(s, http.MethodPost, "/estimate", testAddr, form, nil).Body.String()
	if !strings.Contains(body, "<b>8 jobs</b>, up to about 16 minutes") || !strings.Contains(body, "about 8 GitHub Actions minutes") {
		t.Errorf("estimate = %s", body)
	}
	// Two CPU values double Mayfly's jobs and add a restart each; a burst of 5 multiplies jobs, not time.
	form.Set("burst", "5")
	form["cpus"] = []string{"1", "2"}
	body = do(s, http.MethodPost, "/estimate", testAddr, form, nil).Body.String()
	if !strings.Contains(body, "<b>60 jobs</b>, up to about 26 minutes") || !strings.Contains(body, "about 40 GitHub Actions minutes") {
		t.Errorf("sweep and burst estimate = %s", body)
	}
	delete(form, "cpus")
	form.Del("burst")
	form.Del("runner")
	if body := do(s, http.MethodPost, "/estimate", testAddr, form, nil).Body.String(); !strings.Contains(body, "Pick at least one computer") {
		t.Errorf("estimate without runner = %s", body)
	}
}

// TestAddRunner checks that a runner is saved to the catalog under a name made from its title, once.
func TestAddRunner(t *testing.T) {
	s := newTestServer(t, nil, nil)
	form := url.Values{"title": {"My Pi"}, "labels": {"self-hosted, arm64"}, "description": {"on my desk"}}
	if w := do(s, http.MethodPost, "/runners", testAddr, form, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("add: status %d: %s", w.Code, w.Body)
	}
	c, err := bench.LoadCatalog(s.catalog)
	if d, ok := c.Find("my-pi"); err != nil || !ok || d.Kind != bench.KindSelfHosted || len(d.Labels) != 2 {
		t.Errorf("catalog = %+v, err = %v", c, err)
	}
	w := do(s, http.MethodPost, "/runners", testAddr, form, nil)
	if body := w.Body.String(); w.Code != http.StatusBadRequest || !strings.Contains(body, "already exists") || !strings.Contains(body, `value="on my desk"`) {
		t.Errorf("duplicate: status %d", w.Code)
	}
}

// TestAddJob checks that a job is committed under a name made from its title, and a bad one is shown again.
func TestAddJob(t *testing.T) {
	s := newTestServer(t, nil, nil)
	form := url.Values{"title": {"Python tests"}, "steps": {"- run: pytest"}}
	if w := do(s, http.MethodPost, "/jobs", testAddr, form, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("add: status %d: %s", w.Code, w.Body)
	}
	if len(s.repo.puts) != 1 || s.repo.puts[0] != ".github/workflows/python-tests.yml" {
		t.Errorf("puts = %v", s.repo.puts)
	}
	bad := url.Values{"title": {"Lint"}, "steps": {"run: lint"}}
	w := do(s, http.MethodPost, "/jobs", testAddr, bad, nil)
	if body := w.Body.String(); w.Code != http.StatusBadRequest || !strings.Contains(body, "must be a list") || !strings.Contains(body, `value="Lint"`) {
		t.Errorf("bad job: status %d", w.Code)
	}
}

// TestJobTemplate checks that picking a built-in job fills the fields, and an unknown one empties them.
func TestJobTemplate(t *testing.T) {
	s := newTestServer(t, nil, nil)
	body := do(s, http.MethodGet, "/jobs/template?template=hello", testAddr, nil, nil).Body.String()
	if !strings.Contains(body, `value="Say hello"`) || !strings.Contains(body, "- run: echo") {
		t.Errorf("template fields = %s", body)
	}
	if body := do(s, http.MethodGet, "/jobs/template?template=", testAddr, nil, nil).Body.String(); strings.Contains(body, "Say hello") {
		t.Error("empty choice kept the template")
	}
}

// TestChecks checks the readiness sentences, with and without access to the repository's runners.
func TestChecks(t *testing.T) {
	s := newTestServer(t, nil, nil)
	body := do(s, http.MethodGet, "/checks", testAddr, nil, nil).Body.String()
	for _, want := range []string{`class="ok">Connected to GitHub.`, "no access to Docker", `class="ok">Classic runner: 1 online.`} {
		if !strings.Contains(body, want) {
			t.Errorf("checks lack %q:\n%s", want, body)
		}
	}
	s.repo.runners[0].Status = "offline"
	if body := do(s, http.MethodGet, "/checks", testAddr, nil, nil).Body.String(); !strings.Contains(body, "none online with the labels self-hosted, classic") {
		t.Errorf("offline runner not reported:\n%s", body)
	}
	s.repo.err = &github.APIError{Status: http.StatusForbidden}
	if body := do(s, http.MethodGet, "/checks", testAddr, nil, nil).Body.String(); !strings.Contains(body, "needs admin access") {
		t.Errorf("forbidden not reported:\n%s", body)
	}
}

// TestPast checks a listed run, an unlisted one, and that only CSVs of the directory can be opened.
func TestPast(t *testing.T) {
	s := newTestServer(t, nil, nil)
	w := do(s, http.MethodGet, "/past/2026-11-25-base.csv", testAddr, nil, nil)
	if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, "one small VM") || !strings.Contains(body, "go-build · mayfly") {
		t.Errorf("listed run: status %d", w.Code)
	}
	if w := do(s, http.MethodGet, "/past/2026-12-01-new.csv", testAddr, nil, nil); !strings.Contains(w.Body.String(), "Not in runs.json yet") {
		t.Error("unlisted run lacks its heading")
	}
	for _, target := range []string{"/past/runs.json", "/past/missing.csv", "/past/..%2f..%2fgo.mod"} {
		if w := do(s, http.MethodGet, target, testAddr, nil, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", target, w.Code)
		}
	}
}

// TestEvents checks that a state change reaches an open event stream as one "live" event with the new panel.
func TestEvents(t *testing.T) {
	s := newTestServer(t, nil, nil)
	ts := httptest.NewServer(s)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/events", nil)
	req.Host = testAddr
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}
	s.m.update(func(st *State) {
		st.Running, st.Name, st.CSV, st.Done, st.Total, st.Label = true, "live-a", "x.csv", 3, 8, "Mayfly 0.4.6"
	})

	var event []string
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() && sc.Text() != "" {
		event = append(event, sc.Text())
	}
	if len(event) < 2 || event[0] != "event: live" {
		t.Fatalf("event = %q", event)
	}
	data := strings.Join(event[1:], "\n")
	if !strings.Contains(data, "Running with Mayfly 0.4.6") || !strings.Contains(data, "3 of 8 jobs done") || !strings.Contains(data, "is-running") {
		t.Errorf("event data lacks the new state:\n%s", data)
	}
	for _, line := range event[1:] {
		if !strings.HasPrefix(line, "data: ") {
			t.Errorf("line %q is not a data field", line)
		}
	}
}

// TestVendoredFiles checks that the embedded scripts are served and still match the hashes in VENDORED.md.
func TestVendoredFiles(t *testing.T) {
	s := newTestServer(t, nil, nil)
	doc, err := os.ReadFile("static/VENDORED.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"htmx.min.js", "sse.min.js"} {
		w := do(s, http.MethodGet, "/static/"+name, testAddr, nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d", name, w.Code)
		}
		sum := sha256.Sum256(w.Body.Bytes())
		if !strings.Contains(string(doc), "`"+hex.EncodeToString(sum[:])+"`") {
			t.Errorf("%s: sha256 %x is not the one recorded in VENDORED.md", name, sum)
		}
	}
}
