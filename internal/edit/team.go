package edit

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// Lists plans the files with the hosts from the shared lists, by name. All others
// that ssc once wrote for lists go away.
func (e Editor) Lists(files map[string]string) (*Plan, error) {
	some := e.Survey.Config.IncludedFile(sshconfig.ListFile(1, "file", "x"))
	if some == "" {
		return nil, ErrNoInclude
	}
	folder := filepath.Dir(some)
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	names := slices.Collect(maps.Keys(files))
	for _, entry := range entries {
		if _, wanted := files[entry.Name()]; !wanted && !entry.IsDir() && sshconfig.IsListFile(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	p := &Plan{Wide: true} // lists can have patterns
	for _, name := range names {
		text, wanted := files[name]
		c := FileChange{Path: filepath.Join(folder, name), after: []byte(text), remove: !wanted}
		c.before, err = xdg.ReadFile(c.Path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if c.remove {
			p.Preview += i18n.Tf("%s goes away.", name) + "\n"
		}
		if c.exists = err == nil; c.remove || !c.exists || !bytes.Equal(c.before, c.after) {
			p.Changes = append(p.Changes, c)
		}
	}
	return p, nil
}

// Own returns a function that reports whether the user's config has a name, apart
// from the shared lists.
func (e Editor) Own() func(name string) bool {
	names := map[string]bool{}
	for _, b := range e.Survey.Config.Blocks {
		if b.Match || sshconfig.IsListFile(b.File) {
			continue
		}
		for _, n := range namesOf(b) {
			names[strings.ToLower(n)] = true
		}
	}
	return func(name string) bool { return names[strings.ToLower(name)] }
}
