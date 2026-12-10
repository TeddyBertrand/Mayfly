// Records the toolchains and apt packages finished jobs install, for a later worker image.

package learn

import (
	"context"
	"log/slog"
	"slices"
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

// Learner records the toolchains and apt packages finished jobs installed.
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

// Observe learns the toolchains a job added to the tool cache and the apt packages it installed,
// and logs the toolchains Mayfly cannot learn.
func (l *Learner) Observe(ctx context.Context, spec worker.Spec, fin docker.Finished) {
	log := l.logger.With(logkey.JobID, spec.JobID, logkey.RunnerName, spec.RunnerName, logkey.Repo, spec.Repo)
	var found []Toolchain
	var skipped []string
	for _, c := range fin.Changes {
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
	l.learnPackages(ctx, log, fin)
}

// learnPackages reads apt's history log when the job changed it and learns the packages installed during the job.
func (l *Learner) learnPackages(ctx context.Context, log *slog.Logger, fin docker.Finished) {
	if fin.Files == nil || !historyChanged(fin.Changes) {
		return
	}
	raw, err := fin.Files.ReadFile(ctx, aptHistoryPath, maxHistoryBytes)
	if err != nil {
		log.Warn("apt history unreadable, no packages learned", logkey.Err, err)
		return
	}
	names := parseAptHistory(raw, fin.Started)
	if len(names) > maxPackagesPerJob {
		log.Info("job installed too many apt packages, extra ones ignored", logkey.Packages, len(names))
		names = names[:maxPackagesPerJob]
	}
	added, err := l.store.AddPackages(names, l.now())
	if len(added) > 0 {
		log.Info("apt packages learned", logkey.Packages, added)
	}
	if err != nil {
		log.Warn("learned list not saved, kept in memory", logkey.Err, err)
	}
}

// historyChanged reports whether a job added to or modified apt's history log.
func historyChanged(changes []docker.Change) bool {
	return slices.ContainsFunc(changes, func(c docker.Change) bool {
		return c.Path == aptHistoryPath && c.Kind != docker.ChangeDeleted
	})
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
