// Package favorites remembers entries that the user marks with a star.
// OpenSSH has no place for them, so ssc keeps them in its own file; nothing
// else depends on it.
package favorites

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// Kind identifies which SSH list a favorite belongs to.
type Kind int

// Kinds of SSH favorites.
const (
	Host Kind = iota
	Bastion
	Tunnel
)

// Snippet identifies a snippet by its name and optional shared list name.
type Snippet struct {
	Name string `json:"name"`
	List string `json:"list,omitempty"`
}

// Store holds the user's favorites.
type Store struct {
	path     string
	hosts    []string
	bastions []string
	tunnels  []string
	snippets []Snippet
}

type file struct {
	Version  int       `json:"version"`
	Hosts    []string  `json:"hosts,omitempty"`
	Bastions []string  `json:"bastions,omitempty"`
	Tunnels  []string  `json:"tunnels,omitempty"`
	Snippets []Snippet `json:"snippets,omitempty"`
}

const version = 1

// DefaultPath returns the favorites file of the current user.
func DefaultPath() (string, error) {
	dir, err := xdg.Data()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "favorites.json"), nil
}

// Open reads the store. A missing file is an empty store.
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	data, err := xdg.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Version != version {
		return nil, errors.New(i18n.Tf("%s: version %d is not supported", path, f.Version))
	}
	s.hosts = f.Hosts
	s.bastions = f.Bastions
	s.tunnels = f.Tunnels
	s.snippets = f.Snippets
	return s, nil
}

func (s *Store) listPtr(kind Kind) *[]string {
	switch kind {
	case Bastion:
		return &s.bastions
	case Tunnel:
		return &s.tunnels
	default:
		return &s.hosts
	}
}

// Has reports whether an entry known under any of names is a favorite.
func (s *Store) Has(kind Kind, names []string) bool {
	list := *s.listPtr(kind)
	for _, n := range names {
		if containsFold(list, n) {
			return true
		}
	}
	return false
}

// HasSnippet reports whether the snippet identified by (list, name) is a favorite.
func (s *Store) HasSnippet(list, name string) bool {
	return slices.ContainsFunc(s.snippets, func(sn Snippet) bool {
		return strings.EqualFold(sn.List, list) && strings.EqualFold(sn.Name, name)
	})
}

// Set marks or unmarks an entry under the last of names, its canonical one.
// It re-reads the file first so changes from other windows are preserved.
func (s *Store) Set(kind Kind, names []string, on bool) error {
	return s.SetAll(kind, [][]string{names}, on)
}

// SetAll marks or unmarks several entries at once.
func (s *Store) SetAll(kind Kind, entries [][]string, on bool) error {
	entries = slices.DeleteFunc(slices.Clone(entries), func(names []string) bool { return len(names) == 0 })
	if len(entries) == 0 {
		return nil
	}
	saved, err := Open(s.path)
	if err != nil {
		return err
	}
	list := saved.listPtr(kind)
	next := slices.Clone(*list)
	for _, names := range entries {
		next = slices.DeleteFunc(next, func(existing string) bool {
			return containsFold(names, existing)
		})
		if on {
			next = append(next, names[len(names)-1])
		}
	}
	*list = next
	if err := write(saved); err != nil {
		return err
	}
	s.hosts, s.bastions, s.tunnels, s.snippets = saved.hosts, saved.bastions, saved.tunnels, saved.snippets
	return nil
}

// SetSnippet marks or unmarks a snippet identified by (list, name).
// It re-reads the file first so changes from other windows are preserved.
func (s *Store) SetSnippet(list, name string, on bool) error {
	if name == "" {
		return nil
	}
	saved, err := Open(s.path)
	if err != nil {
		return err
	}
	next := slices.DeleteFunc(slices.Clone(saved.snippets), func(sn Snippet) bool {
		return strings.EqualFold(sn.List, list) && strings.EqualFold(sn.Name, name)
	})
	if on {
		next = append(next, Snippet{Name: name, List: list})
	}
	saved.snippets = next
	if err := write(saved); err != nil {
		return err
	}
	s.hosts, s.bastions, s.tunnels, s.snippets = saved.hosts, saved.bastions, saved.tunnels, saved.snippets
	return nil
}

func containsFold(list []string, s string) bool {
	return slices.ContainsFunc(list, func(o string) bool { return strings.EqualFold(o, s) })
}

func write(s *Store) error {
	data, err := json.MarshalIndent(file{
		Version:  version,
		Hosts:    s.hosts,
		Bastions: s.bastions,
		Tunnels:  s.tunnels,
		Snippets: s.snippets,
	}, "", "  ")
	if err != nil {
		return err
	}
	return xdg.WriteFile(s.path, append(data, '\n'))
}
