// Tests evicting learned entries that jobs stopped using, in the store and in the Rebaker's loop.

package learn

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

const (
	testEvictAfter = 72 * time.Hour
	testEvictEvery = 20 * time.Millisecond
)

// listBaker tags each build with the number of toolchains in the store, so a test can tell what a build held.
type listBaker struct{ store *Store }

// Build returns a tag that names how many toolchains repo holds in the store.
func (b listBaker) Build(_ context.Context, repo string) (string, error) {
	return fmt.Sprintf("mayfly-worker-learned:n%d", len(b.store.Toolchains(repo))), nil
}

// newEvictStore returns a store on a fresh file.
func newEvictStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "learned.json"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestStoreEvict checks what goes: stale actions always, stale toolchains once a report was seen, packages never.
func TestStoreEvict(t *testing.T) {
	s := newEvictStore(t)
	node := Toolchain{Tool: "node", Version: "22.1.0", Arch: "x64"}
	stale, fresh := testNow.Add(-testEvictAfter-time.Hour), testNow.Add(-time.Hour)
	if _, err := s.Add(testRepo, []Toolchain{python}, stale); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddPackages(testRepo, []string{"jq"}, stale); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddActions(testRepo, []Action{{"octo", "old", "v1"}}, stale); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddActions(testRepo, []Action{{"octo", "new", "v1"}}, fresh); err != nil {
		t.Fatal(err)
	}

	gone, err := s.Evict(testNow.Add(-testEvictAfter))
	if want := []Eviction{{testRepo, "octo/old@v1"}}; err != nil || !reflect.DeepEqual(gone, want) {
		t.Fatalf("before a report: evicted %v, %v; want %v (the toolchain only has an install time)", gone, err, want)
	}

	if err := s.ReportUse(testRepo, nil, testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(testRepo, []Toolchain{python}, stale); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(testRepo, []Toolchain{node}, fresh); err != nil {
		t.Fatal(err)
	}
	gone, err = s.Evict(testNow.Add(-testEvictAfter))
	if want := []Eviction{{testRepo, python.String()}}; err != nil || !reflect.DeepEqual(gone, want) {
		t.Fatalf("after a report: evicted %v, %v; want %v", gone, err, want)
	}

	reopened, err := Open(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Toolchains(testRepo); len(got) != 1 || got[0].Toolchain != node {
		t.Errorf("reopened toolchains = %v, want only node", got)
	}
	if got := reopened.Actions(testRepo); len(got) != 1 || got[0].Repo != "new" {
		t.Errorf("reopened actions = %v, want only the fresh one", got)
	}
	if got := reopened.Packages(testRepo); len(got) != 1 {
		t.Errorf("reopened packages = %v, want the old package kept", got)
	}
	if gone, err := reopened.Evict(testNow.Add(-testEvictAfter)); gone != nil || err != nil {
		t.Errorf("a second pass evicted %v, %v; want nothing", gone, err)
	}
}

// runRebaker runs r until the test ends and fails the test if Run does not stop.
func runRebaker(t *testing.T, r *Rebaker) {
	t.Helper()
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
}

// newEvictingRebaker returns a Rebaker on store that evicts after evictAfter and checks often.
func newEvictingRebaker(store *Store, m *fakeManager, evictAfter time.Duration) *Rebaker {
	r := NewRebaker(store, listBaker{store}, m, testQuiet, evictAfter, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.evictEvery = testEvictEvery
	return r
}

// seedReported teaches the store python for testRepo, last seen at seen, and marks the repository as having
// reported toolchain use, which is the state a real job leaves behind.
func seedReported(t *testing.T, s *Store, seen time.Time) {
	t.Helper()
	if _, err := s.Add(testRepo, []Toolchain{python}, seen); err != nil {
		t.Fatal(err)
	}
	if err := s.ReportUse(testRepo, nil, seen); err != nil {
		t.Fatal(err)
	}
}

// seedPackage teaches the store an apt package for testRepo. Packages are never evicted, so the repository
// keeps an image after its toolchains go.
func seedPackage(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.AddPackages(testRepo, []string{"jq"}, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// TestRebakerEvictsAtStartup checks a stale toolchain is gone before the first build.
func TestRebakerEvictsAtStartup(t *testing.T) {
	store := newEvictStore(t)
	seedPackage(t, store)
	seedReported(t, store, time.Now().Add(-testEvictAfter-time.Hour))
	m := &fakeManager{}
	runRebaker(t, newEvictingRebaker(store, m, testEvictAfter))
	eventually(t, "the startup build", func() bool { cur, _ := m.state(); return cur != "" })
	if cur, _ := m.state(); cur != "mayfly-worker-learned:n0" {
		t.Errorf("first image = %q, want a build without the stale toolchain", cur)
	}
}

// TestRebakerEvictsWhileRunning checks a toolchain that goes unused is dropped by a later pass and
// the image is rebuilt without it.
func TestRebakerEvictsWhileRunning(t *testing.T) {
	store := newEvictStore(t)
	seedPackage(t, store)
	m := &fakeManager{}
	runRebaker(t, newEvictingRebaker(store, m, 5*testQuiet))
	eventually(t, "the startup build", func() bool { cur, _ := m.state(); return cur == "mayfly-worker-learned:n0" })

	seedReported(t, store, time.Now())
	eventually(t, "the build with the toolchain", func() bool { cur, _ := m.state(); return cur == "mayfly-worker-learned:n1" })
	eventually(t, "the eviction", func() bool { return len(store.Toolchains(testRepo)) == 0 })
	eventually(t, "the rebuild without it", func() bool { cur, _ := m.state(); return cur == "mayfly-worker-learned:n0" })
}

// TestRebakerKeepsUsedToolchains checks a toolchain that jobs keep reporting is never evicted.
func TestRebakerKeepsUsedToolchains(t *testing.T) {
	store := newEvictStore(t)
	seedReported(t, store, time.Now())
	evictAfter := 5 * testQuiet
	runRebaker(t, newEvictingRebaker(store, &fakeManager{}, evictAfter))
	deadline := time.Now().Add(3 * evictAfter)
	for time.Now().Before(deadline) {
		if err := store.ReportUse(testRepo, []Toolchain{python}, time.Now()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(testEvictEvery / 2)
	}
	if got := store.Toolchains(testRepo); len(got) != 1 {
		t.Errorf("toolchains = %v, want the used one kept", got)
	}
}

// TestRebakerEvictionOff checks that 0 keeps even very old entries.
func TestRebakerEvictionOff(t *testing.T) {
	store := newEvictStore(t)
	seedReported(t, store, time.Now().Add(-1000*time.Hour))
	m := &fakeManager{}
	runRebaker(t, newEvictingRebaker(store, m, 0))
	eventually(t, "the startup build", func() bool { cur, _ := m.state(); return cur == "mayfly-worker-learned:n1" })
	time.Sleep(5 * testEvictEvery)
	if got := store.Toolchains(testRepo); len(got) != 1 {
		t.Errorf("toolchains = %v, want the old one kept with eviction off", got)
	}
}
