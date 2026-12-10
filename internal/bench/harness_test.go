// Tests the harness against a fake GitHub API: dispatching, polling and failures.

package bench

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/github"
)

// fakeAPI hands out run IDs in order, reports each run in progress for polls polls, then completed with conclusion.
type fakeAPI struct {
	polls      int
	conclusion func(runner string) string
	// stuck reports whether run id stays in progress forever; nil means no run is stuck.
	stuck     func(id int64) bool
	cancelled []int64
	pollErrs  int
	// jobLag is how many jobs calls per run still report in_progress, as GitHub's jobs endpoint can after the run completed.
	jobLag  int
	jobSeen map[int64]int
	// names returns the runner name of run id's job; nil names it after the runner type.
	names func(id int64) string

	// mu guards every field: the jobs of a burst are polled concurrently.
	mu         sync.Mutex
	nextID     int64
	runner     map[int64]string
	seen       map[int64]int
	dispatched []map[string]string
}

// DispatchWorkflow records the inputs and returns the next run ID.
func (f *fakeAPI) DispatchWorkflow(_ context.Context, _, file, _ string, inputs map[string]string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	if f.runner == nil {
		f.runner, f.seen = map[int64]string{}, map[int64]int{}
	}
	runner := runnerOf[inputs[RunsOnInput]]
	f.runner[f.nextID] = runner
	f.dispatched = append(f.dispatched, map[string]string{"file": file, "runner": runner, "runs_on": inputs[RunsOnInput]})
	return f.nextID, nil
}

// testLabels are the runs-on labels of the test runner types, and runnerOf maps their JSON back to the type.
var (
	testLabels = map[string][]string{"hosted": {"ubuntu-24.04"}, "mayfly": {"self-hosted", "mayfly"}}
	runnerOf   = map[string]string{`["ubuntu-24.04"]`: "hosted", `["self-hosted","mayfly"]`: "mayfly"}
)

// Run fails the first pollErrs polls, then reports in_progress until polls are used up.
func (f *fakeAPI) Run(_ context.Context, _ string, id int64) (github.WorkflowRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pollErrs > 0 {
		f.pollErrs--
		return github.WorkflowRun{}, errors.New("connection reset")
	}
	f.seen[id]++
	if (f.stuck != nil && f.stuck(id)) || f.seen[id] <= f.polls {
		return github.WorkflowRun{ID: id, Status: "in_progress"}, nil
	}
	return github.WorkflowRun{ID: id, Status: github.RunStatusCompleted, Conclusion: f.conclusion(f.runner[id])}, nil
}

// RunJobs returns one job taking 8 s to start, 12 s to the first step and 40 s in total, in progress for the first jobLag calls.
func (f *fakeAPI) RunJobs(_ context.Context, _ string, id int64) ([]github.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.jobSeen == nil {
		f.jobSeen = map[int64]int{}
	}
	f.jobSeen[id]++
	status := github.RunStatusCompleted
	if f.jobSeen[id] <= f.jobLag {
		status = "in_progress"
	}
	name := f.runner[id] + "-1"
	if f.names != nil {
		name = f.names(id)
	}
	return []github.Job{{
		ID: id * 10, RunnerName: name, Status: status,
		CreatedAt: at(0), StartedAt: at(8), CompletedAt: at(40),
		Steps: []github.Step{{Number: 1, Name: "Set up job", StartedAt: at(10)}, {Number: 2, Name: "Run x", StartedAt: at(12)}},
	}}, nil
}

// CancelRun records the cancel and refuses it like GitHub does for a run stuck before its job exists.
func (f *fakeAPI) CancelRun(_ context.Context, _ string, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelled = append(f.cancelled, id)
	return errors.New("409 Conflict")
}

// testHarness returns a harness over api that polls every millisecond.
func testHarness(api API) (*Harness, Config) {
	h := &Harness{API: api, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return at(0) }, Sleep: SleepContext}
	cfg := Config{Repo: "o/r", Ref: "main", Workflows: []string{"go-build"}, Runners: []string{"hosted", "mayfly"},
		Labels: testLabels, Warmup: 1, Runs: 1, Poll: time.Millisecond, RunTimeout: time.Second}
	return h, cfg
}

