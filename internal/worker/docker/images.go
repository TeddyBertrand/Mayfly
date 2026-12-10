// Picks the image new workers run, per repository, and lists and removes images (decisions 036, 042).

package docker

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/TeddyBertrand/Mayfly/internal/logkey"
)

// ErrImageInUse means a container still uses the image, so it was not removed.
var ErrImageInUse = errors.New("image is used by a container")

// SetImage makes workers of repo started from now on run tag, a locally built image. An empty tag goes back
// to the configured image. Workers already running keep theirs, and other repositories are not affected.
func (b *Backend) SetImage(repo, tag string) {
	key := strings.ToLower(repo)
	b.learnedMu.Lock()
	defer b.learnedMu.Unlock()
	if tag == "" {
		delete(b.learned, key)
		return
	}
	if b.learned == nil {
		b.learned = map[string]string{}
	}
	b.learned[key] = tag
}

// ListImages returns the tags of the local images in repository, as repository:tag.
func (b *Backend) ListImages(ctx context.Context, repository string) ([]string, error) {
	return b.eng.listImages(ctx, repository)
}

// RemoveImage removes the image tagged tag. An image that is already gone is not an error, and one a
// container uses returns ErrImageInUse.
func (b *Backend) RemoveImage(ctx context.Context, tag string) error {
	return b.eng.removeImage(ctx, tag)
}

// workerImage returns the image for a new worker of repo: the repository's learned image when it is set and
// still on the host, else the configured one. A learned image that was removed by hand is forgotten, because
// pulling it fails.
func (b *Backend) workerImage(ctx context.Context, repo string, log *slog.Logger) string {
	key := strings.ToLower(repo)
	b.learnedMu.RLock()
	learned, ok := b.learned[key]
	b.learnedMu.RUnlock()
	if !ok {
		return b.image
	}
	exists, err := b.eng.imageExists(ctx, learned)
	if err == nil && !exists {
		log.Warn("learned image is missing, using the configured image", logkey.Image, learned)
		b.learnedMu.Lock()
		if b.learned[key] == learned {
			delete(b.learned, key)
		}
		b.learnedMu.Unlock()
		return b.image
	}
	return learned
}

// listImages returns the repository:tag names of the local images whose repository is repository.
func (e *engine) listImages(ctx context.Context, repository string) ([]string, error) {
	filters, err := json.Marshal(map[string][]string{"reference": {repository}})
	if err != nil {
		return nil, err
	}
	var images []struct {
		RepoTags []string `json:"RepoTags"`
	}
	path := "/images/json?filters=" + url.QueryEscape(string(filters))
	if err := e.call(ctx, "list images", http.MethodGet, path, nil, &images, http.StatusOK); err != nil {
		return nil, err
	}
	var tags []string
	for _, img := range images {
		tags = append(tags, img.RepoTags...)
	}
	return tags, nil
}

// removeImage removes the image tagged tag; the daemon answers 409 while a container uses it.
func (e *engine) removeImage(ctx context.Context, tag string) error {
	err := e.call(ctx, "remove image", http.MethodDelete, "/images/"+tag, nil, nil, http.StatusOK)
	if isNotFound(err) {
		return nil
	}
	if isConflict(err) {
		return ErrImageInUse
	}
	return err
}
