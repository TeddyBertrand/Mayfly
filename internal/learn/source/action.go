// Finds the commit a public action's ref points to, and where its archive is downloaded from.

package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// ActionAPIBase is the GitHub API that resolves a ref to a commit.
	ActionAPIBase = "https://api.github.com/"
	// ActionDownloadBase serves repository archives; an action download must start with it.
	ActionDownloadBase = "https://codeload.github.com/"

	// shaMediaType makes the commits endpoint answer with the bare commit SHA.
	shaMediaType = "application/vnd.github.sha"
	// maxSHABody caps the answer read from the API; a SHA is 40 characters.
	maxSHABody = 1 << 10
	// actionCacheTTL is how long a resolved ref is kept. The unauthenticated API allows 60 calls an hour,
	// and a tag such as v4 moves rarely.
	actionCacheTTL = 6 * time.Hour
)

var (
	// shaPattern is a full lowercase hex commit SHA.
	shaPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// errRateLimited is a 403 or 429 from the API.
	errRateLimited = errors.New("rate limited")
)

// Actions resolves refs of public actions. It sends no credential, so a private repository answers 404.
type Actions struct {
	fetcher
	api string
	now func() time.Time

	mu   sync.Mutex
	memo map[string]memoSHA
}

// memoSHA is a resolved ref and when it was looked up.
type memoSHA struct {
	sha string
	at  time.Time
}

// NewActions returns an Actions source that reads api.github.com.
func NewActions() *Actions {
	return &Actions{fetcher: newFetcher(), api: ActionAPIBase, now: time.Now, memo: map[string]memoSHA{}}
}

// ResolveSHA returns the commit SHA of owner/repo at ref, or an error wrapping ErrNotListed when the
// repository or ref is not public. A ref that already is a SHA is returned without a request.
func (a *Actions) ResolveSHA(ctx context.Context, owner, repo, ref string) (string, error) {
	if shaPattern.MatchString(ref) {
		return ref, nil
	}
	key := owner + "/" + repo + "@" + ref
	a.mu.Lock()
	m, ok := a.memo[key]
	a.mu.Unlock()
	if ok && a.now().Sub(m.at) < actionCacheTTL {
		return m.sha, nil
	}
	sha, err := a.lookup(ctx, owner, repo, ref)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	a.memo[key] = memoSHA{sha: sha, at: a.now()}
	a.mu.Unlock()
	return sha, nil
}

// ArchiveURL returns where the archive of the commit sha of owner/repo is downloaded from.
func ArchiveURL(owner, repo, sha string) string {
	return ActionDownloadBase + owner + "/" + repo + "/tar.gz/" + sha
}

// lookup asks the API which commit ref names in owner/repo.
func (a *Actions) lookup(ctx context.Context, owner, repo, ref string) (string, error) {
	url := a.api + "repos/" + owner + "/" + repo + "/commits/" + ref
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", shaMediaType)
	resp, err := a.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("resolve %s/%s@%s: %w", owner, repo, ref, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusUnprocessableEntity:
		return "", fmt.Errorf("action %s/%s@%s: %w", owner, repo, ref, ErrNotListed)
	case http.StatusForbidden, http.StatusTooManyRequests:
		return "", fmt.Errorf("resolve %s/%s@%s: %w", owner, repo, ref, errRateLimited)
	default:
		return "", fmt.Errorf("resolve %s/%s@%s: status %d", owner, repo, ref, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSHABody))
	if err != nil {
		return "", fmt.Errorf("resolve %s/%s@%s: %w", owner, repo, ref, err)
	}
	sha := strings.TrimSpace(string(body))
	if !shaPattern.MatchString(sha) {
		return "", fmt.Errorf("resolve %s/%s@%s: the API did not answer with a commit SHA", owner, repo, ref)
	}
	return sha, nil
}
