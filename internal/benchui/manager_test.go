// Tests the manager's runs: state, results, refusing a second start and stopping.

package benchui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/bench"
)

// day is the fixed clock of the tests, so file names are known.
var day = time.Date(2026, 12, 8, 14, 2, 0, 0, time.UTC)

// testCfg is a schedule of one workflow on two runners, without warm-up: two jobs.
var testCfg = bench.Config{Workflows: []string{"go-build"}, Runners: []string{"hosted", "mayfly"}, Runs: 1}

// job returns a successful measured record of workflow go-build on runner r taking total seconds.
func job(r string, total int) bench.Record {
	return bench.Record{Item: bench.Item{Workflow: "go-build", Runner: r}, RunID: int64(total), Conclusion: bench.ConclusionSuccess,
		Timing: bench.Timing{Total: time.Duration(total) * time.Second}}
}

// scripted returns a RunFunc that starts and emits recs in order, then waits on gate (if not nil) or ctx.
func scripted(recs []bench.Record, gate chan struct{}) RunFunc {
	return func(ctx context.Context, _ bench.Config, hooks Hooks, emit func(bench.Record) error) error {
		for i, r := range recs {
			hooks.OnStart(i, len(recs), r.Item)
			if err := emit(r); err != nil {
				return err
			}
		}
		if gate == nil {
			return nil
		}
		select {
		case <-gate:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// newTestManager returns a manager writing into a temp dir.
func newTestManager(t *testing.T, run RunFunc) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	return NewManager(run, dir, func() time.Time { return day }, slog.New(slog.NewTextHandler(io.Discard, nil))), dir
}

// TestManagerRun checks a full run: the state while running and after, the CSV and the summary.
func TestManagerRun(t *testing.T) {
	gate := make(chan struct{})
	m, dir := newTestManager(t, scripted([]bench.Record{job("hosted", 40), job("mayfly", 30)}, gate))
	changed, unsubscribe := m.Subscribe()
	defer unsubscribe()
	if err := m.Start("azure-a", testCfg, Plan{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, changed, func() bool { return m.Snapshot().Done == 2 })
	s := m.Snapshot()
	if !s.Running || s.Total != 2 || s.CSV != "2026-12-08-azure-a.csv" || s.Current == nil || s.Current.Runner != "mayfly" {
		t.Fatalf("running state = %+v", s)
	}
	close(gate)
	m.Wait()
	s = m.Snapshot()
	if s.Running || s.Err != "" || len(s.Records) != 2 || !s.EndedAt.Equal(day) {
		t.Errorf("final state = %+v", s)
	}
	csv, err := os.ReadFile(filepath.Join(dir, "2026-12-08-azure-a.csv"))
	if err != nil || strings.Count(string(csv), "\n") != 3 {
		t.Errorf("csv = %q, err = %v; want a header and two rows", csv, err)
	}
	md, err := os.ReadFile(filepath.Join(dir, "2026-12-08-azure-a.md"))
	if err != nil || !strings.Contains(string(md), "| go-build | mayfly | 1 |") {
		t.Errorf("summary = %q, err = %v", md, err)
	}
}

// TestManagerBusyAndStop checks that a second start is refused while running, and that Stop ends the run
// as "stopped" with its files written.
func TestManagerBusyAndStop(t *testing.T) {
	m, dir := newTestManager(t, scripted([]bench.Record{job("hosted", 40)}, make(chan struct{})))
	if err := m.Start("a", testCfg, Plan{}); err != nil {
		t.Fatal(err)
	}
	if err := m.Start("b", testCfg, Plan{}); !errors.Is(err, ErrBusy) {
		t.Errorf("second start err = %v, want ErrBusy", err)
	}
	m.Stop()
	m.Wait()
	if s := m.Snapshot(); s.Running || s.Err != runStopped || len(s.Records) != 1 {
		t.Errorf("state = %+v, want stopped with one record", s)
	}
	if _, err := os.Stat(filepath.Join(dir, "2026-12-08-a.md")); err != nil {
		t.Errorf("summary of a stopped run: %v", err)
	}
	if err := m.Start("b", testCfg, Plan{}); err != nil {
		t.Errorf("start after stop: %v", err)
	}
	m.Stop()
	m.Wait()
}

// TestManagerRunError checks that a harness error ends the run with its message.
func TestManagerRunError(t *testing.T) {
	m, _ := newTestManager(t, func(context.Context, bench.Config, Hooks, func(bench.Record) error) error {
		return errors.New("2 runs in a row timed out")
	})
	if err := m.Start("a", testCfg, Plan{}); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if s := m.Snapshot(); s.Running || !strings.Contains(s.Err, "timed out") {
		t.Errorf("state = %+v, want the harness error", s)
	}
}

// TestManagerStages checks a CPU sweep: each stage runs its own runners after its own Prepare, with the host
// tag it returned, progress counts every stage, Restore runs once at the end, and after a stop or a failed
// Prepare, which skips the rest.
func TestManagerStages(t *testing.T) {
	type call struct {
		runners []string
		tag     string
		tagged  []string
	}
	var (
		mu    sync.Mutex
		calls []call
		block bool
	)
	m, _ := newTestManager(t, func(ctx context.Context, cfg bench.Config, hooks Hooks, emit func(bench.Record) error) error {
		mu.Lock()
		calls = append(calls, call{cfg.Runners, cfg.HostTag, cfg.HostTagged})
		b := block
		mu.Unlock()
		if b {
			<-ctx.Done()
			return ctx.Err()
		}
		for _, r := range cfg.Runners {
			hooks.OnStart(0, 1, bench.Item{Workflow: "go-build", Runner: r})
			if err := emit(job(r, 30)); err != nil {
				return err
			}
		}
		return nil
	})
	restored := 0
	stage := func(cpus string) Stage {
		return Stage{Label: "Mayfly, " + cpus + " CPUs per job", Runners: []string{"mayfly-cpu" + cpus}, Tagged: []string{"mayfly-cpu" + cpus},
			Prepare: func(_ context.Context, say func(string)) (string, error) { say("Starting"); return "bench", nil }}
	}
	plan := Plan{
		Stages:  []Stage{{Runners: []string{"hosted"}}, stage("1"), stage("2")},
		Restore: func(context.Context) error { restored++; return nil },
	}
	cfg := testCfg
	cfg.Runners = []string{"hosted", "mayfly-cpu1", "mayfly-cpu2"}
	if err := m.Start("sweep", cfg, plan); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	s := m.Snapshot()
	want := []call{{[]string{"hosted"}, "", nil}, {[]string{"mayfly-cpu1"}, "bench", []string{"mayfly-cpu1"}},
		{[]string{"mayfly-cpu2"}, "bench", []string{"mayfly-cpu2"}}}
	if !reflect.DeepEqual(calls, want) || restored != 1 || s.Err != "" || s.Done != 3 || s.Total != 3 || s.Stages != 3 ||
		s.Stage != 3 || s.Label != "Mayfly, 2 CPUs per job" {
		t.Errorf("calls = %v, restored = %d, state = %+v", calls, restored, s)
	}

	calls, block = nil, true
	changed, unsubscribe := m.Subscribe()
	defer unsubscribe()
	if err := m.Start("stopped", cfg, plan); err != nil {
		t.Fatal(err)
	}
	waitFor(t, changed, func() bool { mu.Lock(); defer mu.Unlock(); return len(calls) == 1 })
	m.Stop()
	m.Wait()
	if s := m.Snapshot(); len(calls) != 1 || restored != 1 || s.Err != runStopped {
		t.Errorf("stopped before any Prepare: calls = %v, restored = %d, err = %q", calls, restored, s.Err)
	}

	calls, block = nil, false
	plan.Stages[1].Prepare = func(context.Context, func(string)) (string, error) { return "", errors.New("no image") }
	if err := m.Start("failed", cfg, plan); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if s := m.Snapshot(); len(calls) != 1 || restored != 2 || s.Err != "no image" {
		t.Errorf("failed prepare: calls = %v, restored = %d, err = %q", calls, restored, s.Err)
	}
}

// TestManagerBursts checks that each burst is summarised with Mayfly's metric deltas and peak memory on tagged
// runners only, shown in the state and written to the burst file.
func TestManagerBursts(t *testing.T) {
	var reads atomic.Int32
	metrics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := reads.Add(1) - 1
		_, _ = fmt.Fprintf(w, "mayfly_pool_requests_total{repo=\"o/r\",result=\"hit\"} %d\n"+
			"mayfly_pool_requests_total{repo=\"o/r\",result=\"miss_max\"} %d\nmayfly_worker_boot_seconds_count %d\n", 2*n, n, n)
	}))
	defer metrics.Close()
	probe := &Probe{MetricsURL: metrics.URL, Client: metrics.Client(), Every: time.Millisecond,
		Memory: func(context.Context) (uint64, error) { return 300 * megabyte, nil }}

	m, dir := newTestManager(t, func(ctx context.Context, cfg bench.Config, hooks Hooks, emit func(bench.Record) error) error {
		for _, r := range cfg.Runners {
			it := bench.Item{Workflow: "go-build", Runner: r}
			done := hooks.Observe(ctx, it, cfg.Burst)
			recs := []bench.Record{job(r, 30), job(r, 50)}
			recs[1].Queue = 20 * time.Second
			for _, rec := range recs {
				if err := emit(rec); err != nil {
					return err
				}
			}
			done(recs)
		}
		return nil
	})
	cfg := testCfg
	cfg.Burst, cfg.HostTagged = 2, []string{"mayfly"}
	if err := m.Start("burst", cfg, Plan{Probe: probe}); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	s := m.Snapshot()
	if s.Err != "" || len(s.Bursts) != 2 {
		t.Fatalf("state = %+v", s)
	}
	hosted, mayfly := s.Bursts[0], s.Bursts[1]
	if hosted.Hits != unknown || hosted.PeakMemory != 0 || hosted.Succeeded != 2 || hosted.MaxQueue != 20*time.Second ||
		hosted.MeanQueue != 10*time.Second || hosted.MaxTotal != 50*time.Second {
		t.Errorf("hosted burst = %+v, want times only", hosted)
	}
	if mayfly.Hits != 2 || mayfly.Misses != 1 || mayfly.ColdBoots != 1 || mayfly.PeakMB() != 300 {
		t.Errorf("mayfly burst = %+v, want the metric deltas and peak memory", mayfly)
	}
	file, err := os.ReadFile(filepath.Join(dir, "2026-12-08-burst.bursts.csv"))
	if err != nil || !strings.Contains(string(file), "go-build,hosted,0,false,2,2,10,20,50,,,,\n") ||
		!strings.Contains(string(file), "go-build,mayfly,0,false,2,2,10,20,50,2,1,1,300\n") {
		t.Errorf("burst file = %q, err = %v", file, err)
	}
}

