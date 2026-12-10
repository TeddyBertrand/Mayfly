// Keeps the learned toolchains and apt packages in memory and in a JSON file.

package learn

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const (
	// maxEntries bounds the learned image: a toolchain takes a few hundred MB on a 32 GB host disk.
	maxEntries = 20
	// tempPattern names the temporary file a save writes before renaming it.
	tempPattern = ".learned-*"
)

// Entry is a learned toolchain and when a job last installed it.
type Entry struct {
	Toolchain
	LastSeen time.Time `json:"last_seen"`
}

// PackageEntry is a learned apt package and when a job last installed it.
type PackageEntry struct {
	Name     string    `json:"name"`
	LastSeen time.Time `json:"last_seen"`
}

// contents is the JSON document on disk; actions will get their own field.
type contents struct {
	Toolchains []Entry        `json:"toolchains"`
	Packages   []PackageEntry `json:"packages,omitempty"`
}

// Store keeps the learned toolchains in memory and in a JSON file. It is safe for concurrent use.
type Store struct {
	path    string
	updated chan struct{}

	mu       sync.Mutex
	entries  []Entry
	packages []PackageEntry
}

// Open reads the learned list at path; a missing file is an empty list. On any other error it returns
// the error with an empty, usable Store, since everything in it can be learned again.
func Open(path string) (*Store, error) {
	s := &Store{path: path, updated: make(chan struct{}, 1)}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("read learned list: %w", err)
	}
	var c contents
	if err := json.Unmarshal(raw, &c); err != nil {
		return s, fmt.Errorf("parse learned list %s: %w", path, err)
	}
	for _, e := range c.Toolchains {
		if e.supported() {
			s.put(e)
		}
	}
	for _, p := range c.Packages {
		if packagePattern.MatchString(p.Name) {
			s.putPackage(p)
		}
	}
	return s, nil
}

// Toolchains returns a copy of the learned toolchains, most recently seen last.
func (s *Store) Toolchains() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.entries)
}

// Packages returns a copy of the learned apt packages, most recently seen last.
func (s *Store) Packages() []PackageEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.packages)
}

// Updated returns a channel that receives when Add or AddPackages learned something the list did not have.
// Signals that arrive while one is pending are merged into it.
func (s *Store) Updated() <-chan struct{} {
	return s.updated
}

// Add records that a job installed ts at now, saves the list, and returns the toolchains that are new.
// The list stays updated in memory when the save fails, so the next Add saves it too.
func (s *Store) Add(ts []Toolchain, now time.Time) ([]Toolchain, error) {
	if len(ts) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var added []Toolchain
	for _, t := range ts {
		if s.put(Entry{Toolchain: t, LastSeen: now.UTC()}) {
			added = append(added, t)
		}
	}
	if len(added) > 0 {
		s.signal()
	}
	return added, s.save()
}

// AddPackages records that a job installed names at now, saves the list, and returns the names that are new.
// Names must already match packagePattern.
func (s *Store) AddPackages(names []string, now time.Time) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var added []string
	for _, n := range names {
		if s.putPackage(PackageEntry{Name: n, LastSeen: now.UTC()}) {
			added = append(added, n)
		}
	}
	if len(added) > 0 {
		s.signal()
	}
	return added, s.save()
}

// signal wakes whoever waits on Updated; a signal already pending absorbs this one.
func (s *Store) signal() {
	select {
	case s.updated <- struct{}{}:
	default:
	}
}

// putPackage inserts or refreshes p and reports whether it is new, dropping the least recently seen
// package beyond maxPackages. The caller holds the lock, or owns s alone.
func (s *Store) putPackage(p PackageEntry) bool {
	i := slices.IndexFunc(s.packages, func(o PackageEntry) bool { return o.Name == p.Name })
	if i >= 0 {
		s.packages = slices.Delete(s.packages, i, i+1)
	}
	s.packages = append(s.packages, p)
	slices.SortStableFunc(s.packages, func(a, b PackageEntry) int { return a.LastSeen.Compare(b.LastSeen) })
	if extra := len(s.packages) - maxPackages; extra > 0 {
		s.packages = slices.Delete(s.packages, 0, extra)
	}
	return i < 0
}

// put inserts or refreshes e and reports whether it is new, dropping the least recently seen entry
// beyond maxEntries. The caller holds the lock, or owns s alone.
func (s *Store) put(e Entry) bool {
	i := slices.IndexFunc(s.entries, func(o Entry) bool { return o.Toolchain == e.Toolchain })
	if i >= 0 {
		s.entries = slices.Delete(s.entries, i, i+1)
	}
	s.entries = append(s.entries, e)
	slices.SortStableFunc(s.entries, func(a, b Entry) int { return a.LastSeen.Compare(b.LastSeen) })
	if extra := len(s.entries) - maxEntries; extra > 0 {
		s.entries = slices.Delete(s.entries, 0, extra)
	}
	return i < 0
}

// save writes the list through a temporary file and a rename, so a crash never leaves half a file.
// The caller holds the lock.
func (s *Store) save() error {
	raw, err := json.MarshalIndent(contents{Toolchains: s.entries, Packages: s.packages}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode learned list: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), tempPattern)
	if err != nil {
		return fmt.Errorf("save learned list: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save learned list: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("save learned list: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return fmt.Errorf("save learned list: %w", err)
	}
	return nil
}
