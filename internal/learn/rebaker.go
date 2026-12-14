// Rebuilds each repository's learned worker image after its list changes (decisions 036, 042).

package learn

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/logkey"
	"github.com/TeddyBertrand/Mayfly/internal/worker/docker"
)

const (
	// retryDelay is how long to wait before building a repository again after a failed build or lookup.
	retryDelay = 10 * time.Minute
	// cleanupInterval is how often superseded images that a container still used are tried again.
	cleanupInterval = time.Hour
	// evictInterval is how often learned entries unused for too long are dropped.
	evictInterval = time.Hour
	// maxLoggedEvicted caps the entries named in one log line.
	maxLoggedEvicted = 20
)

// Baker builds the learned image of one repository and returns its tag, empty when there is nothing to install.
type Baker interface {
	Build(ctx context.Context, repo string) (string, error)
}

// ImageManager is the part of the Docker backend the Rebaker needs to switch a repository's workers to a new image.
type ImageManager interface {
	SetImage(repo, tag string)
	ListImages(ctx context.Context, repository string) ([]string, error)
	RemoveImage(ctx context.Context, tag string) error
}

// Rebaker keeps every repository's learned image up to date. Each repository waits its own quiet period after
// something new was learned for it, then joins a queue that builds one image at a time, since the loop is the
// only caller. It also drops learned entries that jobs stopped using, and the repositories beyond the cap.
type Rebaker struct {
	store      *Store
	baker      Baker
	images     ImageManager
	quiet      time.Duration
	evictAfter time.Duration
	evictEvery time.Duration
	maxRepos   int
	retry      time.Duration
	logger     *slog.Logger
	now        func() time.Time

	// current maps a repository to the learned image its workers use.
	current map[string]string
	// due maps a repository to the time its image is next built.
	due   map[string]time.Time
	baked bool
}

// NewRebaker returns a Rebaker that builds a repository's image quiet after it last learned something new,
// drops entries unused for evictAfter (zero never drops any), and keeps at most maxRepos repositories (below 1
// keeps all).
func NewRebaker(store *Store, baker Baker, images ImageManager, quiet, evictAfter time.Duration, maxRepos int, logger *slog.Logger) *Rebaker {
	return &Rebaker{store: store, baker: baker, images: images, quiet: quiet, evictAfter: evictAfter, maxRepos: maxRepos,
		evictEvery: evictInterval, retry: retryDelay, logger: logger, now: time.Now,
		current: map[string]string{}, due: map[string]time.Time{}}
}

// Run builds every repository's image at once, then each repository again after its quiet period whenever it
// learned something new or lost entries, until ctx ends. A failed build is logged and tried again after
// retryDelay; it never stops the loop or a job.
func (r *Rebaker) Run(ctx context.Context) {
	cleanup := time.NewTicker(cleanupInterval)
	defer cleanup.Stop()
	// Stale entries and surplus repositories go before the first builds, which are already due.
	r.evict()
	r.trim()
	r.store.TakeDirty()
	for _, repo := range r.store.Repos() {
		r.due[repo] = r.now()
	}
	var evictTick <-chan time.Time
	if r.evictAfter > 0 {
		ticker := time.NewTicker(r.evictEvery)
		defer ticker.Stop()
		evictTick = ticker.C
	}
	r.bakeDue(ctx)
	for {
		timer, fire := r.nextTimer()
		select {
		case <-ctx.Done():
			stop(timer)
			return
		case <-r.store.Updated():
			r.schedule(r.store.TakeDirty()...)
			r.trim()
		case <-evictTick:
			r.evict()
		case <-fire:
			r.bakeDue(ctx)
		case <-cleanup.C:
			if r.baked {
				r.removeSuperseded(ctx)
			}
		}
		stop(timer)
	}
}