// TestHarnessRun checks dispatch inputs, polling until completion, timings, and failed runs.
func TestHarnessRun(t *testing.T) {
	api := &fakeAPI{polls: 2, pollErrs: 1, jobLag: 2, conclusion: func(r string) string {
		if r == "mayfly" {
			return "failure"
		}
		return "success"
	}}
	h, cfg := testHarness(api)

	var recs []Record
	if err := h.Run(context.Background(), cfg, func(r Record) error { recs = append(recs, r); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 {
		t.Fatalf("got %d records, want 4", len(recs))
	}
	if api.dispatched[1]["file"] != "go-build.yml" || api.dispatched[1]["runs_on"] != `["self-hosted","mayfly"]` {
		t.Errorf("second dispatch = %v", api.dispatched[1])
	}
	hosted, mayfly := recs[2], recs[3]
	if want := (Timing{Queue: 8 * time.Second, FirstStep: 12 * time.Second, Total: 40 * time.Second}); hosted.Timing != want {
		t.Errorf("hosted timing = %+v, want %+v", hosted.Timing, want)
	}
	if hosted.Warmup || !recs[0].Warmup || hosted.RunnerName != "hosted-1" || hosted.JobID != hosted.RunID*10 {
		t.Errorf("hosted record = %+v", hosted)
	}
	if mayfly.Conclusion != "failure" || mayfly.Timing != (Timing{}) || mayfly.Counts() {
		t.Errorf("failed run should be recorded without timings and not count: %+v", mayfly)
	}
}

// TestHarnessOneTimeout checks that a single stuck run is cancelled, recorded as timed_out, and the benchmark goes on.
func TestHarnessOneTimeout(t *testing.T) {
	api := &fakeAPI{stuck: func(id int64) bool { return id == 2 }, conclusion: func(string) string { return "success" }}
	h, cfg := testHarness(api)
	cfg.RunTimeout = 20 * time.Millisecond

	var recs []Record
	if err := h.Run(context.Background(), cfg, func(r Record) error { recs = append(recs, r); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 || recs[1].Conclusion != ConclusionTimedOut || recs[1].Counts() || recs[2].Conclusion != ConclusionSuccess {
		t.Errorf("records = %+v", recs)
	}
	if len(api.cancelled) != 1 || api.cancelled[0] != 2 {
		t.Errorf("cancelled = %v, want [2]", api.cancelled)
	}
}

// TestHarnessTimeoutsInARow checks that two stuck runs in a row stop the benchmark, keeping both rows.
func TestHarnessTimeoutsInARow(t *testing.T) {
	h, cfg := testHarness(&fakeAPI{stuck: func(int64) bool { return true }, conclusion: func(string) string { return "success" }})
	cfg.RunTimeout = 20 * time.Millisecond
	var recs []Record
	err := h.Run(context.Background(), cfg, func(r Record) error { recs = append(recs, r); return nil })
	if !errors.Is(err, errRunTimedOut) || !strings.Contains(err.Error(), "2 runs in a row") {
		t.Errorf("err = %v, want two timeouts in a row", err)
	}
	if len(recs) != 2 {
		t.Errorf("got %d records, want both timed-out rows", len(recs))
	}
}

// TestHarnessJobNeverCompletes checks that a job stuck behind a completed run times out instead of failing at once.
func TestHarnessJobNeverCompletes(t *testing.T) {
	h, cfg := testHarness(&fakeAPI{jobLag: 1 << 30, conclusion: func(string) string { return "success" }})
	cfg.RunTimeout = 20 * time.Millisecond
	var recs []Record
	err := h.Run(context.Background(), cfg, func(r Record) error { recs = append(recs, r); return nil })
	if !errors.Is(err, errRunTimedOut) || len(recs) != 2 || recs[0].Conclusion != ConclusionTimedOut {
		t.Errorf("err = %v, records = %+v, want timeouts", err, recs)
	}
}

// tagged names run id like the Azure host would for a mayfly run, and foreignIDs like an untagged instance.
func tagged(api *fakeAPI, foreignIDs ...int64) func(int64) string {
	return func(id int64) string {
		if api.runner[id] != MayflyRunner {
			return api.runner[id] + "-1"
		}
		if slices.Contains(foreignIDs, id) {
			return "mayfly-warm-b9d746"
		}
		return "mayfly-azure-warm-05ff84"
	}
}

// TestHarnessOneForeign checks that one mayfly job on another instance is recorded as foreign, left out
// of the summary, and the benchmark goes on.
func TestHarnessOneForeign(t *testing.T) {
	api := &fakeAPI{conclusion: func(string) string { return "success" }}
	api.names = tagged(api, 2)
	h, cfg := testHarness(api)
	cfg.HostTag = "azure"

	var recs []Record
	if err := h.Run(context.Background(), cfg, func(r Record) error { recs = append(recs, r); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 || recs[1].Conclusion != ConclusionForeign || recs[1].Counts() {
		t.Fatalf("records = %+v, want the second foreign and not counted", recs)
	}
	if recs[3].Conclusion != ConclusionSuccess || recs[2].Conclusion != ConclusionSuccess {
		t.Errorf("own and hosted jobs should stay success: %+v", recs)
	}
}

// TestHarnessForeignInARow checks that two foreign mayfly jobs in a row stop the benchmark, keeping both
// rows, even with hosted jobs between them.
func TestHarnessForeignInARow(t *testing.T) {
	api := &fakeAPI{conclusion: func(string) string { return "success" }}
	api.names = tagged(api, 2, 4, 6)
	h, cfg := testHarness(api)
	cfg.HostTag, cfg.Runs = "azure", 2

	var recs []Record
	err := h.Run(context.Background(), cfg, func(r Record) error { recs = append(recs, r); return nil })
	if err == nil || !strings.Contains(err.Error(), "another instance") {
		t.Fatalf("err = %v, want the foreign stop", err)
	}
	if len(recs) != 4 || recs[1].Conclusion != ConclusionForeign || recs[3].Conclusion != ConclusionForeign {
		t.Errorf("records = %+v, want 4 with both foreign rows", recs)
	}
}

// TestHarnessNoHostTag checks that without a host tag no job is ever foreign.
func TestHarnessNoHostTag(t *testing.T) {
	api := &fakeAPI{conclusion: func(string) string { return "success" }}
	api.names = tagged(api, 2, 4)
	h, cfg := testHarness(api)

	var recs []Record
	if err := h.Run(context.Background(), cfg, func(r Record) error { recs = append(recs, r); return nil }); err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Conclusion != ConclusionSuccess {
			t.Errorf("record %+v: want success with the check off", r)
		}
	}
}

// TestHarnessEmitError checks that a failure to record stops the benchmark.
func TestHarnessEmitError(t *testing.T) {
	h, cfg := testHarness(&fakeAPI{conclusion: func(string) string { return "success" }})
	err := h.Run(context.Background(), cfg, func(Record) error { return errors.New("disk full") })
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("err = %v, want the emit error", err)
	}
}

// TestHarnessBurst checks that a burst sends its copies together, observes them once with all their records,
// counts progress in jobs, and checks host tags on every runner type listed in HostTagged.
func TestHarnessBurst(t *testing.T) {
	api := &fakeAPI{polls: 1, conclusion: func(string) string { return "success" },
		names: func(id int64) string { return fmt.Sprintf("mayfly-bench-%d", id) }}
	h, cfg := testHarness(api)
	// Bursts poll at least once a second per job; skip the waits.
	h.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	cfg.Runners, cfg.Warmup, cfg.Burst = []string{"mayfly-cpu2"}, 0, 3
	cfg.Labels = map[string][]string{"mayfly-cpu2": {"self-hosted", "mayfly"}}
	cfg.HostTag, cfg.HostTagged = "bench", []string{"mayfly-cpu2"}
	var starts []int
	h.OnStart = func(n, total int, _ Item) { starts = append(starts, n, total) }
	var observed [][]Record
	h.Observe = func(_ context.Context, it Item, size int) func([]Record) {
		if size != 3 || it.Runner != "mayfly-cpu2" {
			t.Errorf("observe %v size %d", it, size)
		}
		return func(recs []Record) { observed = append(observed, recs) }
	}
	var recs []Record
	if err := h.Run(context.Background(), cfg, func(r Record) error { recs = append(recs, r); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(api.dispatched) != 3 || len(recs) != 3 || len(observed) != 1 || len(observed[0]) != 3 {
		t.Fatalf("dispatched %d, recorded %d, observed %v", len(api.dispatched), len(recs), observed)
	}
	if !slices.Equal(starts, []int{0, 3}) {
		t.Errorf("OnStart calls = %v, want progress in jobs", starts)
	}
	for _, r := range recs {
		if r.Iteration != 0 || r.Conclusion != "success" || r.Total != 40*time.Second {
			t.Errorf("record = %+v", r)
		}
	}

	api = &fakeAPI{polls: 1, conclusion: func(string) string { return "success" }}
	h.API = api
	err := h.Run(context.Background(), cfg, func(Record) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "another instance") {
		t.Errorf("foreign burst: err = %v", err)
	}
}

// TestHarnessMissingLabels checks that a runner type without labels stops the benchmark before any dispatch.
func TestHarnessMissingLabels(t *testing.T) {
	api := &fakeAPI{conclusion: func(string) string { return "success" }}
	h, cfg := testHarness(api)
	cfg.Labels = map[string][]string{"mayfly": {"self-hosted", "mayfly"}}
	err := h.Run(context.Background(), cfg, func(Record) error { return nil })
	if err == nil || !strings.Contains(err.Error(), `no labels for runner "hosted"`) || len(api.dispatched) != 0 {
		t.Errorf("err = %v, dispatched = %d", err, len(api.dispatched))
	}
}

// TestHarnessStop checks that ending the context stops the benchmark, cancels the run in flight on GitHub,
// and keeps the records emitted before, and that OnStart sees each item with the schedule's length.
func TestHarnessStop(t *testing.T) {
	api := &fakeAPI{stuck: func(id int64) bool { return id == 2 }, conclusion: func(string) string { return "success" }}
	h, cfg := testHarness(api)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var started []string
	h.OnStart = func(n, total int, it Item) {
		started = append(started, fmt.Sprintf("%d/%d %s", n, total, it.Runner))
		if n == 1 {
			time.AfterFunc(20*time.Millisecond, cancel)
		}
	}
	var recs []Record
	err := h.Run(ctx, cfg, func(r Record) error { recs = append(recs, r); return nil })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if len(recs) != 1 || !slices.Equal(api.cancelled, []int64{2}) {
		t.Errorf("records = %d, cancelled = %v; want the first record kept and run 2 cancelled", len(recs), api.cancelled)
	}
	if want := []string{"0/4 hosted", "1/4 mayfly"}; !slices.Equal(started, want) {
		t.Errorf("started = %v, want %v", started, want)
	}
}
