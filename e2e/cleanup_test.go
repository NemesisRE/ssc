package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestCleanUp merges a host that is there twice, archives one that has not answered for
// long, and brings it back. ssh has the last word on every step.
func TestCleanUp(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	dir := shortDir(t)
	config := filepath.Join(dir, "config")
	before := `Host db1
  HostName 192.0.2.4

Host db1-root
  HostName 192.0.2.4
  User root

# old but good
Host web1
  HostName 192.0.2.2
  User old

Host *
  User me
`
	writeFile(t, config, before)
	notes := filepath.Join(dir, "state", "ssc")
	if err := os.MkdirAll(notes, 0o700); err != nil {
		t.Fatal(err)
	}
	var history strings.Builder
	for _, days := range []int{200, 1} {
		fmt.Fprintf(&history, `{"at":%q,"target":"192.0.2.2 22 ","up":false,"reason":"no answer"}`+"\n", time.Now().AddDate(0, 0, -days).UTC().Format(time.RFC3339))
	}
	writeFile(t, filepath.Join(notes, "reachability.jsonl"), history.String())

	term := openSSC(t, dir, config, offline)
	term.sees("3 of 3", "0 Messages")
	term.send("0", enter)
	term.sees("no answer", "same address as db1", "2 of 2")
	term.send("sdb", enter)
	term.sees("1 of 2")
	term.send(enter)
	term.sees("What should happen to db1-root and db1?", "192.0.2.4")
	term.pick("Merge them, db1 stays")
	term.sees("Merge db1-root into db1")
	term.send(" ") // the user of the other one
	term.sees("◉ root", "User root")
	term.send(ctrlS)
	term.sees("db1 and db1-root are one host now")
	for _, name := range []string{"db1", "db1-root"} {
		if out := ask(t, config, name); !strings.Contains(out, "user root\n") || !strings.Contains(out, "hostname 192.0.2.4\n") {
			t.Errorf("%s:\n%s", name, out)
		}
	}
	merged := read(t, config)

	term.esc()
	term.sees("1 of 1")
	term.send("x")
	term.sees("Archive web1?", "# old but good")
	term.pick("Archive this")
	term.sees("1 host archived, R shows it", "Nothing to clean up")
	if strings.Contains(read(t, config), "web1") || !strings.Contains(ask(t, config, "web1"), "hostname web1\n") {
		t.Errorf("still there:\n%s", read(t, config))
	}
	archive := filepath.Join(dir, "data", "ssc", "archive.yaml")
	if data := read(t, archive); !strings.Contains(data, "# old but good") {
		t.Errorf("archive:\n%s", data)
	}

	term.send("R")
	term.sees("192.0.2.2", "ARCHIVED")
	term.send(enter)
	term.sees("Bring web1 back?")
	term.pick("Bring back")
	term.sees("1 host is back in the SSH config")
	if got := read(t, config); got != merged {
		t.Errorf("not as it was:\n%s\nwant\n%s", got, merged)
	}
	if !strings.Contains(ask(t, config, "web1"), "user old\n") {
		t.Error("ssh does not know web1 as before")
	}
}
