// Reads a repository's visibility and fork pull request setting (decision 033).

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
	// ApprovalAllExternal reports whether the public repository waits for approval before running a workflow
	// from any outside contributor's fork (decision 035).
	ApprovalAllExternal bool
}

// approvalAllExternal is the fork pull request approval policy that holds every outside contributor's workflow.
const approvalAllExternal = "all_external_contributors"

// RepoPolicy reads repo's visibility, then its fork pull request workflow setting when private, or its
// fork pull request approval policy when public.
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
		var approval struct {
			Policy string `json:"approval_policy"`
		}
		path := "/repos/" + repo + "/actions/permissions/fork-pr-contributor-approval"
		if err := c.do(ctx, http.MethodGet, path, token, nil, &approval, http.StatusOK); err != nil {
			return RepoPolicy{}, fmt.Errorf("repo policy: %w", err)
		}
		return RepoPolicy{ApprovalAllExternal: approval.Policy == approvalAllExternal}, nil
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
