//go:build !windows

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/sshtest"
)

// TestDeadJumpHost uses a connection to a jump host that is dead, but that ssh still keeps.
func TestDeadJumpHost(t *testing.T) {
	dir := shortDir(t)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	bastionKey, targetKey := keygen(t, dir, "bastion_id", "secret"), keygen(t, dir, "target_id", "")
	target := sshd(t, dir, "target", targetKey+".pub", `ForceCommand echo "[target-reached]"; read -r line`)
	bastion, freeze := sshtest.Freezable(t, sshd(t, dir, "bastion", bastionKey+".pub"))
	service, local := serve(t, "hello from the service"), freePort(t)

	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host gate
  HostName 127.0.0.1
  Port %d
  IdentityFile %s
  ControlPath %s/cm-%%C
Host web01
  HostName localhost
Host web02
  HostName localhost
  LocalForward %d %s
Host web*
  Port %d
  IdentityFile %s
  ProxyJump gate
Host *
  User %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  StrictHostKeyChecking accept-new
`, bastion, bastionKey, dir, local, service, target, targetKey, me.Username, filepath.Join(dir, "known_hosts")))
	t.Cleanup(func() { _ = exec.Command("ssh", "-F", config, "-O", "exit", "gate").Run() })

	term := openSSC(t, dir, config)
	term.sees("gate", "web01")
	term.send("2")
	term.sees("○ disconnected")
	term.send("\r")
	term.expect("Enter passphrase")
	term.send("secret\r")
	term.sees("gate connected,")

	// A connection that answers changes nothing.
	term.send("1")
	term.sees("web01")
	term.send("\x1b[F", "\r")
	term.expect("[target-reached]")
	term.send("\r")
	term.sees("Connection to web01 closed.")

	freeze()
	term.send("\r")
	term.sees("Waiting for an answer of gate")
	term.sees("The open connection to gate no longer answers")
	term.pick("Connect gate again and go on")
	term.expect("Enter passphrase")
	term.send("secret\r")
	term.expect("[target-reached]")
	term.send("\r")
	term.sees("Connection to web01 closed.")

	// The same for a tunnel, whose connection of its own leads through the jump host.
	freeze()
	term.send("3")
	term.sees("○ stopped")
	term.send("\r")
	term.sees("The open connection to gate no longer answers")
	term.pick("Connect gate again and go on")
	term.expect("Enter passphrase")
	term.send("secret\r")
	term.sees("Tunnel web02 is running")
	if got := said(t, local); got != "hello from the service" {
		t.Errorf("through the tunnel came %q", got)
	}
	term.send("\r")
	term.sees("Tunnel web02 stopped")
	term.send("qq")
	term.exits()
}

// TestDeadLogin does the same with a login that ssc holds itself, as on Windows.
func TestDeadLogin(t *testing.T) {
	dir := shortDir(t)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := keygen(t, dir, "id", "")
	port, freeze := sshtest.Freezable(t, sshd(t, dir, "gate", key+".pub"))
	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf("Host gate\n  HostName 127.0.0.1\n  Port %d\n  User %s\n  IdentityFile %s\n  IdentitiesOnly yes\n  UserKnownHostsFile %s\n  StrictHostKeyChecking accept-new\n",
		port, me.Username, key, filepath.Join(dir, "known_hosts")))
	if out, err := exec.Command("ssh", "-F", config, "gate", "true").CombinedOutput(); err != nil { // saves the host key
		t.Fatalf("%v\n%s", err, out)
	}
	ctx := t.Context()
	r := sshconfig.Resolver{Config: config}
	m := control.New(r)
	m.Dir, m.Children, m.Self = dir, true, program(t)
	gate := sshconfig.Bastion{Name: "gate", Dest: "gate", Settings: r.Resolve(ctx, "gate")}
	if m.Kept(gate) {
		t.Error("there is no login yet")
	}
	login := func() {
		t.Helper()
		cmd := m.OpenBastion(ctx, gate)
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = cmd.Wait() }()
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		for range 100 {
			if m.BastionOpen(ctx, gate) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("there is no login")
	}
	login()
	if !m.Kept(gate) || m.Silent(ctx, gate) {
		t.Error("the jump host answers")
	}
	freeze()
	if !m.BastionOpen(ctx, gate) || !m.Silent(ctx, gate) {
		t.Error("the login is held, but the jump host does not answer")
	}
	if err := m.Drop(ctx, gate); err != nil || m.Kept(gate) || m.BastionOpen(ctx, gate) {
		t.Errorf("the login is still there: %v", err)
	}
	login()
	if m.Silent(ctx, gate) {
		t.Error("the new login answers")
	}
}
