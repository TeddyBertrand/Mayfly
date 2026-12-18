// Finds the CPython builds uv installs in the latest python-build-standalone release.

package source

import (
	"context"
	"fmt"
	"strings"
)

const (
	// UVPythonDownloadBase is the only place a uv-managed Python archive may come from.
	UVPythonDownloadBase = "https://github.com/astral-sh/python-build-standalone/releases/download/"

	// uvPythonLatestURL names the newest release, and the folder its assets are served from.
	uvPythonLatestURL = "https://raw.githubusercontent.com/astral-sh/python-build-standalone/latest-release/latest-release.json"
	uvPythonSumsFile  = "SHA256SUMS"
	// uvPythonVariant is the build uv downloads; it is the smallest, without debug symbols or test files.
	uvPythonVariant = "install_only_stripped"
	// uvPythonSumFields is how many columns a checksum line has: the hash, then the file name.
	uvPythonSumFields = 2
)

// UVPython resolves the Python builds that uv downloads.
type UVPython struct {
	fetcher
	latest string
	base   string
}

// NewUVPython returns a source that reads python-build-standalone on GitHub.
func NewUVPython() *UVPython {
	return &UVPython{fetcher: newFetcher(), latest: uvPythonLatestURL, base: UVPythonDownloadBase}
}

// Resolve returns the build of CPython version for arch in the latest release, with its published checksum.
// A patch version that only an older release holds is not listed.
func (u *UVPython) Resolve(ctx context.Context, version, arch string) (Download, error) {
	native, ok := uvArch[arch]
	if !ok {
		return Download{}, fmt.Errorf("uv python %s/%s: %w", version, arch, ErrNotListed)
	}
	var latest struct {
		Tag         string `json:"tag"`
		AssetPrefix string `json:"asset_url_prefix"`
	}
	if err := u.getJSON(ctx, u.latest, &latest); err != nil {
		return Download{}, err
	}
	folder := strings.TrimSuffix(latest.AssetPrefix, "/") + "/"
	if latest.Tag == "" || !strings.HasPrefix(folder, u.base) {
		return Download{}, fmt.Errorf("uv python: latest release points outside %s", u.base)
	}
	sums, err := u.get(ctx, folder+uvPythonSumsFile)
	if err != nil {
		return Download{}, err
	}
	name := "cpython-" + version + "+" + latest.Tag + "-" + native + "-" + uvLinuxTarget + "-" + uvPythonVariant + ".tar.gz"
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) == uvPythonSumFields && fields[1] == name {
			return Download{URL: folder + name, SHA256: fields[0]}, nil
		}
	}
	return Download{}, fmt.Errorf("uv python %s/%s: %w", version, arch, ErrNotListed)
}
