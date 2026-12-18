// Tests learning uv's Python: the hook's report, what is learned from it and the install.

package learn

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TeddyBertrand/Mayfly/internal/learn/source"
	"github.com/TeddyBertrand/Mayfly/internal/learn/tool"
)

// TestHookReportsUVPython checks that real folders are reported when setup-uv put the directory on PATH, and
// that symlinks, free-threaded builds and other architectures are not.
func TestHookReportsUVPython(t *testing.T) {
	pyDir := t.TempDir()
	for _, name := range []string{"cpython-3.13.18-linux-x86_64-gnu", "cpython-3.12.16-linux-aarch64-gnu",
		"cpython-3.14.1+freethreaded-linux-x86_64-gnu", "cpython-3.13.18-linux-s390x-gnu", "cpython-3.11.1-macos-aarch64-none"} {
		if err := os.Mkdir(filepath.Join(pyDir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(pyDir, "cpython-3.13.18-linux-x86_64-gnu"), filepath.Join(pyDir, "cpython-3.13-linux-x86_64-gnu")); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		path string
		want string
	}{
		"setup-uv ran":    {path: "/usr/bin:" + pyDir, want: "uv-python/3.12.16/arm64\nuv-python/3.13.18/x64\nuv-python/3.14.1+freethreaded/x64\n"},
		"setup-uv absent": {path: "/usr/bin"},
	} {
		out := filepath.Join(t.TempDir(), "toolchains")
		if err := runHookEnv(t, "PATH="+tc.path, "MAYFLY_UV_PYTHON_DIR="+pyDir, "MAYFLY_TOOLCHAINS_OUT="+out,
			"MAYFLY_ACTIONS_DIR="+t.TempDir(), "MAYFLY_ACTIONS_OUT="+filepath.Join(t.TempDir(), "actions")); err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(out); err != nil || string(raw) != tc.want {
			t.Errorf("%s: hook wrote %q, %v, want %q", name, raw, err, tc.want)
		}
	}
}

// TestUVPythonFromReport checks that uv's Python is learned from the report, and the free-threaded build is not.
func TestUVPythonFromReport(t *testing.T) {
	report := "uv-python/3.12.16/arm64\nuv-python/3.13.18/x64\nuv-python/3.14.1+freethreaded/x64\nuv-python/3.13/x64\n"
	got := names(learnedFromReport(parseToolchainReport([]byte(report))))
	if len(got) != 2 || got[0] != "uv-python@3.12.16/arm64" || got[1] != "uv-python@3.13.18/x64" {
		t.Errorf("learned %v", got)
	}
}

// TestRenderUVPython checks the install lands in the folder uv names and carries the checksum.
func TestRenderUVPython(t *testing.T) {
	url := source.UVPythonDownloadBase + "20261215/cpython-3.13.18+20261215-x86_64-unknown-linux-gnu-install_only_stripped.tar.gz"
	d := Download{Toolchain: Toolchain{tool.UVPython, "3.13.18", archX64}, URL: url, SHA256: testSHA}
	got, err := renderDockerfile(testBase, testRepo, []Download{d}, nil, nil)
	if err != nil {
		t.Fatalf("renderDockerfile: %v", err)
	}
	for _, want := range []string{"/home/runner/.local/share/uv/python/cpython-3.13.18-linux-x86_64-gnu", testSHA + "  /tmp/py.tar.gz", "--strip-components=1"} {
		if !strings.Contains(got, want) {
			t.Errorf("Dockerfile lacks %q:\n%s", want, got)
		}
	}
	d.URL = "https://evil.example.org/py.tar.gz"
	if _, err := renderDockerfile(testBase, testRepo, []Download{d}, nil, nil); err == nil {
		t.Error("renderDockerfile accepted a URL outside the official base")
	}
}