// TestParseCounts checks the sums read from /metrics, and that missing metrics stay unknown.
func TestParseCounts(t *testing.T) {
	in := "# HELP x\nmayfly_pool_requests_total{repo=\"a\",result=\"hit\"} 3\nmayfly_pool_requests_total{repo=\"b\",result=\"hit\"} 1\n" +
		"mayfly_pool_requests_total{repo=\"a\",result=\"miss_empty\"} 2\nmayfly_pool_requests_total{repo=\"a\",result=\"miss_max\"} 1\n" +
		"mayfly_worker_boot_seconds_count 7\nmayfly_worker_boot_seconds_sum 70.5\n"
	if c := parseCounts(strings.NewReader(in)); c != (counts{4, 3, 7}) {
		t.Errorf("counts = %+v", c)
	}
	if c := parseCounts(strings.NewReader("mayfly_jobs_waiting 0\n")); c != (counts{unknown, unknown, unknown}) {
		t.Errorf("old release: counts = %+v, want all unknown", c)
	}
	if c := parseCounts(strings.NewReader("mayfly_pool_requests_total{repo=\"a\",result=\"miss_unresolved\"} 0\n")); c.hits != 0 || c.misses != 0 {
		t.Errorf("pool without hits: counts = %+v, want zeros", c)
	}
}

