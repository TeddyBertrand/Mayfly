// The GitHub REST client for the App: requests, error handling and cached installation tokens.

package github

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	// tokenRefreshMargin renews a token early so it cannot expire mid-request.
	tokenRefreshMargin = 5 * time.Minute
	// requestTimeout bounds one API call, including reading the response.
	requestTimeout = 10 * time.Second
	// maxErrorBody caps how much of an error response is read for its message.
	maxErrorBody = 64 << 10

	// apiVersion pins the REST API version GitHub answers with.
	apiVersion = "2022-11-28"
	// mediaType is the media type GitHub recommends for REST requests.
	mediaType = "application/vnd.github+json"

	// GitHub's own headers: the API version we send, and the primary rate limit it reports.
	headerAPIVersion         = "X-GitHub-Api-Version"
	headerRateLimitRemaining = "X-RateLimit-Remaining"
	headerRateLimitReset     = "X-RateLimit-Reset"

	// Standard HTTP headers and the JSON media type of request bodies.
	headerAccept        = "Accept"
	headerAuthorization = "Authorization"
	headerContentType   = "Content-Type"
	headerRetryAfter    = "Retry-After"
	mediaTypeJSON       = "application/json"
)

// Client calls the GitHub REST API as a GitHub App, caching installation tokens.
type Client struct {
	baseURL string
	appID   int64
	key     *rsa.PrivateKey
	http    *http.Client
	now     func() time.Time

	mu     sync.Mutex
	tokens map[int64]installationToken
	// refresh serializes the token refresh of one installation, so another installation never waits for it.
	refresh map[int64]*sync.Mutex
}

// refreshLock returns the lock that serializes the token refresh of installationID.
func (c *Client) refreshLock(installationID int64) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refresh == nil {
		c.refresh = make(map[int64]*sync.Mutex)
	}
	l := c.refresh[installationID]
	if l == nil {
		l = &sync.Mutex{}
		c.refresh[installationID] = l
	}
	return l
}

// cachedToken returns the cached token of installationID when it is not near expiry.
func (c *Client) cachedToken(installationID int64) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tok, ok := c.tokens[installationID]
	if ok && c.now().Add(tokenRefreshMargin).Before(tok.expiresAt) {
		return tok.value, true
	}
	return "", false
}

// installationToken is a cached token and its expiry time.
type installationToken struct {
	value     string
	expiresAt time.Time
}

// APIError is a non-2xx response from GitHub. It never contains credentials.
type APIError struct {
	Method  string
	Path    string
	Status  int
	Message string

	rateLimited bool
	wait        time.Duration
}

// Error implements error.
func (e *APIError) Error() string {
	return fmt.Sprintf("github %s %s: %d %s", e.Method, e.Path, e.Status, e.Message)
}

// Temporary reports whether the request may succeed later: server errors and rate limits.
func (e *APIError) Temporary() bool {
	return e.Status >= http.StatusInternalServerError || e.Status == http.StatusTooManyRequests || e.rateLimited
}

// RetryAfter returns how long GitHub asked us to wait, or zero if it did not say.
func (e *APIError) RetryAfter() time.Duration {
	return e.wait
}

// netError is a request that got no answer from GitHub (connection reset, timeout). It is always worth retrying.
type netError struct{ err error }

// Error implements error.
func (e *netError) Error() string { return e.err.Error() }

// Unwrap returns the underlying transport error.
func (e *netError) Unwrap() error { return e.err }

// Temporary reports true: a lost connection says nothing about whether the request is valid.
func (e *netError) Temporary() bool { return true }

// rateLimit reads GitHub's rate-limit headers and returns whether the response is a rate limit and the wait it asks for.
// Retry-After (secondary limits) wins; otherwise an exhausted quota waits until X-RateLimit-Reset.
func rateLimit(h http.Header, status int, now time.Time) (bool, time.Duration) {
	if s, err := strconv.Atoi(h.Get(headerRetryAfter)); err == nil && s >= 0 {
		return status == http.StatusForbidden || status == http.StatusTooManyRequests, time.Duration(s) * time.Second
	}
	if h.Get(headerRateLimitRemaining) == "0" {
		if reset, err := strconv.ParseInt(h.Get(headerRateLimitReset), 10, 64); err == nil {
			return true, max(0, time.Unix(reset, 0).Sub(now))
		}
		return true, 0
	}
	return false, 0
}

// NewClient returns a Client for appID that signs with key and talks to baseURL.
func NewClient(baseURL string, appID int64, key *rsa.PrivateKey) *Client {
	return &Client{
		baseURL: baseURL,
		appID:   appID,
		key:     key,
		http:    &http.Client{Timeout: requestTimeout},
		now:     time.Now,
		tokens:  make(map[int64]installationToken),
	}
}

// InstallationToken returns a token for installationID, reusing the cached one until it nears expiry.
func (c *Client) InstallationToken(ctx context.Context, installationID int64) (string, error) {
	// Held across the refresh so concurrent callers of one installation wait for one request instead of all refreshing.
	lock := c.refreshLock(installationID)
	lock.Lock()
	defer lock.Unlock()

	if tok, ok := c.cachedToken(installationID); ok {
		return tok, nil
	}

	jwt, err := appJWT(c.appID, c.key, c.now())
	if err != nil {
		return "", err
	}
	var resp struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	path := fmt.Sprintf("/app/installations/%d/access_tokens", installationID)
	if err := c.do(ctx, http.MethodPost, path, jwt, nil, &resp, http.StatusCreated); err != nil {
		return "", err
	}
	if resp.Token == "" {
		return "", fmt.Errorf("github POST %s: empty token in response", path)
	}

	c.mu.Lock()
	c.tokens[installationID] = installationToken{value: resp.Token, expiresAt: resp.ExpiresAt}
	c.mu.Unlock()
	return resp.Token, nil
}

// do sends a JSON request authenticated with bearer and decodes the response into out
// when the status equals want.
func (c *Client) do(ctx context.Context, method, path, bearer string, in, out any, want int) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("github %s %s: encode: %w", method, path, err)
		}
		body = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("github %s %s: %w", method, path, err)
	}
	req.Header.Set(headerAccept, mediaType)
	req.Header.Set(headerAPIVersion, apiVersion)
	req.Header.Set(headerAuthorization, "Bearer "+bearer)
	if in != nil {
		req.Header.Set(headerContentType, mediaTypeJSON)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return &netError{fmt.Errorf("github %s %s: %w", method, path, err)}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != want {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, maxErrorBody)).Decode(&e)
		limited, wait := rateLimit(resp.Header, resp.StatusCode, c.now())
		return &APIError{Method: method, Path: path, Status: resp.StatusCode, Message: e.Message, rateLimited: limited, wait: wait}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("github %s %s: decode: %w", method, path, err)
	}
	return nil
}
