// Tests the container control lifecycle: run, inspect, stop, restart, wait and remove.

package docker

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/config"
)

// realControl returns a Control on the local Docker daemon, or skips the test when none answers.
func realControl(t *testing.T) *Control {
	t.Helper()
	c := NewControl(config.DefaultDockerSocket)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.e.call(ctx, "ping", "GET", "/_ping", nil, nil, 200); err != nil {
		t.Skipf("no Docker daemon at %s: %v", config.DefaultDockerSocket, err)
	}
	return c
}

// TestControlLifecycle runs a container, reads it back, stops, restarts, waits for it and removes it.
func TestControlLifecycle(t *testing.T) {
	c := realControl(t)
	ctx := context.Background()
	name := "mayfly-test-control-" + time.Now().Format("150405000000")
	if err := c.EnsureImage(ctx, smallImage); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Remove(context.Background(), name) })

	spec := RunSpec{Image: smallImage, Cmd: []string{"sh", "-c", "sleep 30"}, Env: []string{"A=1"},
		Binds: []string{t.TempDir() + ":/data:ro"}, ReadOnly: true, Labels: map[string]string{"mayfly.role": "test", LabelJobID: "0"}}
	if _, err := c.Run(ctx, name, spec); err != nil {
		t.Fatal(err)
	}
	ct, found, err := c.Inspect(ctx, name)
	if err != nil || !found {
		t.Fatalf("inspect: found=%v err=%v", found, err)
	}
	if !ct.Running || !slices.Contains(ct.Env, "A=1") || !ct.ReadOnly || len(ct.Binds) != 1 || !strings.HasSuffix(ct.Binds[0], ":/data:ro") {
		t.Errorf("container = %+v", ct)
	}

	if mem, err := c.WorkersMemory(ctx); err != nil || mem == 0 {
		t.Errorf("workers memory = %d, err = %v; want the test worker counted", mem, err)
	}

	if err := c.Stop(ctx, name, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := c.Stop(ctx, name, time.Second); err != nil {
		t.Errorf("second stop: %v", err)
	}
	if ct, _, _ := c.Inspect(ctx, name); ct.Running {
		t.Error("still running after stop")
	}
	if err := c.Start(ctx, name); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(ctx, name); err != nil {
		t.Errorf("second start: %v", err)
	}
	if err := c.Stop(ctx, name, 0); err != nil {
		t.Fatal(err)
	}
	if code, err := c.Wait(ctx, name); err != nil || code == 0 {
		t.Errorf("wait: code=%d err=%v, want the kill's non-zero code", code, err)
	}
	if err := c.Remove(ctx, name); err != nil {
		t.Fatal(err)
	}
	if _, found, err := c.Inspect(ctx, name); found || err != nil {
		t.Errorf("after remove: found=%v err=%v", found, err)
	}
}
