// Tests when the Backend reads a worker's disk changes and what it does when it cannot.

package docker

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/worker"
)

// recordingObserver keeps every call it receives.
type recordingObserver struct {
	mu    sync.Mutex
	specs []worker.Spec
	got   [][]Change
	// started holds each call's Started time.
	started []time.Time
}

// Observe records spec and changes.
func (o *recordingObserver) Observe(_ context.Context, spec worker.Spec, fin Finished) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.specs = append(o.specs, spec)
	o.got = append(o.got, fin.Changes)
	o.started = append(o.started, fin.Started)
}

// TestRunObservesChanges checks the order wait, start, changes, remove and that the observer gets the parsed changes.
func TestRunObservesChanges(t *testing.T) {
	f := newFakeEngine()
	f.changesBody = `[{"Path":"/opt/hostedtoolcache/Python/3.12.8/x64.complete","Kind":1},{"Path":"/tmp/x","Kind":2}]`
	b, _ := newFakeBackend(t, f, 5*time.Second)
	obs := &recordingObserver{}
	b.observer = obs

	before := time.Now()
	if err := b.Run(context.Background(), testSpec); err != nil {
		t.Fatal(err)
	}
	if len(obs.started) != 1 || obs.started[0].Before(before) || obs.started[0].After(time.Now()) {
		t.Errorf("observer start times = %v, want one within the run", obs.started)
	}
	want := []string{"inspect-image", "create", "wait", "start", "changes", "remove"}
	if got := f.callList(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	if f.waitCondition != "next-exit" {
		t.Errorf("wait condition = %q, want next-exit", f.waitCondition)
	}
	wantChanges := []Change{
		{Path: "/opt/hostedtoolcache/Python/3.12.8/x64.complete", Kind: ChangeAdded},
		{Path: "/tmp/x", Kind: ChangeDeleted},
	}
	if len(obs.got) != 1 || !reflect.DeepEqual(obs.got[0], wantChanges) || obs.specs[0].JobID != testSpec.JobID {
		t.Errorf("observer got specs %v changes %v, want one call with %v", obs.specs, obs.got, wantChanges)
	}
}

// TestRunWithoutObserverSkipsChanges checks that no observer means no changes request.
func TestRunWithoutObserverSkipsChanges(t *testing.T) {
	f := newFakeEngine()
	b, _ := newFakeBackend(t, f, 5*time.Second)
	if err := b.Run(context.Background(), testSpec); err != nil {
		t.Fatal(err)
	}
	want := []string{"inspect-image", "create", "wait", "start", "remove"}
	if got := f.callList(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

// TestRunChangesFailureKeepsJob checks that unreadable changes are logged, skip the observer, and still remove the container.
func TestRunChangesFailureKeepsJob(t *testing.T) {
	f := newFakeEngine()
	f.changesCode = http.StatusInternalServerError
	f.changesBody = `{"message":"boom"}`
	b, logs := newFakeBackend(t, f, 5*time.Second)
	obs := &recordingObserver{}
	b.observer = obs

	if err := b.Run(context.Background(), testSpec); err != nil {
		t.Fatalf("err = %v, want nil: learning must not fail a job", err)
	}
	if got := f.callList(); got[len(got)-1] != "remove" {
		t.Errorf("calls = %v, want a final remove", got)
	}
	if len(obs.got) != 0 {
		t.Errorf("observer called %d times, want 0", len(obs.got))
	}
	if !strings.Contains(logs.String(), "worker changes unreadable") {
		t.Errorf("want a warning about the changes:\n%s", logs.String())
	}
}

// TestRunTimeoutSkipsChanges checks that a worker killed by its timeout is not read.
func TestRunTimeoutSkipsChanges(t *testing.T) {
	f := newFakeEngine()
	f.waitForever = true
	b, _ := newFakeBackend(t, f, 100*time.Millisecond)
	obs := &recordingObserver{}
	b.observer = obs

	if err := b.Run(context.Background(), testSpec); err == nil {
		t.Fatal("want a timeout error")
	}
	want := []string{"inspect-image", "create", "wait", "start", "remove"}
	if got := f.callList(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	if len(obs.got) != 0 {
		t.Errorf("observer called %d times, want 0", len(obs.got))
	}
}
