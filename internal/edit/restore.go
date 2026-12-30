package edit

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// stampFormat is the end of the name of a backup.
const stampFormat = "20060102-150405.000000"

// Backup is what the files of one change were before it.
type Backup struct {
	Time  time.Time
	Files []BackupFile
}

// BackupFile is the old version of one file.
type BackupFile struct {
	Path string // where it belongs
	File string // where the backup is
}

// Backups returns all old versions that differ from the files as they are now, the
// newest first.
func (e Editor) Backups() ([]Backup, error) {
	folder := filepath.Join(filepath.Dir(e.Path), backupFolder)
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	byTime := map[time.Time][]BackupFile{}
	now := map[string][]byte{} // no file and an empty one are the same here
	for _, entry := range entries {
		name, at, ok := splitBackup(entry.Name())
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		b := BackupFile{Path: e.origin(name), File: filepath.Join(folder, entry.Name())}
		if sshconfig.IsListFile(b.Path) {
			continue
		}
		old, err := xdg.ReadFile(b.File)
		if err != nil {
			continue
		}
		if _, ok := now[b.Path]; !ok {
			now[b.Path], _ = xdg.ReadFile(b.Path)
		}
		if !bytes.Equal(old, now[b.Path]) {
			byTime[at] = append(byTime[at], b)
		}
	}
	var out []Backup
	for at, files := range byTime {
		out = append(out, Backup{Time: at, Files: files})
	}
	slices.SortFunc(out, func(a, b Backup) int { return b.Time.Compare(a.Time) })
	return out, nil
}

// splitBackup takes the time stamp off the name of a backup.
func splitBackup(name string) (file string, at time.Time, ok bool) {
	cut := len(name) - len(stampFormat) - 1
	if cut < 1 || name[cut] != '.' {
		return "", at, false
	}
	at, err := time.ParseInLocation(stampFormat, name[cut+1:], time.Local)
	return name[:cut], at, err == nil
}

// origin finds the file of a backup. The names of its folders end with "_" there,
// which file names can also contain, so only folders that the config uses count.
func (e Editor) origin(name string) string {
	root := filepath.Dir(e.Path)
	folders := []string{"config.d"}
	if e.Survey != nil {
		for _, file := range e.Survey.Config.Files {
			if rel, err := filepath.Rel(root, filepath.Dir(file)); err == nil && filepath.IsLocal(rel) && rel != "." {
				folders = append(folders, rel)
			}
		}
	}
	slices.SortFunc(folders, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	for _, folder := range folders {
		if file, ok := strings.CutPrefix(name, flatName(folder)+"_"); ok && file != "" {
			return filepath.Join(root, folder, file)
		}
	}
	return filepath.Join(root, name)
}

func flatName(rel string) string {
	return strings.ReplaceAll(filepath.ToSlash(rel), "/", "_")
}

// Restore prepares to bring old versions back. The versions of now get a backup.
func (e Editor) Restore(ctx context.Context, files []BackupFile) (*Plan, error) {
	p := &Plan{Wide: true, Syntax: true}
	for _, b := range files {
		old, err := xdg.ReadFile(b.File)
		if err != nil {
			return nil, err
		}
		c, _, err := e.open(ctx, b.Path)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(old, c.before) {
			continue
		}
		c.after = old
		// A change that created the file has left an empty backup.
		c.remove = len(old) == 0 && filepath.Clean(b.Path) != filepath.Clean(e.Path)
		p.Changes = append(p.Changes, c)
	}
	if len(p.Changes) == 0 {
		return nil, errors.New(i18n.T("The files are already as in this backup."))
	}
	return p, nil
}

// DiffLine is a line that a change adds ('+'), removes ('-') or keeps (' ').
// Op 0 stands for lines that are left out.
type DiffLine struct {
	Op       byte
	Text     string
	Old, New int // the number of the line before and after, 0 where it does not exist
}

// diffContext is how many lines around a difference help to find the place.
const diffContext = 2

// Diff compares the file before and after the change.
func (c FileChange) Diff() []DiffLine {
	all := Compare(splitLines(c.before), splitLines(c.after))
	near := make([]bool, len(all))
	for i, l := range all {
		if l.Op != ' ' {
			for j := max(0, i-diffContext); j <= min(len(all)-1, i+diffContext); j++ {
				near[j] = true
			}
		}
	}
	var out []DiffLine
	for i, l := range all {
		switch {
		case near[i]:
			out = append(out, l)
		case i == 0 || near[i-1]:
			out = append(out, DiffLine{})
		}
	}
	return out
}

// BlockDiff compares a changed block before and after, with all of its lines. It is empty
// for a new block, and as long as nothing differs.
func (p *Plan) BlockDiff() []DiffLine {
	if p.first == 0 || len(p.Changes) != 1 {
		return nil
	}
	var out []DiffLine
	after, changed := 0, false
	for _, l := range Compare(splitLines(p.Changes[0].before), splitLines(p.Changes[0].after)) {
		after = max(after, l.New)
		at := after
		if l.Op == '-' {
			at++ // it was in front of the next line
			if after == p.last {
				at = after
			}
		}
		if at >= p.first && at <= p.last {
			out, changed = append(out, l), changed || l.Op != ' '
		}
	}
	if !changed {
		return nil
	}
	return out
}

func splitLines(data []byte) []string {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if text = strings.TrimSuffix(text, "\n"); text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// maxDiff limits the table for the comparison. Beyond, everything between the
// first and the last difference counts as changed.
const maxDiff = 4_000_000

// Compare finds what a change from a to b adds, removes and keeps. In between two lines that
// stay, those that go away come first.
func Compare(a, b []string) []DiffLine {
	out := compare(a, b)
	before, after := 0, 0
	for i := range out {
		if out[i].Op != '+' {
			before++
			out[i].Old = before
		}
		if out[i].Op != '-' {
			after++
			out[i].New = after
		}
	}
	return out
}

func compare(a, b []string) []DiffLine {
	var head, tail []DiffLine
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		head = append(head, DiffLine{Op: ' ', Text: a[0]})
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		tail = append(tail, DiffLine{Op: ' ', Text: a[len(a)-1]})
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	slices.Reverse(tail)
	out := head
	if len(a)*len(b) <= maxDiff {
		// same[i][j] is the length of the longest common part of a[i:] and b[j:].
		same := make([][]int, len(a)+1)
		for i := range same {
			same[i] = make([]int, len(b)+1)
		}
		for i, line := range slices.Backward(a) {
			for j := len(b) - 1; j >= 0; j-- {
				if line == b[j] {
					same[i][j] = same[i+1][j+1] + 1
				} else {
					same[i][j] = max(same[i+1][j], same[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < len(a) && j < len(b) {
			switch {
			case a[i] == b[j]:
				out = append(out, DiffLine{Op: ' ', Text: a[i]})
				i, j = i+1, j+1
			case same[i+1][j] >= same[i][j+1]:
				out = append(out, DiffLine{Op: '-', Text: a[i]})
				i++
			default:
				out = append(out, DiffLine{Op: '+', Text: b[j]})
				j++
			}
		}
		a, b = a[i:], b[j:]
	}
	for _, l := range a {
		out = append(out, DiffLine{Op: '-', Text: l})
	}
	for _, l := range b {
		out = append(out, DiffLine{Op: '+', Text: l})
	}
	return append(out, tail...)
}

// Removes reports whether the change deletes the file.
func (c FileChange) Removes() bool { return c.remove }
