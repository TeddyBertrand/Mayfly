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

// TestHookReportsRustDefault checks that the default is reported only when the job chose it or ran cargo.
func TestHookReportsRustDefault(t *testing.T) {
	const stable = `default_toolchain = "stable-x86_64-unknown-linux-gnu"`
	for name, tc := range map[string]struct {
		settings, baked string
		ranCargo        bool
		want            string
	}{
		"job installed rust":   {settings: stable, want: "rust/stable/x64\n"},
		"job changed default":  {settings: `default_toolchain = "1.90.0-aarch64-unknown-linux-gnu"`, baked: "stable", want: "rust/1.90.0/arm64\n"},
		"baked and unused":     {settings: stable, baked: "stable"},
		"baked and cargo used": {settings: stable, baked: "stable", ranCargo: true, want: "rust/stable/x64\n"},
		"no default":           {settings: `profile = "minimal"`, ranCargo: true},
	} {
		rustup, cargo := t.TempDir(), t.TempDir()
		files := map[string]string{filepath.Join(rustup, "settings.toml"): tc.settings}
		if tc.baked != "" {
			files[filepath.Join(rustup, "mayfly-default")] = tc.baked
		}
		if tc.ranCargo {
			files[filepath.Join(cargo, ".package-cache")] = ""
		}
		for path, content := range files {
			if err := os.WriteFile(path, []byte(content+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		out := filepath.Join(t.TempDir(), "toolchains")
		if err := runHookEnv(t, "PATH=/usr/bin:/bin", "RUSTUP_HOME="+rustup, "CARGO_HOME="+cargo, "MAYFLY_TOOLCHAINS_OUT="+out,
			"MAYFLY_ACTIONS_DIR="+t.TempDir(), "MAYFLY_ACTIONS_OUT="+filepath.Join(t.TempDir(), "actions")); err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(out); err != nil || string(raw) != tc.want {
			t.Errorf("%s: hook wrote %q, %v, want %q", name, raw, err, tc.want)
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
	for _, want := range []string{"USER runner\nRUN set -eu;", "toolchain install stable --profile minimal", `grep -F "rustc 1.100.1 "`, "sort -V", "default \"$newest\"\nUSER root\n"} {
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
