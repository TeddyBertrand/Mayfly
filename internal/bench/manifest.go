// The manifest of published benchmark runs, grouped as in docs/benchmarks.md.

package bench

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

const (
	// ManifestFile names the file in the results directory that describes the published runs.
	ManifestFile = "runs.json"
	// csvExt is the extension of the result files the manifest must account for.
	csvExt = ".csv"
	// summaryExt is the extension of the Markdown summary written next to each CSV.
	summaryExt = ".md"
	// BurstsSuffix replaces ".csv" in the name of a run's burst file.
	BurstsSuffix = ".bursts.csv"
)

// Manifest lists the published benchmark runs, grouped as in docs/benchmarks.md, and the CSVs left out.
type Manifest struct {
	Sections []Section  `json:"sections"`
	Excluded []Excluded `json:"excluded"`
}

// Section is one benchmark of docs/benchmarks.md: its heading, its setup, and its runs.
type Section struct {
	Heading string `json:"heading"`
	Setup   string `json:"setup"`
	Runs    []Run  `json:"runs"`
}

// Run is one CSV of a section. A non-empty History makes it a column of the history table.
type Run struct {
	Name    string `json:"name"`
	CSV     string `json:"csv"`
	History string `json:"history,omitempty"`
}

// Excluded is a CSV kept in the results directory but left off the page, with the reason.
type Excluded struct {
	CSV    string `json:"csv"`
	Reason string `json:"reason"`
}

// ReadManifest decodes a manifest, refusing unknown fields so a typo in a key is not silently dropped.
func ReadManifest(r io.Reader) (Manifest, error) {
	var m Manifest
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("decode manifest: %w", err)
	}
	return m, nil
}

// Check reports every problem between the manifest and the CSVs in dir: a missing field,
// a file listed twice or missing, a CSV without its summary, or a CSV the manifest does not mention.
func (m Manifest) Check(dir string) error {
	var errs []error
	seen := map[string]bool{}
	note := func(csv string) {
		if seen[csv] {
			errs = append(errs, fmt.Errorf("%s is listed twice", csv))
		}
		seen[csv] = true
		if _, err := os.Stat(filepath.Join(dir, csv)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", csv, err))
		}
	}
	for _, s := range m.Sections {
		if s.Heading == "" || s.Setup == "" || len(s.Runs) == 0 {
			errs = append(errs, fmt.Errorf("section %q needs a heading, a setup and at least one run", s.Heading))
		}
		for _, r := range s.Runs {
			if r.Name == "" {
				errs = append(errs, fmt.Errorf("%s: run needs a name", r.CSV))
			}
			note(r.CSV)
			if _, err := os.Stat(filepath.Join(dir, SummaryFile(r.CSV))); err != nil {
				errs = append(errs, fmt.Errorf("%s: summary: %w", r.CSV, err))
			}
		}
	}
	for _, e := range m.Excluded {
		if e.Reason == "" {
			errs = append(errs, fmt.Errorf("%s: excluded without a reason", e.CSV))
		}
		note(e.CSV)
	}
	csvs, err := filepath.Glob(filepath.Join(dir, "*"+csvExt))
	if err != nil {
		return err
	}
	for _, p := range csvs {
		if name := filepath.Base(p); !seen[name] && !IsSideFile(name) {
			errs = append(errs, fmt.Errorf("%s is neither published nor excluded in %s", name, ManifestFile))
		}
	}
	return errors.Join(errs...)
}

// HistoryRuns returns the runs marked as history columns, in manifest order.
func (m Manifest) HistoryRuns() []Run {
	var out []Run
	for _, s := range m.Sections {
		for _, r := range s.Runs {
			if r.History != "" {
				out = append(out, r)
			}
		}
	}
	return out
}

// SummaryFile returns the name of the Markdown summary written next to a CSV.
func SummaryFile(csv string) string {
	return strings.TrimSuffix(csv, csvExt) + summaryExt
}

// IsSideFile reports whether name is a run's step or burst file rather than a results CSV.
func IsSideFile(name string) bool {
	return strings.HasSuffix(name, stepsSuffix) || strings.HasSuffix(name, BurstsSuffix)
}

// Anchor returns the fragment GitHub gives a Markdown heading: lowercase, spaces as dashes,
// and every character other than letters, digits, dashes and underscores dropped.
func Anchor(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	return b.String()
}
