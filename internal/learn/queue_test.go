// Tests per-repository quiet periods, the one-at-a-time build queue and the repository cap.

package learn

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// testBuildTime is how long a fake build takes, long enough for two overlapping builds to be noticed.
const testBuildTime = 15 * time.Millisecond

// concurrencyBaker counts builds per repository and the most that ran at once. It returns no image for a
// repository the store has forgotten, as the real Builder does.
type concurrencyBaker struct {
	store *Store

	mu     sync.Mutex
	builds map[string]int
	active int
	most   int
}

// Build records the call, takes testBuildTime, and returns a tag that names repo.
func (b *concurrencyBaker) Build(_ context.Context, repo string) (string, error) {
	b.mu.Lock()
	b.active++
	b.most = max(b.most, b.active)
	b.builds[repo]++
	b.mu.Unlock()
	time.Sleep(testBuildTime)
	b.mu.Lock()
	b.active--
	b.mu.Unlock()
	if !slices.Contains(b.store.Repos(), repo) {
		return "", nil
	}
	return learnedRepository + ":" + strings.ReplaceAll(repo, "/", "-"), nil
}

// count returns how many builds ran for repo.
func (b *concurrencyBaker) count(repo string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.builds[repo]
}

// total returns how many builds ran for every repository together.
func (b *concurrencyBaker) total() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, c := range b.builds {
		n += c
	}
	return n
}

// mostAtOnce returns the largest number of builds that ran at the same time.
func (b *concurrencyBaker) mostAtOnce() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.most
}

// discardLogger returns a logger that drops everything.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// imageOf returns the image the manager gave repo's workers.
func (f *fakeManager) imageOf(repo string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.current[repo]
}

// startQueue runs a Rebaker with a repository cap over store until the test ends.
func startQueue(t *testing.T, store *Store, m *fakeManager, maxRepos int) *concurrencyBaker {
	t.Helper()
	b := &concurrencyBaker{store: store, builds: map[string]int{}}
	r := NewRebaker(store, b, m, testQuiet, 0, maxRepos, discardLogger())
	runRebaker(t, r)
	return b
}

// seedRepo teaches the store a package for repo, last seen at seen.
func seedRepo(t *testing.T, s *Store, repo string, seen time.Time) {
	t.Helper()
	if _, err := s.AddPackages(repo, []string{"jq"}, seen); err != nil {
		t.Fatal(err)
	}
}

