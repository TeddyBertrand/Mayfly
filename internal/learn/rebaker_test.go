// Tests the Rebaker's startup build, debounce, retry and removal of superseded images.

package learn

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/worker/docker"
)

const (
	testQuiet   = 80 * time.Millisecond
	testRetry   = 20 * time.Millisecond
	testTimeout = 5 * time.Second
)

// fakeBaker returns a numbered tag per build, or an error while failures is above zero.
type fakeBaker struct {
	mu       sync.Mutex
	builds   int
	failures int
	empty    bool
}

// Build counts the call and returns the scripted answer.
func (f *fakeBaker) Build(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.builds++
	if f.failures > 0 {
		f.failures--
		return "", errors.New("lookup failed")
	}
	if f.empty {
		return "", nil
	}
	return "mayfly-worker-learned:build-" + string(rune('0'+f.builds)), nil
}

// count returns how many builds ran.
func (f *fakeBaker) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.builds
}

// fakeManager records each repository's current image and the removals, and holds a scripted list of local images.
type fakeManager struct {
	mu      sync.Mutex
	current map[string]string
	sets    int
	local   []string
	inUse   map[string]bool
	removed []string
}

// SetImage records the image new workers of repo use; an empty tag clears it.
func (f *fakeManager) SetImage(repo, tag string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.current == nil {
		f.current = map[string]string{}
	}
	f.current[repo] = tag
	f.sets++
}

// ListImages returns the scripted local images.
func (f *fakeManager) ListImages(context.Context, string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.local...), nil
}

// RemoveImage removes tag unless it is scripted as in use.
func (f *fakeManager) RemoveImage(_ context.Context, tag string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inUse[tag] {
		return docker.ErrImageInUse
	}
	f.removed = append(f.removed, tag)
	return nil
}

// state returns testRepo's current image and the removed tags.
func (f *fakeManager) state() (string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.current[testRepo], append([]string(nil), f.removed...)
}

// startRebaker runs a Rebaker over a fresh store holding one toolchain for testRepo until the test ends,
// since a repository that learned nothing gets no image.
func startRebaker(t *testing.T, b *fakeBaker, m *fakeManager) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "learned.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(testRepo, []Toolchain{{toolGo, "1.0.0", archX64}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	r := NewRebaker(store, b, m, testQuiet, 0, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.retry = testRetry
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(testTimeout):
			t.Error("Run did not stop after its context ended")
		}
	})
	return store
}

// eventually fails the test unless cond becomes true within testTimeout.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestRebakerBuildsAtStartup checks the first build needs no learning, switches workers, and removes
// the learned images from earlier runs but keeps one a container still uses.
func TestRebakerBuildsAtStartup(t *testing.T) {
	b := &fakeBaker{}
	m := &fakeManager{
		local: []string{"mayfly-worker-learned:build-1", "mayfly-worker-learned:old", "mayfly-worker-learned:busy", "other:tag"},
		inUse: map[string]bool{"mayfly-worker-learned:busy": true},
	}
	startRebaker(t, b, m)
	eventually(t, "the startup build", func() bool { cur, rm := m.state(); return cur != "" && len(rm) == 1 })
	cur, removed := m.state()
	if cur != "mayfly-worker-learned:build-1" || removed[0] != "mayfly-worker-learned:old" {
		t.Errorf("current = %q, removed = %v; want build-1 in use and only old removed", cur, removed)
	}
}

// TestRebakerWaitsForQuiet checks a burst of learned toolchains causes one build, after the quiet period.
func TestRebakerWaitsForQuiet(t *testing.T) {
	b := &fakeBaker{}
	m := &fakeManager{}
	store := startRebaker(t, b, m)
	eventually(t, "the startup build", func() bool { return b.count() == 1 })

	var last time.Time
	for i, v := range []string{"1.1.1", "1.1.2", "1.1.3"} {
		if _, err := store.Add(testRepo, []Toolchain{{toolGo, v, archX64}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		last = time.Now()
		if i < 2 {
			time.Sleep(testQuiet / 4)
		}
	}
	eventually(t, "the rebuild", func() bool { return b.count() == 2 })
	if wait := time.Since(last); wait < testQuiet*9/10 {
		t.Errorf("rebuilt %s after the last toolchain, before the %s quiet period", wait, testQuiet)
	}
	time.Sleep(2 * testQuiet)
	if got := b.count(); got != 2 {
		t.Errorf("builds = %d, want 2: one at startup and one for the whole burst", got)
	}
}

// TestRebakerIgnoresKnownToolchains checks a toolchain that is already learned starts no build.
func TestRebakerIgnoresKnownToolchains(t *testing.T) {
	b := &fakeBaker{}
	store := startRebaker(t, b, &fakeManager{})
	eventually(t, "the startup build", func() bool { return b.count() == 1 })
	tc := []Toolchain{{toolGo, "1.1.1", archX64}}
	if _, err := store.Add(testRepo, tc, time.Now()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the rebuild", func() bool { return b.count() == 2 })
	if _, err := store.Add(testRepo, tc, time.Now()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * testQuiet)
	if got := b.count(); got != 2 {
		t.Errorf("builds = %d, want 2: seeing a known toolchain again must not rebuild", got)
	}
}

// TestRebakerRetriesFailures checks a failed build keeps the previous image and is tried again.
func TestRebakerRetriesFailures(t *testing.T) {
	b := &fakeBaker{failures: 2}
	m := &fakeManager{current: map[string]string{testRepo: "previous"}}
	startRebaker(t, b, m)
	eventually(t, "the third build", func() bool { return b.count() == 3 })
	eventually(t, "the image switch", func() bool { cur, _ := m.state(); return cur != "previous" })
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sets != 1 {
		t.Errorf("SetImage called %d times, want 1: a failed build must not change the image", m.sets)
	}
}

// TestRebakerNothingToInstall checks an empty tag sends workers back to the configured image.
func TestRebakerNothingToInstall(t *testing.T) {
	b := &fakeBaker{empty: true}
	m := &fakeManager{current: map[string]string{testRepo: "stale"}}
	startRebaker(t, b, m)
	eventually(t, "the startup build", func() bool { cur, _ := m.state(); return cur == "" })
}
