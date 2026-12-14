// The benchmark harness: dispatches workflow runs one at a time and records each job's timing.

package bench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/github"
	"github.com/TeddyBertrand/Mayfly/internal/logkey"
)

const (
	// RunsOnInput is the workflow_dispatch input every benchmark workflow reads its runs-on labels from, as JSON.
	RunsOnInput = "runs_on"
	// ConclusionTimedOut marks a run the harness gave up on; it counts as failed.
	ConclusionTimedOut = "timed_out"
	// maxConsecutiveTimeouts stops the benchmark: one timeout is a GitHub glitch, several in a row a broken setup.
	maxConsecutiveTimeouts = 2
	// ConclusionForeign marks a Mayfly job another Mayfly instance ran (decision 031); it counts as failed.
	ConclusionForeign = "foreign"
	// maxConsecutiveForeign stops the benchmark: two foreign jobs in a row mean another instance is competing.
	maxConsecutiveForeign = 2
	// MayflyRunner is the runner type whose jobs Config.HostTag checks.
	MayflyRunner = "mayfly"
	// cancelTimeout bounds the cancel request sent for the run in flight when the benchmark is stopped.
	cancelTimeout = 10 * time.Second
	// burstPollPerJob spaces the checks of a burst's jobs: 20 jobs checked every 20 s stay near 2 calls a second,
	// within GitHub's 5,000 an hour, even with the run and job calls each check makes.
	burstPollPerJob = time.Second
)

// errRunTimedOut is a run that did not complete within Config.RunTimeout.
var errRunTimedOut = errors.New("run timed out")

// API is the part of the GitHub API the harness uses; github.TokenClient implements it.
type API interface {
	DispatchWorkflow(ctx context.Context, repo, file, ref string, inputs map[string]string) (int64, error)
	Run(ctx context.Context, repo string, runID int64) (github.WorkflowRun, error)
	RunJobs(ctx context.Context, repo string, runID int64) ([]github.Job, error)
	CancelRun(ctx context.Context, repo string, runID int64) error
}

// Config describes one benchmark: which workflows run on which runner types, and how often.
type Config struct {
	Repo      string
	Ref       string
	Workflows []string
	Runners   []string
	// Labels maps each runner type to the runs-on labels its jobs ask for (bench/runners.json).
	Labels map[string][]string
	Warmup int
	Runs   int
	// Poll is how often a dispatched run is checked; RunTimeout gives up on one run.
	Poll       time.Duration
	RunTimeout time.Duration
	// HostTag is the MAYFLY_HOST_TAG of the host under test; a Mayfly job on a runner without it is foreign.
	// Empty turns the check off.
	HostTag string
	// HostTagged lists the runner types HostTag applies to; nil means MayflyRunner only.
	HostTagged []string
	// Burst sends this many copies of each scheduled job at once; 0 or 1 sends one job at a time.
	Burst int
}

// burstSize returns how many jobs each schedule item sends at once.
func (c Config) burstSize() int {
	return max(c.Burst, 1)
}

// tagged reports whether runner's jobs are checked against HostTag.
func (c Config) tagged(runner string) bool {
	if c.HostTagged == nil {
		return runner == MayflyRunner
	}
	return slices.Contains(c.HostTagged, runner)
}

// Harness dispatches the scheduled runs one at a time and records each job's timing.
type Harness struct {
	API    API
	Logger *slog.Logger
	Now    func() time.Time
	// Sleep waits d or until ctx ends; tests replace it to run without waiting.
	Sleep func(ctx context.Context, d time.Duration) error
	// OnStart, when set, is called before each item is dispatched, with the jobs done so far and the total.
	OnStart func(n, total int, it Item)
	// Observe, when set, is called before each burst is dispatched; the function it returns gets the burst's
	// records once they are all complete. Single jobs are not observed.
	Observe func(ctx context.Context, it Item, size int) func([]Record)
}

