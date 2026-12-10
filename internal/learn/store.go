// Keeps the learned toolchains, apt packages and actions in memory and in a JSON file.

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

// ActionEntry is a learned action and when a job last used it.
type ActionEntry struct {
	Action
	LastSeen time.Time `json:"last_seen"`
}

// contents is the JSON document on disk.
type contents struct {
	Toolchains []Entry        `json:"toolchains"`
	Packages   []PackageEntry `json:"packages,omitempty"`
	Actions    []ActionEntry  `json:"actions,omitempty"`
	// UseReported is set once a worker's hook has reported the toolchains a job used (decision 036).
	UseReported bool `json:"use_reported,omitempty"`
}

// Store keeps the learned toolchains, apt packages and actions in memory and in a JSON file. It is safe for concurrent use.
type Store struct {
	path    string
	updated chan struct{}

	mu          sync.Mutex
	entries     []Entry
	packages    []PackageEntry
	actions     []ActionEntry
	useReported bool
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
	s.useReported = c.UseReported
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
	for _, a := range c.Actions {
		if a.valid() {
			s.actions, _ = upsert(s.actions, a, maxActions, sameAction, actionSeen)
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

// Actions returns a copy of the learned actions, most recently seen last.
func (s *Store) Actions() []ActionEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.actions)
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

// ReportUse records that a job used the toolchains in used at now and saves the list. It refreshes only
// toolchains already learned, since one the base image holds is not learned from a report. The first
// report restarts every toolchain's clock at now, because until then last_seen was the last install.
func (s *Store) ReportUse(used []Toolchain, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := !s.useReported
	if changed {
		s.useReported = true
		for i := range s.entries {
			s.entries[i].LastSeen = now.UTC()
		}
	}
	for _, t := range used {
		if slices.ContainsFunc(s.entries, func(e Entry) bool { return e.Toolchain == t }) {
			s.put(Entry{Toolchain: t, LastSeen: now.UTC()})
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.save()
}

// Evict removes the toolchains and actions last seen before cutoff, saves the list, and returns their names.
// Toolchains stay until a hook report has been seen, since before that last_seen is only the last install.
// Packages are never evicted: nothing tells when one is used. It does not signal Updated; the caller decides
// when to rebuild.
func (s *Store) Evict(cutoff time.Time) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var gone []string
	if s.useReported {
		s.entries = slices.DeleteFunc(s.entries, func(e Entry) bool {
			stale := e.LastSeen.Before(cutoff)
			if stale {
				gone = append(gone, e.String())
			}
			return stale
		})
	}
	s.actions = slices.DeleteFunc(s.actions, func(a ActionEntry) bool {
		stale := a.LastSeen.Before(cutoff)
		if stale {
			gone = append(gone, a.String())
		}
		return stale
	})
	if len(gone) == 0 {
		return nil, nil
	}
	return gone, s.save()
}

// signal wakes whoever waits on Updated; a signal already pending absorbs this one.
func (s *Store) signal() {
	select {
	case s.updated <- struct{}{}:
	default:
	}
}

// put inserts or refreshes e and reports whether it is new, dropping the least recently seen entry
// beyond maxEntries. The caller holds the lock, or owns s alone.
func (s *Store) put(e Entry) bool {
	var isNew bool
	s.entries, isNew = upsert(s.entries, e, maxEntries, func(a, b Entry) bool { return a.Toolchain == b.Toolchain }, func(e Entry) time.Time { return e.LastSeen })
	return isNew
}

// putPackage inserts or refreshes p and reports whether it is new. The caller holds the lock, or owns s alone.
func (s *Store) putPackage(p PackageEntry) bool {
	var isNew bool
	s.packages, isNew = upsert(s.packages, p, maxPackages, samePackage, packageSeen)
	return isNew
}

// AddActions records that a job used as at now, saves the list, and returns the actions that are new.
// Actions must already be valid.
func (s *Store) AddActions(as []Action, now time.Time) ([]Action, error) {
	if len(as) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var added []Action
	for _, a := range as {
		var isNew bool
		s.actions, isNew = upsert(s.actions, ActionEntry{Action: a, LastSeen: now.UTC()}, maxActions, sameAction, actionSeen)
		if isNew {
			added = append(added, a)
		}
	}
	if len(added) > 0 {
		s.signal()
	}
	return added, s.save()
}

// upsert returns list with e inserted or refreshed, oldest first, dropping the stalest entries beyond max,
// and whether e was not in the list before.
func upsert[E any](list []E, e E, max int, same func(a, b E) bool, seen func(E) time.Time) ([]E, bool) {
	i := slices.IndexFunc(list, func(o E) bool { return same(o, e) })
	if i >= 0 {
		list = slices.Delete(list, i, i+1)
	}
	list = append(list, e)
	slices.SortStableFunc(list, func(a, b E) int { return seen(a).Compare(seen(b)) })
	if extra := len(list) - max; extra > 0 {
		list = slices.Delete(list, 0, extra)
	}
	return list, i < 0
}

// samePackage, packageSeen, sameAction and actionSeen tell upsert how to compare and age each kind of entry.
func samePackage(a, b PackageEntry) bool   { return a.Name == b.Name }
func packageSeen(p PackageEntry) time.Time { return p.LastSeen }
func sameAction(a, b ActionEntry) bool     { return a.Action == b.Action }
func actionSeen(a ActionEntry) time.Time   { return a.LastSeen }

// save writes the list through a temporary file and a rename, so a crash never leaves half a file.
// The caller holds the lock.
func (s *Store) save() error {
	raw, err := json.MarshalIndent(contents{Toolchains: s.entries, Packages: s.packages, Actions: s.actions, UseReported: s.useReported}, "", "  ")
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
