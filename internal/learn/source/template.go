// Template for a new tool's download lookup: copy it, drop the build tag and adapt the URLs.

//go:build tooltemplate

package source

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// TemplateDownloadBase is where the tool's archives are served; every download URL must start with it.
const TemplateDownloadBase = "https://downloads.example.org/"

// Template resolves versions of the tool.
type Template struct {
	fetcher
	base string
}

// NewTemplate returns a source that reads the official site.
func NewTemplate() *Template {
	return &Template{fetcher: newFetcher(), base: TemplateDownloadBase}
}

// Resolve returns the linux archive of version for arch with its published checksum, or an error wrapping
// ErrNotListed when the site has no such build.
func (s *Template) Resolve(ctx context.Context, version, arch string) (Download, error) {
	url := s.base + "template-" + version + "-linux-" + arch + ".tar.gz"
	sum, err := s.get(ctx, url+".sha256")
	if errors.Is(err, errNotFound) {
		return Download{}, fmt.Errorf("template %s/%s: %w", version, arch, ErrNotListed)
	}
	if err != nil {
		return Download{}, err
	}
	return Download{URL: url, SHA256: strings.TrimSpace(string(sum))}, nil
}
