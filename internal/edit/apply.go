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
	ErrChanged = errors.New("the file has changed in the meantime")
	// ErrNoInclude means that ssh would not read a new file of ssc.
	ErrNoInclude = errors.New("no Include covers a folder for new files")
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
	Note      string // something to know before saving
	Inherited sshconfig.Settings
	Changes   []FileChange
	Names     []string // hosts that may get other settings
	Wide      bool     // any host may get other settings
}

// FileChange is the new content of one file.
type FileChange struct {
	Path   string
	before []byte
	exists bool
	after  []byte
	remove bool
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
	data, err := os.ReadFile(path) //nolint:gosec // a file of the user's SSH config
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
	if sshconfig.IsTeamFile(abs) {
		return errors.New(i18n.T("This comes from a team list, please change it there."))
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
		if data, err := os.ReadFile(c.Path); c.exists && (err != nil || !bytes.Equal(data, c.before)) ||
			!c.exists && !errors.Is(err, fs.ErrNotExist) {
			return nil, errors.New(i18n.Tf("%s has changed in the meantime, press r to read it again", c.Path))
		}
	}
	res := &Result{}
	for _, c := range p.Changes {
		if !c.exists {
			continue
		}
		backup, err := e.backup(c)
		if err != nil {
			return nil, errors.New(i18n.Tf("no backup possible, nothing was changed: %v", err))
		}
		res.Backups = append(res.Backups, backup)
	}
	for i, c := range p.Changes {
		if err := c.apply(); err != nil {
			return nil, errors.Join(err, undo(p.Changes[:i]))
		}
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

// backup copies a file to config.backup, which no usual Include covers.
func (e Editor) backup(c FileChange) (string, error) {
	folder := filepath.Dir(e.Path)
	rel, err := filepath.Rel(folder, c.Path)
	if err != nil {
		return "", err
	}
	folder = filepath.Join(folder, backupFolder)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	name := strings.ReplaceAll(filepath.ToSlash(rel), "/", "_") + "."
	path := filepath.Join(folder, name+time.Now().Format("20060102-150405.000000"))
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
		if _, err := time.Parse("20060102-150405.000000", stamp); ok && err == nil {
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
		return os.Remove(c.Path)
	}
	return write(c.Path, c.after)
}

func undo(changes []FileChange) error {
	var errs []error
	for _, c := range changes {
		if c.exists {
			errs = append(errs, write(c.Path, c.before))
		} else {
			errs = append(errs, os.Remove(c.Path))
		}
	}
	return errors.Join(errs...)
}

// write replaces a file in one step and keeps its permissions.
func write(path string, data []byte) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	mode := fs.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	folder := filepath.Dir(path)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	// The name starts with a dot, so that no Include reads the unfinished file.
	tmp, err := os.CreateTemp(folder, ".ssc-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Close(), os.Chmod(tmp.Name(), mode)); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
