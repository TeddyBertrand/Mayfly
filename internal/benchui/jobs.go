// The demo repository's benchmark workflows: listing them, job templates and saving new ones.

package benchui

import (
	"bufio"
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/TeddyBertrand/Mayfly/internal/github"
)

const (
	// titleMarker and descriptionMarker open a benchmark workflow; only files starting with them are listed.
	titleMarker       = "# mayfly-bench-title: "
	descriptionMarker = "# mayfly-bench-description: "
	// groupMarker puts a workflow in a named set, such as the full benchmark, that one button picks.
	groupMarker = "# mayfly-bench-group: "
	// workflowExt is the extension saved jobs get.
	workflowExt = ".yml"
	// maxSteps caps pasted steps, far above any real job, so a paste cannot be used to push huge files.
	maxSteps = 20 * kilobyte
	// kilobyte converts maxSteps for the error message.
	kilobyte = 1 << 10
	// stepsIndent is how far steps sit inside the generated workflow, under jobs.job.steps.
	stepsIndent = "      "
	// jobsTTL is how long the job list is kept before GitHub is asked again.
	jobsTTL = time.Minute
)

var (
	// errMissingWorkflowScope explains the 404 GitHub gives when the token may not change workflow files.
	errMissingWorkflowScope = errors.New("GitHub refused to save the job: the token is missing the \"workflow\" permission. " +
		"Run `gh auth refresh -s workflow`, write the token file again, and restart the page")
	// jobNamePattern keeps a job name usable as a workflow file name and in CSVs.
	jobNamePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	// workflowTemplate wraps a job's steps in the header every benchmark workflow shares. text/template, not
	// html/template: the output is YAML, and the inputs are checked to be single lines before.
	workflowTemplate = template.Must(template.New("workflow").Parse(workflowSource))
)

//go:embed jobs/*.yml
var templateJobs embed.FS

// workflowSource is the standard header: dispatch with the runs_on input, and the job running on those labels.
const workflowSource = `{{.TitleMarker}}{{.Title}}
{{.DescriptionMarker}}{{.Description}}
# Saved by bench serve. The runs_on input is set by bench to the labels of the runner type under test.
name: {{.Name}}
run-name: {{.Name}} on ${{"{{"}} inputs.runs_on {{"}}"}}
on:
  workflow_dispatch:
    inputs:
      runs_on:
        description: Runner labels as JSON, set by bench
        type: string
        default: '["ubuntu-24.04"]'

permissions:
  contents: read

jobs:
  job:
    runs-on: ${{"{{"}} fromJSON(inputs.runs_on) {{"}}"}}
    timeout-minutes: 15
    steps:
{{.Steps}}`

// Job is a benchmark workflow of the demo repository. Group, when set, names a set the page can pick at once.
type Job struct {
	Name        string
	Title       string
	Description string
	Group       string
}

// Template is a ready-made job: its steps, wrapped like pasted ones when saved.
type Template struct {
	ID          string
	Title       string
	Description string
	Steps       string
}

// RepoAPI is the part of the GitHub API the UI uses; github.TokenClient implements it.
type RepoAPI interface {
	WorkflowFiles(ctx context.Context, repo, ref string) ([]github.RepoFile, error)
	WorkflowFile(ctx context.Context, repo, path, ref string) ([]byte, string, bool, error)
	PutWorkflowFile(ctx context.Context, repo, path, branch, message string, content []byte, sha string) error
	Releases(ctx context.Context, repo string) ([]string, error)
	RepoRunners(ctx context.Context, repo string) ([]github.RunnerStatus, error)
}

// JobStore lists and saves the benchmark workflows of one repository and ref, caching the list for jobsTTL.
type JobStore struct {
	api  RepoAPI
	repo string
	ref  string
	now  func() time.Time

	mu      sync.Mutex
	cached  []Job
	fetched time.Time
}

// NewJobStore returns a store for the workflows of repo on ref.
func NewJobStore(api RepoAPI, repo, ref string, now func() time.Time) *JobStore {
	return &JobStore{api: api, repo: repo, ref: ref, now: now}
}

// List returns the benchmark workflows, sorted by title. Files without the markers are left out.
func (s *JobStore) List(ctx context.Context) ([]Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached != nil && s.now().Sub(s.fetched) < jobsTTL {
		return slices.Clone(s.cached), nil
	}
	files, err := s.api.WorkflowFiles(ctx, s.repo, s.ref)
	if err != nil {
		return nil, err
	}
	jobs := []Job{}
	for _, f := range files {
		content, _, found, err := s.api.WorkflowFile(ctx, s.repo, f.Path, s.ref)
		if err != nil {
			return nil, err
		}
		h, ok := parseHeader(content)
		if !found || !ok {
			continue
		}
		jobs = append(jobs, Job{Name: strings.TrimSuffix(strings.TrimSuffix(f.Name, ".yml"), ".yaml"),
			Title: h.Title, Description: h.Description, Group: h.Group})
	}
	slices.SortFunc(jobs, func(a, b Job) int { return strings.Compare(a.Title, b.Title) })
	s.cached, s.fetched = jobs, s.now()
	return slices.Clone(jobs), nil
}

