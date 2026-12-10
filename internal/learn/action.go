// Reads the actions a job used from the file its job-completed hook wrote (decisions 036 and 039).

package learn

import (
	"regexp"
	"strings"
)

const (
	// actionsPath is the file the worker image's job-completed hook writes, one owner/repo@ref per line.
	actionsPath = "/var/lib/mayfly/actions"
	// maxActionsFileBytes bounds the file read from a worker; a larger one teaches nothing.
	maxActionsFileBytes = 64 << 10
	// maxActions bounds the learned actions: each is an archive in the image.
	maxActions = 100
	// maxActionsPerJob bounds how many actions one job can teach, since the job chooses the file.
	maxActionsPerJob = 50
	// maxLoggedActions caps the actions named in one log line.
	maxLoggedActions = 10

	// actionRefSep separates the repository from the ref in an action reference.
	actionRefSep = "@"
	// parentRef is the path element a ref must not contain, so it cannot climb out of its folder.
	parentRef = ".."
)

var (
	// actionOwnerPattern accepts GitHub user and organisation names.
	actionOwnerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	// actionRepoPattern accepts GitHub repository names.
	actionRepoPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	// actionRefPattern accepts tags, branches and commit SHAs. It keeps shell syntax out of the image build.
	actionRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)
)

// Action is a repository's action at a ref, as a workflow's uses line names it.
type Action struct {
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
	Ref   string `json:"ref"`
}

// String returns the action as owner/repo@ref, the form workflows use.
func (a Action) String() string {
	return a.Owner + "/" + a.Repo + actionRefSep + a.Ref
}

// valid reports whether every part of a has the shape of a GitHub name or ref.
func (a Action) valid() bool {
	return actionOwnerPattern.MatchString(a.Owner) && actionRepoPattern.MatchString(a.Repo) &&
		a.Repo != "." && a.Repo != parentRef && actionRefPattern.MatchString(a.Ref) && !strings.Contains(a.Ref, parentRef)
}

// parseActions returns the valid, distinct actions in the hook's file, in file order.
// The job can rewrite the file, so each line is checked and anything odd is dropped.
func parseActions(raw []byte) []Action {
	var out []Action
	seen := map[Action]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		repo, ref, ok := strings.Cut(strings.TrimSpace(line), actionRefSep)
		owner, name, found := strings.Cut(repo, "/")
		a := Action{Owner: owner, Repo: name, Ref: ref}
		if !ok || !found || !a.valid() || seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	return out
}
