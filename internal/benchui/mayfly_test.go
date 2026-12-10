// Tests switching the Mayfly instance against a fake Docker.

package benchui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/worker/docker"
)

// fakeDocker records every call and keeps containers in memory.
type fakeDocker struct {
	containers map[string]docker.Container
	specs      map[string]docker.RunSpec
	calls      []string
	exitCode   int
}

// Inspect returns a stored container.
func (f *fakeDocker) Inspect(_ context.Context, name string) (docker.Container, bool, error) {
	c, ok := f.containers[name]
	return c, ok, nil
}

// EnsureImage records the pull.
func (f *fakeDocker) EnsureImage(_ context.Context, image string) error {
	f.calls = append(f.calls, "pull "+image)
	return nil
}

// Run stores a running container made from spec.
func (f *fakeDocker) Run(_ context.Context, name string, spec docker.RunSpec) (string, error) {
	f.calls = append(f.calls, "run "+name)
	f.specs[name] = spec
	f.containers[name] = docker.Container{Image: spec.Image, Running: true}
	return name, nil
}

// Start marks a container running.
func (f *fakeDocker) Start(_ context.Context, name string) error {
	f.calls = append(f.calls, "start "+name)
	c := f.containers[name]
	c.Running = true
	f.containers[name] = c
	return nil
}

// Stop marks a container stopped.
func (f *fakeDocker) Stop(_ context.Context, name string, _ time.Duration) error {
	f.calls = append(f.calls, "stop "+name)
	if c, ok := f.containers[name]; ok {
		c.Running = false
		f.containers[name] = c
	}
	return nil
}

// Remove deletes a container.
func (f *fakeDocker) Remove(_ context.Context, name string) error {
	if _, ok := f.containers[name]; ok {
		f.calls = append(f.calls, "remove "+name)
	}
	delete(f.containers, name)
	return nil
}

// Wait returns the configured exit code.
func (f *fakeDocker) Wait(context.Context, string) (int, error) { return f.exitCode, nil }

// newFakeDocker returns a machine with the usual Mayfly running and a stopped tunnel.
func newFakeDocker() *fakeDocker {
	return &fakeDocker{specs: map[string]docker.RunSpec{}, containers: map[string]docker.Container{
		"mayfly-mayfly-1": {Image: ImageRepo + ":dev", Running: true, Env: []string{"MAYFLY_APP_ID=1", "MAYFLY_HOST_TAG=local"},
			User: "1000:1000", Binds: []string{"/keys/app.pem:/run/secrets/app_key:ro"}, Network: "mayfly_default", ReadOnly: true},
		"mayfly-tunnel-1": {Image: "cloudflare/cloudflared", Running: false},
	}}
}

// newTestMayfly returns a switch whose tunnel metrics and webhook are served by a local server.
// webhookStatus is what GET /webhook answers.
func newTestMayfly(t *testing.T, d *fakeDocker, webhookStatus int) *Mayfly {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/quicktunnel", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"hostname":"brave-otter-12.trycloudflare.com"}`)
	})
	mux.HandleFunc("/webhook", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(webhookStatus) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	m := NewMayfly(d, "mayfly-mayfly-1", "mayfly-tunnel-1", srv.URL+"/quicktunnel")
	m.public = func(host string) string {
		if host != "brave-otter-12.trycloudflare.com" {
			t.Errorf("tunnel host = %q", host)
		}
		return srv.URL
	}
	// The first failed check ends the wait, as if its whole limit had passed.
	m.sleep = func(context.Context, time.Duration) error { return context.DeadlineExceeded }
	return m
}

// TestMayflyPrepareAndRestore checks the whole swap: the copy's settings, the webhook update, and the way back.
func TestMayflyPrepareAndRestore(t *testing.T) {
	d := newFakeDocker()
	m := newTestMayfly(t, d, http.StatusMethodNotAllowed)
	var said []string
	tag, err := m.Prepare(context.Background(), Target{Version: "v0.4.6"}, func(s string) { said = append(said, s) })
	if err != nil {
		t.Fatal(err)
	}
	if tag != benchHostTag {
		t.Errorf("host tag = %q, want %q for 0.4.6", tag, benchHostTag)
	}
	want := []string{"pull " + ImageRepo + ":0.4.6", "stop mayfly-mayfly-1", "stop mayfly-bench", "run mayfly-bench", "start mayfly-tunnel-1",
		"run mayfly-bench-setwebhook", "remove mayfly-bench-setwebhook"}
	if !slices.Equal(d.calls, want) {
		t.Errorf("calls = %v\nwant    %v", d.calls, want)
	}
	spec := d.specs["mayfly-bench"]
	if spec.Image != ImageRepo+":0.4.6" || !slices.Equal(spec.Aliases, []string{"mayfly"}) || spec.Network != "mayfly_default" ||
		!slices.Contains(spec.Env, "MAYFLY_HOST_TAG=bench") || slices.Contains(spec.Env, "MAYFLY_HOST_TAG=local") ||
		!slices.Equal(spec.Binds, []string{"/keys/app.pem:/run/secrets/app_key:ro"}) || !spec.ReadOnly || spec.User != "1000:1000" {
		t.Errorf("copy spec = %+v", spec)
	}
	hook := d.specs["mayfly-bench-setwebhook"]
	if hook.Image != ImageRepo+":dev" || !slices.Equal(hook.Entrypoint, []string{setWebhookPath}) || len(hook.Cmd) != 1 || !strings.HasSuffix(hook.Cmd[0], "/webhook") {
		t.Errorf("setwebhook spec = %+v", hook)
	}
	if len(said) == 0 {
		t.Error("no progress reported")
	}
	if active, _ := m.Active(context.Background()); active != "Mayfly 0.4.6 (under test)" {
		t.Errorf("active = %q", active)
	}

	d.calls = nil
	if err := m.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.calls, []string{"remove mayfly-bench", "start mayfly-mayfly-1"}) {
		t.Errorf("restore calls = %v", d.calls)
	}
	if active, _ := m.Active(context.Background()); active != "your usual Mayfly (dev)" {
		t.Errorf("active after restore = %q", active)
	}
}

