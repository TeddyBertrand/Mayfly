// Package benchui serves bench serve, a local web UI that runs a benchmark and shows it live.
package benchui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/bench"
	"github.com/TeddyBertrand/Mayfly/internal/logkey"
)

const (
	// resultsPerm lets others read the results; they hold timings and run IDs, nothing secret.
	resultsPerm = 0o644
	// dateLayout prefixes a run's file names, as the earlier results do.
	dateLayout = "2006-01-02"
	// csvExt is the extension of a run's records.
	csvExt = ".csv"
	// runStopped is the error of a run stopped from the page; the template shows it as "Stopped", not a failure.
	runStopped = "stopped"
	// restoreTimeout bounds putting the usual setup back, which includes stopping a Mayfly that removes its workers.
	restoreTimeout = 2 * time.Minute
)

var (
	// ErrBusy is returned when a run is started while another one is in progress.
	ErrBusy = errors.New("a benchmark is already running")
	// namePattern keeps run names safe as file names: lowercase words joined by dashes.
	namePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

// Hooks are the harness callbacks a run uses: bench.Harness.OnStart and bench.Harness.Observe.
type Hooks struct {
	OnStart func(n, total int, it bench.Item)
	Observe func(ctx context.Context, it bench.Item, size int) func([]bench.Record)
}

// RunFunc runs one benchmark with hooks, calling emit after each job; bench.Harness.Run in production.
type RunFunc func(ctx context.Context, cfg bench.Config, hooks Hooks, emit func(bench.Record) error) error

// Stage is one part of a run: the runner types measured under one setup of the machine.
type Stage struct {
	// Label names what is under test, e.g. "Mayfly 0.4.6, 2 CPUs per job"; empty for the usual setup.
	Label string
	// Runners are the runner types this stage measures; Tagged are those checked against Prepare's host tag.
	Runners []string
	Tagged  []string
	// Prepare, when set, reports each step through say and returns the host tag the stage checks.
	Prepare func(ctx context.Context, say func(string)) (string, error)
}

// Plan is how a run changes the machine: its stages in order, and how to put the usual setup back.
// The zero Plan runs every runner in one stage and changes nothing.
type Plan struct {
	// Mayfly names the release under test for the page, e.g. "Mayfly 0.4.6"; empty for the usual one.
	Mayfly string
	Stages []Stage
	// Restore runs after the run, whatever its outcome, if any stage was prepared.
	Restore func(ctx context.Context) error
	// Probe, when set, reads Mayfly's metrics and memory during each burst on a tagged runner.
	Probe *Probe
}

// State is a copy of the current or last run, safe to read without the manager's lock.
type State struct {
	Name      string
	CSV       string
	Label     string
	Mayfly    string
	Phase     string
	Config    bench.Config
	StartedAt time.Time
	EndedAt   time.Time
	Running   bool
	Stopping  bool
	Done      int
	Total     int
	Current   *bench.Item
	Records   []bench.Record
	Bursts    []Burst
	// Stage and Stages count the stages, for "setting 2 of 4" on the page.
	Stage  int
	Stages int
	Err    string
}

// stages returns plan's stages, or one stage with every runner of cfg when it has none.
func (p Plan) stages(cfg bench.Config) []Stage {
	if len(p.Stages) > 0 {
		return p.Stages
	}
	return []Stage{{Runners: cfg.Runners, Tagged: cfg.HostTagged}}
}

// jobs returns how many jobs cfg sends for runners, counting every copy of a burst.
func jobs(cfg bench.Config, runners []string) int {
	return len(bench.Schedule(cfg.Workflows, runners, cfg.Warmup, cfg.Runs)) * max(cfg.Burst, 1)
}

// Manager runs at most one benchmark at a time and tells subscribers whenever its state changes.
type Manager struct {
	run    RunFunc
	dir    string
	now    func() time.Time
	logger *slog.Logger

	mu     sync.Mutex
	state  State
	cancel context.CancelFunc
	done   chan struct{}
	subs   map[chan struct{}]struct{}
}

// NewManager returns a manager that writes each run's CSV and summary into dir.
func NewManager(run RunFunc, dir string, now func() time.Time, logger *slog.Logger) *Manager {
	return &Manager{run: run, dir: dir, now: now, logger: logger, subs: map[chan struct{}]struct{}{}}
}

// Start validates name, creates its CSV and runs plan's stages of cfg in the background, one after the other.
// It fails with ErrBusy while a run is in progress, and never overwrites an earlier run's file.
func (m *Manager) Start(name string, cfg bench.Config, plan Plan) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("name %q: use lowercase letters, digits and single dashes, e.g. azure-a", name)
	}
	if cfg.Runs < 1 || cfg.Warmup < 0 || len(cfg.Workflows) == 0 || len(cfg.Runners) == 0 {
		return errors.New("need runs >= 1, warm-up >= 0, and at least one workflow and runner")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Running {
		return ErrBusy
	}
	now := m.now()
	csvName := now.UTC().Format(dateLayout) + "-" + name + csvExt
	// O_EXCL: never overwrite an earlier benchmark's results.
	f, err := os.OpenFile(filepath.Join(m.dir, csvName), os.O_WRONLY|os.O_CREATE|os.O_EXCL, resultsPerm)
	if err != nil {
		return err
	}
	w, err := bench.NewWriter(f)
	if err != nil {
		_ = f.Close()
		return err
	}

	sf, err := os.OpenFile(filepath.Join(m.dir, bench.StepsFile(csvName)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, resultsPerm)
	if err != nil {
		_ = f.Close()
		return err
	}
	sw, err := bench.NewStepWriter(sf)
	if err != nil {
		_ = errors.Join(f.Close(), sf.Close())
		return err
	}

	var (
		bf *os.File
		bw *burstWriter
	)
	if cfg.Burst > 1 {
		if bf, err = os.OpenFile(filepath.Join(m.dir, BurstsFile(csvName)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, resultsPerm); err == nil {
			bw, err = newBurstWriter(bf)
		}
		if err != nil {
			_ = errors.Join(f.Close(), sf.Close())
			return err
		}
	}

	stages := plan.stages(cfg)
	total := 0
	for _, st := range stages {
		total += jobs(cfg, st.Runners)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.state = State{Name: name, CSV: csvName, Label: stages[0].Label, Mayfly: plan.Mayfly, Config: cfg, StartedAt: now, Running: true,
		Total: total, Stages: len(stages), Stage: 1}
	m.cancel, m.done = cancel, make(chan struct{})
	m.notifyLocked()
	log := m.logger.With(logkey.File, csvName)
	log.Info("benchmark started")

	go func() {
		defer close(m.done)
		defer cancel()
		emit := func(r bench.Record) error {
			if err := errors.Join(w.Write(r), sw.Write(r)); err != nil {
				return err
			}
			m.update(func(s *State) { s.Records = append(s.Records, r); s.Done++ })
			return nil
		}
		var runErr error
		prepared := false
		for i, st := range stages {
			m.update(func(s *State) { s.Stage, s.Label = i+1, st.Label })
			scfg := cfg
			scfg.Runners, scfg.HostTagged = st.Runners, st.Tagged
			if st.Prepare != nil {
				prepared = true
				if runErr = m.prepare(ctx, &scfg, st); runErr != nil {
					break
				}
			}
			hooks := Hooks{OnStart: m.onStart, Observe: m.observer(scfg, plan.Probe, bw)}
			if runErr = m.run(ctx, scfg, hooks, emit); runErr != nil {
				break
			}
		}
		var restoreErr error
		if prepared {
			restoreErr = m.restore(ctx, plan.Restore)
		}
		closeErr := errors.Join(f.Close(), sf.Close())
		if bf != nil {
			closeErr = errors.Join(closeErr, bf.Close())
		}
		sumErr := m.writeSummary(csvName)
		err := errors.Join(runErr, restoreErr, closeErr, sumErr)
		m.update(func(s *State) {
			s.Running, s.Current, s.Phase, s.EndedAt = false, nil, "", m.now()
			switch {
			case errors.Is(runErr, context.Canceled):
				s.Err = runStopped
			case err != nil:
				s.Err = err.Error()
			}
		})
		log.Info("benchmark ended", logkey.Result, m.Snapshot().Err)
	}()
	return nil
}

// onStart records the job about to be dispatched; progress comes from the records, across stages.
func (m *Manager) onStart(_, _ int, it bench.Item) {
	m.update(func(s *State) { s.Current, s.Phase = &it, "" })
}

// observer returns the harness's Observe hook for cfg: each burst is summarised, shown and written to bw,
// with Mayfly's metrics and memory from probe on runners checked against the host tag.
func (m *Manager) observer(cfg bench.Config, probe *Probe, bw *burstWriter) func(context.Context, bench.Item, int) func([]bench.Record) {
	if bw == nil {
		return nil
	}
	return func(ctx context.Context, it bench.Item, _ int) func([]bench.Record) {
		var finish func(*Burst)
		if probe != nil && slices.Contains(cfg.HostTagged, it.Runner) {
			finish = probe.Watch(ctx)
		}
		return func(recs []bench.Record) {
			b := newBurst(it, recs)
			if finish != nil {
				finish(&b)
			}
			if err := bw.write(b); err != nil {
				m.logger.Warn("burst not written", logkey.Err, err)
			}
			m.update(func(s *State) { s.Bursts = append(s.Bursts, b) })
		}
	}
}

// prepare runs st.Prepare, showing each step as the phase, and sets the host tag it returns on cfg.
func (m *Manager) prepare(ctx context.Context, cfg *bench.Config, st Stage) error {
	m.update(func(s *State) { s.Current = nil })
	tag, err := st.Prepare(ctx, func(step string) { m.update(func(s *State) { s.Phase = step }) })
	if err != nil {
		return err
	}
	cfg.HostTag = tag
	m.update(func(s *State) { s.Config.HostTag = tag })
	return nil
}

// restore runs restore even when the run was stopped, bounded by restoreTimeout.
func (m *Manager) restore(ctx context.Context, restore func(context.Context) error) error {
	if restore == nil {
		return nil
	}
	m.update(func(s *State) { s.Current, s.Phase = nil, "Putting your usual setup back" })
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restoreTimeout)
	defer cancel()
	return restore(rctx)
}

// writeSummary writes the Markdown summary of the run's records next to its CSV, as bench run prints it.
func (m *Manager) writeSummary(csvName string) error {
	recs := m.Snapshot().Records
	f, err := os.OpenFile(filepath.Join(m.dir, bench.SummaryFile(csvName)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, resultsPerm)
	if err != nil {
		return err
	}
	if err := errors.Join(bench.WriteSummary(f, bench.Summaries(recs)), bench.WritePhases(f, recs)); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// Stop asks the running benchmark to stop; it ends once the run in flight is cancelled on GitHub.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Running && m.cancel != nil {
		m.cancel()
		m.state.Stopping = true
		m.notifyLocked()
	}
}

// Wait blocks until the current run, if any, has ended and written its files.
func (m *Manager) Wait() {
	m.mu.Lock()
	done := m.done
	m.mu.Unlock()
	if done != nil {
		<-done
	}
}

// Snapshot returns a copy of the state that later updates do not change.
func (m *Manager) Snapshot() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.state
	s.Records = slices.Clone(m.state.Records)
	s.Bursts = slices.Clone(m.state.Bursts)
	return s
}

// Subscribe returns a channel that receives a signal after each state change, and a function to unsubscribe.
// Signals are coalesced: a subscriber that falls behind gets one pending signal, then reads the latest state.
func (m *Manager) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	m.subs[ch] = struct{}{}
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		delete(m.subs, ch)
		m.mu.Unlock()
	}
}

// update applies change to the state under the lock and notifies subscribers.
func (m *Manager) update(change func(*State)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change(&m.state)
	m.notifyLocked()
}

// notifyLocked signals every subscriber without blocking; the caller holds m.mu.
func (m *Manager) notifyLocked() {
	for ch := range m.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
