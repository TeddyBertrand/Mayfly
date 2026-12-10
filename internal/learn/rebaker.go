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
	// retryDelay is how long to wait before building again after a failed build or lookup.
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

// Rebaker keeps every repository's learned image up to date: it builds them at startup, then again once no
// new toolchain was learned for the quiet period. One build runs at a time, since the loop is its only caller.
// It also drops learned entries that jobs stopped using, and rebuilds without them.
type Rebaker struct {
	store      *Store
	baker      Baker
	images     ImageManager
	quiet      time.Duration
	evictAfter time.Duration
	evictEvery time.Duration
	retry      time.Duration
	logger     *slog.Logger
	now        func() time.Time

	// current maps a repository to the learned image its workers use.
	current map[string]string
	baked   bool
}

// NewRebaker returns a Rebaker that waits quiet after the last newly learned toolchain before building,
// and drops entries unused for evictAfter; zero never drops any.
func NewRebaker(store *Store, baker Baker, images ImageManager, quiet, evictAfter time.Duration, logger *slog.Logger) *Rebaker {
	return &Rebaker{store: store, baker: baker, images: images, quiet: quiet, evictAfter: evictAfter,
		evictEvery: evictInterval, retry: retryDelay, logger: logger, now: time.Now, current: map[string]string{}}
}

// Run builds at once, then after every quiet period that follows a newly learned toolchain or an eviction,
// until ctx ends. A failed build is logged and tried again after retryDelay; it never stops the loop or a job.
func (r *Rebaker) Run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	cleanup := time.NewTicker(cleanupInterval)
	defer cleanup.Stop()
	// Entries stale at startup go before the first build, which is already due.
	r.evict()
	var evictTick <-chan time.Time
	if r.evictAfter > 0 {
		ticker := time.NewTicker(r.evictEvery)
		defer ticker.Stop()
		evictTick = ticker.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.store.Updated():
			timer.Reset(r.quiet)
		case <-evictTick:
			if r.evict() {
				timer.Reset(r.quiet)
			}
		case <-timer.C:
			if !r.bake(ctx) && ctx.Err() == nil {
				timer.Reset(r.retry)
			}
		case <-cleanup.C:
			if r.baked {
				r.removeSuperseded(ctx)
			}
		}
	}
}

// evict drops the learned entries unused for evictAfter and reports whether any went, so the caller can
// rebuild without them.
func (r *Rebaker) evict() bool {
	if r.evictAfter <= 0 {
		return false
	}
	gone, err := r.store.Evict(r.now().Add(-r.evictAfter))
	if err != nil {
		r.logger.Warn("learned list not saved, kept in memory", logkey.Err, err)
	}
	if len(gone) == 0 {
		return false
	}
	shown := make([]string, 0, maxLoggedEvicted)
	for _, e := range gone[:min(len(gone), maxLoggedEvicted)] {
		shown = append(shown, e.String())
	}
	r.logger.Info("unused learned entries evicted", logkey.Evicted, shown,
		logkey.Total, len(gone), logkey.MaxAge, r.evictAfter.String())
	return true
}

// bake builds the image of every repository that learned something, points that repository's new workers at
// it, sends repositories the store forgot back to the base image, and removes the images nobody uses.
// It reports whether every build worked; a repository whose build failed keeps its previous image.
func (r *Rebaker) bake(ctx context.Context) bool {
	repos := r.store.Repos()
	ok := true
	for _, repo := range repos {
		tag, err := r.baker.Build(ctx, repo)
		if err != nil {
			if ctx.Err() != nil {
				return false
			}
			r.logger.Warn("learned image not built, will retry", logkey.Repo, repo, logkey.Err, err, logkey.Wait, r.retry.String())
			ok = false
			continue
		}
		r.images.SetImage(repo, tag)
		if tag == "" {
			delete(r.current, repo)
			continue
		}
		if r.current[repo] != tag {
			r.logger.Info("new workers of the repository use the learned image", logkey.Repo, repo, logkey.Image, tag)
		}
		r.current[repo] = tag
	}
	for repo := range r.current {
		if !slices.Contains(repos, repo) {
			r.images.SetImage(repo, "")
			delete(r.current, repo)
		}
	}
	r.baked = true
	r.removeSuperseded(ctx)
	return ok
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
