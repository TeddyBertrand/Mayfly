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

// runHook runs the hook against actionsDir and out and returns its exit error. Its toolchain report goes
// to a throwaway file.
func runHook(t *testing.T, actionsDir, out string) error {
	t.Helper()
	return runHookEnv(t, "MAYFLY_ACTIONS_DIR="+actionsDir, "MAYFLY_ACTIONS_OUT="+out, "MAYFLY_TOOLCHAINS_OUT="+filepath.Join(t.TempDir(), "toolchains"))
}

// runHookEnv runs the hook with only the given environment and empty rustup and cargo homes, which env
// may override, and returns its exit error.
func runHookEnv(t *testing.T, env ...string) error {
	t.Helper()
	cmd := exec.Command("sh", hookScript)
	// Without this the hook reads the host's own /home/runner/.rustup, which GitHub's runners have.
	cmd.Env = append([]string{"RUSTUP_HOME=" + t.TempDir(), "CARGO_HOME=" + t.TempDir()}, env...)
	return cmd.Run()
}

// TestHookListsToolchains checks that only tool cache directories on PATH are reported, cut to three parts.
func TestHookListsToolchains(t *testing.T) {
	out := filepath.Join(t.TempDir(), "toolchains")
	path := strings.Join([]string{
		"/opt/hostedtoolcache/node/24.22.3/x64/bin",
		"/usr/local/bin",
		"/opt/hostedtoolcache/Python/3.12.1/x64",
		"/opt/hostedtoolcache/Python/3.12.1/x64/bin",
		"/opt/hostedtoolcache/go/1.27.4",
		"/opt/hostedtoolcache",
		"/other/opt/hostedtoolcache/go/1.20.0/x64/bin",
		"/opt/hostedtoolcache/*/*/*",
	}, ":")
	err := runHookEnv(t, "PATH="+path, "RUNNER_TOOL_CACHE=/opt/hostedtoolcache", "MAYFLY_TOOLCHAINS_OUT="+out,
		"MAYFLY_ACTIONS_DIR="+t.TempDir(), "MAYFLY_ACTIONS_OUT="+filepath.Join(t.TempDir(), "actions"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	want := "node/24.22.3/x64\nPython/3.12.1/x64\nPython/3.12.1/x64\n*/*/*\n"
	if string(raw) != want {
		t.Errorf("hook wrote %q, want %q", raw, want)
	}
	if got := parseToolchainReport(raw); len(got) != 2 || got[0].Tool != "node" || got[1].Tool != "Python" {
		t.Errorf("the Go parser must keep node and Python once and drop the glob line, got %v", got)
	}
}

// TestHookWritesEmptyToolchainReport checks that a job without tool cache entries still leaves the file.
func TestHookWritesEmptyToolchainReport(t *testing.T) {
	out := filepath.Join(t.TempDir(), "toolchains")
	err := runHookEnv(t, "PATH=/usr/bin:/bin", "MAYFLY_TOOLCHAINS_OUT="+out,
		"MAYFLY_ACTIONS_DIR="+t.TempDir(), "MAYFLY_ACTIONS_OUT="+filepath.Join(t.TempDir(), "actions"))
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(out); err != nil || len(raw) != 0 {
		t.Errorf("want an empty file, got %q, %v", raw, err)
	}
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
