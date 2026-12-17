// Tests writing config files into a worker; the live part needs MAYFLY_DOCKER_TEST=1.

package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/worker"
)

// TestFilesArchive checks that folders come before their files, once each, all owned by the runner.
func TestFilesArchive(t *testing.T) {
	raw, err := filesArchive(map[string]string{".cargo/config.toml": "a", ".cargo/other": "b"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for tr := tar.NewReader(bytes.NewReader(raw)); ; {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Uid != runnerID || hdr.Gid != runnerID {
			t.Errorf("%s is owned by %d:%d", hdr.Name, hdr.Uid, hdr.Gid)
		}
		names = append(names, hdr.Name)
	}
	if want := []string{".cargo/", ".cargo/config.toml", ".cargo/other"}; !slices.Equal(names, want) {
		t.Errorf("archive holds %v, want %v", names, want)
	}
}

// TestLiveWorkerFiles starts a real worker and checks it can read and change the files written for it.
func TestLiveWorkerFiles(t *testing.T) {
	if os.Getenv("MAYFLY_DOCKER_TEST") != "1" {
		t.Skip("set MAYFLY_DOCKER_TEST=1 to start a worker on the local Docker daemon")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	const image = "ghcr.io/actions/actions-runner:2.338.2"
	b := New(Options{Socket: "/var/run/docker.sock", Image: image, Owner: "test-instance", Files: map[string]string{".cargo/config.toml": "hello\n"}}, log)
	b.cmd = []string{"sh", "-c", "cat .cargo/config.toml && stat -c %U .cargo .cargo/config.toml && touch .cargo/new && echo writable"}
	id, wait, stopWait, err := b.start(ctx, worker.Spec{RunnerName: "mayfly-files-test"}, image, log)
	if err != nil {
		t.Fatal(err)
	}
	defer stopWait()
	defer b.remove(id, log)
	if _, err := wait(); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, "docker", "logs", id).CombinedOutput()
	if got := strings.Fields(string(out)); err != nil || !slices.Equal(got, []string{"hello", "runner", "runner", "writable"}) {
		t.Errorf("worker printed %q, %v", out, err)
	}
}
