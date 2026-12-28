package edit

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Manual is a change that the user makes in an editor.
type Manual struct {
	Path    string
	Command []string // the program with its arguments
	Managed bool     // chezmoi opens its source and writes the file

	before []byte
	backup string
}

// Manually prepares to open a file at a line, counted from 1, and makes a backup.
func (e Editor) Manually(ctx context.Context, path string, line int) (*Manual, error) {
	if sshconfig.IsListFile(path) {
		return nil, errors.New(i18n.T("This comes from a list, please change it there."))
	}
	m := &Manual{Path: path, Managed: managed(ctx, path)}
	var err error
	if m.Managed {
		// What the user writes into the file itself would be lost with the next apply.
		m.Command = []string{"chezmoi", "edit", "--apply", "--", path}
	} else if m.Command, err = editorCommand(os.Getenv, exec.LookPath, path, line); err != nil {
		return nil, err
	}
	if m.before, err = os.ReadFile(path); err != nil { //nolint:gosec // a file of the user's SSH config
		return nil, err
	}
	if m.backup, err = e.backup(FileChange{Path: path, before: m.before}, time.Now()); err != nil {
		return nil, errors.New(i18n.Tf("no backup possible, nothing was changed: %v", err))
	}
	return m, nil
}

// Changed reports whether the file is another one than before. If not, the backup
// goes away, so that looking at a file does not push real backups out.
func (m *Manual) Changed() bool {
	now, err := os.ReadFile(m.Path)
	if err != nil || !bytes.Equal(now, m.before) {
		return true
	}
	if m.backup != "" {
		_ = os.Remove(m.backup)
		m.backup = ""
	}
	return false
}

// Check reads the config after the editor. The error says what ssh cannot use now,
// the result has the new survey even then, if there is one.
func (e Editor) Check(ctx context.Context, m *Manual) (*Result, error) {
	after, err := sshconfig.Take(ctx, e.Path, e.Resolver)
	if err != nil {
		return nil, err
	}
	res := &Result{Survey: after}
	if m.backup != "" {
		res.Backups = []string{m.backup}
	}
	if len(after.Hosts) == 0 { // nobody has asked ssh yet
		if set := e.Resolver.Resolve(ctx, "ssc-test"); set.Err != nil {
			return res, set.Err
		}
	}
	res.Changed, err = e.compare(&Plan{Wide: true}, after)
	return res, err
}

// Undo brings back what was there before the editor.
func (m *Manual) Undo() error {
	now, err := os.ReadFile(m.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return undo([]FileChange{{Path: m.Path, before: m.before, exists: true, after: now, remove: err != nil}})
}

// editorCommand returns the user's editor with a file, at the right line if the
// editor is a known one.
func editorCommand(env func(string) string, find func(string) (string, error), path string, line int) ([]string, error) {
	var command []string
	for _, name := range []string{"VISUAL", "EDITOR"} {
		text := strings.TrimSpace(env(name))
		if text == "" {
			continue
		}
		// A path with spaces, as is common on Windows, or a program with arguments.
		if _, err := find(text); err == nil {
			command = []string{text}
		} else if command = splitCommand(text); len(command) == 0 {
			continue
		}
		if _, err := find(command[0]); err != nil {
			return nil, errors.New(i18n.Tf("The editor %q from $%s cannot be found.", command[0], name))
		}
		break
	}
	if command == nil {
		usual := []string{"editor", "nano", "vim", "vi"}
		if runtime.GOOS == "windows" {
			usual = []string{"edit", "notepad"}
		}
		at := slices.IndexFunc(usual, func(p string) bool { _, err := find(p); return err == nil })
		if at < 0 {
			return nil, errors.New(i18n.T("No editor found, please set $EDITOR."))
		}
		command = []string{usual[at]}
	}
	program := strings.ToLower(filepath.Base(filepath.ToSlash(command[0])))
	program = program[strings.LastIndex(program, `\`)+1:]
	for _, end := range []string{".exe", ".cmd", ".bat"} {
		program = strings.TrimSuffix(program, end)
	}
	n := strconv.Itoa(max(1, line))
	// These return at once and leave the window open, unless they are told to wait.
	wait := func(long string, all ...string) {
		if !slices.ContainsFunc(command[1:], func(a string) bool { return slices.Contains(append(all, long), a) }) {
			command = append(command, long)
		}
	}
	switch program {
	case "vi", "vim", "nvim", "view", "nano", "pico", "emacs", "emacsclient", "micro", "kak", "joe", "jed", "ne", "mg", "editor", "sensible-editor":
		return append(command, "+"+n, path), nil
	case "gvim", "mvim":
		wait("-f", "--nofork")
		return append(command, "+"+n, path), nil
	case "code", "code-insiders", "codium", "vscodium", "cursor", "windsurf":
		wait("--wait", "-w")
		return append(command, "--goto", path+":"+n), nil
	case "subl", "zed", "zeditor":
		wait("--wait", "-w")
		return append(command, path+":"+n), nil
	case "hx", "helix":
		return append(command, path+":"+n), nil
	case "kate":
		wait("--block", "-b")
		return append(command, "--line", n, path), nil
	case "notepad++":
		return append(command, "-multiInst", "-n"+n, path), nil
	}
	return append(command, path), nil
}

// splitCommand splits at spaces outside of quotes. A backslash is an ordinary
// character, because Windows has it in paths.
func splitCommand(text string) []string {
	var out []string
	var word strings.Builder
	var quote rune
	open := false
	for _, r := range text {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			quote, open = r, true
		case r == ' ' || r == '\t':
			if open {
				out = append(out, word.String())
				word.Reset()
			}
			open = false
		default:
			word.WriteRune(r)
			open = true
		}
	}
	if open {
		out = append(out, word.String())
	}
	return out
}
