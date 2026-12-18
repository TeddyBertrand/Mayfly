// Package tool defines each learned toolchain in one file and registers them all in one place.
package tool

import (
	"fmt"
	"maps"
	"slices"

	"github.com/TeddyBertrand/Mayfly/internal/learn/source"
)

const (
	// CacheDir is where setup-* actions install toolchains in the worker image (RUNNER_TOOL_CACHE).
	CacheDir = "/opt/hostedtoolcache/"
	// MarkerSuffix ends the empty file an action creates once a toolchain is fully installed.
	MarkerSuffix = ".complete"
	// RunnerUser owns the tool cache in the worker image, so setup-* actions can add versions next to the baked ones.
	RunnerUser = "runner"
)

// Download is one validated toolchain archive: the tool cache names of what it holds and where to fetch it.
type Download struct {
	Tool    string
	Version string
	Arch    string
	URL     string
	SHA256  string
	// Release is the exact version a moving Version such as "stable" meant at lookup; empty for other tools.
	Release string
}

// Definition is everything Mayfly needs to learn one tool: where its archive may come from, whether that
// archive has a published checksum, how to look a version up, and the Dockerfile instruction that installs it.
type Definition struct {
	// DownloadBase is what every download URL of this tool must start with.
	DownloadBase string
	// Checksummed is true when the source publishes a sha256, which the image build then verifies.
	Checksummed bool
	// NewSource returns the lookup of this tool's official source.
	NewSource func() source.Source
	// Install returns the Dockerfile instructions that install one validated download.
	Install func(d Download) string
	// ValidVersion reports whether a version may be learned; nil accepts stable X.Y.Z releases only. It must
	// refuse anything that is not safe inside a shell command.
	ValidVersion func(version string) bool
	// FromReport is true when the job hook's report is how the tool is learned, because it leaves no marker.
	FromReport bool
	// HasRelease is true when the source returns the exact Release behind the version.
	HasRelease bool
	// CacheArch maps Mayfly's architecture names (x64, arm64) to the folder names this tool's setup action
	// uses in the tool cache; nil when the action uses Mayfly's names.
	CacheArch map[string]string
}

// registry holds the supported tools by tool cache name. Each tool's file adds itself from an init function,
// so adding a tool is one new file and no edit anywhere else.
var registry = map[string]Definition{}

// register adds def under its tool cache name. It panics on a name taken twice, which is a coding mistake
// caught at startup, not something a job can cause.
func register(name string, def Definition) {
	if _, taken := registry[name]; taken {
		panic("tool: " + name + " is registered twice")
	}
	registry[name] = def
}

// Lookup returns the definition of the tool with this tool cache name.
func Lookup(name string) (Definition, bool) {
	def, ok := registry[name]
	return def, ok
}

// Names returns the tool cache names of every supported tool, sorted.
func Names() []string {
	return slices.Sorted(maps.Keys(registry))
}

// CanonicalArch converts an architecture folder name of the tool's cache entry to Mayfly's name, and reports
// whether it is one the tool uses. A tool without CacheArch uses Mayfly's names unchanged.
func CanonicalArch(name, folder string) (string, bool) {
	def, ok := registry[name]
	if !ok || def.CacheArch == nil {
		return folder, true
	}
	for canonical, native := range def.CacheArch {
		if native == folder {
			return canonical, true
		}
	}
	return "", false
}

// archFolder returns the architecture folder name d's tool uses in the tool cache.
func archFolder(d Download) string {
	if native, ok := registry[d.Tool].CacheArch[d.Arch]; ok {
		return native
	}
	return d.Arch
}

// toolDir returns the tool cache folder of d's tool.
func toolDir(d Download) string {
	return CacheDir + d.Tool
}

// versionDir returns the tool cache folder of d's version.
func versionDir(d Download) string {
	return toolDir(d) + "/" + d.Version
}

// chownToolCache returns the shell commands that give d's folders to the runner user.
func chownToolCache(d Download) string {
	return fmt.Sprintf("chown -R %[1]s:%[1]s %[2]s; chown %[1]s:%[1]s %[3]s", RunnerUser, versionDir(d), toolDir(d))
}

// installTarball returns the RUN instruction for a tool published as a checksummed tarball: it unpacks into
// the architecture folder and writes the .complete marker itself.
func installTarball(d Download) string {
	archDir := versionDir(d) + "/" + archFolder(d)
	return fmt.Sprintf("RUN set -eu; mkdir -p %[1]s; curl -fsSL -o /tmp/dl.tar.gz %[2]s; "+
		"echo \"%[3]s  /tmp/dl.tar.gz\" | sha256sum -c -; tar -xzf /tmp/dl.tar.gz -C %[1]s --strip-components=1; "+
		"rm /tmp/dl.tar.gz; touch %[1]s%[4]s; %[5]s\n",
		archDir, d.URL, d.SHA256, MarkerSuffix, chownToolCache(d))
}