// TestStoreTakeDirty checks which repositories learned something new, and that refreshing an entry or a bad
// repository marks nothing.
func TestStoreTakeDirty(t *testing.T) {
	_, s, _ := newTestLearner(t)
	if got := s.TakeDirty(); len(got) != 0 {
		t.Fatalf("a new store has dirty repositories %v", got)
	}
	if _, err := s.Add(otherRepo, []Toolchain{python}, testNow); err != nil {
		t.Fatal(err)
	}
	seedRepo(t, s, testRepo, testNow)
	select {
	case <-s.Updated():
	default:
		t.Fatal("learning something new must signal Updated")
	}
	if got, want := s.TakeDirty(), []string{testRepo, otherRepo}; !reflect.DeepEqual(got, want) {
		t.Errorf("TakeDirty = %v, want %v", got, want)
	}
	if got := s.TakeDirty(); len(got) != 0 {
		t.Errorf("a second TakeDirty = %v, want none", got)
	}

	if _, err := s.Add(otherRepo, []Toolchain{python}, testNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add("not a repo", []Toolchain{python}, testNow); err == nil {
		t.Fatal("a bad repository must be refused")
	}
	select {
	case <-s.Updated():
		t.Error("refreshing a known entry must not signal")
	default:
	}
	if got := s.TakeDirty(); len(got) != 0 {
		t.Errorf("refresh or a bad repository marked %v dirty", got)
	}
}

// TestTrimRepos checks the least recently active repositories go first, that nothing goes at or below the
// cap or with the cap off, that ties break by name, and that the result is saved.
func TestTrimRepos(t *testing.T) {
	_, s, _ := newTestLearner(t)
	seedRepo(t, s, "octo/a", testNow)
	seedRepo(t, s, "octo/b", testNow.Add(time.Hour))
	seedRepo(t, s, "octo/c", testNow.Add(time.Hour))
	seedRepo(t, s, "octo/d", testNow.Add(2*time.Hour))
	s.TakeDirty()

	for _, max := range []int{0, -1, 4, 10} {
		if dropped, err := s.TrimRepos(max); dropped != nil || err != nil {
			t.Errorf("TrimRepos(%d) = %v, %v; want nothing dropped", max, dropped, err)
		}
	}
	dropped, err := s.TrimRepos(2)
	if want := []string{"octo/a", "octo/b"}; err != nil || !reflect.DeepEqual(dropped, want) {
		t.Fatalf("TrimRepos(2) = %v, %v; want %v: the oldest, then the first of the tie", dropped, err, want)
	}
	if got, want := s.Repos(), []string{"octo/c", "octo/d"}; !reflect.DeepEqual(got, want) {
		t.Errorf("repos = %v, want %v", got, want)
	}
	reopened, err := Open(s.path)
	if err != nil || !reflect.DeepEqual(reopened.Repos(), []string{"octo/c", "octo/d"}) {
		t.Errorf("reopened repos = %v, %v; want the trimmed list saved", reopened.Repos(), err)
	}
}

// TestTrimReposUsesLatestActivity checks a repository whose entries are still used outlives a newer one
// that was only installed once.
func TestTrimReposUsesLatestActivity(t *testing.T) {
	_, s, _ := newTestLearner(t)
	if _, err := s.Add("octo/busy", []Toolchain{python}, testNow); err != nil {
		t.Fatal(err)
	}
	seedRepo(t, s, "octo/quiet", testNow.Add(time.Hour))
	if _, err := s.Add("octo/busy", []Toolchain{python}, testNow.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if dropped, err := s.TrimRepos(1); err != nil || !reflect.DeepEqual(dropped, []string{"octo/quiet"}) {
		t.Errorf("TrimRepos(1) = %v, %v; want the repository that was not seen again", dropped, err)
	}
}

// TestRebakerQuietIsPerRepository checks a repository that learned something is built again after its own
// quiet period and the others are not touched.
func TestRebakerQuietIsPerRepository(t *testing.T) {
	store := newEvictStore(t)
	seedRepo(t, store, testRepo, time.Now())
	seedRepo(t, store, otherRepo, time.Now())
	m := &fakeManager{}
	b := startQueue(t, store, m, 0)
	eventually(t, "both startup builds", func() bool { return b.count(testRepo) == 1 && b.count(otherRepo) == 1 })

	if _, err := store.Add(testRepo, []Toolchain{python}, time.Now()); err != nil {
		t.Fatal(err)
	}
	added := time.Now()
	eventually(t, "the changed repository's rebuild", func() bool { return b.count(testRepo) == 2 })
	if wait := time.Since(added); wait < testQuiet*9/10 {
		t.Errorf("rebuilt %s after the change, before the %s quiet period", wait, testQuiet)
	}
	time.Sleep(2 * testQuiet)
	if got := b.count(otherRepo); got != 1 {
		t.Errorf("the untouched repository was built %d times, want 1", got)
	}
	if got := b.count(testRepo); got != 2 {
		t.Errorf("the changed repository was built %d times, want 2", got)
	}
}

// TestRebakerBuildsOneAtATime checks repositories that are due together are built in turn, never together.
func TestRebakerBuildsOneAtATime(t *testing.T) {
	store := newEvictStore(t)
	for _, repo := range []string{"octo/a", "octo/b", "octo/c", "octo/d"} {
		seedRepo(t, store, repo, time.Now())
	}
	b := startQueue(t, store, &fakeManager{}, 0)
	eventually(t, "all four builds", func() bool { return b.total() == 4 })
	if got := b.mostAtOnce(); got != 1 {
		t.Errorf("%d builds ran at once, want 1", got)
	}
}

// TestRebakerCapAtStartup checks the repositories beyond the cap are forgotten before any build, oldest first.
func TestRebakerCapAtStartup(t *testing.T) {
	store := newEvictStore(t)
	seedRepo(t, store, "octo/old", testNow)
	seedRepo(t, store, "octo/mid", testNow.Add(time.Hour))
	seedRepo(t, store, "octo/new", testNow.Add(2*time.Hour))
	m := &fakeManager{}
	b := startQueue(t, store, m, 2)
	eventually(t, "the two kept repositories", func() bool { return m.imageOf("octo/mid") != "" && m.imageOf("octo/new") != "" })
	if got := b.count("octo/old"); got != 0 {
		t.Errorf("the dropped repository was built %d times, want 0", got)
	}
	if got, want := store.Repos(), []string{"octo/mid", "octo/new"}; !reflect.DeepEqual(got, want) {
		t.Errorf("repos = %v, want %v", got, want)
	}
}

// TestRebakerCapWhileRunning checks a repository that pushes the count over the cap makes the least recently
// active one lose its image and go back to the base image.
func TestRebakerCapWhileRunning(t *testing.T) {
	store := newEvictStore(t)
	seedRepo(t, store, "octo/old", time.Now().Add(-time.Hour))
	m := &fakeManager{}
	startQueue(t, store, m, 1)
	eventually(t, "the first repository's image", func() bool { return m.imageOf("octo/old") != "" })

	seedRepo(t, store, "octo/new", time.Now())
	eventually(t, "the new repository's image", func() bool { return m.imageOf("octo/new") != "" })
	eventually(t, "the old repository back on the base image", func() bool { return m.imageOf("octo/old") == "" })
	if got, want := store.Repos(), []string{"octo/new"}; !reflect.DeepEqual(got, want) {
		t.Errorf("repos = %v, want %v", got, want)
	}
}