// Run executes every item of cfg's schedule in order and passes each record to emit.
// Runs are sequential so jobs never compete for the same host. A run that times out is cancelled and recorded
// as timed_out; a Mayfly job another instance ran is recorded as foreign. maxConsecutiveTimeouts or
// maxConsecutiveForeign in a row, or any other error, stops the benchmark. When ctx ends, the run in flight
// is cancelled on GitHub too, so a stopped benchmark leaves no job behind.
func (h *Harness) Run(ctx context.Context, cfg Config, emit func(Record) error) error {
	items := Schedule(cfg.Workflows, cfg.Runners, cfg.Warmup, cfg.Runs)
	size := cfg.burstSize()
	total := len(items) * size
	var st streak
	for n, it := range items {
		log := h.Logger.With(logkey.Workflow, it.Workflow, logkey.Runner, it.Runner, logkey.Iteration, it.Iteration)
		if h.OnStart != nil {
			h.OnStart(n*size, total, it)
		}
		var observed func([]Record)
		if size > 1 && h.Observe != nil {
			observed = h.Observe(ctx, it, size)
		}
		recs, errs := h.runBurst(ctx, cfg, it, size)
		if ctx.Err() != nil && slices.ContainsFunc(errs, func(err error) bool { return err != nil }) {
			for _, rec := range recs {
				h.cancelInFlight(ctx, cfg, rec.RunID, log)
			}
			return ctx.Err()
		}
		var stop error
		for i := range recs {
			if stop = h.settle(ctx, cfg, &recs[i], errs[i], &st, log); stop != nil {
				break
			}
		}
		if observed != nil {
			observed(recs)
		}
		for _, rec := range recs {
			if rec.Conclusion == "" {
				continue
			}
			if err := emit(rec); err != nil {
				return fmt.Errorf("record run %d: %w", rec.RunID, err)
			}
			log.Info("run recorded", logkey.RunID, rec.RunID, logkey.Conclusion, rec.Conclusion,
				logkey.Total, rec.Total, logkey.Progress, fmt.Sprintf("%d/%d", (n+1)*size, total))
		}
		if stop != nil {
			return stop
		}
	}
	return nil
}

// streak counts timed-out and foreign jobs in a row, which stop the benchmark when they repeat.
type streak struct {
	timeouts int
	foreign  int
}

// settle sets rec's conclusion from its error, cancels a timed-out run, and returns an error when the benchmark
// must stop. A record left without a conclusion is not emitted.
func (h *Harness) settle(ctx context.Context, cfg Config, rec *Record, err error, st *streak, log *slog.Logger) error {
	if err == nil && isForeign(cfg, *rec) {
		st.foreign++
		rec.Conclusion = ConclusionForeign
		log.Warn("job ran on another mayfly instance", logkey.RunID, rec.RunID, logkey.RunnerName, rec.RunnerName)
		if st.foreign >= maxConsecutiveForeign {
			return fmt.Errorf("%d mayfly jobs in a row ran on runners without host tag %q, last %s: another instance is taking jobs",
				st.foreign, cfg.HostTag, rec.RunnerName)
		}
	} else if err == nil && cfg.tagged(rec.Runner) {
		st.foreign = 0
	}
	switch {
	case errors.Is(err, errRunTimedOut):
		st.timeouts++
		rec.Conclusion = ConclusionTimedOut
		// A run stuck before GitHub created its job cannot be cancelled (409); it expires on its own.
		if cerr := h.API.CancelRun(ctx, cfg.Repo, rec.RunID); cerr != nil {
			log.Warn("cancel timed-out run failed", logkey.RunID, rec.RunID, logkey.Err, cerr)
		}
		if st.timeouts >= maxConsecutiveTimeouts {
			return fmt.Errorf("%d runs in a row timed out, last %s on %s: %w", st.timeouts, rec.Workflow, rec.Runner, err)
		}
	case err != nil:
		rec.Conclusion = ""
		return fmt.Errorf("%s on %s, iteration %d: %w", rec.Workflow, rec.Runner, rec.Iteration, err)
	default:
		st.timeouts = 0
	}
	return nil
}

// runBurst sends size copies of it at once and waits for all of them; errs[i] is the error of recs[i].
// Every job of a burst is polled less often, size seconds at least, so the burst stays within GitHub's API rate,
// and gets size times the run timeout.
func (h *Harness) runBurst(ctx context.Context, cfg Config, it Item, size int) ([]Record, []error) {
	recs, errs := make([]Record, size), make([]error, size)
	if size == 1 {
		recs[0], errs[0] = h.runOne(ctx, cfg, it)
		return recs, errs
	}
	for i := range recs {
		recs[i], errs[i] = h.dispatch(ctx, cfg, it)
	}
	cfg.Poll = max(cfg.Poll, time.Duration(size)*burstPollPerJob)
	// Worst case the host runs the copies one after another, so the last one waits for all the others.
	cfg.RunTimeout *= time.Duration(size)
	var wg sync.WaitGroup
	for i := range recs {
		if errs[i] != nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			recs[i], errs[i] = h.await(ctx, cfg, recs[i])
		}()
	}
	wg.Wait()
	return recs, errs
}

