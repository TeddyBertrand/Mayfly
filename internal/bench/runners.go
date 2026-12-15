// The catalog of runner types a benchmark can run on, read from JSON.

package bench

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
)

const (
	// RunnersFile names the runner catalog, next to the results directory.
	RunnersFile = "runners.json"
	// KindHosted is a GitHub-hosted runner: every job uses Actions minutes on a private repository.
	KindHosted = "hosted"
	// KindMayfly is a Mayfly instance.
	KindMayfly = "mayfly"
	// KindSelfHosted is any other self-hosted runner, which must be online with the runner's labels.
	KindSelfHosted = "self-hosted"
)

var (
	// runnerNamePattern keeps a runner name usable in CSVs, file names and the runs_on input.
	runnerNamePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	// labelPattern accepts the characters GitHub allows in runner labels.
	labelPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	// kinds are the accepted values of RunnerDef.Kind.
	kinds = []string{KindHosted, KindMayfly, KindSelfHosted}
)

// RunnerDef is one runner type a benchmark can run on: its name and description, and the labels a job asks for.
type RunnerDef struct {
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Labels      []string `json:"labels"`
	Kind        string   `json:"kind"`
}

// Catalog is the list of runner types a benchmark can pick from.
type Catalog struct {
	Runners []RunnerDef `json:"runners"`
}

// ReadCatalog decodes a catalog, refusing unknown fields, and checks every entry.
func ReadCatalog(r io.Reader) (Catalog, error) {
	var c Catalog
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Catalog{}, fmt.Errorf("decode runner catalog: %w", err)
	}
	var errs []error
	seen := map[string]bool{}
	for _, d := range c.Runners {
		if err := d.Check(); err != nil {
			errs = append(errs, err)
		}
		if seen[d.Name] {
			errs = append(errs, fmt.Errorf("runner %q is listed twice", d.Name))
		}
		seen[d.Name] = true
	}
	return c, errors.Join(errs...)
}

// LoadCatalog reads the catalog file at path.
func LoadCatalog(path string) (Catalog, error) {
	f, err := os.Open(path)
	if err != nil {
		return Catalog{}, err
	}
	defer func() { _ = f.Close() }()
	return ReadCatalog(f)
}

// Check reports what is wrong with d: a bad name, no title, no or bad labels, or an unknown kind.
func (d RunnerDef) Check() error {
	var errs []error
	if !runnerNamePattern.MatchString(d.Name) {
		errs = append(errs, fmt.Errorf("runner name %q: use lowercase letters, digits and single dashes", d.Name))
	}
	if d.Title == "" {
		errs = append(errs, fmt.Errorf("runner %q needs a title", d.Name))
	}
	if len(d.Labels) == 0 {
		errs = append(errs, fmt.Errorf("runner %q needs at least one label", d.Name))
	}
	for _, l := range d.Labels {
		if !labelPattern.MatchString(l) {
			errs = append(errs, fmt.Errorf("runner %q: label %q has characters GitHub does not allow", d.Name, l))
		}
	}
	if !slices.Contains(kinds, d.Kind) {
		errs = append(errs, fmt.Errorf("runner %q: kind %q is not one of %v", d.Name, d.Kind, kinds))
	}
	return errors.Join(errs...)
}

// Find returns the runner called name.
func (c Catalog) Find(name string) (RunnerDef, bool) {
	i := slices.IndexFunc(c.Runners, func(d RunnerDef) bool { return d.Name == name })
	if i < 0 {
		return RunnerDef{}, false
	}
	return c.Runners[i], true
}

// Labels returns the labels of each named runner, or an error naming the runners the catalog lacks.
func (c Catalog) Labels(names []string) (map[string][]string, error) {
	out := map[string][]string{}
	var missing []string
	for _, n := range names {
		d, ok := c.Find(n)
		if !ok {
			missing = append(missing, n)
			continue
		}
		out[n] = d.Labels
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("runners %v are not in %s", missing, RunnersFile)
	}
	return out, nil
}
