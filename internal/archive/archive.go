// Package archive keeps hosts that the user has taken out of the SSH config, with
// everything about them, and what the user wants to keep despite a suggestion. It is one
// readable file that ssh does not read.
package archive

import (
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

// Host is an archived host.
type Host struct {
	Name     string    `yaml:"name"`
	Aliases  []string  `yaml:"aliases,omitempty"`
	Archived time.Time `yaml:"archived"`
	Config   string    `yaml:"config"` // the SSH config that it comes from

	// What ssh used for it at that time.
	Address string `yaml:"address"`
	User    string `yaml:"user,omitempty"`
	Port    string `yaml:"port,omitempty"`
	Jump    string `yaml:"jump,omitempty"`

	Tags    []string `yaml:"tags,omitempty"`
	Entries []Entry  `yaml:"entries"`
}

// Entry is a part of the SSH config as it was.
type Entry struct {
	File string `yaml:"file"`
	Text string `yaml:"text"`
	// The headers of the entries around it, to find the place again.
	Before string `yaml:"before,omitempty"` // it stood before this one
	After  string `yaml:"after,omitempty"`
}

// Names returns Name and all aliases.
func (h Host) Names() []string { return append([]string{h.Name}, h.Aliases...) }

// ID tells archived hosts apart, also if one was archived twice.
func (h Host) ID() string {
	return strings.ToLower(h.Name) + " " + h.Config + " " + h.Archived.UTC().Format(time.RFC3339)
}

type file struct {
	Version int    `yaml:"version"`
	Hosts   []Host `yaml:"hosts,omitempty"`
	Keep    Keep   `yaml:"keep,omitempty"`
}

// Keep is what ssc does not suggest any more, by the names of the hosts.
type Keep struct {
	Hosts []string   `yaml:"hosts,omitempty"`
	Pairs [][]string `yaml:"pairs,flow,omitempty"`
}

const (
	version = 1
	title   = "# Hosts that you have archived in ssc. ssh does not read this file.\n"
)

// Store is the file as it was read.
type Store struct {
	path   string
	data   []byte
	exists bool
	file   file
}

// DefaultPath returns the archive of the current user.
func DefaultPath() (string, error) {
	dir, err := xdg.Data()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "archive.yaml"), nil
}

// Open reads the archive. A missing file is an empty one.
func Open(path string) (*Store, error) {
	s := &Store{path: path, file: file{Version: version}}
	data, err := xdg.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	s.data, s.exists, s.file = data, true, file{}
	if _, err := yamlfile.Decode(data, &s.file); err != nil {
		return nil, errors.New(i18n.Tf("%s: %v", path, err))
	}
	if s.file.Version != version {
		return nil, errors.New(i18n.Tf("%s: version %d is not supported", path, s.file.Version))
	}
	return s, nil
}

// Path is where the file is.
func (s *Store) Path() string { return s.path }

// Content returns the file as it was read, and whether there is one.
func (s *Store) Content() (data []byte, exists bool) { return s.data, s.exists }

// Hosts returns what was archived from an SSH config.
func (s *Store) Hosts(config string) []Host {
	return slices.DeleteFunc(slices.Clone(s.file.Hosts), func(h Host) bool { return h.Config != Key(config) })
}

// Key is how the archive names an SSH config.
func Key(config string) string {
	if abs, err := filepath.Abs(config); err == nil {
		return abs
	}
	return config
}

// With returns the content of the file with more hosts.
func (s *Store) With(hosts []Host) ([]byte, error) {
	next := s.file
	next.Hosts = slices.Concat(next.Hosts, hosts)
	return encode(next)
}

// Without returns the content of the file without some hosts.
func (s *Store) Without(hosts []Host) ([]byte, error) {
	next := s.file
	next.Hosts = slices.DeleteFunc(slices.Clone(next.Hosts), func(h Host) bool {
		return slices.ContainsFunc(hosts, func(o Host) bool { return o.ID() == h.ID() })
	})
	return encode(next)
}

