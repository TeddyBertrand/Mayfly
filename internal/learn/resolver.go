// Maps a learned toolchain to the source package's lookup for its tool (decision 036).

package learn

import (
	"context"
	"fmt"

	"github.com/TeddyBertrand/Mayfly/internal/learn/source"
	"github.com/TeddyBertrand/Mayfly/internal/learn/tool"
)

// ErrNotListed means the official source does not publish the requested version.
var ErrNotListed = source.ErrNotListed

// Download is where to fetch one toolchain and the sha256 its archive must match, empty when none is published.
type Download struct {
	Toolchain
	URL    string
	SHA256 string
	// Release is the exact version a moving Version such as "stable" meant at lookup; empty for other tools.
	Release string
}

// ActionDownload is a public action pinned to the commit its ref pointed to, and where its archive is.
type ActionDownload struct {
	Action
	SHA string
	URL string
}

// Resolver finds the official download of a toolchain with one source per tool, and the commit of an action.
type Resolver struct {
	sources map[string]source.Source
	actions *source.Actions
}

// NewResolver returns a Resolver that reads the official source of every supported tool and the GitHub API.
func NewResolver() *Resolver {
	sources := map[string]source.Source{}
	for _, name := range tool.Names() {
		def, _ := tool.Lookup(name)
		sources[name] = def.NewSource()
	}
	return &Resolver{sources: sources, actions: source.NewActions()}
}

// ResolveAction returns the archive of a at the commit its ref points to, or an error wrapping ErrNotListed
// when the action is not public.
func (r *Resolver) ResolveAction(ctx context.Context, a Action) (ActionDownload, error) {
	sha, err := r.actions.ResolveSHA(ctx, a.Owner, a.Repo, a.Ref)
	if err != nil {
		return ActionDownload{}, err
	}
	return ActionDownload{Action: a, SHA: sha, URL: source.ArchiveURL(a.Owner, a.Repo, sha)}, nil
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
	return Download{Toolchain: t, URL: d.URL, SHA256: d.SHA256, Release: d.Release}, nil
}
