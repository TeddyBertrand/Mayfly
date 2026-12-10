// Maps a learned toolchain to the source package's lookup for its tool (decision 036).

package learn

import (
	"context"
	"fmt"

	"github.com/TeddyBertrand/Mayfly/internal/learn/source"
)

// ErrNotListed means the official source does not publish the requested version.
var ErrNotListed = source.ErrNotListed

// Download is where to fetch one toolchain and the sha256 its archive must match, empty when none is published.
type Download struct {
	Toolchain
	URL    string
	SHA256 string
}

// Resolver finds the official download of a toolchain with one source per tool.
type Resolver struct {
	sources map[string]source.Source
}

// NewResolver returns a Resolver that reads the official sources of Go, Node and Python.
func NewResolver() *Resolver {
	return &Resolver{sources: map[string]source.Source{
		toolGo:     source.NewGo(),
		toolNode:   source.NewNode(),
		toolPython: source.NewPython(),
	}}
}

// Resolve returns the download of t, or an error wrapping ErrNotListed when the source lacks that version.
func (r *Resolver) Resolve(ctx context.Context, t Toolchain) (Download, error) {
	src, ok := r.sources[t.Tool]
	if !ok {
		return Download{}, fmt.Errorf("resolve %s: unsupported tool", t)
	}
	d, err := src.Resolve(ctx, t.Version, t.Arch)
	if err != nil {
		return Download{}, fmt.Errorf("resolve %s: %w", t, err)
	}
	return Download{Toolchain: t, URL: d.URL, SHA256: d.SHA256}, nil
}
