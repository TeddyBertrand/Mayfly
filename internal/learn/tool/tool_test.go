// Tests that every tool file registers itself and that a name cannot be taken twice.

package tool

import (
	"slices"
	"testing"
)

// TestRegistry checks that each tool is found by name and that Names lists them sorted.
func TestRegistry(t *testing.T) {
	want := []string{Python, Go, Node}
	if got := Names(); !slices.Equal(got, want) {
		t.Errorf("Names() = %v, want %v", got, want)
	}
	for _, name := range want {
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
