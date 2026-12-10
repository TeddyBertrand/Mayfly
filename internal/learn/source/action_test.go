// Tests resolving a public action's ref to a commit against a fake GitHub API.

package source

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const commitSHA = "0123456789abcdef0123456789abcdef01234567"

// fakeAPI answers /repos/actions/checkout/commits/{ref} like GitHub and counts requests.
type fakeAPI struct {
	mu     sync.Mutex
	calls  int
	accept string
	status int
	body   string
}

// ServeHTTP records the call and answers with the configured status and body.
func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.accept = r.Header.Get("Accept")
	w.WriteHeader(f.status)
	_, _ = w.Write([]byte(f.body))
}

// newTestActions returns an Actions source on a fake API and a controllable clock.
func newTestActions(t *testing.T, api *fakeAPI) (*Actions, *time.Time) {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	a := NewActions()
	a.api = srv.URL + "/"
	a.now = func() time.Time { return now }
	return a, &now
}

// TestActionsResolveSHA checks a lookup, the media type it asks for, and that a SHA ref needs no request.
func TestActionsResolveSHA(t *testing.T) {
	api := &fakeAPI{status: http.StatusOK, body: commitSHA + "\n"}
	a, _ := newTestActions(t, api)
	got, err := a.ResolveSHA(context.Background(), "actions", "checkout", "v4")
	if err != nil || got != commitSHA || api.accept != "application/vnd.github.sha" {
		t.Errorf("ResolveSHA = %q, %v, accept %q", got, err, api.accept)
	}
	pinned := strings.Repeat("b", 40)
	got, err = a.ResolveSHA(context.Background(), "actions", "checkout", pinned)
	if err != nil || got != pinned || api.calls != 1 {
		t.Errorf("pinned ref = %q, %v after %d calls; want itself and no new call", got, err, api.calls)
	}
}

// TestActionsResolveSHAFailures checks which answers mean "not public" and which are a failed lookup.
func TestActionsResolveSHAFailures(t *testing.T) {
	for _, tt := range []struct {
		name       string
		status     int
		body       string
		notListed  bool
		wantFailed bool
	}{
		{"private or unknown", http.StatusNotFound, `{}`, true, false},
		{"unknown ref", http.StatusUnprocessableEntity, `{}`, true, false},
		{"rate limited", http.StatusForbidden, `{}`, false, true},
		{"server error", http.StatusBadGateway, ``, false, true},
		{"not a sha", http.StatusOK, `<html>`, false, true},
	} {
		a, _ := newTestActions(t, &fakeAPI{status: tt.status, body: tt.body})
		_, err := a.ResolveSHA(context.Background(), "actions", "checkout", "v4")
		if err == nil || errors.Is(err, ErrNotListed) != tt.notListed {
			t.Errorf("%s: err = %v, want not listed = %v", tt.name, err, tt.notListed)
		}
	}
}

// TestActionsResolveSHAMemo checks that a ref is looked up once until the cache expires.
func TestActionsResolveSHAMemo(t *testing.T) {
	api := &fakeAPI{status: http.StatusOK, body: commitSHA}
	a, now := newTestActions(t, api)
	for range 3 {
		if _, err := a.ResolveSHA(context.Background(), "actions", "checkout", "v4"); err != nil {
			t.Fatal(err)
		}
	}
	if api.calls != 1 {
		t.Errorf("%d calls, want 1", api.calls)
	}
	*now = now.Add(actionCacheTTL + time.Minute)
	if _, err := a.ResolveSHA(context.Background(), "actions", "checkout", "v4"); err != nil || api.calls != 2 {
		t.Errorf("after the TTL: err %v, %d calls, want a second lookup", err, api.calls)
	}
}
