// Tests learning explicit apt packages from the history log a job leaves behind.

package learn

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/worker/docker"
)

const (
	historyOld = "Start-Date: 2026-12-01  08:00:00\nCommandline: apt-get install -y make\nInstall: make:amd64 (4.3-4.1)\nEnd-Date: 2026-12-01  08:00:02\n"
	historyJob = "Start-Date: 2026-12-10  09:00:10\nCommandline: apt-get install -y jq\n" +
		"Install: jq:amd64 (1.7.1-3), libjq1:amd64 (1.7.1-3, automatic), libonig5:amd64 (6.9.9-1, automatic)\nEnd-Date: 2026-12-10  09:00:14\n"
)

// fakeFiles serves files by path, and records what was asked.
type fakeFiles struct {
	files map[string]string
	asked []string
}

// ReadFile returns the file at path or fs.ErrNotExist.
func (f *fakeFiles) ReadFile(_ context.Context, path string, maxBytes int64) ([]byte, error) {
	f.asked = append(f.asked, path)
	content, ok := f.files[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	if int64(len(content)) > maxBytes {
		return nil, docker.ErrFileTooLarge
	}
	return []byte(content), nil
}

// TestParseAptHistory checks which Install items are learned: explicit, recent, and well formed.
func TestParseAptHistory(t *testing.T) {
	since := testNow
	tests := []struct {
		name, log string
		want      []string
	}{
		{"explicit only", historyJob, []string{"jq"}},
		{"before the job", historyOld, nil},
		{"old and new", historyOld + "\n" + historyJob, []string{"jq"}},
		{"several", "Start-Date: 2026-12-10  09:01:00\nInstall: curl:amd64 (8.5.0-2), git:amd64 (1:2.43.0-1, automatic), zip:amd64 (3.0-13), curl:amd64 (8.5.0-2)\n", []string{"curl", "zip"}},
		{"same second as start", "Start-Date: 2026-12-10  09:00:00\nInstall: jq:amd64 (1.7)\n", []string{"jq"}},
		{"bad names", "Start-Date: 2026-12-10  09:01:00\nInstall: $(id):amd64 (1), -rf:amd64 (1), Jq:amd64 (1), a:amd64 (1), g++:amd64 (4:13.2)\n", []string{"g++"}},
		{"no start date", "Install: jq:amd64 (1.7)\n", nil},
		{"bad start date", "Start-Date: yesterday\nInstall: jq:amd64 (1.7)\n", nil},
		{"no install", "Start-Date: 2026-12-10  09:01:00\nRemove: jq:amd64 (1.7)\n", nil},
		{"empty", "", nil},
	}
	for _, tt := range tests {
		if got := parseAptHistory([]byte(tt.log), since); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

// TestObserveLearnsPackages checks that a changed history log teaches its explicit packages, saved and reloaded.
func TestObserveLearnsPackages(t *testing.T) {
	l, s, logs := newTestLearner(t)
	files := &fakeFiles{files: map[string]string{aptHistoryPath: historyOld + "\n" + historyJob}}
	l.Observe(context.Background(), testSpec, docker.Finished{
		Changes: []docker.Change{{Path: aptHistoryPath, Kind: docker.ChangeModified}},
		Files:   files,
		Started: testNow,
	})
	want := []PackageEntry{{Name: "jq", LastSeen: testNow}}
	if got := s.Packages(testRepo); !reflect.DeepEqual(got, want) {
		t.Errorf("learned %v, want %v", got, want)
	}
	if !strings.Contains(logs.String(), "apt packages learned") {
		t.Errorf("no log of the learned package:\n%s", logs.String())
	}
	reopened, err := Open(s.path)
	if err != nil || !reflect.DeepEqual(reopened.Packages(testRepo), want) {
		t.Errorf("reopened = %v, %v; want %v", reopened.Packages(testRepo), err, want)
	}
}

// TestObserveSkipsUnchangedHistory checks that no read happens when the job did not touch the log.
func TestObserveSkipsUnchangedHistory(t *testing.T) {
	l, s, _ := newTestLearner(t)
	files := &fakeFiles{files: map[string]string{aptHistoryPath: historyJob}}
	l.Observe(context.Background(), testSpec, docker.Finished{
		Changes: []docker.Change{{Path: "/tmp/x", Kind: docker.ChangeAdded}, {Path: aptHistoryPath, Kind: docker.ChangeDeleted}},
		Files:   files,
		Started: testNow,
	})
	if len(files.asked) != 0 || len(s.Packages(testRepo)) != 0 {
		t.Errorf("read %v and learned %v, want neither", files.asked, s.Packages(testRepo))
	}
}

// TestObserveHistoryUnreadable checks that a missing or oversized log is logged and teaches nothing.
func TestObserveHistoryUnreadable(t *testing.T) {
	l, s, logs := newTestLearner(t)
	big := strings.Repeat("x", maxHistoryBytes+1)
	for _, files := range []*fakeFiles{{files: map[string]string{}}, {files: map[string]string{aptHistoryPath: big}}} {
		l.Observe(context.Background(), testSpec, docker.Finished{
			Changes: []docker.Change{{Path: aptHistoryPath, Kind: docker.ChangeAdded}},
			Files:   files,
			Started: testNow,
		})
	}
	if len(s.Packages(testRepo)) != 0 || strings.Count(logs.String(), "apt history unreadable") != 2 {
		t.Errorf("learned %v, logs:\n%s", s.Packages(testRepo), logs.String())
	}
}

// TestObserveCapsPackagesPerJob checks that one job cannot teach more than maxPackagesPerJob packages.
func TestObserveCapsPackagesPerJob(t *testing.T) {
	l, s, _ := newTestLearner(t)
	var items []string
	for i := range maxPackagesPerJob + 10 {
		items = append(items, fmt.Sprintf("pkg%d:amd64 (1.0)", i))
	}
	log := "Start-Date: 2026-12-10  09:01:00\nInstall: " + strings.Join(items, ", ") + "\n"
	l.Observe(context.Background(), testSpec, docker.Finished{
		Changes: []docker.Change{{Path: aptHistoryPath, Kind: docker.ChangeAdded}},
		Files:   &fakeFiles{files: map[string]string{aptHistoryPath: log}},
		Started: testNow,
	})
	if got := len(s.Packages(testRepo)); got != maxPackagesPerJob {
		t.Errorf("learned %d packages, want %d", got, maxPackagesPerJob)
	}
}

// TestStorePackagesRefreshCapAndValidate checks refresh, the cap, and that edited files are validated.
func TestStorePackagesRefreshCapAndValidate(t *testing.T) {
	_, s, _ := newTestLearner(t)
	for i := range maxPackages {
		if _, err := s.AddPackages(testRepo, []string{fmt.Sprintf("pkg%d", i)}, testNow.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	added, err := s.AddPackages(testRepo, []string{"pkg0"}, testNow.Add(time.Hour*24))
	if err != nil || len(added) != 0 {
		t.Errorf("refresh: added %v, err %v; want neither", added, err)
	}
	if _, err := s.AddPackages(testRepo, []string{"extra"}, testNow.Add(time.Hour*25)); err != nil {
		t.Fatal(err)
	}
	got := s.Packages(testRepo)
	if len(got) != maxPackages || got[0].Name != "pkg2" || got[len(got)-2].Name != "pkg0" {
		t.Errorf("want %d packages with pkg1 dropped, pkg2 oldest and pkg0 refreshed, got first %v", maxPackages, got[0])
	}

	raw := `{"repos":{"octo/demo":{"packages":[{"name":"$(id)","last_seen":"2026-12-10T09:00:00Z"},{"name":"jq","last_seen":"2026-12-10T09:00:00Z"}]}}}`
	if err := os.WriteFile(s.path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.path)
	if got := reopened.Packages(testRepo); err != nil || len(got) != 1 || got[0].Name != "jq" {
		t.Errorf("got %v, %v; want only jq", got, err)
	}
}
