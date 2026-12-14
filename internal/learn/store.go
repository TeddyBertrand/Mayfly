// Keeps each repository's learned toolchains, apt packages and actions in memory and in one JSON file.

package learn

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// maxEntries bounds one repository's toolchains: each takes a few hundred MB on a 32 GB host disk.
	maxEntries = 20
	// tempPattern names the temporary file a save writes before renaming it.
	tempPattern = ".learned-*"
	// repoSep separates the owner from the name in a repository.
	repoSep = "/"
)

// errBadRepo is returned for a repository that is not owner/name in GitHub's format.
var errBadRepo = errors.New("not a valid owner/name repository")

// Entry is a learned toolchain and when a job last used it.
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

// Eviction is an entry Evict dropped from a repository's list.
type Eviction struct {
	Repo string
	Name string
}

// String returns the eviction as repository: name, for logs.
func (e Eviction) String() string {
	return e.Repo + ": " + e.Name
}

// repoLists is what one repository's jobs taught Mayfly (decision 042).
type repoLists struct {
	Toolchains []Entry        `json:"toolchains,omitempty"`
	Packages   []PackageEntry `json:"packages,omitempty"`
	Actions    []ActionEntry  `json:"actions,omitempty"`
	// UseReported is set once a worker's hook has reported the toolchains a job of this repository used.
	UseReported bool `json:"use_reported,omitempty"`
}

// document is the JSON file on disk, keyed by lowercase owner/name. The one-list keys of decision 036
// are only recognised so that an old file is ignored instead of misread.
type document struct {
	Repos            map[string]*repoLists `json:"repos"`
	LegacyToolchains json.RawMessage       `json:"toolchains,omitempty"`
	LegacyPackages   json.RawMessage       `json:"packages,omitempty"`
	LegacyActions    json.RawMessage       `json:"actions,omitempty"`
}

// legacy reports whether the file holds the one-list format of decision 036.
func (d document) legacy() bool {
	return len(d.LegacyToolchains) > 0 || len(d.LegacyPackages) > 0 || len(d.LegacyActions) > 0
}

// Store keeps each repository's learned toolchains, apt packages and actions in memory and in a JSON file.
// It is safe for concurrent use.
type Store struct {
	path    string
	updated chan struct{}

	mu    sync.Mutex
	repos map[string]*repoLists
	// dirty holds the repositories that learned something new since TakeDirty last ran.
	dirty map[string]struct{}
}

// Open reads the learned lists at path; a missing file is an empty store. On any other error it returns
// the error with an empty, usable Store, since everything in it can be learned again. A file in the
// one-list format of decision 036 is such an error: it is ignored and the next save replaces it.
func Open(path string) (*Store, error) {
	s := &Store{path: path, updated: make(chan struct{}, 1), repos: map[string]*repoLists{}, dirty: map[string]struct{}{}}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("read learned list: %w", err)
	}
	var d document
	if err := json.Unmarshal(raw, &d); err != nil {
		return s, fmt.Errorf("parse learned list %s: %w", path, err)
	}
	if d.legacy() && len(d.Repos) == 0 {
		return s, fmt.Errorf("learned list %s is in the one-list format of decision 036, ignored and learned again per repository", path)
	}
	for name, rl := range d.Repos {
		key, ok := repoKey(name)
		if !ok || rl == nil {
			continue
		}
		r := s.lists(key)
		r.UseReported = r.UseReported || rl.UseReported
		for _, e := range rl.Toolchains {
			if e.supported() {
				r.put(e)
			}
		}
		for _, p := range rl.Packages {
			if packagePattern.MatchString(p.Name) {
				r.putPackage(p)
			}
		}
		for _, a := range rl.Actions {
			if a.valid() {
				r.putAction(a)
			}
		}
	}
	return s, nil
}

// repoKey returns the lowercase owner/name form of repo, which is how the store keys it, and whether repo
// has the shape of a GitHub repository.
func repoKey(repo string) (string, bool) {
	key := strings.ToLower(repo)
	owner, name, ok := strings.Cut(key, repoSep)
	if !ok || !actionOwnerPattern.MatchString(owner) || !actionRepoPattern.MatchString(name) || name == "." || name == parentRef {
		return "", false
	}
	return key, true
}

// lists returns the lists of the repository under key, creating them. The caller holds the lock, or owns s alone.
func (s *Store) lists(key string) *repoLists {
	r := s.repos[key]
	if r == nil {
		r = &repoLists{}
		s.repos[key] = r
	}
	return r
}

