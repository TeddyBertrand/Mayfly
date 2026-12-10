// Tests the runner catalog: the committed one, bad entries and adding a runner.

package bench

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestRealCatalog checks the committed runner catalog.
func TestRealCatalog(t *testing.T) {
	c, err := LoadCatalog(filepath.Join("../../bench", RunnersFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hosted", "mayfly", "classic"} {
		if _, ok := c.Find(name); !ok {
			t.Errorf("catalog lacks %q", name)
		}
	}
}

// TestReadCatalogErrors checks that every bad entry is reported at once, and unknown fields are refused.
func TestReadCatalogErrors(t *testing.T) {
	_, err := ReadCatalog(strings.NewReader(`{"runners": [
		{"name": "Bad Name", "title": "x", "labels": ["a"], "kind": "hosted"},
		{"name": "ok", "title": "", "labels": [], "kind": "cloud"},
		{"name": "ok", "title": "y", "labels": ["has space"], "kind": "mayfly"}]}`))
	if err == nil {
		t.Fatal("want errors")
	}
	for _, want := range []string{"Bad Name", "needs a title", "at least one label", `kind "cloud"`, "listed twice", "has space"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
	if _, err := ReadCatalog(strings.NewReader(`{"runners": [], "extra": 1}`)); err == nil {
		t.Error("want an error for an unknown field")
	}
}

// TestCatalogAddSaveLabels checks adding a runner, saving and reading it back, and looking up labels.
func TestCatalogAddSaveLabels(t *testing.T) {
	c := Catalog{Runners: []RunnerDef{{Name: "hosted", Title: "GitHub", Labels: []string{"ubuntu-24.04"}, Kind: KindHosted}}}
	arm := RunnerDef{Name: "arm", Title: "Arm box", Labels: []string{"self-hosted", "arm64"}, Kind: KindSelfHosted}
	if err := c.Add(arm); err != nil {
		t.Fatal(err)
	}
	if err := c.Add(arm); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("duplicate add: err = %v", err)
	}
	path := filepath.Join(t.TempDir(), RunnersFile)
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	back, err := LoadCatalog(path)
	if err != nil || !reflect.DeepEqual(back, c) {
		t.Errorf("read back %+v, err = %v", back, err)
	}
	labels, err := back.Labels([]string{"arm", "hosted"})
	if err != nil || !reflect.DeepEqual(labels["arm"], []string{"self-hosted", "arm64"}) {
		t.Errorf("labels = %v, err = %v", labels, err)
	}
	if _, err := back.Labels([]string{"gone"}); err == nil {
		t.Error("want an error for an unknown runner")
	}
}
