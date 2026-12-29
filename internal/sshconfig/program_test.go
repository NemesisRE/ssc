package sshconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeSSH(t *testing.T) {
	root := t.TempDir()
	folder := func(name string, files ...string) string {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	git, cygwin := folder("git", "ssh.exe", "msys-2.0.dll"), folder("cygwin", "ssh.exe", "cygwin1.dll")
	system, newer, other := folder("system", "ssh.exe"), folder("newer", "ssh.exe"), folder("other")
	for name, c := range map[string]struct {
		dirs   []string
		system string
		want   string
	}{
		"Git Bash":            {[]string{other, git, system}, system, system},
		"Cygwin":              {[]string{cygwin, git, system}, system, system},
		"newer one installed": {[]string{git, newer, system}, system, newer},
		"PowerShell":          {[]string{other, system, git}, system, ""},
		"system not in PATH":  {[]string{git}, system, system},
		"none in PATH":        {[]string{other}, system, system},
		"only the one of Git": {[]string{git}, other, ""},
		"none at all":         {[]string{other}, other, ""},
	} {
		if got := nativeSSH(c.dirs, c.system); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
