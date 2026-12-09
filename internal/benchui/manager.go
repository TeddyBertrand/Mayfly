// Package benchui serves bench serve: a local web UI that starts a benchmark and shows each job as it lands.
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

// RunFunc runs one benchmark, calling onStart before each job and emit after it; bench.Harness.Run in production.
type RunFunc func(ctx context.Context, cfg bench.Config, onStart func(n, total int, it bench.Item), emit func(bench.Record) error) error

// Setup changes the machine before a run and puts it back after; the zero Setup changes nothing.
type Setup struct {
	// Label names what is under test, e.g. "Mayfly 0.4.6".
	Label string
	// Prepare reports each step through say and returns the host tag the run checks, empty for none.
	Prepare func(ctx context.Context, say func(string)) (string, error)
	// Restore runs after the run, whatever its outcome, if Prepare was called.
	Restore func(ctx context.Context) error
}

// State is a copy of the current or last run, safe to read without the manager's lock.
type State struct {
	Name      string
	CSV       string
	Label     string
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
	Err       string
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

// Start validates name, creates its CSV and starts cfg in the background, after setup prepares the machine.
// It fails with ErrBusy while a run is in progress, and never overwrites an earlier run's file.
func (m *Manager) Start(name string, cfg bench.Config, setup Setup) error {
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

	ctx, cancel := context.WithCancel(context.Background())
	m.state = State{Name: name, CSV: csvName, Label: setup.Label, Config: cfg, StartedAt: now, Running: true,
		Total: len(bench.Schedule(cfg.Workflows, cfg.Runners, cfg.Warmup, cfg.Runs))}
	m.cancel, m.done = cancel, make(chan struct{})
	m.notifyLocked()
	log := m.logger.With(logkey.File, csvName)
	log.Info("benchmark started")

	go func() {
		defer close(m.done)
		defer cancel()
		runErr := m.prepare(ctx, &cfg, setup)
		if runErr == nil {
			runErr = m.run(ctx, cfg, m.onStart, func(r bench.Record) error {
				if err := w.Write(r); err != nil {
					return err
				}
				m.update(func(s *State) { s.Records = append(s.Records, r); s.Done++ })
				return nil
			})
		}
		restoreErr := m.restore(ctx, setup)
		closeErr := f.Close()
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

// onStart records the job about to be dispatched.
func (m *Manager) onStart(_ int, total int, it bench.Item) {
	m.update(func(s *State) { s.Current, s.Total, s.Phase = &it, total, "" })
}

// prepare runs setup.Prepare, showing each step as the phase, and sets the host tag it returns on cfg.
func (m *Manager) prepare(ctx context.Context, cfg *bench.Config, setup Setup) error {
	if setup.Prepare == nil {
		return nil
	}
	tag, err := setup.Prepare(ctx, func(step string) { m.update(func(s *State) { s.Phase = step }) })
	if err != nil {
		return err
	}
	cfg.HostTag = tag
	m.update(func(s *State) { s.Config.HostTag = tag })
	return nil
}

// restore runs setup.Restore even when the run was stopped, bounded by restoreTimeout.
func (m *Manager) restore(ctx context.Context, setup Setup) error {
	if setup.Restore == nil {
		return nil
	}
	m.update(func(s *State) { s.Current, s.Phase = nil, "Putting your usual setup back" })
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restoreTimeout)
	defer cancel()
	return setup.Restore(rctx)
}

// writeSummary writes the Markdown summary of the run's records next to its CSV, as bench run prints it.
func (m *Manager) writeSummary(csvName string) error {
	recs := m.Snapshot().Records
	f, err := os.OpenFile(filepath.Join(m.dir, bench.SummaryFile(csvName)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, resultsPerm)
	if err != nil {
		return err
	}
	if err := bench.WriteSummary(f, bench.Summaries(recs)); err != nil {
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
