// Package source finds the official download of a toolchain version, one file per tool.
package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	// ArchX64 and ArchARM64 are the architecture names of the runner's tool cache, which every source takes.
	ArchX64   = "x64"
	ArchARM64 = "arm64"

	// requestTimeout bounds one request to a download source.
	requestTimeout = 30 * time.Second
	// maxBody caps a response read from a source, since the feeds are large but bounded.
	maxBody = 64 << 20
)

var (
	// ErrNotListed means the official source does not publish the requested version for this platform.
	ErrNotListed = errors.New("not listed by the official source")
	// errNotFound is a 404 from a source.
	errNotFound = errors.New("not found")
)

// Download is where to fetch one toolchain archive and the sha256 it must match, empty when none is published.
type Download struct {
	URL    string
	SHA256 string
	// Release is the exact version a moving name such as "stable" meant at lookup; empty for other tools.
	Release string
}

// Source finds the download of one tool. Resolve returns ErrNotListed when the source lacks that version
// or architecture; any other error is a failed lookup that may work later.
type Source interface {
	Resolve(ctx context.Context, version, arch string) (Download, error)
}

// fetcher reads documents from the sources over HTTPS; each tool's source embeds it.
type fetcher struct {
	http *http.Client
}

// newFetcher returns a fetcher with a request timeout.
func newFetcher() fetcher {
	return fetcher{http: &http.Client{Timeout: requestTimeout}}
}

// getJSON fetches url and decodes the JSON body into out.
func (f fetcher) getJSON(ctx context.Context, url string, out any) error {
	body, err := f.get(ctx, url)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode %s: %w", url, err)
	}
	return nil
}

// get fetches url and returns its body, at most maxBody bytes. A 404 wraps errNotFound.
func (f fetcher) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := f.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("get %s: %w", url, errNotFound)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get %s: status %d", url, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", url, err)
	}
	return body, nil
}
