package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeEditor replaces a text in the file. The folder in FAKE_EDITOR has the two
// texts and gets the arguments.
func fakeEditor() {
	dir := os.Getenv("FAKE_EDITOR")
	change, err := os.ReadFile(filepath.Join(dir, "change"))
	if err != nil {
		os.Exit(1)
	}
	_ = os.WriteFile(filepath.Join(dir, "arguments"), []byte(strings.Join(os.Args[1:], "\n")), 0o600)
	path := os.Args[len(os.Args)-1]
	old, now, _ := strings.Cut(string(change), "|")
	data, err := os.ReadFile(path)
	if err == nil {
		err = os.WriteFile(path, []byte(strings.Replace(string(data), old, now, 1)), 0o600)
	}
	if err != nil {
		os.Exit(1)
	}
}

// ownConfig has entries in a file that is not one of ssc.
func ownConfig(t *testing.T) (dir, config, work string) {
	t.Helper()
	dir = shortDir(t)
	config = filepath.Join(dir, "config")
	if err := os.Mkdir(filepath.Join(dir, "config.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, config, "Include \""+filepath.ToSlash(dir)+"/config.d/*\"\n")
	work = filepath.Join(dir, "config.d", "10-work.conf")
	writeFile(t, work, `# Work

Host *.example.com
  User ops

# The shop
Host web01.example.com
  HostName web01.example.com

Host web02.example.com
  HostName web02.example.com
  User root
`)
	return dir, config, work
}

func TestOwnEditor(t *testing.T) {
	dir, config, work := ownConfig(t)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "fake-editor --flag")
	t.Setenv("FAKE_EDITOR", dir)
	change := filepath.Join(dir, "change")
	writeFile(t, change, "nothing|")
	term := openSSC(t, dir, config, offline)
	term.sees("web02")
	term.send("E")
	term.sees("10-work.conf is unchanged")
	if got := read(t, filepath.Join(dir, "arguments")); got != "--flag\n"+work {
		t.Errorf("arguments %q", got)
	}

	writeFile(t, change, "User ops|User me")
	term.send("E")
	term.sees("10-work.conf saved, changed hosts: 2, Ctrl+Z undoes it, backup in")
	if got := ask(t, config, "web01.example.com"); !strings.Contains(got, "\nuser me\n") {
		t.Errorf("not saved:%s", got)
	}
	term.send("\x1a")
	term.sees("Undone: 10-work.conf saved")
	if got := ask(t, config, "web01.example.com"); !strings.Contains(got, "\nuser ops\n") {
		t.Errorf("not undone:%s", got)
	}
	term.send("\x19")
	term.sees("Done again: 10-work.conf saved")

	before := read(t, work)
	writeFile(t, change, "User me|Usr me")
	term.send("E")
	term.sees("ssh cannot use 10-work.conf like this", "Open the editor again")
	term.pick("Take the old version back")
	term.sees("web02")
	term.wait("the old version", func() bool { return read(t, work) == before })
	term.send("qq")
	term.exits()
}

func TestMoveEntries(t *testing.T) {
	dir, config, work := ownConfig(t)
	term := openSSC(t, dir, config, offline)
	term.sees("web02")
	term.send("s", "web0", enter)
	term.send("v")
	term.sees("Move to the files of ssc", "Only web01.example.com")
	term.pick("All that this view shows now (2)")
	term.sees("Entries: 2", "web02.example.com  user: ops → root")
	term.pick("Only those that stay the same")
	term.sees("Entries: 1", "ssh uses the same values as before for all hosts.")
	term.pick("Move")
	term.sees("Entries moved: 1")
	if got := read(t, filepath.Join(dir, "config.d", "00-ssc-hosts.conf")); !strings.HasSuffix(got, "# The shop\nHost web01.example.com\n  HostName web01.example.com\n") {
		t.Errorf("not moved:\n%s", got)
	}
	if got := read(t, work); strings.Contains(got, "web01") || strings.Contains(got, "The shop") {
		t.Errorf("still in the old file:\n%s", got)
	}
	term.send("v")
	term.sees("files of ssc already")
	term.send("qq")
	term.exits()
}
