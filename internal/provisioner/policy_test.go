// Tests the repository policy cache and what happens to jobs from a refused repository.

package provisioner

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/github"
)

// fakePolicy returns a settable policy or error and counts its reads.
type fakePolicy struct {
	mu    sync.Mutex
	pol   github.RepoPolicy
	err   error
	calls int
}

// RepoPolicy implements RepoPolicyReader.
func (f *fakePolicy) RepoPolicy(context.Context, int64, string) (github.RepoPolicy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.pol, f.err
}

// set replaces the policy and error the next reads return.
func (f *fakePolicy) set(pol github.RepoPolicy, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pol, f.err = pol, err
}

// count returns how many reads happened.
func (f *fakePolicy) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// TestPolicyCache checks each verdict, that a verdict is reused within policyTTL and read again after,
// that a read error refuses without being cached, and that a nil cache serves everything.
func TestPolicyCache(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name    string
		pol     github.RepoPolicy
		trusted []string
		refused bool
	}{
		{"private without fork workflows", github.RepoPolicy{Private: true}, nil, false},
		{"private with fork workflows", github.RepoPolicy{Private: true, ForkPRWorkflows: true}, nil, true},
		{"public", github.RepoPolicy{}, nil, true},
		{"public with approval but not trusted", github.RepoPolicy{ApprovalAllExternal: true}, nil, true},
		{"trusted public without approval for all", github.RepoPolicy{}, []string{"octo/demo"}, true},
		{"trusted public with approval for all", github.RepoPolicy{ApprovalAllExternal: true}, []string{"Octo/Demo"}, false},
		{"trusted list holds another repo", github.RepoPolicy{ApprovalAllExternal: true}, []string{"octo/other"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := newPolicyCache(&fakePolicy{pol: tt.pol}, time.Now, tt.trusted)
			if err := c.check(ctx, 9, "octo/demo"); errors.Is(err, ErrRepoRefused) != tt.refused || (!tt.refused && err != nil) {
				t.Errorf("check = %v, want refused %v", err, tt.refused)
			}
		})
	}

	now := time.Now()
	f := &fakePolicy{pol: github.RepoPolicy{Private: true}}
	c := newPolicyCache(f, func() time.Time { return now }, nil)
	_ = c.check(ctx, 9, "octo/demo")
	f.set(github.RepoPolicy{Private: true, ForkPRWorkflows: true}, nil)
	if err := c.check(ctx, 9, "Octo/Demo"); err != nil || f.count() != 1 {
		t.Errorf("within TTL: check = %v after %d reads, want the cached verdict from 1 read", err, f.count())
	}
	now = now.Add(policyTTL)
	if err := c.check(ctx, 9, "octo/demo"); !errors.Is(err, ErrRepoRefused) || f.count() != 2 {
		t.Errorf("after TTL: check = %v after %d reads, want refused from a new read", err, f.count())
	}

	now = now.Add(policyTTL)
	f.set(github.RepoPolicy{}, errors.New("502 bad gateway"))
	if err := c.check(ctx, 9, "octo/demo"); err == nil || errors.Is(err, ErrRepoRefused) {
		t.Errorf("read error: check = %v, want the read error", err)
	}
	f.set(github.RepoPolicy{Private: true}, nil)
	if err := c.check(ctx, 9, "octo/demo"); err != nil {
		t.Errorf("after a read error: check = %v, want a fresh read", err)
	}

	var none *policyCache
	if err := none.check(ctx, 9, "octo/demo"); err != nil {
		t.Errorf("nil cache: check = %v, want nil", err)
	}
}

// TestRefusedJobGetsNoRunner checks a job from a refused repository registers no runner and starts no worker.
func TestRefusedJobGetsNoRunner(t *testing.T) {
	jit, b := &fakeJIT{}, newFakeBackend(false)
	p, logs := newTestProvisioner(jit, b, Options{Workers: 1, QueueSize: 10, Policy: &fakePolicy{pol: github.RepoPolicy{}}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	_ = p.Enqueue(testJob)
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(logs.String(), "job refused") && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !strings.Contains(logs.String(), "job refused") || !strings.Contains(logs.String(), "is not private") {
		t.Fatalf("no refusal logged: %s", logs.String())
	}
	jit.mu.Lock()
	registered := len(jit.names)
	jit.mu.Unlock()
	if registered != 0 || len(b.specs) != 0 {
		t.Errorf("refused job registered %d runners and started %d workers, want none", registered, len(b.specs))
	}
}

// TestRefusedPoolRetiresIdle checks a pooled repository that becomes refused has its idle runner retired
// at once, gets no replacement, and is refilled when allowed again.
func TestRefusedPoolRetiresIdle(t *testing.T) {
	f := &fakePolicy{pol: github.RepoPolicy{Private: true}}
	rem := &fakeRemover{}
	// The cache's own clock moves one TTL per call, so every sweep reads the policy again.
	var ticks atomic.Int64
	start := time.Now()
	clock := func() time.Time { return start.Add(policyTTL * time.Duration(ticks.Add(1))) }
	p, b, logs := startPool(t, 1, installed(), func(w *pool) {
		w.remover, w.sweepInterval = rem, 5*time.Millisecond
		w.p.policy = newPolicyCache(f, clock, nil)
	})
	first := b.next(t)

	f.set(github.RepoPolicy{Private: true, ForkPRWorkflows: true}, nil)

	deadline := time.Now().Add(2 * time.Second)
	for {
		p.pool.mu.Lock()
		_, firstWarm := p.pool.warm[first]
		p.pool.mu.Unlock()
		if !firstWarm && rem.count() > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("idle runner of a refused repository not retired (%d deletes): %s", rem.count(), logs.String())
		}
		time.Sleep(time.Millisecond)
	}
	b.none(t)
	if !strings.Contains(logs.String(), "pooled repository refused") {
		t.Errorf("refusal not logged: %s", logs.String())
	}

	f.set(github.RepoPolicy{Private: true}, nil)
	if again := b.next(t); again == first {
		t.Errorf("replacement reused the retired name %q", again)
	}
}
