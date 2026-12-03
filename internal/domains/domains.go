// Package domains keeps the operator's domains: named sets of repositories
// that belong to one subject, under which the session list shows their
// sessions together. A domain is made by hand; nothing joins one by itself.
//
// The panel owns the file outright, the way it owns a review's comments.json,
// so it is written whole: there are no comments or hand-kept order in it to
// preserve, which is what makes the configuration file's line-surgical
// writers necessary.
package domains

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/kroticw/fleetdeck/internal/board"
)

// Domain is one named set of repositories. Dir is the directory the domain
// was made from, a path from home, used only to offer its repositories; it
// may be empty. Repos are paths from home, as a session's repo is.
type Domain struct {
	Name  string   `json:"name"`
	Dir   string   `json:"dir,omitempty"`
	Repos []string `json:"repos,omitempty"`
}

// Store is the domains file, read once and written on every change.
type Store struct {
	path, home string

	mu   sync.Mutex
	list []Domain
}

// Open reads the domains file at path; a missing file is no domains. home is
// the directory every path in a domain is relative to.
func Open(path, home string) (*Store, error) {
	s := &Store{path: path, home: home}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.list); err != nil {
		return nil, fmt.Errorf("domains %s: %w", path, err)
	}
	return s, nil
}

// List is every domain, by name, as a copy the caller may keep.
func (s *Store) List() []Domain {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.list)
}

// Create adds d. Its name must be new; each repository it lists must not be
// in another domain.
func (s *Store) Create(d Domain) error {
	return s.change(func(list []Domain) ([]Domain, error) {
		return append(list, d), nil
	})
}

// Rename gives the domain named name the name to; its folder and
// repositories stay.
func (s *Store) Rename(name, to string) error {
	return s.change(func(list []Domain) ([]Domain, error) {
		i, err := find(list, name)
		if err != nil {
			return nil, err
		}
		list[i].Name = to
		return list, nil
	})
}

// Delete removes the domain named name. Its repositories go back to standing
// on their own.
func (s *Store) Delete(name string) error {
	return s.change(func(list []Domain) ([]Domain, error) {
		i, err := find(list, name)
		if err != nil {
			return nil, err
		}
		return slices.Delete(list, i, i+1), nil
	})
}

// AddRepo puts repo into the domain named name, taking it out of any other
// domain it was in: a repository belongs to one domain at a time.
func (s *Store) AddRepo(name, repo string) error {
	return s.change(func(list []Domain) ([]Domain, error) {
		i, err := find(list, name)
		if err != nil {
			return nil, err
		}
		r, err := board.NormalizeRepo(repo)
		if err != nil || r == "" {
			return nil, fmt.Errorf("repo %q must be a path inside the home directory", repo)
		}
		for j := range list {
			list[j].Repos = slices.DeleteFunc(list[j].Repos, func(x string) bool { return x == r })
		}
		list[i].Repos = append(list[i].Repos, r)
		return list, nil
	})
}

// RemoveRepo takes repo out of the domain named name.
func (s *Store) RemoveRepo(name, repo string) error {
	return s.change(func(list []Domain) ([]Domain, error) {
		i, err := find(list, name)
		if err != nil {
			return nil, err
		}
		r, _ := board.NormalizeRepo(repo)
		list[i].Repos = slices.DeleteFunc(list[i].Repos, func(x string) bool { return x == r })
		return list, nil
	})
}

// ReposIn is the repositories dir offers: dir itself when it is one,
// otherwise each directory right inside it that is, as paths from home.
// Hidden directories are left out.
func (s *Store) ReposIn(dir string) ([]string, error) {
	rel, err := board.NormalizeRepo(dir)
	if err != nil {
		return nil, fmt.Errorf("%q must be a directory inside the home directory", dir)
	}
	abs := filepath.Join(s.home, rel)
	if rel != "" && isRepo(abs) {
		return []string{rel}, nil
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	repos := []string{}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && isRepo(filepath.Join(abs, e.Name())) {
			repos = append(repos, filepath.Join(rel, e.Name()))
		}
	}
	return repos, nil
}

// isRepo is whether dir holds a .git, a directory or a linked worktree's file.
func isRepo(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// change applies edit to a copy of the list, checks the result and writes
// it; nothing changes when either fails.
func (s *Store) change(edit func([]Domain) ([]Domain, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := edit(clone(s.list))
	if err != nil {
		return err
	}
	if next, err = normalize(next); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.list = next
	return nil
}

// normalize cleans every name and path, sorts domains by name and each
// domain's repositories, and refuses a list the session list could not
// draw: an empty or repeated name, a path outside home, a repository in two
// domains.
func normalize(list []Domain) ([]Domain, error) {
	owner := map[string]string{}
	seen := map[string]bool{}
	for i := range list {
		d := &list[i]
		d.Name = strings.TrimSpace(d.Name)
		key := strings.ToLower(d.Name)
		switch {
		case d.Name == "" || strings.ContainsAny(d.Name, "\r\n"):
			return nil, fmt.Errorf("a domain needs a name on one line, got %q", d.Name)
		case seen[key]:
			return nil, fmt.Errorf("there is already a domain named %q", d.Name)
		}
		seen[key] = true
		dir, err := board.NormalizeRepo(d.Dir)
		if err != nil {
			return nil, fmt.Errorf("domain %q: dir %q must be inside the home directory", d.Name, d.Dir)
		}
		d.Dir = dir
		var repos []string
		for _, r := range d.Repos {
			repo, err := board.NormalizeRepo(r)
			if err != nil || repo == "" {
				return nil, fmt.Errorf("domain %q: repo %q must be a path inside the home directory", d.Name, r)
			}
			if other, taken := owner[repo]; taken && other != d.Name {
				return nil, fmt.Errorf("repo %s is already in domain %q", repo, other)
			}
			owner[repo] = d.Name
			repos = append(repos, repo)
		}
		slices.Sort(repos)
		d.Repos = slices.Compact(repos)
	}
	slices.SortFunc(list, func(a, b Domain) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return list, nil
}

func find(list []Domain, name string) (int, error) {
	for i, d := range list {
		if d.Name == name {
			return i, nil
		}
	}
	return 0, fmt.Errorf("there is no domain named %q", name)
}

func clone(list []Domain) []Domain {
	out := make([]Domain, len(list))
	for i, d := range list {
		out[i] = Domain{Name: d.Name, Dir: d.Dir, Repos: slices.Clone(d.Repos)}
	}
	return out
}
