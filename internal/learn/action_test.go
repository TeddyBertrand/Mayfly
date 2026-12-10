// Tests learning the actions a job used from the file its hook wrote.

package learn

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/worker/docker"
)

const actionSHA = "0123456789abcdef0123456789abcdef01234567"

// TestParseActions checks which lines of the hook's file become actions.
func TestParseActions(t *testing.T) {
	tests := []struct {
		name, file string
		want       []Action
	}{
		{"tag and sha", "actions/checkout@v4\nactions/setup-go@" + actionSHA + "\n", []Action{{"actions", "checkout", "v4"}, {"actions", "setup-go", actionSHA}}},
		{"branch with slash", "pypa/gh-action-pypi-publish@release/v1\n", []Action{{"pypa", "gh-action-pypi-publish", "release/v1"}}},
		{"duplicates and blanks", "a/b@v1\n\n a/b@v1 \na/b@v2\n", []Action{{"a", "b", "v1"}, {"a", "b", "v2"}}},
		{"no ref", "actions/checkout\n", nil},
		{"no repo", "actions@v4\n", nil},
		{"shell in ref", "a/b@v1;rm -rf /\na/b@$(id)\na/b@`id`\na/b@v1 v2\n", nil},
		{"shell in repo or owner", "a;b/c@v1\na/b$c@v1\n-a/b@v1\n", nil},
		{"climbing", "a/..@v1\na/.@v1\na/b@../x\na/b@v1/../../x\n", nil},
		{"ref starts badly", "a/b@-v1\na/b@/v1\n", nil},
		{"too long", "a/b@" + strings.Repeat("x", 101) + "\n", nil},
		{"empty", "", nil},
	}
	for _, tt := range tests {
		if got := parseActions([]byte(tt.file)); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

// TestObserveLearnsActions checks that a changed actions file teaches its actions, saved and reloaded.
func TestObserveLearnsActions(t *testing.T) {
	l, s, logs := newTestLearner(t)
	files := &fakeFiles{files: map[string]string{actionsPath: "actions/checkout@v4\nnot an action\n"}}
	l.Observe(context.Background(), testSpec, docker.Finished{
		Changes: []docker.Change{{Path: actionsPath, Kind: docker.ChangeModified}},
		Files:   files,
		Started: testNow,
	})
	want := []ActionEntry{{Action: Action{"actions", "checkout", "v4"}, LastSeen: testNow}}
	if got := s.Actions(testRepo); !reflect.DeepEqual(got, want) {
		t.Errorf("learned %v, want %v", got, want)
	}
	if !strings.Contains(logs.String(), "actions learned") {
		t.Errorf("no log of the learned action:\n%s", logs.String())
	}
	reopened, err := Open(s.path)
	if err != nil || !reflect.DeepEqual(reopened.Actions(testRepo), want) {
		t.Errorf("reopened = %v, %v; want %v", reopened.Actions(testRepo), err, want)
	}
}

// TestObserveActionsFileCases checks a deleted file, an unread file, an unreadable one, and the per-job cap.
func TestObserveActionsFileCases(t *testing.T) {
	l, s, logs := newTestLearner(t)
	files := &fakeFiles{files: map[string]string{actionsPath: "actions/checkout@v4\n"}}
	l.Observe(context.Background(), testSpec, docker.Finished{
		Changes: []docker.Change{{Path: actionsPath, Kind: docker.ChangeDeleted}, {Path: "/tmp/x", Kind: docker.ChangeAdded}},
		Files:   files,
		Started: testNow,
	})
	if len(files.asked) != 0 || len(s.Actions(testRepo)) != 0 {
		t.Errorf("read %v and learned %v, want neither", files.asked, s.Actions(testRepo))
	}

	l.Observe(context.Background(), testSpec, docker.Finished{
		Changes: []docker.Change{{Path: actionsPath, Kind: docker.ChangeAdded}},
		Files:   &fakeFiles{files: map[string]string{}},
	})
	if !strings.Contains(logs.String(), "actions file unreadable") {
		t.Errorf("a missing file must be logged:\n%s", logs.String())
	}

	var lines []string
	for i := range maxActionsPerJob + 10 {
		lines = append(lines, fmt.Sprintf("octo/tool%d@v1", i))
	}
	l.Observe(context.Background(), testSpec, docker.Finished{
		Changes: []docker.Change{{Path: actionsPath, Kind: docker.ChangeAdded}},
		Files:   &fakeFiles{files: map[string]string{actionsPath: strings.Join(lines, "\n")}},
	})
	if got := len(s.Actions(testRepo)); got != maxActionsPerJob {
		t.Errorf("learned %d actions, want %d", got, maxActionsPerJob)
	}
}

// TestStoreActionsRefreshCapAndValidate checks refresh, the cap, and that edited files are validated.
func TestStoreActionsRefreshCapAndValidate(t *testing.T) {
	_, s, _ := newTestLearner(t)
	for i := range maxActions {
		if _, err := s.AddActions(testRepo, []Action{{"octo", fmt.Sprintf("tool%d", i), "v1"}}, testNow.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	added, err := s.AddActions(testRepo, []Action{{"octo", "tool0", "v1"}}, testNow.Add(24*time.Hour))
	if err != nil || len(added) != 0 {
		t.Errorf("refresh: added %v, err %v; want neither", added, err)
	}
	if _, err := s.AddActions(testRepo, []Action{{"octo", "extra", "v1"}}, testNow.Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	got := s.Actions(testRepo)
	if len(got) != maxActions || got[0].Repo != "tool2" || got[len(got)-2].Repo != "tool0" {
		t.Errorf("want %d actions with tool1 dropped and tool0 refreshed, got first %v", maxActions, got[0])
	}
}
