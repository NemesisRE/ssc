// Package snippets keeps the user's own snippets in a file of its own. The file has the
// format of a shared list, so that somebody can copy a snippet from one to the other.
package snippets

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
)

const title = "# Your own snippets for ssc: commands that you can run on several hosts.\nversion: 1\n"

// Store is the file as it was read.
type Store struct {
	path string
	list []hostlist.Snippet
}

// DefaultPath returns the file of the current user.
func DefaultPath() (string, error) {
	dir, err := xdg.Data()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "snippets.yaml"), nil
}

// Open reads the file. A missing one has no snippets.
func Open(path string) (*Store, error) {
	_, list, err := read(path)
	if err != nil {
		return nil, err
	}
	return &Store{path: path, list: list}, nil
}

func read(path string) ([]byte, []hostlist.Snippet, error) {
	data, err := xdg.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(data) == 0 {
		return []byte(title), nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	l, err := hostlist.Parse(data)
	if err != nil {
		return nil, nil, err
	}
	if len(l.JumpHosts)+len(l.Hosts)+len(l.Tunnels) > 0 {
		return nil, nil, errors.New(i18n.Tf("%s can only have snippets", path))
	}
	return data, l.Snippets, nil
}

// All returns the snippets in the order of the file.
func (s *Store) All() []hostlist.Snippet { return s.list }

// List is the content in the form that a change is checked against.
func (s *Store) List() hostlist.List { return hostlist.List{Version: 1, Snippets: s.list} }

// Change saves a change on top of what another window may have saved. Comments and the
// order stay.
func (s *Store) Change(c hostlist.SnippetChange) error {
	data, _, err := read(s.path)
	if err != nil {
		return err
	}
	if data, err = c.Apply(data); err != nil {
		return err
	}
	if err := xdg.WriteFile(s.path, data); err != nil {
		return err
	}
	now, err := hostlist.Parse(data)
	s.list = now.Snippets
	return err
}