// nextTimer returns a timer that fires when the earliest due repository is ready, and its channel; both are
// nil when nothing is due.
func (r *Rebaker) nextTimer() (*time.Timer, <-chan time.Time) {
	var next time.Time
	for _, at := range r.due {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	if next.IsZero() {
		return nil, nil
	}
	t := time.NewTimer(max(0, next.Sub(r.now())))
	return t, t.C
}

// stop stops t unless it is nil.
func stop(t *time.Timer) {
	if t != nil {
		t.Stop()
	}
}

// schedule makes each repo's image due one quiet period from now, which moves back one that was already waiting.
func (r *Rebaker) schedule(repos ...string) {
	for _, repo := range repos {
		r.due[repo] = r.now().Add(r.quiet)
	}
}

// evict drops the learned entries unused for evictAfter, and schedules the repositories that lost some so their
// image is rebuilt without them.
func (r *Rebaker) evict() {
	if r.evictAfter <= 0 {
		return
	}
	gone, err := r.store.Evict(r.now().Add(-r.evictAfter))
	if err != nil {
		r.logger.Warn("learned list not saved, kept in memory", logkey.Err, err)
	}
	if len(gone) == 0 {
		return
	}
	shown := make([]string, 0, maxLoggedEvicted)
	for _, e := range gone[:min(len(gone), maxLoggedEvicted)] {
		shown = append(shown, e.String())
	}
	r.logger.Info("unused learned entries evicted", logkey.Evicted, shown,
		logkey.Total, len(gone), logkey.MaxAge, r.evictAfter.String())
	for _, e := range gone {
		r.schedule(e.Repo)
	}
}

// trim forgets the repositories with the oldest activity beyond maxRepos, and schedules each so its image
// is removed.
func (r *Rebaker) trim() {
	dropped, err := r.store.TrimRepos(r.maxRepos)
	if err != nil {
		r.logger.Warn("learned list not saved, kept in memory", logkey.Err, err)
	}
	if len(dropped) == 0 {
		return
	}
	r.logger.Info("repositories beyond the limit forgotten, their learned images will be removed",
		logkey.Repos, dropped, logkey.Total, r.maxRepos)
	r.schedule(dropped...)
}

// bakeDue builds the image of every repository whose time has come, one after another and in name order,
// then removes the images no repository uses. A failed build is scheduled again after retryDelay.
func (r *Rebaker) bakeDue(ctx context.Context) {
	now := r.now()
	var ready []string
	for repo, at := range r.due {
		if !at.After(now) {
			ready = append(ready, repo)
		}
	}
	slices.Sort(ready)
	for _, repo := range ready {
		if ctx.Err() != nil {
			return
		}
		delete(r.due, repo)
		if !r.bake(ctx, repo) && ctx.Err() == nil {
			r.due[repo] = r.now().Add(r.retry)
		}
	}
	r.baked = true
	r.removeSuperseded(ctx)
}

// bake builds repo's image and points its new workers at it, or back at the base image when nothing is left
// to install. It reports whether the build worked; on failure the previous image stays in use.
func (r *Rebaker) bake(ctx context.Context, repo string) bool {
	tag, err := r.baker.Build(ctx, repo)
	if err != nil {
		if ctx.Err() == nil {
			r.logger.Warn("learned image not built, will retry", logkey.Repo, repo, logkey.Err, err, logkey.Wait, r.retry.String())
		}
		return false
	}
	r.images.SetImage(repo, tag)
	if tag == "" {
		if _, had := r.current[repo]; had {
			r.logger.Info("workers of the repository are back on the configured image", logkey.Repo, repo)
		}
		delete(r.current, repo)
		return true
	}
	if r.current[repo] != tag {
		r.logger.Info("new workers of the repository use the learned image", logkey.Repo, repo, logkey.Image, tag)
	}
	r.current[repo] = tag
	return true
}

// removeSuperseded removes every learned image that no repository's workers use. An image a container still
// uses stays until the next pass.
func (r *Rebaker) removeSuperseded(ctx context.Context) {
	tags, err := r.images.ListImages(ctx, learnedRepository)
	if err != nil {
		r.logger.Warn("learned images not listed", logkey.Err, err)
		return
	}
	inUse := map[string]bool{}
	for _, tag := range r.current {
		inUse[tag] = true
	}
	for _, tag := range tags {
		if inUse[tag] || !strings.HasPrefix(tag, learnedRepository+":") {
			continue
		}
		err := r.images.RemoveImage(ctx, tag)
		switch {
		case errors.Is(err, docker.ErrImageInUse):
			r.logger.Debug("superseded learned image still in use, kept", logkey.Image, tag)
		case err != nil:
			r.logger.Warn("superseded learned image not removed", logkey.Image, tag, logkey.Err, err)
		default:
			r.logger.Info("superseded learned image removed", logkey.Image, tag)
		}
	}
}
