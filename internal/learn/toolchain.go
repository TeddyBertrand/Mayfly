// Package learn remembers what jobs install, so a later worker image can hold it (decision 036).
// It keeps names only, never files: what a job wrote must not reach another job.
package learn

import (
	"regexp"
	"strings"

	"github.com/TeddyBertrand/Mayfly/internal/learn/source"
	"github.com/TeddyBertrand/Mayfly/internal/learn/tool"
)

const (
	// toolCacheDir is where setup-* actions install toolchains in the worker image (RUNNER_TOOL_CACHE).
	toolCacheDir = tool.CacheDir
	// markerSuffix ends the empty file an action creates once a toolchain is fully installed.
	markerSuffix = tool.MarkerSuffix
	// markerSep splits a marker into tool, version and architecture; markerParts is how many there are.
	markerSep   = "/"
	markerParts = 3

	// toolchainsPath is the file the worker image's job-completed hook writes, one tool/version/arch per line.
	toolchainsPath = "/var/lib/mayfly/toolchains"
	// maxToolchainsFileBytes bounds the file read from a worker; a larger one reports nothing.
	maxToolchainsFileBytes = 64 << 10
)

// The architectures workers run on.
const (
	archX64   = source.ArchX64
	archARM64 = source.ArchARM64
)

var (
	supportedArchs = map[string]bool{archX64: true, archARM64: true}
	// versionPattern accepts stable releases only. It also keeps shell syntax out of the future image build.
	versionPattern = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}$`)
)

// Toolchain is one tool version, named as the runner's tool cache names it.
type Toolchain struct {
	Tool    string `json:"tool"`
	Version string `json:"version"`
	Arch    string `json:"arch"`
}

// String returns the toolchain as tool@version/arch, for logs.
func (t Toolchain) String() string {
	return t.Tool + "@" + t.Version + "/" + t.Arch
}

// supported reports whether t is a stable version of a tool Mayfly can download from its official source.
func (t Toolchain) supported() bool {
	def, known := tool.Lookup(t.Tool)
	if !known || !supportedArchs[t.Arch] {
		return false
	}
	if def.ValidVersion != nil {
		return def.ValidVersion(t.Version)
	}
	return versionPattern.MatchString(t.Version)
}

// parseMarker reads a tool cache marker such as /opt/hostedtoolcache/Python/3.12.8/x64.complete.
// It returns false for any other path; the job chose the path, so the result still needs supported.
func parseMarker(path string) (Toolchain, bool) {
	rest, ok := strings.CutPrefix(path, toolCacheDir)
	if !ok {
		return Toolchain{}, false
	}
	if rest, ok = strings.CutSuffix(rest, markerSuffix); !ok {
		return Toolchain{}, false
	}
	parts := strings.Split(rest, markerSep)
	if len(parts) != markerParts {
		return Toolchain{}, false
	}
	return newToolchain(parts[0], parts[1], parts[2])
}

// newToolchain builds a Toolchain from the names in a tool cache path, converting an architecture folder
// the tool names differently (uv's x86_64) to Mayfly's. It returns false when the tool does not use that folder.
func newToolchain(name, version, folder string) (Toolchain, bool) {
	arch, ok := tool.CanonicalArch(name, folder)
	if !ok {
		return Toolchain{}, false
	}
	return Toolchain{Tool: name, Version: version, Arch: arch}, true
}

// parseToolchainReport returns the supported, distinct toolchains in the hook's file, in file order.
// The job can rewrite the file, so each line is checked and anything odd is dropped.
func parseToolchainReport(raw []byte) []Toolchain {
	var out []Toolchain
	seen := map[Toolchain]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		parts := strings.Split(strings.TrimSpace(line), markerSep)
		if len(parts) != markerParts {
			continue
		}
		t, ok := newToolchain(parts[0], parts[1], parts[2])
		if !ok || !t.supported() || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}
