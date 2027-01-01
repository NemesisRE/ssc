//go:build !windows

package e2e

import (
	"fmt"
	"os/exec"
	"os/user"
	"path/filepath"
	"testing"
)

// TestWhy finds out why hosts behind a jump host do not connect. The jump host asks for
// a passphrase, so ssc has to offer the login first and then goes on by itself.
func TestWhy(t *testing.T) {
	dir := shortDir(t)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key, locked := keygen(t, dir, "id", ""), keygen(t, dir, "locked", "secret")
	target := sshd(t, dir, "target", key+".pub")
	bastion := sshd(t, dir, "bastion", locked+".pub")

	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host gate
  HostName 127.0.0.1
  Port %d
  IdentityFile %s
  ControlPath %s/cm-%%C
Host good
  HostName 127.0.0.1
  Port %d
Host lost
  HostName nobody.invalid
Host shut
  HostName 127.0.0.1
  Port %d
Host good lost shut
  ProxyJump gate
Host *
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  GlobalKnownHostsFile none
  StrictHostKeyChecking accept-new
`, bastion, locked, dir, target, freePort(t), me.Username, key, filepath.Join(dir, "known_hosts")))
	t.Cleanup(func() { _ = exec.Command("ssh", "-F", config, "-O", "exit", "gate").Run() })

	term := openSSC(t, dir, config, offline)
	term.sees("4 of 4")
	host := func(name string) {
		t.Helper()
		term.send("s"+name, enter)
		term.sees("1 of 4")
		term.send("W")
		term.sees("Connection to " + name)
	}
	host("good")
	term.sees("gate: Host key is not known yet", "Compare the host key")
	term.pick("Compare the host key")
	term.sees("Trust the host key of gate?")
	term.pick("Trust and save")
	term.sees("New host key saved for gate")
	term.send("W")
	term.sees("gate answers, but is not connected")
	term.pick("Connect gate and go on")
	term.expect("Enter passphrase")
	term.send("secret\r")
	term.sees("gate is connected", "Compare the host key") // of the host itself now
	term.pick("Compare the host key")
	term.pick("Trust and save")
	term.sees("New host key saved for good")
	term.send("W")
	term.sees("Try to log in once")
	term.pick("Try to log in once, without a question")
	term.sees("works with the key")
	term.esc()
	term.esc()

	host("lost")
	term.sees("gate does not know the name nobody.invalid", "not checked")
	term.esc()
	term.esc()
	host("shut")
	term.sees("refuses the connection")
	term.esc()
	term.send("qq")
	term.exits()
}
