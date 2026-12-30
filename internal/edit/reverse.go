package edit

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"slices"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// ErrNoReverse means that a change is in files that belong to shared lists.
var ErrNoReverse = i18n.Error("This comes from a list, please change it there.")

// Reverse plans to take changes back that have been made, the last one first. It refuses
// if a file is no longer as the changes have left it. The reverse of a reverse makes the
// changes again.
func (e Editor) Reverse(ctx context.Context, changes []FileChange, names []string) (*Plan, error) {
	p := &Plan{Wide: true, Syntax: true, Names: names}
	for _, c := range slices.Backward(changes) {
		if !c.data {
			if sshconfig.IsListFile(c.Path) {
				return nil, ErrNoReverse
			}
			if err := e.Editable(ctx, c.Path); err != nil {
				return nil, err
			}
		}
		now, err := xdg.ReadFile(c.Path)
		gone := errors.Is(err, fs.ErrNotExist)
		if err != nil && !gone {
			return nil, err
		}
		if gone != c.remove || !gone && !bytes.Equal(now, c.after) {
			return nil, errors.New(i18n.Tf("%s has changed since then, so ssc leaves it alone.", c.Path))
		}
		p.Changes = append(p.Changes, FileChange{
			Path: c.Path, before: c.after, exists: !c.remove, after: c.before, remove: !c.exists, data: c.data,
		})
	}
	return p, nil
}

// OfList reports whether the change is in a file that shared lists write.
func (c FileChange) OfList() bool { return sshconfig.IsListFile(c.Path) }

// Change is what the user has done in the editor.
func (m *Manual) Change() (FileChange, error) {
	now, err := xdg.ReadFile(m.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return FileChange{}, err
	}
	return FileChange{Path: m.Path, before: m.before, exists: true, after: now, remove: err != nil}, nil
}

// onlyData reports whether a change leaves the SSH config alone, so that ssh has nothing
// to say about it.
func (p *Plan) onlyData() bool {
	return len(p.Changes) > 0 && !slices.ContainsFunc(p.Changes, func(c FileChange) bool { return !c.data })
}
