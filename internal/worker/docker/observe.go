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

// Finished describes a worker whose job ran to its end. Everything on its disk was written by the job,
// so an Observer treats Changes and Files as untrusted.
type Finished struct {
	// Changes are the paths the job added, modified or deleted.
	Changes []Change
	// Files reads the stopped container's files, and is only valid during the Observe call.
	Files FileReader
	// Started is when Mayfly began starting the worker, so a log entry older than this predates the job.
	Started time.Time
}

// Observer receives a finished worker before its container is removed.
type Observer interface {
	Observe(ctx context.Context, spec worker.Spec, fin Finished)
}

// observe hands the stopped container's changes and a file reader to the Observer; a failure is logged, never returned,
// since learning must not fail a job.
func (b *Backend) observe(ctx context.Context, id string, spec worker.Spec, started time.Time, log *slog.Logger) {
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
	b.observer.Observe(ctx, spec, Finished{Changes: changes, Files: containerFiles{eng: b.eng, id: id}, Started: started})
}