// TestMayflyPrepareOldVersion checks that a release before host tags gets none, so foreign jobs are not checked.
func TestMayflyPrepareOldVersion(t *testing.T) {
	m := newTestMayfly(t, newFakeDocker(), http.StatusMethodNotAllowed)
	tag, err := m.Prepare(context.Background(), Target{Version: "0.2.6"}, func(string) {})
	if err != nil || tag != "" {
		t.Errorf("tag = %q, err = %v", tag, err)
	}
}

// TestMayflyPrepareSettings checks a sweep stage: the usual image with the CPUs and jobs-at-once settings
// changed, and that a bad CPU value is refused before anything is touched.
func TestMayflyPrepareSettings(t *testing.T) {
	d := newFakeDocker()
	m := newTestMayfly(t, d, http.StatusMethodNotAllowed)
	tag, err := m.Prepare(context.Background(), Target{CPUs: "2", Workers: 4}, func(string) {})
	if err != nil || tag != benchHostTag {
		t.Fatalf("tag = %q, err = %v", tag, err)
	}
	spec := d.specs["mayfly-bench"]
	if spec.Image != ImageRepo+":dev" || !slices.Contains(spec.Env, "MAYFLY_WORKER_CPUS=2") || !slices.Contains(spec.Env, "MAYFLY_WORKERS=4") {
		t.Errorf("copy spec = %+v", spec)
	}
	if slices.ContainsFunc(d.calls, func(c string) bool { return strings.HasPrefix(c, "pull") }) {
		t.Errorf("calls = %v, want no pull for the usual image", d.calls)
	}

	d.calls = nil
	if _, err := m.Prepare(context.Background(), Target{CPUs: "two"}, func(string) {}); err == nil || len(d.calls) != 0 {
		t.Errorf("bad cpus: err = %v, calls = %v", err, d.calls)
	}
	if s := (Target{Version: "0.4.6", CPUs: "2", Workers: 4}).String(); s != "Mayfly 0.4.6, 2 CPUs per job, 4 jobs at once" {
		t.Errorf("String() = %q", s)
	}
}

// TestMayflyPrepareErrors checks the refusals and failures, each with a message a newcomer can act on.
func TestMayflyPrepareErrors(t *testing.T) {
	tests := []struct {
		name    string
		version string
		setup   func(*fakeDocker)
		status  int
		want    string
	}{
		{"not a version", "latest", nil, http.StatusMethodNotAllowed, "not a release version"},
		{"no image", "0.1.0", nil, http.StatusMethodNotAllowed, "no published image"},
		{"no mayfly", "1.0.0", func(d *fakeDocker) { delete(d.containers, "mayfly-mayfly-1") }, http.StatusMethodNotAllowed, "make compose-dev"},
		{"no tunnel", "1.0.0", func(d *fakeDocker) { delete(d.containers, "mayfly-tunnel-1") }, http.StatusMethodNotAllowed, "tunnel is not set up"},
		{"setwebhook fails", "1.0.0", func(d *fakeDocker) { d.exitCode = 1 }, http.StatusMethodNotAllowed, "setting the webhook failed"},
		{"unreachable", "1.0.0", nil, http.StatusBadGateway, "cannot reach Mayfly"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newFakeDocker()
			if tt.setup != nil {
				tt.setup(d)
			}
			_, err := newTestMayfly(t, d, tt.status).Prepare(context.Background(), Target{Version: tt.version}, func(string) {})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

// TestLess checks version ordering.
func TestLess(t *testing.T) {
	a, _ := parseVersion("v0.4.5")
	b, _ := parseVersion("0.4.6")
	c, _ := parseVersion("1.0.0")
	if !less(a, b) || !less(b, c) || less(c, a) || less(b, b) {
		t.Error("wrong order")
	}
}
