// Package transfer looks into folders here and on hosts, and copies files between them with
// scp or rsync. Nothing can ask a question: what needs an answer fails instead of waiting.
package transfer

import (
	"cmp"
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/natural"
)

// Entry is a file or a folder. A link counts as what it leads to, as for scp.
type Entry struct {
	Name string
	Dir  bool
	Size int64
	Time time.Time
	Mode fs.FileMode
	Link bool
}

// Same reports whether rsync would leave a file as it is.
func (e Entry) Same(o Entry) bool {
	return !e.Dir && !o.Dir && e.Size == o.Size && e.Time.Unix() == o.Time.Unix()
}

// Place is where files are: this computer or a host.
type Place interface {
	// List returns what is in a folder, folders first.
	List(ctx context.Context, dir string) ([]Entry, error)
	// Home is where somebody starts.
	Home(ctx context.Context) (string, error)
	Join(dir, name string) string
	// Up returns the folder above, or "" if there is none.
	Up(dir string) string
	// Read returns the content of a file, but not more than some bytes of it.
	Read(ctx context.Context, name string, most int64) (data []byte, e Entry, more bool, err error)
	// Writable returns an error if a file cannot be changed. It changes nothing.
	Writable(ctx context.Context, name string) error
	// Write replaces the content of a file, if it is still what it was before.
	Write(ctx context.Context, name string, before, after []byte) error
}

// Local is this computer.
type Local struct{}

// List returns what is in a folder, folders first.
func (Local) List(_ context.Context, dir string) ([]Entry, error) {
	list, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, d := range list {
		info, err := os.Stat(filepath.Join(dir, d.Name()))
		if err != nil { // a link to nowhere
			if info, err = d.Info(); err != nil {
				continue
			}
		}
		e := entry(d.Name(), info)
		e.Link = d.Type()&os.ModeSymlink != 0
		out = append(out, e)
	}
	sortEntries(out)
	return out, nil
}

// Home is the folder in which ssc was started.
func (Local) Home(context.Context) (string, error) { return os.Getwd() }

// Join adds a name to a folder.
func (Local) Join(dir, name string) string { return filepath.Join(dir, name) }

// Up returns the folder above, or "" if there is none.
func (Local) Up(dir string) string {
	if up := filepath.Dir(dir); up != dir {
		return up
	}
	return ""
}

func upRemote(dir string) string {
	if up := path.Dir(dir); up != dir && dir != "" {
		return up
	}
	return ""
}

func entry(name string, info fs.FileInfo) Entry {
	return Entry{Name: name, Dir: info.IsDir(), Size: info.Size(), Time: info.ModTime(), Mode: info.Mode()}
}

// sortEntries puts folders first, and what is hidden behind the others.
func sortEntries(list []Entry) {
	rank := func(e Entry) int {
		n := 0
		if !e.Dir {
			n += 2
		}
		if strings.HasPrefix(e.Name, ".") {
			n++
		}
		return n
	}
	slices.SortFunc(list, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), natural.Compare(a.Name, b.Name))
	})
}