// TestManagerStartErrors checks the refusals that happen before anything runs.
func TestManagerStartErrors(t *testing.T) {
	m, dir := newTestManager(t, scripted(nil, nil))
	if err := os.WriteFile(filepath.Join(dir, "2026-12-08-taken.csv"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		name string
		cfg  bench.Config
	}{
		"path in name":  {"../x", testCfg},
		"upper case":    {"Azure", testCfg},
		"empty name":    {"", testCfg},
		"zero runs":     {"a", bench.Config{Workflows: []string{"w"}, Runners: []string{"r"}}},
		"no runner":     {"a", bench.Config{Workflows: []string{"w"}, Runs: 1}},
		"existing file": {"taken", testCfg},
	} {
		t.Run(name, func(t *testing.T) {
			if err := m.Start(tc.name, tc.cfg, Plan{}); err == nil {
				t.Error("want an error")
				m.Wait()
			}
		})
	}
	if m.Snapshot().Running {
		t.Error("a refused start left a run going")
	}
}

// TestSubscribeCoalesces checks that a subscriber that does not read holds one pending signal, not a backlog.
func TestSubscribeCoalesces(t *testing.T) {
	m, _ := newTestManager(t, nil)
	changed, unsubscribe := m.Subscribe()
	for range 5 {
		m.update(func(s *State) { s.Done++ })
	}
	if len(changed) != 1 {
		t.Errorf("pending signals = %d, want 1", len(changed))
	}
	unsubscribe()
	<-changed
	m.update(func(s *State) { s.Done++ })
	if len(changed) != 0 {
		t.Error("an unsubscribed channel still received a signal")
	}
}

// waitFor reads signals from changed until cond holds, failing after a second.
func waitFor(t *testing.T, changed <-chan struct{}, cond func() bool) {
	t.Helper()
	deadline := time.After(time.Second)
	for !cond() {
		select {
		case <-changed:
		case <-deadline:
			t.Fatal("condition not met in time")
		}
	}
}
