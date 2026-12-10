// Tests reading releases, workflow files and runners, and writing workflow files.

package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// fakeRepoAPI serves releases, a workflow directory, one workflow file, file writes and runners for o/r.
// The written request bodies are appended to puts.
func fakeRepoAPI(t *testing.T) (*TokenClient, *[]map[string]string) {
	t.Helper()
	var puts []map[string]string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/o/r/releases", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"tag_name":"v1.0.0"},{"tag_name":"v1.1.0-rc1","prerelease":true},{"tag_name":"v0.9.0","draft":true},{"tag_name":"v0.2.6"}]`))
	})
	mux.HandleFunc("GET /repos/o/r/contents/.github/workflows", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ref") != "main" {
			t.Errorf("ref = %q", r.URL.Query().Get("ref"))
		}
		_, _ = w.Write([]byte(`[{"name":"go.yml","path":".github/workflows/go.yml","type":"file"},
			{"name":"sub","path":".github/workflows/sub","type":"dir"},
			{"name":"notes.md","path":".github/workflows/notes.md","type":"file"}]`))
	})
	mux.HandleFunc("GET /repos/o/r/contents/.github/workflows/go.yml", func(w http.ResponseWriter, _ *http.Request) {
		content := base64.StdEncoding.EncodeToString([]byte("name: go\n"))
		_, _ = w.Write([]byte(`{"encoding":"base64","sha":"abc","content":"` + content[:4] + `\n` + content[4:] + `"}`))
	})
	mux.HandleFunc("GET /repos/o/r/contents/.github/workflows/none.yml", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
	})
	mux.HandleFunc("PUT /repos/o/r/contents/.github/workflows/", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		puts = append(puts, body)
		if body["sha"] == "" {
			w.WriteHeader(http.StatusCreated)
		}
		_, _ = w.Write([]byte(`{}`))
	})
	mux.HandleFunc("GET /repos/o/r/actions/runners", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"runners":[{"name":"classic-1","status":"online","busy":false,"labels":[{"name":"self-hosted"},{"name":"classic"}]}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return NewTokenClient(srv.URL, "user-token"), &puts
}

// TestReleases checks that drafts and pre-releases are left out, in GitHub's order.
func TestReleases(t *testing.T) {
	c, _ := fakeRepoAPI(t)
	got, err := c.Releases(context.Background(), "o/r")
	if err != nil || !reflect.DeepEqual(got, []string{"v1.0.0", "v0.2.6"}) {
		t.Errorf("releases = %v, err = %v", got, err)
	}
}

// TestWorkflowFiles checks that only YAML files directly in the directory are listed.
func TestWorkflowFiles(t *testing.T) {
	c, _ := fakeRepoAPI(t)
	got, err := c.WorkflowFiles(context.Background(), "o/r", "main")
	if err != nil || !reflect.DeepEqual(got, []RepoFile{{Name: "go.yml", Path: ".github/workflows/go.yml"}}) {
		t.Errorf("files = %v, err = %v", got, err)
	}
}

// TestWorkflowFile checks decoding of wrapped base64, and a missing file.
func TestWorkflowFile(t *testing.T) {
	c, _ := fakeRepoAPI(t)
	content, sha, found, err := c.WorkflowFile(context.Background(), "o/r", ".github/workflows/go.yml", "main")
	if err != nil || !found || sha != "abc" || string(content) != "name: go\n" {
		t.Errorf("content = %q, sha = %q, found = %v, err = %v", content, sha, found, err)
	}
	if _, _, found, err := c.WorkflowFile(context.Background(), "o/r", ".github/workflows/none.yml", "main"); found || err != nil {
		t.Errorf("missing file: found = %v, err = %v", found, err)
	}
}

// TestPutWorkflowFile checks a create, an update with its SHA, and that paths outside the directory are refused.
func TestPutWorkflowFile(t *testing.T) {
	c, puts := fakeRepoAPI(t)
	ctx := context.Background()
	if err := c.PutWorkflowFile(ctx, "o/r", ".github/workflows/py.yml", "main", "add py", []byte("x"), ""); err != nil {
		t.Fatal(err)
	}
	if err := c.PutWorkflowFile(ctx, "o/r", ".github/workflows/py.yml", "main", "update py", []byte("y"), "abc"); err != nil {
		t.Fatal(err)
	}
	if len(*puts) != 2 || (*puts)[0]["content"] != "eA==" || (*puts)[0]["branch"] != "main" || (*puts)[1]["sha"] != "abc" {
		t.Errorf("puts = %v", *puts)
	}
	for _, path := range []string{"README.md", ".github/workflows/../x.yml", ".github/workflows/a/b.yml"} {
		if err := c.PutWorkflowFile(ctx, "o/r", path, "main", "m", nil, ""); err == nil {
			t.Errorf("%s: want an error", path)
		}
	}
}

// TestRepoRunners checks that labels are flattened to their names.
func TestRepoRunners(t *testing.T) {
	c, _ := fakeRepoAPI(t)
	got, err := c.RepoRunners(context.Background(), "o/r")
	want := []RunnerStatus{{Name: "classic-1", Status: "online", Labels: []string{"self-hosted", "classic"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("runners = %+v, err = %v", got, err)
	}
}
