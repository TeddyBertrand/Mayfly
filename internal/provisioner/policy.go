package provisioner

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/github"
)

// policyTTL is how long a repository's policy is trusted before it is read again: a fork setting
// switched on is caught within this delay, for two API calls per repository per period (decision 033).
const policyTTL = time.Minute

// ErrRepoRefused marks a repository Mayfly will not register runners on, because fork pull requests could run there.
var ErrRepoRefused = errors.New("repository refused")

// RepoPolicyReader reads what decides whether a repository may be served; github.Client implements it.
type RepoPolicyReader interface {
	RepoPolicy(ctx context.Context, installationID int64, repo string) (github.RepoPolicy, error)
}

// policyCache remembers each repository's verdict for policyTTL. Read errors are not remembered.
type policyCache struct {
	reader  RepoPolicyReader
	now     func() time.Time
	mu      sync.Mutex
	entries map[string]policyEntry
}

// policyEntry is one repository's verdict: nil when it may be served.
type policyEntry struct {
	verdict error
	checked time.Time
}

// newPolicyCache returns a cache over reader, or nil when reader is nil, which serves every repository.
func newPolicyCache(reader RepoPolicyReader, now func() time.Time) *policyCache {
	if reader == nil {
		return nil
	}
	return &policyCache{reader: reader, now: now, entries: map[string]policyEntry{}}
}

// check returns nil when repo may be served, an error wrapping ErrRepoRefused when it may not, or the
// read error. Any error means no runner: when the policy cannot be read, Mayfly fails closed.
func (c *policyCache) check(ctx context.Context, installationID int64, repo string) error {
	if c == nil {
		return nil
	}
	key := repoKey(repo)
	c.mu.Lock()
	e, ok := c.entries[key]
	c.mu.Unlock()
	if ok && c.now().Sub(e.checked) < policyTTL {
		return e.verdict
	}

	rctx, cancel := context.WithTimeout(ctx, jitTimeout)
	defer cancel()
	pol, err := c.reader.RepoPolicy(rctx, installationID, repo)
	if err != nil {
		return fmt.Errorf("read repository policy: %w", err)
	}
	var verdict error
	switch {
	case !pol.Private:
		verdict = fmt.Errorf("%w: %s is not private, so anyone can open a fork pull request", ErrRepoRefused, repo)
	case pol.ForkPRWorkflows:
		verdict = fmt.Errorf("%w: %s runs workflows from fork pull requests", ErrRepoRefused, repo)
	}
	c.mu.Lock()
	c.entries[key] = policyEntry{verdict: verdict, checked: c.now()}
	c.mu.Unlock()
	return verdict
}
