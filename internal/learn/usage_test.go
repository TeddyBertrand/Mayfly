// Tests recording which learned toolchains a job used, from the report its hook wrote.

package learn

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/worker/docker"
)

// TestParseToolchainReport checks which lines of the hook's report name a toolchain.
func TestParseToolchainReport(t *testing.T) {
	tests := []struct {
		name, file string
		want       []Toolchain
	}{
		{"two tools", "node/22.1.0/x64\nPython/3.12.8/x64\n", []Toolchain{{"node", "22.1.0", "x64"}, python}},
		{"duplicates and blanks", "go/1.20.0/x64\n\n go/1.20.0/x64 \n", []Toolchain{{"go", "1.20.0", "x64"}}},
		{"unsupported tool", "Ruby/3.4.1/x64\n", nil},
		{"unstable version", "Python/3.14.0-rc.1/x64\n", nil},
		{"shell in a part", "Python/$(id)/x64\nPython/3.12.8/x64; id\n", nil},
		{"wrong part count", "Python/3.12.8\nPython/3.12.8/x64/bin\n../Python/3.12.8/x64\n", nil},
		{"empty", "", nil},
	}
	for _, tt := range tests {
		if got := parseToolchainReport([]byte(tt.file)); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

// TestObserveRecordsToolchainUse checks that a reported toolchain is refreshed without a new install,
// and that one the store does not know is not learned from a report.
func TestObserveRecordsToolchainUse(t *testing.T) {
	l, s, _ := newTestLearner(t)
	node := Toolchain{Tool: "node", Version: "22.1.0", Arch: "x64"}
	for _, ts := range [][]Toolchain{{python}, {node}} {
		if _, err := s.Add(ts, testNow.Add(-72*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	l.Observe(context.Background(), testSpec, docker.Finished{
		Changes: []docker.Change{{Path: toolchainsPath, Kind: docker.ChangeAdded}},
		Files:   &fakeFiles{files: map[string]string{toolchainsPath: "Python/3.12.8/x64\ngo/1.27.4/x64\n"}},
	})
	want := []Entry{{Toolchain: node, LastSeen: testNow}, {Toolchain: python, LastSeen: testNow}}
	if got := s.Toolchains(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v (first report restarts every clock, go is not learned)", got, want)
	}

	later := testNow.Add(24 * time.Hour)
	l.now = func() time.Time { return later }
	l.Observe(context.Background(), testSpec, docker.Finished{
		Changes: []docker.Change{{Path: toolchainsPath, Kind: docker.ChangeAdded}},
		Files:   &fakeFiles{files: map[string]string{toolchainsPath: "Python/3.12.8/x64\n"}},
	})
	want = []Entry{{Toolchain: node, LastSeen: testNow}, {Toolchain: python, LastSeen: later}}
	if got := s.Toolchains(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want only Python refreshed to %v", got, later)
	}
	reopened, err := Open(s.path)
	if err != nil || !reflect.DeepEqual(reopened.Toolchains(), want) || !reopened.useReported {
		t.Errorf("reopened = %v, reported %v, %v; want the same list and the flag kept", reopened.Toolchains(), reopened.useReported, err)
	}
}

// TestObserveToolchainReportCases checks that no file, an unread file and an unreadable one change nothing.
func TestObserveToolchainReportCases(t *testing.T) {
	l, s, logs := newTestLearner(t)
	if _, err := s.Add([]Toolchain{python}, testNow.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	files := &fakeFiles{files: map[string]string{toolchainsPath: "Python/3.12.8/x64\n"}}
	l.Observe(context.Background(), testSpec, docker.Finished{
		Changes: []docker.Change{{Path: toolchainsPath, Kind: docker.ChangeDeleted}},
		Files:   files,
	})
	if len(files.asked) != 0 || s.useReported {
		t.Errorf("read %v, reported %v; want neither for a deleted file", files.asked, s.useReported)
	}

	l.Observe(context.Background(), testSpec, docker.Finished{
		Changes: []docker.Change{{Path: toolchainsPath, Kind: docker.ChangeAdded}},
		Files:   &fakeFiles{files: map[string]string{}},
	})
	if s.useReported || !strings.Contains(logs.String(), "toolchain report unreadable") {
		t.Errorf("reported %v, logs:\n%s; want a warning and no flag", s.useReported, logs.String())
	}
	if got := s.Toolchains(); got[0].LastSeen != testNow.Add(-time.Hour) {
		t.Errorf("last_seen moved to %v without a report", got[0].LastSeen)
	}
}

// TestReportUseEmptyReport checks that an empty report still starts the clock but refreshes nothing else.
func TestReportUseEmptyReport(t *testing.T) {
	_, s, _ := newTestLearner(t)
	if err := s.ReportUse(nil, testNow); err != nil {
		t.Fatal(err)
	}
	if !s.useReported {
		t.Error("an empty report must still mark reporting as working")
	}
}
