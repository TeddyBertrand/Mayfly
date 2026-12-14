// Tests switching the worker image and listing and removing images, against a fake daemon.

package docker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// imageDaemon returns a Backend whose engine talks to a fake daemon answering with handler.
func imageDaemon(t *testing.T, handler http.HandlerFunc) *Backend {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &Backend{
		eng:    &engine{http: srv.Client(), base: srv.URL},
		image:  "base:1",
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

// TestListImages checks the reference filter is sent and the tags of every image come back.
func TestListImages(t *testing.T) {
	var filters string
	b := imageDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		filters = r.URL.Query().Get("filters")
		_, _ = io.WriteString(w, `[{"RepoTags":["mayfly-worker-learned:a","mayfly-worker-learned:b"]},{"RepoTags":null}]`)
	})
	got, err := b.ListImages(context.Background(), "mayfly-worker-learned")
	if err != nil {
		t.Fatalf("ListImages: %v", err)
	}
	if want := []string{"mayfly-worker-learned:a", "mayfly-worker-learned:b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("tags = %v, want %v", got, want)
	}
	if want := `{"reference":["mayfly-worker-learned"]}`; filters != want {
		t.Errorf("filters = %s, want %s", filters, want)
	}
}

// TestRemoveImage covers removed, already gone, in use and a daemon failure.
func TestRemoveImage(t *testing.T) {
	for _, tc := range []struct {
		status  int
		wantErr error
		anyErr  bool
	}{
		{status: http.StatusOK},
		{status: http.StatusNotFound},
		{status: http.StatusConflict, wantErr: ErrImageInUse},
		{status: http.StatusInternalServerError, anyErr: true},
	} {
		b := imageDaemon(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodDelete || r.URL.Path != "/images/mayfly-worker-learned:a" {
				t.Errorf("request %s %s", r.Method, r.URL.Path)
			}
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, `{"message":"x"}`)
		})
		err := b.RemoveImage(context.Background(), "mayfly-worker-learned:a")
		switch {
		case tc.anyErr:
			if err == nil || errors.Is(err, ErrImageInUse) {
				t.Errorf("status %d: error = %v, want a daemon error", tc.status, err)
			}
		case !errors.Is(err, tc.wantErr):
			t.Errorf("status %d: error = %v, want %v", tc.status, err, tc.wantErr)
		}
	}
}

// TestWorkerImage checks the configured image is the default, the learned one wins while it exists,
// and a learned image that vanished is forgotten for good.
func TestWorkerImage(t *testing.T) {
	present := true
	var inspects int
	b := imageDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/json") {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		inspects++
		if present {
			_, _ = io.WriteString(w, "{}")
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	ctx, log := context.Background(), b.logger
	const repo = "octo/demo"
	if got := b.workerImage(ctx, repo, log); got != "base:1" || inspects != 0 {
		t.Fatalf("no learned image: got %q after %d inspects, want base:1 after none", got, inspects)
	}
	b.SetImage(repo, "learned:1")
	if got := b.workerImage(ctx, repo, log); got != "learned:1" {
		t.Fatalf("learned image present: got %q", got)
	}
	present = false
	if got := b.workerImage(ctx, repo, log); got != "base:1" {
		t.Fatalf("learned image missing: got %q, want base:1", got)
	}
	inspects = 0
	if got := b.workerImage(ctx, repo, log); got != "base:1" || inspects != 0 {
		t.Fatalf("after forgetting: got %q after %d inspects, want base:1 after none", got, inspects)
	}
	b.SetImage(repo, "learned:2")
	b.SetImage(repo, "")
	if got := b.workerImage(ctx, repo, log); got != "base:1" {
		t.Errorf("SetImage(repo, \"\") did not go back to the configured image: %q", got)
	}
}

// TestWorkerImagePerRepository checks each repository runs its own learned image, whatever the case of its
// name, and that a repository without one runs the configured image.
func TestWorkerImagePerRepository(t *testing.T) {
	b := imageDaemon(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{}") })
	ctx, log := context.Background(), b.logger
	b.SetImage("Octo/Demo", "learned:demo")
	b.SetImage("octo/other", "learned:other")
	tests := map[string]string{
		"octo/demo":  "learned:demo",
		"OCTO/DEMO":  "learned:demo",
		"octo/other": "learned:other",
		"octo/third": "base:1",
		"":           "base:1",
	}
	for repo, want := range tests {
		if got := b.workerImage(ctx, repo, log); got != want {
			t.Errorf("workerImage(%q) = %q, want %q", repo, got, want)
		}
	}
	b.SetImage("octo/demo", "")
	if got := b.workerImage(ctx, "octo/other", log); got != "learned:other" {
		t.Errorf("clearing one repository changed another: %q", got)
	}
}