// Remove deletes hosts for good.
func (s *Store) Remove(hosts []Host) error {
	return s.change(func(now *Store) ([]byte, error) { return now.Without(hosts) })
}

// Uses reports whether an archived host has a tag.
func (s *Store) Uses(tag string) bool {
	return slices.ContainsFunc(s.file.Hosts, func(h Host) bool { return has(h.Tags, tag) })
}

// ChangeTags changes the tags of all archived hosts.
func (s *Store) ChangeTags(change func([]string) ([]string, error)) error {
	return s.change(func(now *Store) ([]byte, error) {
		next := now.file
		next.Hosts = slices.Clone(next.Hosts)
		for i := range next.Hosts {
			list, err := change(next.Hosts[i].Tags)
			if err != nil {
				return nil, err
			}
			next.Hosts[i].Tags = list
		}
		return encode(next)
	})
}

// change works on the newest state, which another window may have saved.
func (s *Store) change(do func(now *Store) ([]byte, error)) error {
	now, err := Open(s.path)
	if err != nil {
		return err
	}
	data, err := do(now)
	if err != nil {
		return err
	}
	if err := xdg.WriteFile(s.path, data); err != nil {
		return err
	}
	fresh, err := Open(s.path)
	if err == nil {
		*s = *fresh
	}
	return err
}

// encode checks that nothing gets lost: the entries exist nowhere else.
func encode(f file) ([]byte, error) {
	data, err := yamlfile.Encode(f)
	if err != nil {
		return nil, err
	}
	var again file
	if _, err := yamlfile.Decode(data, &again); err != nil {
		return nil, err
	}
	same := len(again.Hosts) == len(f.Hosts)
	for i := 0; same && i < len(f.Hosts); i++ {
		a, b := again.Hosts[i], f.Hosts[i]
		same = a.Archived.Equal(b.Archived)
		a.Archived = b.Archived
		for _, h := range []*Host{&a, &b} { // the file does not tell empty ones from none
			h.Aliases, h.Tags, h.Entries = append([]string{}, h.Aliases...), append([]string{}, h.Tags...), append([]Entry{}, h.Entries...)
		}
		same = same && reflect.DeepEqual(a, b)
	}
	if !same {
		return nil, errors.New(i18n.T("The entry has characters that the archive cannot keep."))
	}
	return append([]byte(title), data...), nil
}

// Kept reports whether a host stays without another suggestion.
func (s *Store) Kept(names []string) bool {
	return slices.ContainsFunc(s.file.Keep.Hosts, func(n string) bool { return has(names, n) })
}

// KeptPair reports whether two hosts stay although they look like the same one.
func (s *Store) KeptPair(a, b []string) bool {
	return slices.ContainsFunc(s.file.Keep.Pairs, func(p []string) bool { return isPair(p, a, b) })
}

func isPair(p, a, b []string) bool {
	return len(p) == 2 && (has(a, p[0]) && has(b, p[1]) || has(a, p[1]) && has(b, p[0]))
}

func has(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}

// Pair is a host, or two of them that look like the same one, each with all names.
type Pair struct{ A, B []string }

// SetKept remembers what stays, or suggests it again.
func (s *Store) SetKept(list []Pair, keep bool) error {
	return s.change(func(now *Store) ([]byte, error) {
		next := now.file
		k := Keep{Hosts: slices.Clone(next.Keep.Hosts), Pairs: slices.Clone(next.Keep.Pairs)}
		for _, p := range list {
			if len(p.B) == 0 {
				k.Hosts = slices.DeleteFunc(k.Hosts, func(n string) bool { return has(p.A, n) })
				if keep {
					k.Hosts = append(k.Hosts, p.A[0])
				}
				continue
			}
			k.Pairs = slices.DeleteFunc(k.Pairs, func(o []string) bool { return isPair(o, p.A, p.B) })
			if keep {
				k.Pairs = append(k.Pairs, []string{p.A[0], p.B[0]})
			}
		}
		next.Keep = k
		return encode(next)
	})
}
