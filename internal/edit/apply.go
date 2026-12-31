// Package edit changes the SSH config. It touches only the lines in question,
// keeps a backup, and takes a change back if ssh does not like the result.
package edit

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// Files that ssc creates. ssh takes the first value it finds and reads the files
// in alphabetical order: hosts come first, and patterns never win over others.
const (
	BastionFile = sshconfig.BastionFile
	HostFile    = "00-ssc-hosts.conf"
	TunnelFile  = "00-ssc-tunnels.conf"
	PatternFile = "zz-ssc-patterns.conf"
)

const (
	backupFolder = "config.backup"
	keepBackups  = 20
)

var (
	// ErrChanged means that a file is no longer as ssc has read it.
	ErrChanged = i18n.Error("the file has changed in the meantime")
	// ErrNoInclude means that ssh would not read a new file of ssc.
	ErrNoInclude = i18n.Error("no Include covers a folder for new files")
)

// Editor changes the config of a survey.
type Editor struct {
	Survey   *sshconfig.Survey // nil if there is no config yet
	Path     string            // the main file
	Resolver sshconfig.Resolver
}

// Plan is a change that has not been made yet.
type Plan struct {
	Preview   string // the block after the change, empty if it goes away
	Syntax    bool   // the preview is SSH config and not a text
	Note      string // something to know before saving
	Inherited sshconfig.Settings
	Changes   []FileChange
	Names     []string // hosts that may get other settings
	Wide      bool     // any host may get other settings
	ShowDiff  bool     // show a line-by-line diff of each changed file instead of only the new blocks

	first, last int // the lines of a changed block, 0 for a new one
}

// FileChange is the new content of one file.
type FileChange struct {
	Path   string
	before []byte
	exists bool
	after  []byte
	remove bool
	data   bool // a file of ssc and not of ssh, so it gets no backup
}

// DataChange is the new content of a file of ssc's own that belongs to a change of the SSH
// config. Both are saved, or none of them.
func DataChange(path string, before []byte, exists bool, after []byte) FileChange {
	return FileChange{Path: path, before: before, exists: exists, after: after, data: true}
}

// Result tells what a change did.
type Result struct {
	Survey  *sshconfig.Survey
	Changed []string // other hosts with new settings
	Backups []string
}

// open reads a file for a change and refuses those that ssc must not touch.
func (e Editor) open(ctx context.Context, path string) (FileChange, *text, error) {
	c := FileChange{Path: path}
	data, err := xdg.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return c, &text{}, nil
	case err != nil:
		return c, nil, err
	}
	if err := e.Editable(ctx, path); err != nil {
		return c, nil, err
	}
	c.before, c.exists = data, true
	return c, parseText(data), nil
}

// Editable tells why ssc must not change a file.
func (e Editor) Editable(ctx context.Context, path string) error {
	folder, err := filepath.Abs(filepath.Dir(e.Path))
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(folder, abs); err != nil || !filepath.IsLocal(rel) {
		return errors.New(i18n.Tf("%s is outside of %s, ssc does not change it", path, folder))
	}
	if sshconfig.IsListFile(abs) {
		return errors.New(i18n.T("This comes from a list, please change it there."))
	}
	if managed(ctx, abs) {
		return errors.New(i18n.Tf("chezmoi manages %s, please change it there", path))
	}
	return nil
}

// managed asks chezmoi whether it would overwrite a file. It does not do that
// with a "create_" file, which it only creates once.
func managed(ctx context.Context, path string) bool {
	program, err := exec.LookPath("chezmoi")
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, program, "source-path", "--", path).Output() //nolint:gosec // no shell
	if err != nil {
		var exit *exec.ExitError
		// chezmoi fails for files it does not know. If it did not even finish,
		// better leave the file alone.
		return !errors.As(err, &exit) || ctx.Err() != nil
	}
	return !strings.HasPrefix(filepath.Base(strings.TrimSpace(string(out))), "create_")
}

// Apply makes the change. If ssh then reports an error, or a host changes that
// has nothing to do with it, all files get their old content back.
func (e Editor) Apply(ctx context.Context, p *Plan) (*Result, error) {
	for _, c := range p.Changes {
		if data, err := xdg.ReadFile(c.Path); c.exists && (err != nil || !bytes.Equal(data, c.before)) ||
			!c.exists && !errors.Is(err, fs.ErrNotExist) {
			return nil, errors.New(i18n.Tf("%s has changed in the meantime, press r to read it again", c.Path))
		}
	}
	res := &Result{}
	now := time.Now() // the same for all files, so that they come back together
	for _, c := range p.Changes {
		if c.data {
			continue
		}
		backup, err := e.backup(c, now)
		if err != nil {
			return nil, errors.New(i18n.Tf("no backup possible, nothing was changed: %v", err))
		}
		if c.exists {
			res.Backups = append(res.Backups, backup)
		}
	}
	for i, c := range p.Changes {
		if err := c.apply(); err != nil {
			return nil, errors.Join(err, undo(p.Changes[:i]))
		}
	}
	if p.onlyData() {
		res.Survey = e.Survey
		return res, nil
	}
	after, err := sshconfig.Take(ctx, e.Path, e.Resolver)
	if err == nil {
		res.Survey = after
		res.Changed, err = e.compare(p, after)
	}
	if err != nil {
		if failed := undo(p.Changes); failed != nil {
			return nil, errors.Join(err, failed)
		}
		return nil, errors.New(i18n.Tf("Nothing was changed. %v", err))
	}
	return res, nil
}

