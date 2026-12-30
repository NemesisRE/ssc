package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

// TestUndo deletes a host by mistake. Ctrl+Z must bring it back and not stop ssc, which is
// what a shell does with a program that leaves this key to the terminal.
func TestUndo(t *testing.T) {
	const ctrlZ, ctrlY = "\x1a", "\x19"
	dir := shortDir(t)
	config, file := filepath.Join(dir, "config"), filepath.Join(dir, "config.d", "10-work.conf")
	if err := os.Mkdir(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, config, "Include \""+filepath.ToSlash(dir)+"/config.d/*\"\n")
	const work = "# mine\nHost web01\n  HostName 192.0.2.1\n\nHost web02\n  HostName 192.0.2.2\n"
	writeFile(t, file, work)

	term := openSSC(t, dir, config, offline)
	term.sees("2 of 2")
	term.send("D")
	term.sees("Really delete web01?")
	term.send(down, enter)
	term.sees("web01 deleted, Ctrl+Z undoes it", "1 of 1")
	term.send(ctrlZ)
	term.sees("Undone: web01 deleted, Ctrl+Y does it again", "2 of 2")
	if got := read(t, file); got != work {
		t.Errorf("the file is not as before:\n%s", got)
	}
	term.send(ctrlY)
	term.sees("Done again: web01 deleted", "1 of 1")
}
