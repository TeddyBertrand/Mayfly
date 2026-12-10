// Shared test helpers for the source package: a fake download server and the lookup-failure check.

package source

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

const testSHA = "7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840"

// serve starts a server answering with bodies by path (404 otherwise) and returns its URL and a fetcher for it.
func serve(t *testing.T, bodies map[string]string) (string, fetcher) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := bodies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, fetcher{http: srv.Client()}
}

// assertNotListed fails unless err wraps ErrNotListed.
func assertNotListed(t *testing.T, name string, err error) {
	t.Helper()
	if !errors.Is(err, ErrNotListed) {
		t.Errorf("%s: error = %v, want ErrNotListed", name, err)
	}
}

// assertLookupFailure fails if src answers a broken source with success or with ErrNotListed.
func assertLookupFailure(t *testing.T, src Source, version string) {
	t.Helper()
	_, err := src.Resolve(context.Background(), version, ArchX64)
	if err == nil || errors.Is(err, ErrNotListed) {
		t.Errorf("error = %v, want a lookup failure that is not ErrNotListed", err)
	}
}
