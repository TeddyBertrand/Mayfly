// Tests learning Rust: the hook's report, what is learned from it and the rendered install.

package learn

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/TeddyBertrand/Mayfly/internal/learn/source"
	"github.com/TeddyBertrand/Mayfly/internal/learn/tool"
)

// TestHookReportsRustDefault checks that rustup's default toolchain is reported, and nothing without one.
func TestHookReportsRustDefault(t *testing.T) {
	for settings, want := range map[string]string{
		`default_toolchain = "stable-x86_64-unknown-linux-gnu"`:  "rust/stable/x64\n",
		`default_toolchain = "1.90.0-aarch64-unknown-linux-gnu"`: "rust/1.90.0/arm64\n",
		`profile = "minimal"`: "",
	} {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "settings.toml"), []byte(settings+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(t.TempDir(), "toolchains")
		if err := runHookEnv(t, "PATH=/usr/bin:/bin", "RUSTUP_HOME="+home, "MAYFLY_TOOLCHAINS_OUT="+out,
			"MAYFLY_ACTIONS_DIR="+t.TempDir(), "MAYFLY_ACTIONS_OUT="+filepath.Join(t.TempDir(), "actions")); err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(out); err != nil || string(raw) != want {
			t.Errorf("%s: hook wrote %q, %v, want %q", settings, raw, err, want)
		}
	}
}

// TestLearnedFromReport checks that only Rust is learned from the report, and only stable or exact versions.
func TestLearnedFromReport(t *testing.T) {
	report := "rust/stable/x64\nrust/nightly/x64\nrust/1.90/x64\nrust/1.90.0/x64\ngo/1.27.4/x64\ngo/stable/x64\n"
	got := names(learnedFromReport(parseToolchainReport([]byte(report))))
	if want := []string{"rust@stable/x64", "rust@1.90.0/x64"}; !slices.Equal(got, want) {
		t.Errorf("learned %v, want %v", got, want)
	}
}

// TestRenderRust checks the rendered install and that a bad release never reaches the Dockerfile.
func TestRenderRust(t *testing.T) {
	d := Download{Toolchain: Toolchain{tool.Rust, "stable", archX64}, URL: source.RustDownloadBase + "rustup/dist/x/rustup-init", SHA256: testSHA, Release: "1.100.1"}
	got, err := renderDockerfile(testBase, testRepo, []Download{d}, nil, nil)
	if err != nil {
		t.Fatalf("renderDockerfile: %v", err)
	}
	for _, want := range []string{"USER runner\nRUN set -eu;", "toolchain install stable --profile minimal", `grep -F "rustc 1.100.1 "`, "default none\nUSER root\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("Dockerfile lacks %q:\n%s", want, got)
		}
	}
	for _, bad := range []string{"", `1.0.0"; evil; "`} {
		d.Release = bad
		if _, err := renderDockerfile(testBase, testRepo, []Download{d}, nil, nil); err == nil {
			t.Errorf("renderDockerfile accepted release %q", bad)
		}
	}
}
