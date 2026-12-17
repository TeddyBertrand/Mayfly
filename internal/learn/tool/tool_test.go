// Tests that every tool file registers itself and that a name cannot be taken twice.

package tool

import (
	"slices"
	"testing"
)

// TestRegistry checks that the shipped tools are registered, and that every registered tool is complete.
// It does not pin the full list, so a new tool needs no edit here.
func TestRegistry(t *testing.T) {
	names := Names()
	if !slices.IsSorted(names) {
		t.Errorf("Names() = %v, not sorted", names)
	}
	for _, want := range []string{Go, Node, Python} {
		if !slices.Contains(names, want) {
			t.Errorf("Names() = %v, lacks %s", names, want)
		}
	}
	for _, name := range names {
		def, ok := Lookup(name)
		if !ok || def.Install == nil || def.NewSource == nil || def.DownloadBase == "" {
			t.Errorf("%s is missing or incomplete: %+v", name, def)
		}
	}
	if _, ok := Lookup("ruby"); ok {
		t.Error("Lookup found a tool nobody registered")
	}
}

// TestRegisterTwicePanics checks that a duplicate name is refused loudly.
func TestRegisterTwicePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("register accepted a name taken twice")
		}
	}()
	register(Go, Definition{})
}
