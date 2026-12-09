package benchui

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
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
	return func(ctx context.Context, _ bench.Config, onStart func(int, int, bench.Item), emit func(bench.Record) error) error {
		for i, r := range recs {
			onStart(i, len(recs), r.Item)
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
	if err := m.Start("azure-a", testCfg, Setup{}); err != nil {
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
	if err := m.Start("a", testCfg, Setup{}); err != nil {
		t.Fatal(err)
	}
	if err := m.Start("b", testCfg, Setup{}); !errors.Is(err, ErrBusy) {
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
	if err := m.Start("b", testCfg, Setup{}); err != nil {
		t.Errorf("start after stop: %v", err)
	}
	m.Stop()
	m.Wait()
}

// TestManagerRunError checks that a harness error ends the run with its message.
func TestManagerRunError(t *testing.T) {
	m, _ := newTestManager(t, func(context.Context, bench.Config, func(int, int, bench.Item), func(bench.Record) error) error {
		return errors.New("2 runs in a row timed out")
	})
	if err := m.Start("a", testCfg, Setup{}); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if s := m.Snapshot(); s.Running || !strings.Contains(s.Err, "timed out") {
		t.Errorf("state = %+v, want the harness error", s)
	}
}

// TestManagerSetup checks that the host tag from Prepare reaches the run, and that Restore runs after a stop
// and after a failed Prepare, which skips the run.
func TestManagerSetup(t *testing.T) {
	var gotTag string
	var ran bool
	m, _ := newTestManager(t, func(ctx context.Context, cfg bench.Config, _ func(int, int, bench.Item), _ func(bench.Record) error) error {
		gotTag, ran = cfg.HostTag, true
		<-ctx.Done()
		return ctx.Err()
	})
	restored := 0
	setup := Setup{
		Label: "Mayfly 0.4.6",
		Prepare: func(_ context.Context, say func(string)) (string, error) {
			say("Starting Mayfly 0.4.6")
			return "bench", nil
		},
		Restore: func(context.Context) error { restored++; return nil },
	}
	changed, unsubscribe := m.Subscribe()
	defer unsubscribe()
	if err := m.Start("a", testCfg, setup); err != nil {
		t.Fatal(err)
	}
	waitFor(t, changed, func() bool { return m.Snapshot().Config.HostTag == "bench" })
	m.Stop()
	m.Wait()
	if s := m.Snapshot(); !ran || gotTag != "bench" || restored != 1 || s.Label != "Mayfly 0.4.6" || s.Phase != "" || s.Err != runStopped {
		t.Errorf("ran = %v, tag = %q, restored = %d, state = %+v", ran, gotTag, restored, s)
	}

	ran = false
	setup.Prepare = func(context.Context, func(string)) (string, error) { return "", errors.New("no image") }
	if err := m.Start("b", testCfg, setup); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if s := m.Snapshot(); ran || restored != 2 || s.Err != "no image" {
		t.Errorf("ran = %v, restored = %d, err = %q", ran, restored, s.Err)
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
			if err := m.Start(tc.name, tc.cfg, Setup{}); err == nil {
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
