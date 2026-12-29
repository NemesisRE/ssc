package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestOneTimeCodeInGitBash has the ssh of Git first in PATH, as its shell does. That one
// cannot use the login that ssc keeps open.
func TestOneTimeCodeInGitBash(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(filepath.Dir(git), "..", "usr", "bin")
	for _, name := range []string{"ssh.exe", "msys-2.0.dll"} {
		if !exists(filepath.Join(bin, name)) {
			t.Fatalf("no %s in %s", name, bin)
		}
	}
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
	oneTimeCode(t)
}
