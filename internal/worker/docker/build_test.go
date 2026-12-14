// Tests building an image from a generated Dockerfile, against a fake daemon and a real one.

package docker

import (
	"archive/tar"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDaemon answers /build with stream and /images/*/json with imageStatus, and records the build request.
type fakeDaemon struct {
	stream      string
	buildStatus int
	imageStatus int

	mu         sync.Mutex
	tag        string
	dockerfile string
	mediaType  string
}

// handler serves the two endpoints buildImage uses.
func (f *fakeDaemon) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/build":
			tr := tar.NewReader(r.Body)
			hdr, err := tr.Next()
			if err != nil {
				t.Errorf("read build context: %v", err)
			}
			body, _ := io.ReadAll(tr)
			f.mu.Lock()
			f.tag, f.dockerfile, f.mediaType = r.URL.Query().Get("t"), string(body), r.Header.Get("Content-Type")
			f.mu.Unlock()
			if hdr == nil || hdr.Name != "Dockerfile" {
				t.Errorf("build context starts with %+v, want Dockerfile", hdr)
			}
			w.WriteHeader(f.buildStatus)
			_, _ = io.WriteString(w, f.stream)
		case strings.HasSuffix(r.URL.Path, "/json"):
			w.WriteHeader(f.imageStatus)
			_, _ = io.WriteString(w, "{}")
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	})
}

// TestBuildImage covers a good build, an error line inside a 200 stream, a daemon error and a missing image.
func TestBuildImage(t *testing.T) {
	cases := []struct {
		name    string
		daemon  *fakeDaemon
		wantErr string
	}{
		{"success", &fakeDaemon{buildStatus: 200, imageStatus: 200, stream: `{"stream":"Step 1/2\n"}` + "\n" + `{"aux":{"ID":"sha256:1"}}` + "\n"}, ""},
		{"error line", &fakeDaemon{buildStatus: 200, imageStatus: 200, stream: `{"stream":"x"}` + "\n" + `{"error":"checksum mismatch","errorDetail":{"message":"checksum mismatch"}}` + "\n"}, "checksum mismatch"},
		{"daemon error", &fakeDaemon{buildStatus: 500, imageStatus: 200, stream: `{"message":"out of disk"}`}, "out of disk"},
		{"image missing", &fakeDaemon{buildStatus: 200, imageStatus: 404, stream: `{"stream":"x"}` + "\n"}, "does not exist"},
		{"truncated stream", &fakeDaemon{buildStatus: 200, imageStatus: 200, stream: `{"stream":"x"`}, "read build stream"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.daemon.handler(t))
			defer srv.Close()
			e := &engine{http: srv.Client(), base: srv.URL}
			err := e.buildImage(context.Background(), "mayfly-worker-learned:test", []byte("FROM scratch\n"))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("buildImage: %v", err)
				}
				if tc.daemon.tag != "mayfly-worker-learned:test" || tc.daemon.dockerfile != "FROM scratch\n" || tc.daemon.mediaType != mediaTypeTar {
					t.Errorf("daemon got tag=%q dockerfile=%q type=%q", tc.daemon.tag, tc.daemon.dockerfile, tc.daemon.mediaType)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("buildImage error = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

// TestDockerBuildImage builds a tiny image on the real daemon and checks it exists afterwards.
func TestDockerBuildImage(t *testing.T) {
	b, _ := realBackend(t, smallImage, nil, time.Minute)
	if err := b.eng.pullImage(context.Background(), smallImage); err != nil {
		t.Skipf("cannot pull %s: %v", smallImage, err)
	}
	tag := "mayfly-test-build:" + strings.ToLower(strings.ReplaceAll(time.Now().Format("150405.000000"), ".", ""))
	t.Cleanup(func() {
		_ = b.eng.call(context.Background(), "remove image", http.MethodDelete, "/images/"+tag, nil, nil, http.StatusOK)
	})
	if err := b.BuildImage(context.Background(), tag, []byte("FROM "+smallImage+"\nRUN echo ok > /ok\n")); err != nil {
		t.Fatalf("BuildImage: %v", err)
	}
	ok, err := b.ImageExists(context.Background(), tag)
	if err != nil || !ok {
		t.Fatalf("ImageExists(%s) = %v, %v; want true", tag, ok, err)
	}
	if err := b.BuildImage(context.Background(), tag+"-bad", []byte("FROM "+smallImage+"\nRUN exit 3\n")); err == nil {
		t.Fatal("a failing RUN did not fail the build")
	}
}
