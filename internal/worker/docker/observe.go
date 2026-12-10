// Types for reading what a worker's job changed on its disk before its container is removed.

package docker

import (
	"context"
	"log/slog"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/logkey"
	"github.com/TeddyBertrand/Mayfly/internal/worker"
)

// observeTimeout bounds reading a stopped worker, so a slow daemon cannot hold its removal back.
const observeTimeout = 30 * time.Second

// ChangeKind is how a path changed in a worker's filesystem, with the values the Engine API uses.
type ChangeKind int

// The kinds of change GET /containers/{id}/changes reports.
const (
	ChangeModified ChangeKind = 0
	ChangeAdded    ChangeKind = 1
	ChangeDeleted  ChangeKind = 2
)

// Change is one path a job added, modified or deleted on the worker's disk; tmpfs mounts never appear.
type Change struct {
	Path string     `json:"Path"`
	Kind ChangeKind `json:"Kind"`
}

// Observer receives what a worker's job changed on disk, after the job ran to its end and before
// the container is removed. Changes and files are written by the job, so an Observer treats them as untrusted.
// files is only valid during the call.
type Observer interface {
	Observe(ctx context.Context, spec worker.Spec, changes []Change, files FileReader)
}

// observe hands the stopped container's changes and a file reader to the Observer; a failure is logged, never returned,
// since learning must not fail a job.
func (b *Backend) observe(ctx context.Context, id string, spec worker.Spec, log *slog.Logger) {
	if b.observer == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, observeTimeout)
	defer cancel()
	changes, err := b.eng.containerChanges(ctx, id)
	if err != nil {
		log.Warn("worker changes unreadable, nothing learned", logkey.Err, err)
		return
	}
	log.Debug("worker changes read", logkey.Changes, len(changes))
	b.observer.Observe(ctx, spec, changes, containerFiles{eng: b.eng, id: id})
}