// Save checks the job, wraps its steps in the standard header and commits it as a new workflow.
// An existing file is never overwritten.
func (s *JobStore) Save(ctx context.Context, name, title, description, steps string) error {
	content, err := RenderWorkflow(name, title, description, steps)
	if err != nil {
		return err
	}
	p := path.Join(github.WorkflowsDir, name+workflowExt)
	if _, _, found, err := s.api.WorkflowFile(ctx, s.repo, p, s.ref); err != nil {
		return err
	} else if found {
		return fmt.Errorf("a job called %q already exists; pick another name", name)
	}
	err = s.api.PutWorkflowFile(ctx, s.repo, p, s.ref, "Add benchmark job "+name, content, "")
	var apiErr *github.APIError
	// GitHub answers 404, not 403, when a token without the workflow scope writes under .github/workflows.
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return errMissingWorkflowScope
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.cached = nil
	s.mu.Unlock()
	return nil
}

// RenderWorkflow returns the workflow file of a job, after checking the name, the one-line title and
// description, and that steps look like a YAML list without tabs.
func RenderWorkflow(name, title, description, steps string) ([]byte, error) {
	var errs []error
	if !jobNamePattern.MatchString(name) {
		errs = append(errs, fmt.Errorf("short name %q: use lowercase letters, digits and single dashes, e.g. python-tests", name))
	}
	title, description = strings.TrimSpace(title), strings.TrimSpace(description)
	if title == "" || strings.ContainsAny(title, "\r\n") {
		errs = append(errs, errors.New("the title must be one line"))
	}
	if strings.ContainsAny(description, "\r\n") {
		errs = append(errs, errors.New("the description must be one line"))
	}
	steps = strings.ReplaceAll(strings.TrimSpace(steps), "\r\n", "\n")
	switch {
	case steps == "":
		errs = append(errs, errors.New("add at least one step"))
	case len(steps) > maxSteps:
		errs = append(errs, fmt.Errorf("the steps are longer than %d KB", maxSteps/kilobyte))
	case strings.Contains(steps, "\t"):
		errs = append(errs, errors.New("the steps contain tabs; YAML only allows spaces"))
	case !strings.HasPrefix(steps, "- "):
		errs = append(errs, errors.New(`the steps must be a list: each step starts with "- ", e.g. "- run: echo hello"`))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	var indented strings.Builder
	for _, line := range strings.Split(steps, "\n") {
		if strings.TrimSpace(line) != "" {
			indented.WriteString(stepsIndent + line)
		}
		indented.WriteString("\n")
	}
	var b bytes.Buffer
	err := workflowTemplate.Execute(&b, map[string]string{
		"TitleMarker": titleMarker, "DescriptionMarker": descriptionMarker,
		"Name": name, "Title": title, "Description": description, "Steps": indented.String(),
	})
	return b.Bytes(), err
}

// header is what the marker comments at the top of a benchmark workflow say about it.
type header struct {
	Title       string
	Description string
	Group       string
}

// parseHeader reads the marker comments from the first lines of a workflow file; ok is false without a title.
func parseHeader(content []byte) (h header, ok bool) {
	sc := bufio.NewScanner(bytes.NewReader(content))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, titleMarker):
			h.Title = strings.TrimSpace(strings.TrimPrefix(line, titleMarker))
		case strings.HasPrefix(line, descriptionMarker):
			h.Description = strings.TrimSpace(strings.TrimPrefix(line, descriptionMarker))
		case strings.HasPrefix(line, groupMarker):
			h.Group = strings.TrimSpace(strings.TrimPrefix(line, groupMarker))
		case strings.HasPrefix(line, "#"):
		default:
			return h, h.Title != ""
		}
	}
	return h, h.Title != ""
}

// Templates returns the built-in jobs, in file name order.
func Templates() ([]Template, error) {
	entries, err := fs.ReadDir(templateJobs, "jobs")
	if err != nil {
		return nil, err
	}
	var out []Template
	for _, e := range entries {
		b, err := templateJobs.ReadFile("jobs/" + e.Name())
		if err != nil {
			return nil, err
		}
		h, ok := parseHeader(b)
		if !ok {
			return nil, fmt.Errorf("template %s has no title marker", e.Name())
		}
		var steps []string
		for _, line := range strings.Split(string(b), "\n") {
			if !strings.HasPrefix(line, "#") {
				steps = append(steps, line)
			}
		}
		out = append(out, Template{ID: strings.TrimSuffix(e.Name(), ".yml"), Title: h.Title, Description: h.Description,
			Steps: strings.TrimSpace(strings.Join(steps, "\n"))})
	}
	return out, nil
}