// cancelInFlight cancels run id after ctx ended, on a context of its own since ctx can no longer carry a request.
// An id of zero means nothing was dispatched yet.
func (h *Harness) cancelInFlight(ctx context.Context, cfg Config, id int64, log *slog.Logger) {
	if id == 0 {
		return
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cancelTimeout)
	defer cancel()
	if err := h.API.CancelRun(cctx, cfg.Repo, id); err != nil {
		log.Warn("cancel stopped run failed", logkey.RunID, id, logkey.Err, err)
		return
	}
	log.Info("stopped run cancelled", logkey.RunID, id)
}

// isForeign reports whether rec is a Mayfly job whose runner lacks cfg.HostTag, so another instance ran it.
func isForeign(cfg Config, rec Record) bool {
	return cfg.HostTag != "" && cfg.tagged(rec.Runner) && rec.RunnerName != "" &&
		!strings.HasPrefix(rec.RunnerName, github.HostPrefix(cfg.HostTag))
}

// runOne dispatches it, waits for the run to complete and measures its single job.
func (h *Harness) runOne(ctx context.Context, cfg Config, it Item) (Record, error) {
	rec, err := h.dispatch(ctx, cfg, it)
	if err != nil {
		return rec, err
	}
	return h.await(ctx, cfg, rec)
}

// dispatch starts the workflow of it on its runner's labels and records when and which run.
func (h *Harness) dispatch(ctx context.Context, cfg Config, it Item) (Record, error) {
	rec := Record{DispatchedAt: h.Now(), Item: it}
	labels, ok := cfg.Labels[it.Runner]
	if !ok {
		return rec, fmt.Errorf("no labels for runner %q", it.Runner)
	}
	runsOn, err := json.Marshal(labels)
	if err != nil {
		return rec, err
	}
	id, err := h.API.DispatchWorkflow(ctx, cfg.Repo, it.Workflow+".yml", cfg.Ref, map[string]string{RunsOnInput: string(runsOn)})
	rec.RunID = id
	return rec, err
}

// await waits for rec's run to complete, measures its single job, and fails after cfg.RunTimeout from now.
func (h *Harness) await(ctx context.Context, cfg Config, rec Record) (Record, error) {
	id := rec.RunID
	ctx, cancel := context.WithTimeout(ctx, cfg.RunTimeout)
	defer cancel()
	run, err := h.waitRun(ctx, cfg, id)
	if err != nil {
		return rec, err
	}
	job, err := h.waitJob(ctx, cfg, id)
	if err != nil {
		return rec, err
	}
	rec.JobID, rec.RunnerName, rec.Conclusion = job.ID, job.RunnerName, run.Conclusion
	if run.Conclusion != ConclusionSuccess {
		return rec, nil
	}
	rec.Steps = StepTimes(job.Steps)
	if rec.Timing, err = Measure(job); err != nil {
		return rec, err
	}
	return rec, nil
}

// waitRun polls run id until it completes or ctx's deadline passes.
func (h *Harness) waitRun(ctx context.Context, cfg Config, id int64) (github.WorkflowRun, error) {
	return poll(ctx, h, cfg, id, func() (github.WorkflowRun, bool, error) {
		run, err := h.API.Run(ctx, cfg.Repo, id)
		return run, run.Status == github.RunStatusCompleted, err
	})
}

// waitJob polls the jobs of run id until its single job reads completed too.
// The runs and jobs endpoints are updated separately, so a completed run can still list its job as in progress.
func (h *Harness) waitJob(ctx context.Context, cfg Config, id int64) (github.Job, error) {
	return poll(ctx, h, cfg, id, func() (github.Job, bool, error) {
		jobs, err := h.API.RunJobs(ctx, cfg.Repo, id)
		if err != nil {
			return github.Job{}, false, err
		}
		if len(jobs) != 1 {
			return github.Job{}, false, fmt.Errorf("run %d has %d jobs, want 1", id, len(jobs))
		}
		return jobs[0], jobs[0].Status == github.RunStatusCompleted, nil
	})
}

// poll calls check every cfg.Poll until it reports done or ctx's deadline passes. A failed check is logged and retried.
func poll[T any](ctx context.Context, h *Harness, cfg Config, id int64, check func() (T, bool, error)) (T, error) {
	var zero T
	for {
		if err := h.Sleep(ctx, cfg.Poll); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return zero, fmt.Errorf("run %d not completed after %s: %w", id, cfg.RunTimeout, errRunTimedOut)
			}
			return zero, err
		}
		v, done, err := check()
		if err != nil {
			h.Logger.Warn("poll failed, retrying", logkey.RunID, id, logkey.Err, err)
			continue
		}
		if done {
			return v, nil
		}
	}
}

// SleepContext waits d, or returns ctx's error if it ends first.
func SleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
