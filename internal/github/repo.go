// Reads a repository's releases, workflow files and runners, and writes workflow files.

package github

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// WorkflowsDir is where GitHub looks for a repository's workflow files.
const WorkflowsDir = ".github/workflows"

var (
	// workflowPathPattern accepts a file directly under .github/workflows, so a path cannot leave it.
	workflowPathPattern = regexp.MustCompile(`^\.github/workflows/[A-Za-z0-9._-]+\.ya?ml$`)
	// refPattern accepts a branch name without characters that could change the request.
	refPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
)

// RepoFile is one file of a repository directory listing.
type RepoFile struct {
	Name string
	Path string
}

// RunnerStatus is a self-hosted runner registered on a repository, with its labels.
type RunnerStatus struct {
	Name   string
	Status string
	Busy   bool
	Labels []string
}

// Releases returns the tag of every published release of repo, newest first; drafts and pre-releases are left out.
func (t *TokenClient) Releases(ctx context.Context, repo string) ([]string, error) {
	if !repoPattern.MatchString(repo) {
		return nil, fmt.Errorf("list releases: invalid repo %q", repo)
	}
	type release struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	// Filtered after listing: the pager stops at a short page, so items must return the whole page.
	all, err := list(ctx, t.c, "/repos/"+repo+"/releases", t.token, func(p []release) []release { return p })
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range all {
		if !r.Draft && !r.Prerelease {
			out = append(out, r.Tag)
		}
	}
	return out, nil
}

// WorkflowFiles lists the files in repo's workflow directory on ref.
func (t *TokenClient) WorkflowFiles(ctx context.Context, repo, ref string) ([]RepoFile, error) {
	if !repoPattern.MatchString(repo) || !refPattern.MatchString(ref) {
		return nil, fmt.Errorf("list workflows: invalid repo %q or ref %q", repo, ref)
	}
	var entries []struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Type string `json:"type"`
	}
	path := "/repos/" + repo + "/contents/" + WorkflowsDir + "?ref=" + url.QueryEscape(ref)
	if err := t.c.do(ctx, http.MethodGet, path, t.token, nil, &entries, http.StatusOK); err != nil {
		return nil, err
	}
	var out []RepoFile
	for _, e := range entries {
		if e.Type == "file" && workflowPathPattern.MatchString(e.Path) {
			out = append(out, RepoFile{Name: e.Name, Path: e.Path})
		}
	}
	return out, nil
}

// WorkflowFile returns the content of a workflow file on ref and its blob SHA, which an update must send back.
// found is false when the file does not exist.
func (t *TokenClient) WorkflowFile(ctx context.Context, repo, path, ref string) (content []byte, sha string, found bool, err error) {
	if !repoPattern.MatchString(repo) || !workflowPathPattern.MatchString(path) || !refPattern.MatchString(ref) {
		return nil, "", false, fmt.Errorf("get workflow: invalid repo %q, path %q or ref %q", repo, path, ref)
	}
	var f struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
		SHA      string `json:"sha"`
	}
	err = t.c.do(ctx, http.MethodGet, "/repos/"+repo+"/contents/"+path+"?ref="+url.QueryEscape(ref), t.token, nil, &f, http.StatusOK)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return nil, "", false, nil
	}
	if err != nil {
		return nil, "", false, err
	}
	if f.Encoding != "base64" {
		return nil, "", false, fmt.Errorf("get workflow %s: unexpected encoding %q", path, f.Encoding)
	}
	// GitHub wraps the base64 content at 60 characters.
	b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	if err != nil {
		return nil, "", false, fmt.Errorf("get workflow %s: %w", path, err)
	}
	return b, f.SHA, true, nil
}

// PutWorkflowFile commits content to path on branch with message. sha is the current blob SHA when the file
// exists, empty to create it; GitHub refuses the update if the file changed since.
func (t *TokenClient) PutWorkflowFile(ctx context.Context, repo, path, branch, message string, content []byte, sha string) error {
	if !repoPattern.MatchString(repo) || !workflowPathPattern.MatchString(path) || !refPattern.MatchString(branch) {
		return fmt.Errorf("put workflow: invalid repo %q, path %q or branch %q", repo, path, branch)
	}
	body := map[string]string{"message": message, "content": base64.StdEncoding.EncodeToString(content), "branch": branch}
	want := http.StatusCreated
	if sha != "" {
		body["sha"], want = sha, http.StatusOK
	}
	return t.c.do(ctx, http.MethodPut, "/repos/"+repo+"/contents/"+path, t.token, body, nil, want)
}

// RepoRunners returns the self-hosted runners registered on repo. The token needs admin access to the repository.
func (t *TokenClient) RepoRunners(ctx context.Context, repo string) ([]RunnerStatus, error) {
	if !repoPattern.MatchString(repo) {
		return nil, fmt.Errorf("list runners: invalid repo %q", repo)
	}
	type page struct {
		Runners []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Busy   bool   `json:"busy"`
			Labels []struct {
				Name string `json:"name"`
			} `json:"labels"`
		} `json:"runners"`
	}
	return list(ctx, t.c, "/repos/"+repo+"/actions/runners", t.token, func(p page) []RunnerStatus {
		out := make([]RunnerStatus, 0, len(p.Runners))
		for _, r := range p.Runners {
			rs := RunnerStatus{Name: r.Name, Status: r.Status, Busy: r.Busy}
			for _, l := range r.Labels {
				rs.Labels = append(rs.Labels, l.Name)
			}
			out = append(out, rs)
		}
		return out
	})
}
