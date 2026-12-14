// Tests that learned lists are kept per repository and never leak from one repository to another.

package learn

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/worker"
	"github.com/TeddyBertrand/Mayfly/internal/worker/docker"
)

const otherRepo = "octo/other"

// TestRepoKey checks which repositories the store accepts and that case does not split a repository.
func TestRepoKey(t *testing.T) {
	tests := []struct {
		repo, key string
		ok        bool
	}{
		{"octo/demo", "octo/demo", true},
		{"Octo/Demo", "octo/demo", true},
		{"octo/my.repo_1-x", "octo/my.repo_1-x", true},
		{"", "", false},
		{"octo", "", false},
		{"/demo", "", false},
		{"octo/", "", false},
		{"octo/..", "", false},
		{"octo/.", "", false},
		{"-octo/demo", "", false},
		{"octo/de mo", "", false},
		{"octo/demo/extra", "", false},
		{"octo/demo\n", "", false},
	}
	for _, tt := range tests {
		if key, ok := repoKey(tt.repo); key != tt.key || ok != tt.ok {
			t.Errorf("repoKey(%q) = %q, %v; want %q, %v", tt.repo, key, ok, tt.key, tt.ok)
		}
	}
}

// TestStoreKeepsRepositoriesApart checks a job teaches only its own repository, whatever the case it is named in.
func TestStoreKeepsRepositoriesApart(t *testing.T) {
	_, s, _ := newTestLearner(t)
	if _, err := s.Add("Octo/Demo", []Toolchain{python}, testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddPackages(otherRepo, []string{"jq"}, testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddActions(otherRepo, []Action{{"octo", "tool", "v1"}}, testNow); err != nil {
		t.Fatal(err)
	}
	if got := s.Toolchains(testRepo); len(got) != 1 || got[0].Toolchain != python {
		t.Errorf("%s toolchains = %v, want python once, whatever the case", testRepo, got)
	}
	if got := s.Packages(testRepo); len(got) != 0 {
		t.Errorf("%s packages = %v, want none from the other repository", testRepo, got)
	}
	if got := s.Toolchains(otherRepo); len(got) != 0 {
		t.Errorf("%s toolchains = %v, want none from the first repository", otherRepo, got)
	}
	if got, want := s.Repos(), []string{testRepo, otherRepo}; !reflect.DeepEqual(got, want) {
		t.Errorf("repos = %v, want %v", got, want)
	}
	reopened, err := Open(s.path)
	if err != nil || len(reopened.Packages(otherRepo)) != 1 || len(reopened.Actions(otherRepo)) != 1 || len(reopened.Packages(testRepo)) != 0 {
		t.Errorf("reopened repos = %v, %v; want each repository's own lists back", reopened.Repos(), err)
	}
}

// TestStoreRejectsBadRepository checks every write names its error and changes nothing for a bad repository.
func TestStoreRejectsBadRepository(t *testing.T) {
	_, s, _ := newTestLearner(t)
	bad := "not a repo"
	if _, err := s.Add(bad, []Toolchain{python}, testNow); !errors.Is(err, errBadRepo) {
		t.Errorf("Add err = %v, want errBadRepo", err)
	}
	if _, err := s.AddPackages(bad, []string{"jq"}, testNow); !errors.Is(err, errBadRepo) {
		t.Errorf("AddPackages err = %v, want errBadRepo", err)
	}
	if _, err := s.AddActions(bad, []Action{{"octo", "tool", "v1"}}, testNow); !errors.Is(err, errBadRepo) {
		t.Errorf("AddActions err = %v, want errBadRepo", err)
	}
	if err := s.ReportUse(bad, nil, testNow); !errors.Is(err, errBadRepo) {
		t.Errorf("ReportUse err = %v, want errBadRepo", err)
	}
	if len(s.Repos()) != 0 {
		t.Errorf("repos = %v, want none", s.Repos())
	}
}

// TestObserveWithoutRepository checks a job with no usable repository teaches nothing.
func TestObserveWithoutRepository(t *testing.T) {
	l, s, logs := newTestLearner(t)
	l.Observe(context.Background(), worker.Spec{JobID: 1, Repo: ""}, docker.Finished{
		Changes: []docker.Change{{Path: "/opt/hostedtoolcache/Python/3.12.8/x64.complete", Kind: docker.ChangeAdded}},
	})
	if len(s.Repos()) != 0 || !strings.Contains(logs.String(), "no valid repository") {
		t.Errorf("repos = %v, logs:\n%s; want nothing learned and a warning", s.Repos(), logs.String())
	}
}

// TestUseReportedIsPerRepository checks one repository's first report restarts only its own clocks.
func TestUseReportedIsPerRepository(t *testing.T) {
	_, s, _ := newTestLearner(t)
	old := testNow.Add(-100 * 24 * time.Hour)
	for _, repo := range []string{testRepo, otherRepo} {
		if _, err := s.Add(repo, []Toolchain{python}, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ReportUse(testRepo, nil, testNow); err != nil {
		t.Fatal(err)
	}
	if got := s.Toolchains(testRepo)[0].LastSeen; !got.Equal(testNow) {
		t.Errorf("%s last_seen = %v, want the first report's time", testRepo, got)
	}
	if got := s.Toolchains(otherRepo)[0].LastSeen; !got.Equal(old) || s.UseReported(otherRepo) {
		t.Errorf("%s last_seen = %v, reported %v; want it untouched by another repository's report", otherRepo, got, s.UseReported(otherRepo))
	}
}

// TestEvictForgetsEmptyRepositories checks a repository with nothing left is dropped and others stay.
func TestEvictForgetsEmptyRepositories(t *testing.T) {
	_, s, _ := newTestLearner(t)
	old := testNow.Add(-100 * 24 * time.Hour)
	if _, err := s.AddActions(testRepo, []Action{{"octo", "old", "v1"}}, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddActions(otherRepo, []Action{{"octo", "old", "v1"}}, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddPackages(otherRepo, []string{"jq"}, old); err != nil {
		t.Fatal(err)
	}
	gone, err := s.Evict(testNow.Add(-testEvictAfter))
	if err != nil || len(gone) != 2 {
		t.Fatalf("evicted %v, %v; want one action from each repository", gone, err)
	}
	if got, want := s.Repos(), []string{otherRepo}; !reflect.DeepEqual(got, want) {
		t.Errorf("repos = %v, want %v: the emptied one forgotten, the one with a package kept", got, want)
	}
}

// TestBuilderBuildsEachRepositoryApart checks an image holds only what its own repository learned, carries
// that repository in a label and a tag of its own, and that a repository with nothing learned gets none.
func TestBuilderBuildsEachRepositoryApart(t *testing.T) {
	goTC := Toolchain{toolGo, "1.27.4", archX64}
	nodeTC := Toolchain{toolNode, "24.22.3", archX64}
	res := &fakeResolver{downloads: map[string]Download{goTC.String(): goDownload("1.27.4"), nodeTC.String(): nodeDownload("24.22.3")}}
	imgs := &fakeImages{existing: map[string]bool{}}
	b := newTestBuilder(t, []Toolchain{goTC}, res, imgs)
	if _, err := b.store.Add(otherRepo, []Toolchain{nodeTC}, testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := b.store.AddPackages(otherRepo, []string{"jq"}, testNow); err != nil {
		t.Fatal(err)
	}

	demo, err := b.Build(context.Background(), "Octo/Demo")
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Build(context.Background(), otherRepo)
	if err != nil {
		t.Fatal(err)
	}
	if demo == other || !strings.HasPrefix(demo, learnedRepository+":"+repoHash(testRepo)+"-") || !strings.HasPrefix(other, learnedRepository+":"+repoHash(otherRepo)+"-") {
		t.Errorf("tags %q and %q must be different and start with their own repository's hash", demo, other)
	}
	if df := imgs.dockerfiles[demo]; !strings.Contains(df, "go/1.27.4") || strings.Contains(df, "node") || strings.Contains(df, "jq") ||
		!strings.Contains(df, labelRepo+`="`+testRepo+`"`) {
		t.Errorf("%s Dockerfile must hold only go and name its repository:\n%s", testRepo, df)
	}
	if df := imgs.dockerfiles[other]; !strings.Contains(df, "node/24.22.3") || strings.Contains(df, "go/1.27.4") || !strings.Contains(df, "jq") {
		t.Errorf("%s Dockerfile must hold node and jq only:\n%s", otherRepo, df)
	}
	if tag, err := b.Build(context.Background(), "octo/third"); err != nil || tag != "" {
		t.Errorf("Build for a repository with nothing learned = %q, %v; want no image", tag, err)
	}
	if _, err := b.Build(context.Background(), "not a repo"); !errors.Is(err, errBadRepo) {
		t.Errorf("Build for a bad repository: err = %v, want errBadRepo", err)
	}
}

// repoBaker tags each repository's image after the repository, so a test can tell the images apart.
type repoBaker struct {
	store  *Store
	builds map[string]int
}

// Build counts the call and returns a tag that names repo, or none when the store has forgotten it.
func (b *repoBaker) Build(_ context.Context, repo string) (string, error) {
	b.builds[repo]++
	if !slices.Contains(b.store.Repos(), repo) {
		return "", nil
	}
	return learnedRepository + ":" + strings.ReplaceAll(repo, "/", "-"), nil
}

// TestRebakerBakesEachRepository checks every repository's workers get their own image after its own quiet
// period, that only a repository that changed is built again, and that one the store forgets goes back to
// the base image and loses its image. A fake clock keeps the timing exact.
func TestRebakerBakesEachRepository(t *testing.T) {
	_, s, _ := newTestLearner(t)
	if _, err := s.AddPackages(testRepo, []string{"jq"}, testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddActions(otherRepo, []Action{{"octo", "tool", "v1"}}, testNow); err != nil {
		t.Fatal(err)
	}
	demoTag, otherTag := learnedRepository+":octo-demo", learnedRepository+":octo-other"
	stale := learnedRepository + ":stale"
	m := &fakeManager{local: []string{demoTag, otherTag, stale}}
	baker := &repoBaker{store: s, builds: map[string]int{}}
	r := NewRebaker(s, baker, m, testQuiet, 0, 0, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := testNow
	r.now = func() time.Time { return now }
	ctx := context.Background()

	r.schedule(testRepo, otherRepo)
	now = now.Add(2 * testQuiet)
	r.bakeDue(ctx)
	if got := m.current; got[testRepo] != demoTag || got[otherRepo] != otherTag {
		t.Errorf("images = %v, want each repository on its own", got)
	}
	if _, removed := m.state(); !reflect.DeepEqual(removed, []string{stale}) {
		t.Errorf("removed %v, want only the image no repository uses", removed)
	}

	now = now.Add(3 * time.Hour)
	r.evictAfter = time.Hour
	r.evict()
	r.bakeDue(ctx)
	if baker.builds[testRepo] != 1 || baker.builds[otherRepo] != 1 {
		t.Errorf("builds = %v: the eviction's quiet period has not passed, nothing may be built yet", baker.builds)
	}
	m.removed = nil
	now = now.Add(2 * testQuiet)
	r.bakeDue(ctx)
	if baker.builds[testRepo] != 1 || baker.builds[otherRepo] != 2 {
		t.Errorf("builds = %v, want only the repository that lost an entry built again", baker.builds)
	}
	if got := m.current; got[otherRepo] != "" || got[testRepo] != demoTag {
		t.Errorf("images = %v, want the emptied repository back on the base image and the other untouched", got)
	}
	if _, removed := m.state(); !reflect.DeepEqual(removed, []string{otherTag, stale}) {
		t.Errorf("removed %v, want the forgotten repository's image gone", removed)
	}
}

// TestRenderDockerfileRejectsBadRepository checks only a lowercase owner/name reaches the label.
func TestRenderDockerfileRejectsBadRepository(t *testing.T) {
	for _, repo := range []string{"", "Octo/Demo", "octo", "octo/demo\"\nRUN evil", "octo/demo extra"} {
		if _, err := renderDockerfile(testBase, repo, nil, []string{"jq"}, nil); err == nil {
			t.Errorf("renderDockerfile accepted repository %q", repo)
		}
	}
}

// TestOpenOneListFile checks a file in the one-list format of decision 036 is ignored with an error, and
// that the next save replaces it with the per-repository format.
func TestOpenOneListFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "learned.json")
	raw := `{"toolchains":[{"tool":"go","version":"1.26.0","arch":"x64","last_seen":"2026-12-10T09:00:00Z"}]}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err == nil || !strings.Contains(err.Error(), "one-list format") || len(s.Repos()) != 0 {
		t.Fatalf("Open = %v repos %v; want the one-list error and an empty store", err, s.Repos())
	}
	if _, err := s.Add(testRepo, []Toolchain{python}, testNow); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil || len(reopened.Toolchains(testRepo)) != 1 {
		t.Errorf("reopened = %v, %v; want the new format with one toolchain", reopened.Toolchains(testRepo), err)
	}
}
