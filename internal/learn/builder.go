// Builds the learned worker image from the learned toolchains (decision 036).

package learn

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"

	"github.com/TeddyBertrand/Mayfly/internal/logkey"
)

const (
	// learnedRepository names the host-local image, apart from the released mayfly-worker so a pull never targets it.
	learnedRepository = "mayfly-worker-learned"
	// untaggedBase is the tag used when the base image reference has none, or pins a digest.
	untaggedBase = "latest"
	// hashLen is how many hex characters of the content hash go into the tag.
	hashLen = 12
	// repoHashLen is how many hex characters of a repository's hash start its tags.
	repoHashLen = 8
	// maxBaseTagLen keeps the whole tag under the 128 characters Docker accepts.
	maxBaseTagLen = 100
)

// ImageBuilder is the part of the Docker backend the Builder needs.
type ImageBuilder interface {
	ImageExists(ctx context.Context, image string) (bool, error)
	BuildImage(ctx context.Context, tag string, dockerfile []byte) error
}

// Resolution finds the download of a toolchain and the archive of an action.
type Resolution interface {
	Resolve(ctx context.Context, t Toolchain) (Download, error)
	ResolveAction(ctx context.Context, a Action) (ActionDownload, error)
}

// Builder turns the learned list into a worker image on the host.
type Builder struct {
	store    *Store
	resolver Resolution
	images   ImageBuilder
	base     string
	arch     string
	logger   *slog.Logger

	mu sync.Mutex
}

// NewBuilder returns a Builder that builds on top of the base worker image for this host's architecture.
func NewBuilder(store *Store, resolver Resolution, images ImageBuilder, base string, logger *slog.Logger) *Builder {
	return &Builder{store: store, resolver: resolver, images: images, base: base, arch: cacheArch(runtime.GOARCH), logger: logger}
}

// Build makes sure an image holding what repo's jobs learned exists and returns its tag. Nothing another
// repository learned goes into it (decision 042).
// It returns an empty tag when nothing learned can be installed, so the caller keeps using the base image.
// A version the official source does not list is skipped; any other failed lookup aborts, so an image
// is never built from a partial list by accident. Calls run one at a time.
func (b *Builder) Build(ctx context.Context, repo string) (string, error) {
	key, ok := repoKey(repo)
	if !ok {
		return "", fmt.Errorf("build learned image for %q: %w", repo, errBadRepo)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	downloads, err := b.resolveAll(ctx, key)
	if err != nil {
		return "", err
	}
	packages := b.packages(key)
	actions, err := b.resolveActions(ctx, key)
	if err != nil {
		return "", err
	}
	if len(downloads) == 0 && len(packages) == 0 && len(actions) == 0 {
		return "", nil
	}
	dockerfile, err := renderDockerfile(b.base, key, downloads, packages, actions)
	if err != nil {
		return "", err
	}
	tag := imageTag(key, b.base, dockerfile)
	log := b.logger.With(logkey.Repo, key, logkey.Image, tag)
	exists, err := b.images.ImageExists(ctx, tag)
	if err != nil {
		return "", fmt.Errorf("look for learned image %s: %w", tag, err)
	}
	if exists {
		log.Debug("learned image already built")
		return tag, nil
	}
	log.Info("building learned image", logkey.Toolchains, toolchainList(downloads), logkey.Packages, packages, logkey.Actions, actionList(actions))
	if err := b.images.BuildImage(ctx, tag, []byte(dockerfile)); err != nil {
		return "", fmt.Errorf("build learned image %s: %w", tag, err)
	}
	log.Info("learned image built")
	return tag, nil
}

// packages returns the names of the apt packages repo learned.
func (b *Builder) packages(repo string) []string {
	entries := b.store.Packages(repo)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	return names
}

// resolveActions pins every action repo learned to its current commit. An action that is not public is left out;
// any other failed lookup aborts, so a rate limit or an outage retries the whole build later.
func (b *Builder) resolveActions(ctx context.Context, repo string) ([]ActionDownload, error) {
	var out []ActionDownload
	for _, e := range b.store.Actions(repo) {
		d, err := b.resolver.ResolveAction(ctx, e.Action)
		if errors.Is(err, ErrNotListed) {
			b.logger.Warn("learned action not public or not found, left out of the image", logkey.Actions, e.String())
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// resolveAll looks up every toolchain repo learned that matches this host's architecture.
func (b *Builder) resolveAll(ctx context.Context, repo string) ([]Download, error) {
	var downloads []Download
	for _, e := range b.store.Toolchains(repo) {
		if e.Arch != b.arch {
			continue
		}
		d, err := b.resolver.Resolve(ctx, e.Toolchain)
		if errors.Is(err, ErrNotListed) {
			b.logger.Warn("learned toolchain not listed by its source, left out of the image", logkey.Toolchains, e.String())
			continue
		}
		if err != nil {
			return nil, err
		}
		downloads = append(downloads, d)
	}
	return downloads, nil
}

// imageTag names the image after a hash of repo, the base's tag and a hash of the whole Dockerfile.
// The Dockerfile holds every URL and checksum, so the tag changes with the base, the list or a source.
// Docker names are lowercase only and a repository name can hold characters a tag cannot, so the
// repository is hashed; the image's label holds its real name.
func imageTag(repo, base, dockerfile string) string {
	sum := sha256.Sum256([]byte(dockerfile))
	return learnedRepository + ":" + repoHash(repo) + "-" + cut(baseTag(base), maxBaseTagLen) + "-" + hex.EncodeToString(sum[:])[:hashLen]
}

// repoHash returns the short hash of a repository that starts every one of its images' tags.
func repoHash(repo string) string {
	sum := sha256.Sum256([]byte(repo))
	return hex.EncodeToString(sum[:])[:repoHashLen]
}

// baseTag returns the tag part of an image reference, or untaggedBase when it has none or pins a digest.
func baseTag(ref string) string {
	if strings.Contains(ref, "@") {
		return untaggedBase
	}
	i := strings.LastIndex(ref, ":")
	if i < 0 || strings.Contains(ref[i:], "/") {
		return untaggedBase
	}
	return ref[i+1:]
}

// cacheArch converts a Go architecture name to the tool cache's.
func cacheArch(goarch string) string {
	if goarch == "amd64" {
		return archX64
	}
	return goarch
}
