// Tests listing and saving benchmark workflows against a fake repository.

package benchui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/github"
)

// fakeRepo is an in-memory demo repository for the job store and the checks.
type fakeRepo struct {
	files    map[string]string
	releases []string
	runners  []github.RunnerStatus
	lists    int
	puts     []string
	err      error
	putErr   error
}

// WorkflowFiles lists the files of the fake repository and counts the calls.
func (f *fakeRepo) WorkflowFiles(context.Context, string, string) ([]github.RepoFile, error) {
	f.lists++
	if f.err != nil {
		return nil, f.err
	}
	var out []github.RepoFile
	for p := range f.files {
		out = append(out, github.RepoFile{Name: strings.TrimPrefix(p, github.WorkflowsDir+"/"), Path: p})
	}
	return out, nil
}

// WorkflowFile returns a file's content with a fixed SHA.
func (f *fakeRepo) WorkflowFile(_ context.Context, _, path, _ string) ([]byte, string, bool, error) {
	c, ok := f.files[path]
	return []byte(c), "sha", ok, nil
}

// PutWorkflowFile stores the file and records its path, or fails with putErr.
func (f *fakeRepo) PutWorkflowFile(_ context.Context, _, path, _, _ string, content []byte, _ string) error {
	if f.putErr != nil {
		return f.putErr
	}
	f.files[path] = string(content)
	f.puts = append(f.puts, path)
	return nil
}

// Releases returns the configured tags.
func (f *fakeRepo) Releases(context.Context, string) ([]string, error) { return f.releases, f.err }

// RepoRunners returns the configured runners.
func (f *fakeRepo) RepoRunners(context.Context, string) ([]github.RunnerStatus, error) {
	return f.runners, f.err
}

// newFakeRepo returns a repository with one benchmark workflow and one unrelated workflow.
func newFakeRepo() *fakeRepo {
	return &fakeRepo{files: map[string]string{
		".github/workflows/npm-test.yml":     "# mayfly-bench-title: Run JavaScript tests\n# mayfly-bench-description: npm ci and npm test.\nname: npm-test\n",
		".github/workflows/mayfly-smoke.yml": "name: smoke\n# mayfly-bench-title: too late\n",
	}}
}

// TestJobStoreList checks that only marked workflows are listed, and that the list is cached until a save.
func TestJobStoreList(t *testing.T) {
	repo := newFakeRepo()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	s := NewJobStore(repo, "o/demo", "main", func() time.Time { return now })
	jobs, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0] != (Job{Name: "npm-test", Title: "Run JavaScript tests", Description: "npm ci and npm test."}) {
		t.Errorf("jobs = %+v", jobs)
	}
	_, _ = s.List(context.Background())
	if repo.lists != 1 {
		t.Errorf("lists = %d, want the second call served from the cache", repo.lists)
	}
	if err := s.Save(context.Background(), "hello", "Say hello", "", "- run: echo hi"); err != nil {
		t.Fatal(err)
	}
	if jobs, _ = s.List(context.Background()); len(jobs) != 2 || repo.lists != 2 {
		t.Errorf("after save: jobs = %+v, lists = %d", jobs, repo.lists)
	}
	now = now.Add(2 * jobsTTL)
	_, _ = s.List(context.Background())
	if repo.lists != 3 {
		t.Errorf("lists = %d, want a refresh after the TTL", repo.lists)
	}
}

// TestJobStoreSaveRefusesExisting checks that a name in use is refused without writing.
func TestJobStoreSaveRefusesExisting(t *testing.T) {
	repo := newFakeRepo()
	s := NewJobStore(repo, "o/demo", "main", time.Now)
	err := s.Save(context.Background(), "npm-test", "Again", "", "- run: echo")
	if err == nil || !strings.Contains(err.Error(), "already exists") || len(repo.puts) != 0 {
		t.Errorf("err = %v, puts = %v", err, repo.puts)
	}
}

// TestJobStoreSaveWithoutWorkflowScope checks that GitHub's 404 for a token without the workflow scope is explained.
func TestJobStoreSaveWithoutWorkflowScope(t *testing.T) {
	repo := newFakeRepo()
	repo.putErr = &github.APIError{Method: "PUT", Status: 404, Message: "Not Found"}
	err := NewJobStore(repo, "o/demo", "main", time.Now).Save(context.Background(), "rust", "Rust", "", "- run: cargo build")
	if !errors.Is(err, errMissingWorkflowScope) {
		t.Errorf("err = %v", err)
	}
}

// TestRenderWorkflow checks the generated file and that it reads back through parseHeader.
func TestRenderWorkflow(t *testing.T) {
	b, err := RenderWorkflow("py", " Python tests ", "Runs pytest.", "- uses: actions/setup-python@v5\n  with:\n    python-version: \"3.12\"\n\n- run: pytest\r\n")
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	for _, want := range []string{
		"# mayfly-bench-title: Python tests\n",
		"run-name: py on ${{ inputs.runs_on }}\n",
		"runs-on: ${{ fromJSON(inputs.runs_on) }}\n",
		"    steps:\n      - uses: actions/setup-python@v5\n        with:\n          python-version: \"3.12\"\n\n      - run: pytest\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("workflow lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\r") {
		t.Error("workflow keeps carriage returns")
	}
	if h, ok := parseHeader(b); !ok || h.Title != "Python tests" || h.Description != "Runs pytest." || h.Group != "" {
		t.Errorf("header = %+v, %v", h, ok)
	}
}

// TestRenderWorkflowErrors checks each refusal, all reported at once.
func TestRenderWorkflowErrors(t *testing.T) {
	_, err := RenderWorkflow("Bad Name", "two\nlines", "also\ntwo", "- run:\tx")
	if err == nil {
		t.Fatal("want errors")
	}
	for _, want := range []string{"short name", "title must be one line", "description must be one line", "tabs"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
	for _, steps := range []string{"", "run: echo", strings.Repeat("- run: x\n", maxSteps)} {
		if _, err := RenderWorkflow("ok", "Ok", "", steps); err == nil {
			t.Errorf("steps %.20q: want an error", steps)
		}
	}
}

// TestTemplates checks that every built-in job has a title and renders.
func TestTemplates(t *testing.T) {
	tpls, err := Templates()
	if err != nil {
		t.Fatal(err)
	}
	if len(tpls) < 4 {
		t.Errorf("templates = %d, want the four built-ins", len(tpls))
	}
	for _, tpl := range tpls {
		if _, err := RenderWorkflow(tpl.ID, tpl.Title, tpl.Description, tpl.Steps); err != nil {
			t.Errorf("template %s: %v", tpl.ID, err)
		}
	}
}

// TestJobStoreListError checks that a GitHub error reaches the caller.
func TestJobStoreListError(t *testing.T) {
	repo := newFakeRepo()
	repo.err = errors.New("401 Bad credentials")
	if _, err := NewJobStore(repo, "o/demo", "main", time.Now).List(context.Background()); err == nil {
		t.Error("want the GitHub error")
	}
}