// compare finds hosts that the change broke or changed.
func (e Editor) compare(p *Plan, after *sshconfig.Survey) ([]string, error) {
	loops := func(s *sshconfig.Survey) (out []string) {
		if s == nil {
			return nil
		}
		for _, problem := range s.Problems {
			if problem.Kind == sshconfig.JumpLoop {
				out = append(out, problem.Subject)
			}
		}
		return out
	}
	known := loops(e.Survey)
	for _, l := range loops(after) {
		if !slices.Contains(known, l) {
			return nil, errors.New(i18n.Tf("The jump host %s would lead back to itself.", l))
		}
	}
	before := map[string]sshconfig.Settings{}
	if e.Survey != nil {
		for i, h := range e.Survey.Hosts {
			before[h.Name] = e.Survey.Settings[i]
		}
	}
	var changed []string
	for i, h := range after.Hosts {
		now := after.Settings[i]
		old, ok := before[h.Name]
		if now.Err != nil && (!ok || old.Err == nil) {
			return nil, errors.New(i18n.Tf("ssh cannot use %q: %s", h.Name, now.Err.Error()))
		}
		if ok && old.Err == nil && !slices.Contains(p.Names, h.Name) && !reflect.DeepEqual(old, now) {
			changed = append(changed, h.Name)
		}
	}
	if len(changed) > 0 && !p.Wide {
		return nil, errors.New(i18n.Tf("Other hosts would change as well: %s", strings.Join(changed, ", ")))
	}
	return changed, nil
}

// backup copies a file to config.backup, which no usual Include covers. A file that
// does not exist yet leaves an empty one.
func (e Editor) backup(c FileChange, at time.Time) (string, error) {
	folder := filepath.Dir(e.Path)
	rel, err := filepath.Rel(folder, c.Path)
	if err != nil {
		return "", err
	}
	folder = filepath.Join(folder, backupFolder)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	name := flatName(rel) + "."
	path := filepath.Join(folder, name+at.Format(stampFormat))
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // in the user's SSH folder
	if err != nil {
		return "", err
	}
	_, err = f.Write(c.before)
	if err := errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	prune(folder, name)
	return path, nil
}

// prune keeps the newest backups of a file. Only names with a time stamp of ssc
// are ever deleted.
func prune(folder, name string) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return
	}
	var own []string
	for _, entry := range entries {
		stamp, ok := strings.CutPrefix(entry.Name(), name)
		if _, err := time.Parse(stampFormat, stamp); ok && err == nil {
			own = append(own, entry.Name())
		}
	}
	slices.SortFunc(own, func(a, b string) int { return cmp.Compare(b, a) })
	for _, old := range own[min(len(own), keepBackups):] {
		_ = os.Remove(filepath.Join(folder, old))
	}
}

func (c FileChange) apply() error {
	if c.remove {
		return xdg.Remove(c.Path)
	}
	return xdg.WriteFile(c.Path, c.after)
}

// undo brings the old content back. The check before takes a while with many
// hosts, so a file that somebody else has saved since then stays as it is.
func undo(changes []FileChange) error {
	var errs []error
	for _, c := range changes {
		now, err := xdg.ReadFile(c.Path)
		gone := errors.Is(err, fs.ErrNotExist)
		switch {
		case err != nil && !gone:
			errs = append(errs, err)
		case gone != c.remove || !gone && !bytes.Equal(now, c.after):
			errs = append(errs, errors.New(i18n.Tf("%s was changed by somebody else during the check, so ssc has not restored it. Please look at it.", c.Path)))
		case c.exists:
			errs = append(errs, xdg.WriteFile(c.Path, c.before))
		default:
			errs = append(errs, xdg.Remove(c.Path))
		}
	}
	return errors.Join(errs...)
}

// Unmanaged fails if chezmoi writes a file.
func (e Editor) Unmanaged(ctx context.Context, path string) error {
	if managed(ctx, path) {
		return errors.New(i18n.Tf("chezmoi manages %s, please change it there", path))
	}
	return nil
}

// Rewrite changes a file that is not part of the config, such as known_hosts, and
// keeps a backup. It may be in another folder than the config.
func (e Editor) Rewrite(ctx context.Context, path string, before, after []byte) error {
	if err := e.Unmanaged(ctx, path); err != nil {
		return err
	}
	if now, err := xdg.ReadFile(path); err != nil || !bytes.Equal(now, before) {
		return errors.New(i18n.Tf("%s has changed in the meantime, press r to read it again", path))
	}
	if rel, err := filepath.Rel(filepath.Dir(e.Path), path); err != nil || !filepath.IsLocal(rel) {
		e.Path = path // so that the backup is beside the file
	}
	if _, err := e.backup(FileChange{Path: path, before: before}, time.Now()); err != nil {
		return errors.New(i18n.Tf("no backup possible, nothing was changed: %v", err))
	}
	return xdg.WriteFile(path, after)
}
