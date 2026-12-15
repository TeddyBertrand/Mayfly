// Tests the runner catalog: the committed one, bad entries and label lookup.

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

// TestCatalogLabels checks looking up the labels of known runners, and the error for an unknown one.
func TestCatalogLabels(t *testing.T) {
	c := Catalog{Runners: []RunnerDef{
		{Name: "hosted", Title: "GitHub", Labels: []string{"ubuntu-24.04"}, Kind: KindHosted},
		{Name: "arm", Title: "Arm box", Labels: []string{"self-hosted", "arm64"}, Kind: KindSelfHosted},
	}}
	labels, err := c.Labels([]string{"arm", "hosted"})
	if err != nil || !reflect.DeepEqual(labels["arm"], []string{"self-hosted", "arm64"}) {
		t.Errorf("labels = %v, err = %v", labels, err)
	}
	if _, err := c.Labels([]string{"gone"}); err == nil {
		t.Error("want an error for an unknown runner")
	}
}
