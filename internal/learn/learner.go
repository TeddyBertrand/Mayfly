// Records the toolchains finished jobs installed, so a later worker image can hold them.

package learn

import (
	"context"
	"log/slog"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/logkey"
	"github.com/TeddyBertrand/Mayfly/internal/worker"
	"github.com/TeddyBertrand/Mayfly/internal/worker/docker"
)

const (
	// maxLoggedSkips caps the unsupported tools named in one log line, since the job chooses them.
	maxLoggedSkips = 10
	// maxLoggedName cuts an unsupported tool's name in logs, for the same reason.
	maxLoggedName = 80
)

// Learner records the toolchains finished jobs installed.
type Learner struct {
	store  *Store
	logger *slog.Logger
	now    func() time.Time
}

var _ docker.Observer = (*Learner)(nil)

// NewLearner returns a Learner that saves to store.
func NewLearner(store *Store, logger *slog.Logger) *Learner {
	return &Learner{store: store, logger: logger, now: time.Now}
}

// Observe learns the toolchains a job added to the tool cache and logs those Mayfly cannot learn.
func (l *Learner) Observe(_ context.Context, spec worker.Spec, changes []docker.Change, _ docker.FileReader) {
	log := l.logger.With(logkey.JobID, spec.JobID, logkey.RunnerName, spec.RunnerName, logkey.Repo, spec.Repo)
	var found []Toolchain
	var skipped []string
	for _, c := range changes {
		if c.Kind != docker.ChangeAdded {
			continue
		}
		t, ok := parseMarker(c.Path)
		if !ok {
			continue
		}
		if t.supported() {
			found = append(found, t)
		} else if len(skipped) < maxLoggedSkips {
			skipped = append(skipped, cut(t.String(), maxLoggedName))
		}
	}
	if len(skipped) > 0 {
		log.Info("toolchains installed but not supported, not learned", logkey.Toolchains, skipped)
	}
	added, err := l.store.Add(found, l.now())
	if len(added) > 0 {
		log.Info("toolchains learned", logkey.Toolchains, names(added))
	}
	if err != nil {
		log.Warn("learned list not saved, kept in memory", logkey.Err, err)
	}
}

// names returns the log form of each toolchain.
func names(ts []Toolchain) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.String())
	}
	return out
}

// cut shortens s to at most n bytes.
func cut(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
