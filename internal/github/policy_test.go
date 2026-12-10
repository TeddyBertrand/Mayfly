// Tests reading a repository's visibility and fork pull request setting.

package github

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// TestRepoPolicy checks visibility and the fork setting are read, the setting only for private repos,
// and that API errors and invalid names are errors.
func TestRepoPolicy(t *testing.T) {
	f := newFakeGitHub(t, time.Now().Add(time.Hour))
	var publicForkCalls atomic.Int32
	f.mux.HandleFunc("GET /repos/octo/closed", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"full_name":"octo/closed","private":true}`))
	})
	f.mux.HandleFunc("GET /repos/octo/closed/actions/permissions/fork-pr-workflows-private-repos", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"run_workflows_from_fork_pull_requests":false}`))
	})
	f.mux.HandleFunc("GET /repos/octo/forks", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"private":true}`))
	})
	f.mux.HandleFunc("GET /repos/octo/forks/actions/permissions/fork-pr-workflows-private-repos", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"run_workflows_from_fork_pull_requests":true}`))
	})
	f.mux.HandleFunc("GET /repos/octo/public", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"private":false}`))
	})
	f.mux.HandleFunc("GET /repos/octo/public/actions/permissions/fork-pr-workflows-private-repos", func(w http.ResponseWriter, _ *http.Request) {
		publicForkCalls.Add(1)
	})
	f.mux.HandleFunc("GET /repos/octo/public/actions/permissions/fork-pr-contributor-approval", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"approval_policy":"first_time_contributors"}`))
	})
	f.mux.HandleFunc("GET /repos/octo/held", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"private":false}`))
	})
	f.mux.HandleFunc("GET /repos/octo/held/actions/permissions/fork-pr-contributor-approval", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"approval_policy":"all_external_contributors"}`))
	})
	f.mux.HandleFunc("GET /repos/octo/opaque", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"private":false}`))
	})
	f.mux.HandleFunc("GET /repos/octo/opaque/actions/permissions/fork-pr-contributor-approval", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	f.mux.HandleFunc("GET /repos/octo/broken", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"private":true}`))
	})
	f.mux.HandleFunc("GET /repos/octo/broken/actions/permissions/fork-pr-workflows-private-repos", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	c, _ := newTestClient(t, f, time.Now())
	ctx := context.Background()

	if got, err := c.RepoPolicy(ctx, 9, "octo/closed"); err != nil || got != (RepoPolicy{Private: true}) {
		t.Errorf("closed = %+v, %v", got, err)
	}
	if got, err := c.RepoPolicy(ctx, 9, "octo/forks"); err != nil || got != (RepoPolicy{Private: true, ForkPRWorkflows: true}) {
		t.Errorf("forks = %+v, %v", got, err)
	}
	if got, err := c.RepoPolicy(ctx, 9, "octo/public"); err != nil || got != (RepoPolicy{}) || publicForkCalls.Load() != 0 {
		t.Errorf("public = %+v, %v, fork setting calls %d", got, err, publicForkCalls.Load())
	}
	if got, err := c.RepoPolicy(ctx, 9, "octo/held"); err != nil || got != (RepoPolicy{ApprovalAllExternal: true}) {
		t.Errorf("held = %+v, %v", got, err)
	}
	if _, err := c.RepoPolicy(ctx, 9, "octo/opaque"); err == nil {
		t.Error("opaque: want an error on 403 from the approval policy")
	}
	if _, err := c.RepoPolicy(ctx, 9, "octo/broken"); err == nil {
		t.Error("broken: want an error on 403")
	}
	if _, err := c.RepoPolicy(ctx, 9, "../evil"); err == nil {
		t.Error("invalid repo accepted")
	}
}
