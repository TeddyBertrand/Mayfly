// Rebuilds the learned worker image after the learned list changes (decision 036).

package learn

import (
	"context"
	"errors"
	"log/slog"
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

// Baker builds the learned image and returns its tag, empty when there is nothing to install.
type Baker interface {
	Build(ctx context.Context) (string, error)
}

// ImageManager is the part of the Docker backend the Rebaker needs to switch workers to a new image.
type ImageManager interface {
	SetImage(tag string)
	ListImages(ctx context.Context, repository string) ([]string, error)
	RemoveImage(ctx context.Context, tag string) error
}

// Rebaker keeps the learned image up to date: it builds at startup, then again once no new toolchain
// was learned for the quiet period. One build runs at a time, since the loop is its only caller.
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

	current string
	baked   bool
}

// NewRebaker returns a Rebaker that waits quiet after the last newly learned toolchain before building,
// and drops entries unused for evictAfter; zero never drops any.
func NewRebaker(store *Store, baker Baker, images ImageManager, quiet, evictAfter time.Duration, logger *slog.Logger) *Rebaker {
	return &Rebaker{store: store, baker: baker, images: images, quiet: quiet, evictAfter: evictAfter,
		evictEvery: evictInterval, retry: retryDelay, logger: logger, now: time.Now}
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
				r.removeSuperseded(ctx, r.current)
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

// bake builds the image, points new workers at it and removes the images it replaces. It reports
// whether the build worked; on failure the previous image stays in use.
func (r *Rebaker) bake(ctx context.Context) bool {
	tag, err := r.baker.Build(ctx)
	if err != nil {
		if ctx.Err() == nil {
			r.logger.Warn("learned image not built, will retry", logkey.Err, err, logkey.Wait, r.retry.String())
		}
		return false
	}
	r.images.SetImage(tag)
	r.current, r.baked = tag, true
	if tag != "" {
		r.logger.Info("new workers use the learned image", logkey.Image, tag)
	}
	r.removeSuperseded(ctx, tag)
	return true
}

// removeSuperseded removes every learned image except keep. An image a container still uses stays until
// the next pass.
func (r *Rebaker) removeSuperseded(ctx context.Context, keep string) {
	tags, err := r.images.ListImages(ctx, learnedRepository)
	if err != nil {
		r.logger.Warn("learned images not listed", logkey.Err, err)
		return
	}
	for _, tag := range tags {
		if tag == keep || !strings.HasPrefix(tag, learnedRepository+":") {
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
