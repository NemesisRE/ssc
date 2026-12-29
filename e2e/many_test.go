package e2e

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSeveralHosts changes all hosts that a search shows, and asks ssh what it makes of it.
func TestSeveralHosts(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	dir := t.TempDir()
	config := filepath.Join(dir, "config")
	writeFile(t, config, `Host gate
  HostName 192.0.2.1
Host web1
  HostName 192.0.2.2
  User old
Host web2
  HostName 192.0.2.3
Host db1
  HostName 192.0.2.4
  User old
Host *
  User me
`)
	term := openSSC(t, dir, config, offline)
	term.sees("4 of 4")
	term.send("sweb", enter)
	term.sees("2 of 4")
	term.send("a")
	term.sees("2 selected")
	term.send("e")
	term.sees("Edit 2 hosts", "unchanged (different)")
	term.send("gate", "\t")
	term.send("\x7f")
	term.sees("remove the value")
	term.send(enter)
	term.sees("Change 2 hosts?", "ProxyJump gate")
	term.pick("Save")
	term.sees("2 hosts saved")
	for host, want := range map[string]string{"web1": "user me\nproxyjump gate", "web2": "user me\nproxyjump gate", "db1": "user old\n", "gate": "user me\n"} {
		out := ask(t, config, host)
		for line := range strings.Lines(want) {
			if !strings.Contains(out, strings.TrimSpace(line)) {
				t.Errorf("%s: no %q", host, line)
			}
		}
		if !strings.Contains(want, "proxyjump") && strings.Contains(out, "proxyjump") {
			t.Errorf("%s was changed as well", host)
		}
	}
	term.esc()
	term.sees("4 of 4", "2 selected")
	term.send("D")
	term.sees("Really delete 2 hosts?")
	term.pick("Delete")
	term.sees("2 of 2")
	if data := read(t, config); strings.Contains(data, "web") || !strings.Contains(data, "Host db1") {
		t.Errorf("left:\n%s", data)
	}
}
