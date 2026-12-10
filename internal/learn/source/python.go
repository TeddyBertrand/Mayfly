// Finds Python builds in GitHub's python-versions manifest, which publishes no checksums.

package source

import (
	"context"
	"fmt"
)

const (
	// pythonManifestURL is the list of Python builds that setup-python uses.
	pythonManifestURL = "https://raw.githubusercontent.com/actions/python-versions/main/versions-manifest.json"
	// PythonDownloadBase is the only place a Python archive may come from.
	PythonDownloadBase = "https://github.com/actions/python-versions/releases/download/"

	// pythonPlatformVersion is the Ubuntu version of the worker image's base, which the builds must target.
	pythonPlatformVersion = "24.04"
	// pythonPlatform is the manifest's name for Linux.
	pythonPlatform = "linux"
)

// Python resolves Python versions.
type Python struct {
	fetcher
	manifest string
}

// NewPython returns a Python source that reads GitHub's manifest.
func NewPython() *Python {
	return &Python{fetcher: newFetcher(), manifest: pythonManifestURL}
}

// Resolve returns the build of Python version for arch made for the worker image's Ubuntu. It has no checksum.
func (p *Python) Resolve(ctx context.Context, version, arch string) (Download, error) {
	var versions []struct {
		Version string `json:"version"`
		Files   []struct {
			Arch            string `json:"arch"`
			Platform        string `json:"platform"`
			PlatformVersion string `json:"platform_version"`
			DownloadURL     string `json:"download_url"`
		} `json:"files"`
	}
	if err := p.getJSON(ctx, p.manifest, &versions); err != nil {
		return Download{}, err
	}
	for _, v := range versions {
		if v.Version != version {
			continue
		}
		for _, f := range v.Files {
			if f.Platform == pythonPlatform && f.PlatformVersion == pythonPlatformVersion && f.Arch == arch {
				return Download{URL: f.DownloadURL}, nil
			}
		}
	}
	return Download{}, fmt.Errorf("python %s/%s: %w", version, arch, ErrNotListed)
}
