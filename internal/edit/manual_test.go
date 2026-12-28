package edit

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestManually(t *testing.T) {
	e, file := setup(t)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "ssh") // any program that exists
	backups := func() int {
		list, _ := filepath.Glob(filepath.Join(filepath.Dir(e.Path), backupFolder, "*"))
		return len(list)
	}

	m, err := e.Manually(ctx, file, 3)
	if err != nil {
		t.Fatal(err)
	}
	if backups() != 1 || m.Changed() || backups() != 0 {
		t.Error("a file that stays the same needs no backup")
	}

	if m, err = e.Manually(ctx, file, 3); err != nil {
		t.Fatal(err)
	}
	put(t, file, strings.Replace(work, "User me", "User you", 1))
	if !m.Changed() || backups() != 1 {
		t.Error("the backup of a changed file must stay")
	}
	res, err := e.Check(ctx, m)
	if err != nil || len(res.Changed) == 0 || len(res.Backups) != 1 {
		t.Errorf("result %+v, %v", res, err)
	}

	put(t, file, strings.Replace(work, "User me", "Usr me", 1))
	if res, err = e.Check(ctx, m); err == nil || res == nil {
		t.Errorf("an error of ssh must show: %+v, %v", res, err)
	}
	if err := m.Undo(); err != nil || get(t, file) != work {
		t.Errorf("undo: %v", err)
	}

	list := filepath.Join(filepath.Dir(file), "zz-ssc-shared-01-file-x.conf")
	if !sshconfig.IsListFile(list) {
		t.Fatal("wrong name for this test")
	}
	put(t, list, "")
	if _, err := e.Manually(ctx, list, 1); err == nil {
		t.Error("the file of a list must not open")
	}
}

func TestEditorCommand(t *testing.T) {
	for _, c := range []struct{ visual, editor, want string }{
		{"", "vim", "vim|+7|/c"},
		{"nano", "vim", "nano|+7|/c"},
		{"  ", "/usr/bin/nvim -u NONE", "/usr/bin/nvim|-u|NONE|+7|/c"},
		{"code", "", "code|--wait|--goto|/c:7"},
		{"code -w", "", "code|-w|--goto|/c:7"},
		{"subl -n", "", "subl|-n|--wait|/c:7"},
		{"hx", "", "hx|/c:7"},
		{"gvim", "", "gvim|-f|+7|/c"},
		{`"C:\Program Files\Notepad++\notepad++.exe" -nosession`, "", `C:\Program Files\Notepad++\notepad++.exe|-nosession|-multiInst|-n7|/c`},
		{`C:\Program Files\Vim\vim.exe`, "", `C:\Program Files\Vim\vim.exe|+7|/c`},
		{"unknown --flag", "", "unknown|--flag|/c"},
	} {
		env := func(name string) string { return map[string]string{"VISUAL": c.visual, "EDITOR": c.editor}[name] }
		find := func(p string) (string, error) {
			if strings.Contains(p, " -") {
				return "", os.ErrNotExist
			}
			return p, nil
		}
		got, err := editorCommand(env, find, "/c", 7)
		if err != nil || !slices.Equal(got, strings.Split(c.want, "|")) {
			t.Errorf("%q %q: %q, %v", c.visual, c.editor, got, err)
		}
	}
	none := func(string) (string, error) { return "", errors.New("no") }
	for _, name := range []string{"", "gone"} {
		if _, err := editorCommand(func(string) string { return name }, none, "/c", 1); err == nil {
			t.Errorf("%q must be an error", name)
		}
	}
}
