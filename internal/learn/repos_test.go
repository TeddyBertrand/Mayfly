// Tests that learned lists are kept per repository and never leak from one repository to another.

package learn

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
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
