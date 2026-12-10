// Tests the job-completed hook script that lists a job's actions for Mayfly to learn.

package learn

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const hookScript = "../../images/worker/job-completed.sh"

// runHook runs the hook against actionsDir and out and returns its exit error.
func runHook(t *testing.T, actionsDir, out string) error {
	t.Helper()
	cmd := exec.Command("sh", hookScript)
	cmd.Env = []string{"MAYFLY_ACTIONS_DIR=" + actionsDir, "MAYFLY_ACTIONS_OUT=" + out}
	return cmd.Run()
}

// TestHookListsActions checks that completed action folders become owner/repo@ref lines and others are ignored.
func TestHookListsActions(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{
		"actions/checkout/v4.completed",
		"actions/setup-go/0123456789abcdef0123456789abcdef01234567.completed",
		"octo/tool/feature/x.completed",
		"actions/cache/v4",
	} {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "actions")
	if err := runHook(t, dir, out); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Fields(string(raw))
	want := []string{
		"actions/checkout@v4",
		"actions/setup-go@0123456789abcdef0123456789abcdef01234567",
		"octo/tool@feature/x",
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("hook wrote %v, want %v", got, want)
	}
}

// TestHookNeverFails checks that a missing actions folder or an unwritable output still exits 0.
func TestHookNeverFails(t *testing.T) {
	out := filepath.Join(t.TempDir(), "actions")
	if err := runHook(t, filepath.Join(t.TempDir(), "missing"), out); err != nil {
		t.Errorf("missing actions folder: %v", err)
	}
	if raw, err := os.ReadFile(out); err != nil || len(raw) != 0 {
		t.Errorf("want an empty file, got %q, %v", raw, err)
	}
	if err := runHook(t, t.TempDir(), filepath.Join(t.TempDir(), "no-such-dir", "actions")); err != nil {
		t.Errorf("unwritable output: %v", err)
	}
}
