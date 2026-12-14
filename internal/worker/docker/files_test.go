// Tests reading single files from a stopped worker through the archive endpoint.

package docker

import (
	"context"
	"errors"
	"io/fs"
	"testing"
	"time"
)

// TestObserverReadsFiles checks that the observer's reader returns a file, a missing one and an oversized one.
func TestObserverReadsFiles(t *testing.T) {
	f := newFakeEngine()
	f.files = map[string]string{"/var/log/apt/history.log": "Start-Date: x\n"}
	b, _ := newFakeBackend(t, f, 5*time.Second)
	files := containerFiles{eng: b.eng, id: "c1"}
	ctx := context.Background()

	got, err := files.ReadFile(ctx, "/var/log/apt/history.log", 100)
	if err != nil || string(got) != "Start-Date: x\n" {
		t.Errorf("ReadFile = %q, %v; want the content", got, err)
	}
	if _, err := files.ReadFile(ctx, "/nope", 100); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file error = %v, want fs.ErrNotExist", err)
	}
	if _, err := files.ReadFile(ctx, "/var/log/apt/history.log", 4); !errors.Is(err, ErrFileTooLarge) {
		t.Errorf("oversized file error = %v, want ErrFileTooLarge", err)
	}
}
