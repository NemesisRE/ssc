//go:build !windows

package e2e

import (
	"fmt"
	"os/exec"
	"os/user"
	"path/filepath"
	"testing"
)

// TestSnippet writes a command, runs it behind a jump host that is not connected yet, and
// reads the results.
func TestSnippet(t *testing.T) {
	dir := shortDir(t)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := keygen(t, dir, "id", "")
	web := sshd(t, dir, "web", key+".pub")
	odd := sshd(t, dir, "odd", key+".pub", "ForceCommand echo another answer; exit 3")
	gate := sshd(t, dir, "gate", key+".pub")
	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host gate
  Port %d
  ControlPath %s
Host web01 web02
  Port %d
  ProxyJump gate
Host web03
  Port %d
  ProxyJump gate
Host *
  HostName 127.0.0.1
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
`, gate, filepath.Join(dir, "cm-%C"), web, odd, me.Username, key, filepath.Join(dir, "known_hosts")))
	for _, host := range []string{"web01", "web03"} { // ssc never trusts a host key by itself
		if out, err := exec.Command("ssh", "-F", config, "-J", "none", "-o", "StrictHostKeyChecking=accept-new", host, "exit 0").CombinedOutput(); err != nil && host == "web01" {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	if out, err := exec.Command("ssh", "-F", config, "-o", "ControlPath=none", "-o", "StrictHostKeyChecking=accept-new", "gate", "true").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	t.Cleanup(func() { _ = exec.Command("ssh", "-F", config, "-O", "exit", "gate").Run() })
	term := openSSC(t, dir, config, offline)
	term.sees("NAME", "web03")
	term.send("sweb", enter)
	term.send("a", "J")
	term.sees("No snippet yet")
	term.send(enter)
	term.sees("New snippet")
	term.send("greet", "\t", "\t", "echo one", "\n", "echo two >&2")
	term.sees("│ echo one", "│ echo two >&2")
	term.send(ctrlS)
	term.sees("Snippet greet saved")
	term.send("J")
	term.pick("greet")
	term.sees("greet cannot run yet", "│ echo two", "Not connected to gate")
	term.pick("Connect gate and go on")
	term.sees("your own snippet", "Hosts", "web01", "web03")
	term.pick("Run")
	term.sees("greet: 2 ok, 1 not", "exit code 3", "another answer", "2: web01, web02")
	term.send(down, enter)
	term.sees("2 hosts: ok", "one", "two")
	term.esc()
	term.esc()
	// A program that is missing may only need the files for an interactive shell.
	term.send("J")
	term.sees("new snippet")
	term.send("n")
	term.send("missing", "\t", "\t", "no-such-program", ctrlS)
	term.sees("Snippet missing saved")
	term.send("5")
	term.sees("echo one↵echo two >&2")
	term.send("smissing", enter)
	term.sees("as with ssh")
	term.send("e", "\t", "\t", "\t", "\x1b[C")
	term.send(ctrlS)
	term.sees("interactive, reads .bashrc")
	term.send("qq")
	term.exits()

	// The next ssc still knows what each host has answered.
	term = openSSC(t, dir, config, offline)
	term.sees("NAME", "web03")
	term.send("sweb03", enter)
	term.send("\t", "G") // the results are the last lines of the details
	term.sees("exit code 3 · ")
	term.send("\t")
	term.send("Y")
	term.sees("Results of web03", "greet  exit code 3  another answer")
	term.send(enter)
	term.sees("web03: exit code 3", "greet · today")
	term.esc()
	term.send("D")
	term.pick("All saved results of all hosts")
	term.sees("Results deleted")
	term.send("qq")
	term.exits()
}
