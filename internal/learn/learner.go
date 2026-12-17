// Records the toolchains, apt packages and actions finished jobs use, for a later worker image.

package learn

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/learn/tool"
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

// Learner records the toolchains, apt packages and actions finished jobs used.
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

// Observe learns, for the job's repository only, the toolchains a job added to the tool cache, the apt
// packages it installed and the actions it used, and logs the toolchains Mayfly cannot learn.
func (l *Learner) Observe(ctx context.Context, spec worker.Spec, fin docker.Finished) {
	log := l.logger.With(logkey.JobID, spec.JobID, logkey.RunnerName, spec.RunnerName, logkey.Repo, spec.Repo)
	if _, ok := repoKey(spec.Repo); !ok {
		log.Warn("job has no valid repository, nothing learned")
		return
	}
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
	added, err := l.store.Add(spec.Repo, found, l.now())
	if len(added) > 0 {
		log.Info("toolchains learned", logkey.Toolchains, names(added))
	}
	if err != nil {
		log.Warn("learned list not saved, kept in memory", logkey.Err, err)
	}
	l.learnPackages(ctx, log, spec.Repo, fin)
	l.learnActions(ctx, log, spec.Repo, fin)
	l.recordToolchainUse(ctx, log, spec.Repo, fin)
}

// recordToolchainUse reads the file the job-completed hook wrote and refreshes the toolchains it names,
// whether or not the job installed them. Tools that leave no marker are also learned from it.
func (l *Learner) recordToolchainUse(ctx context.Context, log *slog.Logger, repo string, fin docker.Finished) {
	if fin.Files == nil || !fileChanged(fin.Changes, toolchainsPath) {
		return
	}
	raw, err := fin.Files.ReadFile(ctx, toolchainsPath, maxToolchainsFileBytes)
	if err != nil {
		log.Warn("toolchain report unreadable, no use recorded", logkey.Err, err)
		return
	}
	used := parseToolchainReport(raw)
	added, err := l.store.Add(repo, learnedFromReport(used), l.now())
	if len(added) > 0 {
		log.Info("toolchains learned", logkey.Toolchains, names(added))
	}
	if err != nil {
		log.Warn("learned list not saved, kept in memory", logkey.Err, err)
	}
	if err := l.store.ReportUse(repo, used, l.now()); err != nil {
		log.Warn("learned list not saved, kept in memory", logkey.Err, err)
	}
}

// learnedFromReport returns the toolchains of used whose tool is learned from the hook's report.
func learnedFromReport(used []Toolchain) []Toolchain {
	var out []Toolchain
	for _, t := range used {
		if def, ok := tool.Lookup(t.Tool); ok && def.FromReport {
			out = append(out, t)
		}
	}
	return out
}

// learnActions reads the file the job-completed hook wrote and learns the public actions it names.
func (l *Learner) learnActions(ctx context.Context, log *slog.Logger, repo string, fin docker.Finished) {
	if fin.Files == nil || !fileChanged(fin.Changes, actionsPath) {
		return
	}
	raw, err := fin.Files.ReadFile(ctx, actionsPath, maxActionsFileBytes)
	if err != nil {
		log.Warn("actions file unreadable, no actions learned", logkey.Err, err)
		return
	}
	actions := parseActions(raw)
	if len(actions) > maxActionsPerJob {
		log.Info("job used too many actions, extra ones ignored", logkey.Actions, len(actions))
		actions = actions[:maxActionsPerJob]
	}
	added, err := l.store.AddActions(repo, actions, l.now())
	if len(added) > 0 {
		log.Info("actions learned", logkey.Actions, actionNames(added[:min(len(added), maxLoggedActions)]))
	}
	if err != nil {
		log.Warn("learned list not saved, kept in memory", logkey.Err, err)
	}
}

// actionNames returns the log form of each action.
func actionNames(as []Action) []string {
	out := make([]string, 0, len(as))
	for _, a := range as {
		out = append(out, a.String())
	}
	return out
}

// learnPackages reads apt's history log when the job changed it and learns the packages installed during the job.
func (l *Learner) learnPackages(ctx context.Context, log *slog.Logger, repo string, fin docker.Finished) {
	if fin.Files == nil || !fileChanged(fin.Changes, aptHistoryPath) {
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
	added, err := l.store.AddPackages(repo, names, l.now())
	if len(added) > 0 {
		log.Info("apt packages learned", logkey.Packages, added)
	}
	if err != nil {
		log.Warn("learned list not saved, kept in memory", logkey.Err, err)
	}
}

// fileChanged reports whether a job added to or modified the file at path.
func fileChanged(changes []docker.Change, path string) bool {
	return slices.ContainsFunc(changes, func(c docker.Change) bool {
		return c.Path == path && c.Kind != docker.ChangeDeleted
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
