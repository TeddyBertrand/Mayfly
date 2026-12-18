// Finds uv releases on GitHub, whose assets each have a .sha256 file next to them.

package source

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const (
	// UVDownloadBase serves uv releases; a uv download must start with it.
	UVDownloadBase = "https://github.com/astral-sh/uv/releases/download/"

	uvChecksumSuffix = ".sha256"
	// uvLinuxTarget is the platform part of the asset name; gnu is what setup-uv picks on the worker image.
	uvLinuxTarget = "unknown-linux-gnu"
)

// uvArch maps the tool cache's architecture names to the ones in uv's and python-build-standalone's asset names.
var uvArch = map[string]string{ArchX64: "x86_64", ArchARM64: "aarch64"}

// UVArch returns the architecture name uv uses for arch, and false for one it has no builds for.
func UVArch(arch string) (string, bool) {
	native, ok := uvArch[arch]
	return native, ok
}

// UV resolves uv versions.
type UV struct {
	fetcher
	base string
}

// NewUV returns a uv source that reads the astral-sh/uv GitHub releases.
func NewUV() *UV {
	return &UV{fetcher: newFetcher(), base: UVDownloadBase}
}

// Resolve returns the linux archive of uv version for arch, with the checksum published beside it. The
// architecture is the tool cache's name (x64), converted here to uv's.
func (u *UV) Resolve(ctx context.Context, version, arch string) (Download, error) {
	native, ok := uvArch[arch]
	if !ok {
		return Download{}, fmt.Errorf("uv %s/%s: %w", version, arch, ErrNotListed)
	}
	url := u.base + version + "/uv-" + native + "-" + uvLinuxTarget + ".tar.gz"
	body, err := u.get(ctx, url+uvChecksumSuffix)
	if errors.Is(err, errNotFound) {
		return Download{}, fmt.Errorf("uv %s/%s: %w", version, arch, ErrNotListed)
	}
	if err != nil {
		return Download{}, err
	}
	fields := strings.Fields(string(body))
	if len(fields) == 0 {
		return Download{}, fmt.Errorf("uv %s/%s: empty checksum file", version, arch)
	}
	return Download{URL: url, SHA256: fields[0]}, nil
}