// Repos returns the repositories that have learned lists, sorted.
func (s *Store) Repos() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.repos))
}

// Toolchains returns a copy of repo's learned toolchains, most recently seen last.
func (s *Store) Toolchains(repo string) []Entry {
	return readList(s, repo, func(r *repoLists) []Entry { return r.Toolchains })
}

// Packages returns a copy of repo's learned apt packages, most recently seen last.
func (s *Store) Packages(repo string) []PackageEntry {
	return readList(s, repo, func(r *repoLists) []PackageEntry { return r.Packages })
}

// Actions returns a copy of repo's learned actions, most recently seen last.
func (s *Store) Actions(repo string) []ActionEntry {
	return readList(s, repo, func(r *repoLists) []ActionEntry { return r.Actions })
}

// readList returns a copy of one of repo's lists, or nil when repo has none.
func readList[E any](s *Store, repo string, pick func(*repoLists) []E) []E {
	key, ok := repoKey(repo)
	if !ok {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.repos[key]
	if r == nil {
		return nil
	}
	return slices.Clone(pick(r))
}

// UseReported reports whether a worker's hook has reported toolchain use for repo.
func (s *Store) UseReported(repo string) bool {
	key, ok := repoKey(repo)
	if !ok {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.repos[key]
	return r != nil && r.UseReported
}

// Updated returns a channel that receives when an Add method learned something a list did not have.
// Signals that arrive while one is pending are merged into it; TakeDirty says which repositories.
func (s *Store) Updated() <-chan struct{} {
	return s.updated
}

// TakeDirty returns the repositories that learned something new since the last call, sorted, and forgets them.
func (s *Store) TakeDirty() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Sorted(maps.Keys(s.dirty))
	clear(s.dirty)
	return out
}

// TrimRepos forgets the repositories with the oldest activity until at most max remain, saves, and returns
// the ones it dropped. A repository's activity is the latest time any of its entries was seen, so one that
// still has jobs using it stays. A max below 1 drops nothing.
func (s *Store) TrimRepos(max int) ([]string, error) {
	if max < 1 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var dropped []string
	for len(s.repos) > max {
		oldest, oldestAt := "", time.Time{}
		for _, key := range slices.Sorted(maps.Keys(s.repos)) {
			if at := s.repos[key].activity(); oldest == "" || at.Before(oldestAt) {
				oldest, oldestAt = key, at
			}
		}
		delete(s.repos, oldest)
		delete(s.dirty, oldest)
		dropped = append(dropped, oldest)
	}
	if len(dropped) == 0 {
		return nil, nil
	}
	return dropped, s.save()
}

// activity returns the latest time any of r's entries was seen, or the zero time for an empty repository.
func (r *repoLists) activity() time.Time {
	var latest time.Time
	for _, e := range r.Toolchains {
		latest = laterOf(latest, e.LastSeen)
	}
	for _, p := range r.Packages {
		latest = laterOf(latest, p.LastSeen)
	}
	for _, a := range r.Actions {
		latest = laterOf(latest, a.LastSeen)
	}
	return latest
}

// laterOf returns the later of two times.
func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// markDirty records that the repository under key learned something new and wakes whoever waits on Updated.
// The caller holds the lock.
func (s *Store) markDirty(key string) {
	s.dirty[key] = struct{}{}
	s.signal()
}

// Add records that a job of repo installed ts at now, saves the lists, and returns the toolchains that are new
// to repo. The lists stay updated in memory when the save fails, so the next Add saves them too.
func (s *Store) Add(repo string, ts []Toolchain, now time.Time) ([]Toolchain, error) {
	if len(ts) == 0 {
		return nil, nil
	}
	key, ok := repoKey(repo)
	if !ok {
		return nil, fmt.Errorf("%q: %w", repo, errBadRepo)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.lists(key)
	var added []Toolchain
	for _, t := range ts {
		if r.put(Entry{Toolchain: t, LastSeen: now.UTC()}) {
			added = append(added, t)
		}
	}
	if len(added) > 0 {
		s.markDirty(key)
	}
	return added, s.save()
}

// AddPackages records that a job of repo installed names at now, saves the lists, and returns the names that
// are new to repo. Names must already match packagePattern.
func (s *Store) AddPackages(repo string, names []string, now time.Time) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	key, ok := repoKey(repo)
	if !ok {
		return nil, fmt.Errorf("%q: %w", repo, errBadRepo)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.lists(key)
	var added []string
	for _, n := range names {
		if r.putPackage(PackageEntry{Name: n, LastSeen: now.UTC()}) {
			added = append(added, n)
		}
	}
	if len(added) > 0 {
		s.markDirty(key)
	}
	return added, s.save()
}

// AddActions records that a job of repo used as at now, saves the lists, and returns the actions that are new
// to repo. Actions must already be valid.
func (s *Store) AddActions(repo string, as []Action, now time.Time) ([]Action, error) {
	if len(as) == 0 {
		return nil, nil
	}
	key, ok := repoKey(repo)
	if !ok {
		return nil, fmt.Errorf("%q: %w", repo, errBadRepo)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.lists(key)
	var added []Action
	for _, a := range as {
		if r.putAction(ActionEntry{Action: a, LastSeen: now.UTC()}) {
			added = append(added, a)
		}
	}
	if len(added) > 0 {
		s.markDirty(key)
	}
	return added, s.save()
}

// ReportUse records that a job of repo used the toolchains in used at now and saves the lists. It refreshes
// only toolchains repo already learned, since one the base image holds is not learned from a report. The
// first report for repo restarts every one of its toolchains' clocks at now, because until then last_seen
// was the last install. A repository with nothing learned is left alone, so a report never creates one.
func (s *Store) ReportUse(repo string, used []Toolchain, now time.Time) error {
	key, ok := repoKey(repo)
	if !ok {
		return fmt.Errorf("%q: %w", repo, errBadRepo)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.repos[key]
	if r == nil {
		return nil
	}
	changed := !r.UseReported
	if changed {
		r.UseReported = true
		for i := range r.Toolchains {
			r.Toolchains[i].LastSeen = now.UTC()
		}
	}
	for _, t := range used {
		if slices.ContainsFunc(r.Toolchains, func(e Entry) bool { return e.Toolchain == t }) {
			r.put(Entry{Toolchain: t, LastSeen: now.UTC()})
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.save()
}

// Evict removes the toolchains and actions last seen before cutoff from every repository, saves, and returns
// what it removed. A repository's toolchains stay until a hook report has been seen for it, since before that
// last_seen is only the last install. Packages are never evicted: nothing tells when one is used. A repository
// left with nothing is forgotten. It does not signal Updated; the caller decides when to rebuild.
func (s *Store) Evict(cutoff time.Time) ([]Eviction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var gone []Eviction
	for _, key := range slices.Sorted(maps.Keys(s.repos)) {
		r := s.repos[key]
		if r.UseReported {
			r.Toolchains = slices.DeleteFunc(r.Toolchains, func(e Entry) bool {
				stale := e.LastSeen.Before(cutoff)
				if stale {
					gone = append(gone, Eviction{Repo: key, Name: e.String()})
				}
				return stale
			})
		}
		r.Actions = slices.DeleteFunc(r.Actions, func(a ActionEntry) bool {
			stale := a.LastSeen.Before(cutoff)
			if stale {
				gone = append(gone, Eviction{Repo: key, Name: a.String()})
			}
			return stale
		})
		if len(r.Toolchains) == 0 && len(r.Packages) == 0 && len(r.Actions) == 0 {
			delete(s.repos, key)
		}
	}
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
// beyond maxEntries.
func (r *repoLists) put(e Entry) bool {
	var isNew bool
	r.Toolchains, isNew = upsert(r.Toolchains, e, maxEntries, func(a, b Entry) bool { return a.Toolchain == b.Toolchain }, func(e Entry) time.Time { return e.LastSeen })
	return isNew
}

// putPackage inserts or refreshes p and reports whether it is new.
func (r *repoLists) putPackage(p PackageEntry) bool {
	var isNew bool
	r.Packages, isNew = upsert(r.Packages, p, maxPackages, samePackage, packageSeen)
	return isNew
}

// putAction inserts or refreshes a and reports whether it is new.
func (r *repoLists) putAction(a ActionEntry) bool {
	var isNew bool
	r.Actions, isNew = upsert(r.Actions, a, maxActions, sameAction, actionSeen)
	return isNew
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

// save writes the lists through a temporary file and a rename, so a crash never leaves half a file.
// The caller holds the lock.
func (s *Store) save() error {
	raw, err := json.MarshalIndent(document{Repos: s.repos}, "", "  ")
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
