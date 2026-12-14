// Finds Go releases in the feed the Go team publishes at go.dev, with the sha256 of each file.

package source

import (
	"context"
	"fmt"
)

const (
	// goFeedURL lists every Go release with its files and their sha256.
	goFeedURL = "https://go.dev/dl/?mode=json&include=all"
	// GoDownloadBase is where the files of the feed are served; a Go download must start with it.
	GoDownloadBase = "https://go.dev/dl/"

	goOS            = "linux"
	goKind          = "archive"
	goArchX64       = "amd64"
	goVersionPrefix = "go"
)

// Go resolves Go versions.
type Go struct {
	fetcher
	feed string
	base string
}

// NewGo returns a Go source that reads go.dev.
func NewGo() *Go {
	return &Go{fetcher: newFetcher(), feed: goFeedURL, base: GoDownloadBase}
}

// Resolve returns the linux archive of Go version for arch, with the checksum go.dev publishes.
func (g *Go) Resolve(ctx context.Context, version, arch string) (Download, error) {
	var releases []struct {
		Version string `json:"version"`
		Files   []struct {
			Filename string `json:"filename"`
			OS       string `json:"os"`
			Arch     string `json:"arch"`
			SHA256   string `json:"sha256"`
			Kind     string `json:"kind"`
		} `json:"files"`
	}
	if err := g.getJSON(ctx, g.feed, &releases); err != nil {
		return Download{}, err
	}
	want := goArch(arch)
	for _, rel := range releases {
		if rel.Version != goVersionPrefix+version {
			continue
		}
		for _, f := range rel.Files {
			if f.OS == goOS && f.Arch == want && f.Kind == goKind {
				return Download{URL: g.base + f.Filename, SHA256: f.SHA256}, nil
			}
		}
	}
	return Download{}, fmt.Errorf("go %s/%s: %w", version, arch, ErrNotListed)
}

// goArch converts a tool cache architecture to the name go.dev uses.
func goArch(cacheArch string) string {
	if cacheArch == ArchX64 {
		return goArchX64
	}
	return cacheArch
}
