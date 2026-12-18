// Tests that uv is installed under the architecture folder setup-uv reads.

package tool

import (
	"strings"
	"testing"
)

// TestCanonicalArch checks uv's folder names convert to Mayfly's, and other tools keep theirs.
func TestCanonicalArch(t *testing.T) {
	tests := []struct {
		tool, folder, want string
		ok                 bool
	}{
		{UV, "x86_64", "x64", true},
		{UV, "aarch64", "arm64", true},
		{UV, "x64", "", false},
		{Node, "x64", "x64", true},
		{Node, "x86_64", "x86_64", true},
	}
	for _, tt := range tests {
		got, ok := CanonicalArch(tt.tool, tt.folder)
		if got != tt.want || ok != tt.ok {
			t.Errorf("CanonicalArch(%s, %s) = %q, %v; want %q, %v", tt.tool, tt.folder, got, ok, tt.want, tt.ok)
		}
	}
}

// TestInstallUV checks the instruction writes uv's own folder name and marker, and Node's stays x64.
func TestInstallUV(t *testing.T) {
	def, _ := Lookup(UV)
	got := def.Install(Download{Tool: UV, Version: "0.14.0", Arch: "x64", URL: def.DownloadBase + "0.14.0/uv.tar.gz", SHA256: strings.Repeat("a", 64)})
	for _, want := range []string{"/opt/hostedtoolcache/uv/0.14.0/x86_64", "x86_64.complete", "sha256sum -c"} {
		if !strings.Contains(got, want) {
			t.Errorf("uv instruction lacks %q:\n%s", want, got)
		}
	}
	nodeDef, _ := Lookup(Node)
	got = nodeDef.Install(Download{Tool: Node, Version: "22.1.0", Arch: "x64", URL: nodeDef.DownloadBase + "n.tar.gz", SHA256: strings.Repeat("a", 64)})
	if !strings.Contains(got, "/node/22.1.0/x64") {
		t.Errorf("node instruction changed:\n%s", got)
	}
}
