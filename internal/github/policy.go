package github

import (
	"context"
	"fmt"
	"net/http"
)

// RepoPolicy is what decides whether Mayfly may serve a repository (decision 033).
type RepoPolicy struct {
	// Private is false for a public or internal repository, where anyone can open a fork pull request.
	Private bool
	// ForkPRWorkflows reports whether the private repository runs workflows from fork pull requests.
	ForkPRWorkflows bool
}

// RepoPolicy reads repo's visibility and, when private, its fork pull request workflow setting.
func (c *Client) RepoPolicy(ctx context.Context, installationID int64, repo string) (RepoPolicy, error) {
	if !repoPattern.MatchString(repo) {
		return RepoPolicy{}, fmt.Errorf("repo policy: invalid repo %q", repo)
	}
	token, err := c.InstallationToken(ctx, installationID)
	if err != nil {
		return RepoPolicy{}, err
	}
	var meta struct {
		Private bool `json:"private"`
	}
	if err := c.do(ctx, http.MethodGet, "/repos/"+repo, token, nil, &meta, http.StatusOK); err != nil {
		return RepoPolicy{}, fmt.Errorf("repo policy: %w", err)
	}
	if !meta.Private {
		return RepoPolicy{}, nil
	}
	var forks struct {
		Run bool `json:"run_workflows_from_fork_pull_requests"`
	}
	path := "/repos/" + repo + "/actions/permissions/fork-pr-workflows-private-repos"
	if err := c.do(ctx, http.MethodGet, path, token, nil, &forks, http.StatusOK); err != nil {
		return RepoPolicy{}, fmt.Errorf("repo policy: %w", err)
	}
	return RepoPolicy{Private: true, ForkPRWorkflows: forks.Run}, nil
}
