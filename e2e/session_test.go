//go:build !windows

package e2e

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/state"
)

func reachable(port int) bool {
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err == nil {
		_ = conn.Close()
	}
	return err == nil
}

func (s *terminal) misses(texts ...string) {
	s.t.Helper()
	s.wait(fmt.Sprintf("a screen without %q", texts), func() bool {
		screen := s.emu.String()
		for _, text := range texts {
			if strings.Contains(screen, text) {
				return false
			}
		}
		return true
	})
}

// sshd starts a real OpenSSH server on localhost and returns its port.
func sshd(t *testing.T, dir, name, authorizedKeys string, options ...string) int {
	t.Helper()
	program := ""
	for _, p := range []string{"/usr/sbin/sshd", "/usr/local/sbin/sshd"} {
		if _, err := os.Stat(p); err == nil {
			program = p
		}
	}
	if program == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("sshd is missing: CI must run this test")
		}
		t.Skip("sshd is not installed")
	}
	hostKey := keygen(t, dir, name+"_host", "")
	port := freePort(t)
	lines := append([]string{
		"ListenAddress 127.0.0.1",
		fmt.Sprintf("Port %d", port),
		"HostKey " + hostKey,
		"PidFile none",
		"AuthorizedKeysFile " + authorizedKeys,
		"PasswordAuthentication no",
		"KbdInteractiveAuthentication no",
		"StrictModes no",
		"UsePAM no",
	}, options...)
	config := filepath.Join(dir, name+"_sshd")
	writeFile(t, config, strings.Join(lines, "\n")+"\n")

	var log bytes.Buffer
	cmd := exec.Command(program, "-D", "-e", "-f", config)
	cmd.Stderr = &log
	cmd.WaitDelay = time.Second // an open session keeps the pipe
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("%s log:\n%s", name, log.String())
		}
	})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			_ = conn.Close()
			return port
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not start: %v", name, err)
		}
	}
}

func keygen(t *testing.T, dir, name, passphrase string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", passphrase, "-f", path).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	return path
}

// TestSessionThroughBastion opens a shell on a target that only the bastion
// can reach by name, then returns to ssc.
func TestSessionThroughBastion(t *testing.T) {
	dir := t.TempDir()
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := keygen(t, dir, "id", "")
	target := sshd(t, dir, "target", key+".pub", `ForceCommand echo "[target-reached]"; read -r line; echo "[got $line]"; exit 3`)
	bastion := sshd(t, dir, "bastion", key+".pub", fmt.Sprintf("PermitOpen localhost:%d", target))
	restarts := sshd(t, dir, "restarts", key+".pub", "ForceCommand kill -9 $PPID")
	closed := freePort(t)

	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host gate
  HostName 127.0.0.1
  Port %d
Host web01
  HostName localhost
  Port %d
  ProxyJump gate
Host broken
  HostName 127.0.0.1
  Port %d
Host restarts
  HostName 127.0.0.1
  Port %d
Host *
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  StrictHostKeyChecking accept-new
`, bastion, target, closed, restarts, me.Username, key, filepath.Join(dir, "known_hosts")))

	term := openSSC(t, dir, config)

	term.sees("4 of 4")
	term.send("P")
	term.sees("3 reachable, 1 not")
	term.send("sweb")
	term.sees("1 of 4")
	term.send("\r", "\r")
	term.expect("[target-reached]")
	term.send("hello\r")
	term.expect("[got hello]")
	// The remote command ends with code 3, which is not an ssh error.
	term.sees("Connection to web01 closed.")
	connections := filepath.Join(dir, "state", "ssc", "connections.jsonl")
	if last := state.Connections(connections, config); last.Last("web01").IsZero() || len(last) != 1 {
		t.Errorf("connections %v", last)
	}

	term.send("\x1b")
	term.sees("4 of 4")
	term.send("sbroken")
	term.sees("1 of 4")
	term.send("\r", "\r")
	term.expect("Press Enter to return to ssc.")
	term.send("\r")
	term.sees("ended with an error")
	if last := state.Connections(connections, config); len(last) != 1 {
		t.Errorf("a failed connection was remembered: %v", last)
	}
	term.send("\x1b")
	term.sees("4 of 4")
	// A session that the host ends is no failed login, and nothing waits for Enter.
	term.send("srestarts")
	term.sees("1 of 4")
	term.send("\r", "\r")
	term.sees("The connection to restarts has ended")
	if last := state.Connections(connections, config); last.Last("restarts").IsZero() {
		t.Errorf("connections %v", last)
	}
	term.send("\x1b")
	term.sees("4 of 4")
	term.send("qq")
	term.exits()
}

// serve answers every connection to a local port with a text and returns the address.
func serve(t *testing.T, text string) string {
	t.Helper()
	service, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })
	go func() {
		for {
			conn, err := service.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte(text))
			_ = conn.Close()
		}
	}()
	return service.Addr().String()
}

// said returns what comes from a local port.
func said(t *testing.T, port int) string {
	t.Helper()
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	got, _ := io.ReadAll(conn)
	return string(got)
}

// TestTunnelFromList takes over a list with a tunnel, which only runs after it was
// started, moves away from a port that is in use, and works with plain ssh.
func TestTunnelFromList(t *testing.T) {
	dir := shortDir(t)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := keygen(t, dir, "id", "")
	target, bastion := sshd(t, dir, "target", key+".pub"), sshd(t, dir, "bastion", key+".pub")
	service, busy := serve(t, "hello from the service"), serve(t, "somebody else")
	local, socks := freePort(t), freePort(t)
	_, busyPort, _ := net.SplitHostPort(busy)

	for _, folder := range []string{"config.d", filepath.Join("settings", "ssc")} {
		if err := os.MkdirAll(filepath.Join(dir, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	config, list := filepath.Join(dir, "config"), filepath.Join(dir, "infra.yaml")
	writeFile(t, config, fmt.Sprintf("Include %s/config.d/*\n", dir))
	writeFile(t, filepath.Join(dir, "config.d", "mine.conf"), fmt.Sprintf(`Host *
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  StrictHostKeyChecking accept-new
  ControlMaster auto
  ControlPath %s/cm-%%C
`, me.Username, key, filepath.Join(dir, "known_hosts"), dir))
	writeFile(t, list, fmt.Sprintf(`version: 1
jump_hosts:
  - {name: gate, address: 127.0.0.1, port: %d}
hosts:
  - {name: localhost, port: %d, jump: gate}
tunnels:
  - {name: hello, host: localhost, local_port: %s, target: "%s"}
  - {name: proxy, host: localhost, local_port: %d, target: socks}
`, bastion, target, busyPort, service, socks))
	writeFile(t, filepath.Join(dir, "settings", "ssc", "config.yaml"), "check_updates: false\nlists:\n  - name: infra\n    file: "+list+"\n")
	t.Cleanup(func() { // in case the test ends early
		_ = exec.Command("ssh", "-F", config, "-O", "exit", "gate").Run()
	})

	term := openSSC(t, dir, config)
	term.sees("New version of the lists: infra")
	term.send("7", "V")
	term.sees("only after you have started them", "+ hello: local port "+busyPort)
	term.pick("Take over")
	term.sees("List infra taken over")
	term.send("3", "7") // without the lists, there is room for the details
	term.sees("○ stopped", "from the list infra")
	term.send("\r")
	term.sees("Port " + busyPort + " is already in use on this computer")
	term.send("e")
	term.sees("▌ Another local port, only for you")
	term.send(enter)
	term.send(fmt.Sprint(local))
	term.sees(fmt.Sprintf("LocalForward localhost:%d", local))
	term.send(ctrlS)
	term.sees("hello saved, Enter starts it")
	if reachable(local) {
		t.Fatal("the port is open before the tunnel is")
	}
	term.send("\r")
	term.sees("Tunnel hello is running")
	if got := said(t, local); got != "hello from the service" {
		t.Errorf("through the tunnel came %q", got)
	}
	term.send("\r")
	term.sees("Tunnel hello stopped")
	term.send("qq")
	term.exits()
	for deadline := time.Now().Add(5 * time.Second); reachable(local); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the port is still open after the tunnel was stopped")
		}
	}

	plain := exec.Command("ssh", "-F", config, "-N", "hello")
	if err := plain.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = plain.Process.Kill(); _ = plain.Wait() }()
	for deadline := time.Now().Add(10 * time.Second); !reachable(local); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("plain ssh does not open the tunnel")
		}
	}
	if got := said(t, local); got != "hello from the service" {
		t.Errorf("through plain ssh came %q", got)
	}

	proxy := exec.Command("ssh", "-F", config, "-N", "proxy")
	if err := proxy.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = proxy.Process.Kill(); _ = proxy.Wait() }()
	for deadline := time.Now().Add(10 * time.Second); !reachable(socks); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("plain ssh does not open the proxy")
		}
	}
	if got := throughSocks(t, socks, service); got != "hello from the service" {
		t.Errorf("through the proxy came %q", got)
	}
}

// throughSocks reads what a service says to somebody who comes through a SOCKS proxy.
func throughSocks(t *testing.T, proxy int, service string) string {
	t.Helper()
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", proxy))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	to, err := net.ResolveTCPAddr("tcp4", service)
	if err != nil {
		t.Fatal(err)
	}
	// SOCKS 5 without a password, then a connection to an IPv4 address.
	hello := []byte{5, 1, 0}
	open := append([]byte{5, 1, 0, 1}, to.IP.To4()...)
	open = append(open, byte(to.Port>>8), byte(to.Port))
	for _, step := range []struct {
		send   []byte
		answer int
	}{{hello, 2}, {open, 10}} {
		if _, err := conn.Write(step.send); err != nil {
			t.Fatal(err)
		}
		answer := make([]byte, step.answer)
		if _, err := io.ReadFull(conn, answer); err != nil || answer[1] != 0 {
			t.Fatalf("the proxy answered %v, %v", answer, err)
		}
	}
	data, _ := io.ReadAll(conn)
	return string(data)
}

// TestBastionAndTunnel logs in to a bastion once, with a question on the
// terminal, and then runs a tunnel without another one.
func TestBastionAndTunnel(t *testing.T) {
	dir := shortDir(t)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	bastionKey, targetKey := keygen(t, dir, "bastion_id", "secret"), keygen(t, dir, "target_id", "")
	target := sshd(t, dir, "target", targetKey+".pub")
	bastion := sshd(t, dir, "bastion", bastionKey+".pub")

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
  Port %d
  IdentityFile %s
  ProxyJump gate
  LocalForward %d %s
Host *
  User %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  StrictHostKeyChecking accept-new
`, bastion, bastionKey, dir, target, targetKey, local, service, me.Username, filepath.Join(dir, "known_hosts")))

	t.Cleanup(func() { // in case the test ends early
		_ = exec.Command("ssh", "-F", config, "-O", "exit", "gate").Run()
	})

	term := openSSC(t, dir, config)
	term.sees("2 of 2")
	term.send("\x1b[Bp")
	term.sees("Connect gate first, with b.")
	term.send("2")
	term.sees("○ disconnected")
	term.send("\r")
	term.expect("Enter passphrase")
	term.send("secret\r")
	term.sees("gate connected,")
	term.send("1")
	term.sees("Reachable     ● yes") // checked without being asked
	term.send("p")
	term.sees("web01 reachable: yes")
	term.send("2")

	term.send("3")
	term.sees("○ stopped")
	if reachable(local) {
		t.Fatal("the port is open before the tunnel is")
	}
	term.send("\r")
	term.sees("Tunnel web01 is running") // no second question for the passphrase
	if got := said(t, local); got != "hello from the service" {
		t.Fatalf("through the tunnel came %q", got)
	}

	// Both outlive ssc and are found again.
	term.send("qq")
	term.exits()
	term = openSSC(t, dir, config)
	term.sees("Jump hosts (1/1)")
	term.send("3")
	term.sees("● running")
	term.send("\r")
	term.sees("Tunnel web01 stopped")
	for deadline := time.Now().Add(5 * time.Second); reachable(local); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the port is still open after the tunnel was stopped")
		}
	}
	term.send("2")
	term.sees("● connected")
	term.send("\r")
	term.sees("Really disconnect gate at once?", "web01")
	term.send("\x1b[B\r")
	term.sees("gate disconnected")
	term.send("qq")
	term.exits()
}

// TestChildTunnel covers the way tunnels run on Windows.
func TestChildTunnel(t *testing.T) {
	dir := t.TempDir()
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := keygen(t, dir, "id", "")
	target := sshd(t, dir, "target", key+".pub")
	local := freePort(t)
	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host web01
  LocalForward %d 127.0.0.1:%d
  IdentityFile %s
Host web02
  IdentityFile %s
Host *
  HostName 127.0.0.1
  Port %d
  User %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  StrictHostKeyChecking accept-new
`, local, target, key, keygen(t, dir, "wrong", ""), target, me.Username, filepath.Join(dir, "known_hosts")))

	m := control.New(sshconfig.Resolver{Config: config})
	m.Children = true
	defer m.Close()
	if err := m.SpawnTunnel("web01", sshconfig.Settings{}); err != nil {
		t.Fatal(err)
	}
	if !m.TunnelOpen(t.Context(), "web01") || !reachable(local) {
		t.Error("the tunnel is not open")
	}
	if err := m.CloseTunnel(t.Context(), "web01"); err != nil {
		t.Error(err)
	}
	if m.TunnelOpen(t.Context(), "web01") || reachable(local) {
		t.Error("the tunnel is still open")
	}
	if err := m.SpawnTunnel("web02", sshconfig.Settings{}); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Errorf("a failed login must be reported, got %v", err)
	}
}

// TestListOnBastion reads a list from the jump host: without a question if
// ssh can log in by itself, and otherwise as soon as there is a connection.
func TestListOnBastion(t *testing.T) {
	for name, c := range map[string]struct{ passphrase, options string }{
		"key only":       {},
		"shared login":   {passphrase: "secret", options: "ControlPath @DIR@/cm-%C"},
		"asks each time": {passphrase: "secret"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := shortDir(t)
			me, err := user.Current()
			if err != nil {
				t.Fatal(err)
			}
			key := keygen(t, dir, "id", c.passphrase)
			writeFile(t, filepath.Join(dir, "greeting"), "Authorized users only\n")
			port := sshd(t, dir, "bastion", key+".pub", "Banner "+filepath.Join(dir, "greeting"))
			config := filepath.Join(dir, "config")
			writeFile(t, config, fmt.Sprintf(`Include %s/config.d/*
Host gate
  HostName 127.0.0.1
  Port %d
  IdentityFile %s
  %s
Host web01
  HostName localhost
  ProxyJump gate
Host *
  User %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  StrictHostKeyChecking accept-new
`, dir, port, key, strings.ReplaceAll(c.options, "@DIR@", dir), me.Username, filepath.Join(dir, "known_hosts")))
			t.Cleanup(func() { _ = exec.Command("ssh", "-F", config, "-O", "exit", "gate").Run() })
			if err := os.Mkdir(filepath.Join(dir, "config.d"), 0o700); err != nil {
				t.Fatal(err)
			}
			list := filepath.Join(dir, "the team's $(hosts).yaml")
			writeFile(t, list, "version: 1\nhosts:\n  - {name: db01.example.com, jump: gate}\njump_hosts:\n  - {name: gate, address: gate.example.com}\n")

			term := openSSC(t, dir, config, fmt.Sprintf("lists:\n  - name: infra\n    ssh: gate\n    path: %q\n", list))
			term.sees("2 of 2")
			if c.passphrase != "" {
				term.send("7", "\x1b[F", "A")
				term.expect("Enter passphrase")
				term.send(c.passphrase + "\r")
			}
			term.sees("New version of the lists: infra")
			term.send("\x1b")
			time.Sleep(200 * time.Millisecond) // or Esc and 7 would be Alt+7
			term.send("7", "\x1b[F", "\r")
			term.sees("db01.example.com")
			term.send("\x1b[B\r")
			term.sees("List infra taken over")

			// A change goes back the same way.
			term.send("\x1b[F", "e")
			term.sees("KIND", "gate.example.com")
			term.send("n\r")
			term.sees("New host in the list infra")
			term.send("db02.example.com" + ctrlS)
			term.sees("w saves it")
			term.send("w")
			term.sees("Save on gate")
			term.send("\x1b[B\r")
			if name == "asks each time" {
				term.expect("Enter passphrase")
				term.send(c.passphrase + "\r")
			}
			term.sees("Use the new version of infra")
			term.send("\x1b[B\r")
			term.sees("List infra taken over")
			if data, err := os.ReadFile(list); err != nil || !strings.HasSuffix(string(data), "\n  - name: db02.example.com\n") && !strings.Contains(string(data), "  - name: db02.example.com\njump_hosts:") {
				t.Errorf("error %v, list:\n%s", err, data)
			}
			term.send("qq")
			term.exits()
			if data, err := os.ReadFile(filepath.Join(dir, "config.d", "zz-ssc-shared-01-ssh-infra.conf")); err != nil || !strings.Contains(string(data), "db01.example.com") {
				t.Errorf("error %v, file:\n%s", err, data)
			}
		})
	}
}

// TestCheckWithoutLogin makes sure that a check that nobody has asked for never
// logs in, even if ssh could do it without a question.
func TestCheckWithoutLogin(t *testing.T) {
	dir := shortDir(t)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := keygen(t, dir, "id", "")
	target, bastion := sshd(t, dir, "target", key+".pub"), sshd(t, dir, "bastion", key+".pub")
	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host gate
  HostName 127.0.0.1
  Port %d
  ControlPath %s/cm-%%C
Host web01
  HostName localhost
  Port %d
  ProxyJump gate
Host *
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  StrictHostKeyChecking accept-new
`, bastion, dir, target, me.Username, key, filepath.Join(dir, "known_hosts")))
	r := sshconfig.Resolver{Config: config}
	checker := reach.Checker{SSH: r, Timeout: reach.Timeout, NoLogin: true}
	web01 := r.Resolve(t.Context(), "web01")
	if got := checker.Check(t.Context(), web01); got.State != reach.Unknown {
		t.Errorf("without a connection: %+v", got)
	}
	if out, err := exec.CommandContext(t.Context(), "ssh", "-F", config, "-f", "-N", "-M", "gate").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("ssh", "-F", config, "-O", "exit", "gate").Run() })
	if got := checker.Check(t.Context(), web01); got.State != reach.Up {
		t.Errorf("with a connection: %+v", got)
	}
}

// TestSharedConnections looks at connections that ssc has not started, ends them
// in both ways and removes the file of a dead one.
func TestSharedConnections(t *testing.T) {
	dir := shortDir(t)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := keygen(t, dir, "id", "")
	port := sshd(t, dir, "server", key+".pub")
	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host gate
  HostName localhost
Host web01
  HostName localhost
  ProxyJump gate
Host other
  HostName 127.0.0.2
Host *.example
  HostName 127.0.0.1
Host *
  Port %d
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  ControlPath %s/cm-%%C
  UserKnownHostsFile %s
  StrictHostKeyChecking accept-new
`, port, me.Username, key, dir, filepath.Join(dir, "known_hosts")))
	master := cmp.Or(os.Getenv("SSC_TEST_SSH"), "ssh") // to try another version
	r := sshconfig.Resolver{Config: config}
	start := func(host string) string {
		t.Helper()
		if out, err := exec.CommandContext(t.Context(), master, "-F", config, "-f", "-N", "-M", host).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", host, err, out)
		}
		t.Cleanup(func() {
			_ = exec.Command("ssh", "-F", config, "-O", "exit", host).Run()
		})
		return r.Resolve(t.Context(), host).ControlPath
	}
	gate := start("gate")
	start("a.example") // only a pattern knows it
	var guessed []control.Known
	l, err := net.Listen("unix", r.Resolve(t.Context(), "other").ControlPath)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = l.Close()
	agent, err := net.Listen("unix", filepath.Join(dir, "agent.sock")) // of another program
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = agent.Close() })

	survey, err := sshconfig.Take(t.Context(), config, r)
	if err != nil {
		t.Fatal(err)
	}
	m := control.New(r)
	m.Dir = filepath.Join(dir, "run")
	m.SSH.SSH = master
	asked := 0
	look := func() map[string]control.Connection {
		t.Helper()
		out := map[string]control.Connection{}
		for _, c := range m.Connections(t.Context(), m.Known(survey), func() []control.Known {
			asked++
			return guessed
		}) {
			name := c.Destination()
			if len(c.Names) > 0 {
				name = c.Names[0]
			}
			out[name] = c
		}
		return out
	}
	got := look()
	if len(got) != 3 || asked != 1 {
		t.Fatalf("connections %+v, asked %d times", got, asked)
	}
	if c := got["gate"]; c.State != control.Open || c.PID == 0 || c.Socket != gate || time.Since(c.Since) > time.Minute {
		t.Errorf("gate: %+v", c)
	}
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if here, err = filepath.EvalSymlinks(here); err != nil {
		t.Fatal(err)
	}
	if p := got["gate"].Process; p.User != me.Username || p.Folder != here {
		t.Errorf("the process: %+v, want %s in %s", p, me.Username, here)
	}
	if _, err := exec.LookPath("lsof"); err == nil {
		if c := got["gate"]; !c.Address().IsLoopback() || !strings.HasSuffix(c.Details.Peer, fmt.Sprintf(":%d", port)) || c.Details.Local == "" {
			t.Errorf("the other end: %+v", c.Details)
		}
	}
	if c := got["a.example"]; c.State != control.Open || len(c.Names) != 0 {
		t.Errorf("a host that is not in the config: %+v", c)
	}
	set := r.Resolve(t.Context(), "a.example")
	guessed = []control.Known{{Name: "a.example", Socket: set.ControlPath, Settings: set}}
	if c := look()["a.example"]; len(c.Names) != 1 || c.Known.Settings.HostName != "127.0.0.1" {
		t.Errorf("a host that ssc has guessed: %+v", c)
	}
	if c := got["other"]; c.State != control.Dead {
		t.Errorf("a dead one: %+v", c)
	}
	if err := m.Remove(t.Context(), got["gate"]); err == nil {
		t.Fatal("the socket of a living connection must stay")
	}
	if err := m.Remove(t.Context(), got["other"]); err != nil {
		t.Error(err)
	}

	// A connection in use survives Finish, but not Disconnect.
	use := func() (in io.WriteCloser, done chan error) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), master, "-F", config, "gate", "echo ready; cat")
		in, _ = cmd.StdinPipe()
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(out, make([]byte, len("ready\n"))); err != nil {
			t.Fatal(err)
		}
		done = make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		return in, done
	}
	in, done := use()
	if c := look()["gate"]; c.Details.Known && len(c.Details.Sessions) != 1 {
		t.Errorf("sessions %+v", c.Details)
	} else {
		t.Logf("details: %+v", c.Details)
	}
	if err := m.Finish(t.Context(), got["gate"]); err != nil {
		t.Fatal(err)
	}
	if _, ok := look()["gate"]; ok {
		t.Error("nothing new may use the connection")
	}
	select {
	case err := <-done:
		t.Fatalf("the session has ended: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	_ = in.Close()
	if err := <-done; err != nil {
		t.Errorf("the session failed: %v", err)
	}

	start("gate")
	in, done = use()
	term := openSSC(t, dir, config)
	term.sees("3 of 3")
	term.send("S")
	term.sees("2 of 2", "shared")
	term.send("\x1b[BD")
	term.sees("Really disconnect gate at once?", "web01")
	term.send("\x1b[B\r")
	term.sees("gate disconnected")
	select {
	case err := <-done:
		if err == nil {
			t.Error("the session must be cut off, not end by itself")
		}
	case <-time.After(5 * time.Second):
		t.Error("the session must end")
	}
	_ = in.Close()
	term.send("qq")
	term.exits()
}

// TestHostKeys accepts an unknown key of a target behind a jump host, notices when
// it changes, replaces it, and removes it in the view of all keys.
func TestHostKeys(t *testing.T) {
	dir := t.TempDir()
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := keygen(t, dir, "id", "")
	target := sshd(t, dir, "target", key+".pub")
	bastion := sshd(t, dir, "bastion", key+".pub", fmt.Sprintf("PermitOpen 127.0.0.1:%d", target))
	other := keygen(t, dir, "other", "")
	known, config := filepath.Join(dir, "known_hosts"), filepath.Join(dir, "config")
	public := func(file string) string {
		t.Helper()
		data, err := os.ReadFile(file + ".pub")
		if err != nil {
			t.Fatal(err)
		}
		fields := strings.Fields(string(data))
		return fields[0] + " " + fields[1]
	}
	fingerprint := func(file string) string {
		t.Helper()
		out, err := exec.Command("ssh-keygen", "-lf", file+".pub").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.Fields(string(out))[1]
	}
	gate := fmt.Sprintf("[127.0.0.1]:%d %s\n", bastion, public(filepath.Join(dir, "bastion_host")))
	writeFile(t, known, gate)
	writeFile(t, config, fmt.Sprintf(`
Host gate
  HostName 127.0.0.1
  Port %d
Host web01
  HostName 127.0.0.1
  Port %d
  ProxyJump gate
Host *
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  GlobalKnownHostsFile none
  HashKnownHosts yes
`, bastion, target, me.Username, key, known))
	const enter = "\r"
	server, old := fingerprint(filepath.Join(dir, "target_host")), fingerprint(other)

	term := openSSC(t, dir, config)
	term.sees("2 of 2")
	term.send("sweb01", enter)
	term.sees("1 of 2")
	term.send("H", " ")
	term.sees("Trust the host key of web01?", server, "Compare it with")
	term.send(enter) // the first choice is to cancel
	term.misses("Trust")
	term.send("H", enter)
	term.sees("Trust the host key of web01?")
	term.pick("Trust")
	term.sees("New host key saved for web01")
	name := fmt.Sprintf("[127.0.0.1]:%d", target)
	if out, err := exec.Command("ssh-keygen", "-F", name, "-f", known).CombinedOutput(); err != nil {
		t.Errorf("ssh does not find the key: %v\n%s", err, out)
	}
	term.send("H", enter)
	term.sees("The host key of web01 is the saved one", server)
	term.esc()
	term.misses("saved one")

	writeFile(t, known, gate+name+" "+public(other)+"\n")
	term.send(enter)
	term.expect("Press Enter to return to ssc.")
	term.send(enter)
	term.sees("ended with an error")
	term.send("H", enter)
	term.sees("The host key of web01 has changed", "Somebody may be listening", server, old)
	term.pick("Replace")
	term.sees("New host key saved for web01")
	if list, _ := filepath.Glob(filepath.Join(dir, "config.backup", "known_hosts.*")); len(list) != 1 {
		t.Errorf("backups %q", list)
	}
	if text, err := os.ReadFile(known); err != nil || strings.Contains(string(text), public(other)) || !strings.HasPrefix(string(text), gate) {
		t.Errorf("%v\n%s", err, text)
	}

	term.esc()
	term.send("HH")
	term.sees("Host keys (2)", name, "web01", "gate")
	term.send("sweb01", enter)
	term.sees("1 of 2")
	term.send("D")
	term.sees("Really delete the host key of " + name)
	term.pick("Delete")
	term.sees("Host keys deleted: 1", "Host keys (1)")
	if text, err := os.ReadFile(known); err != nil || string(text) != gate {
		t.Errorf("%v\n%s", err, text)
	}
	term.send("qq")
	term.exits()
}

// TestCopyCommands runs the commands from the clipboard for a target behind a jump host.
func TestCopyCommands(t *testing.T) {
	dir := t.TempDir()
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := keygen(t, dir, "id", "")
	target := sshd(t, dir, "target", key+".pub", "Subsystem sftp internal-sftp")
	bastion := sshd(t, dir, "bastion", key+".pub", fmt.Sprintf("PermitOpen localhost:%d", target))
	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host gate
  HostName 127.0.0.1
  Port %d
Host web01
  HostName localhost
  Port %d
  ProxyJump gate
Host *
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  StrictHostKeyChecking accept-new
`, bastion, target, me.Username, key, filepath.Join(dir, "known_hosts")))
	from := filepath.Join(dir, "from.txt")
	writeFile(t, from, "content")

	// Stand-ins for the clipboard of Linux and macOS.
	bin, clipboard := filepath.Join(dir, "bin"), filepath.Join(dir, "clipboard")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"xclip", "pbcopy"} {
		writeFile(t, filepath.Join(bin, name), "#!/bin/sh\ncat > "+clipboard+"\n")
		if err := os.Chmod(filepath.Join(bin, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{"DISPLAY": ":0", "WAYLAND_DISPLAY": "", "SSH_CONNECTION": "", "SSH_TTY": ""} {
		t.Setenv(name, value)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	term := openSSC(t, dir, config)
	term.sees("2 of 2")
	term.send("sweb\r")
	term.sees("1 of 2")
	for _, program := range []string{"scp", "rsync"} {
		if _, err := exec.LookPath(program); err != nil {
			continue // ssc does not offer it either
		}
		term.send("y")
		term.sees("Copy from web01")
		term.pick(program)
		term.sees("Copied: " + program)
		line := read(t, clipboard)
		run := func(more string) error {
			cmd := exec.Command("sh", "-c", line+more)
			cmd.Dir = t.TempDir()
			out, err := cmd.CombinedOutput()
			if files, _ := os.ReadDir(cmd.Dir); len(files) > 0 {
				t.Errorf("%s%s copies to the wrong place", line, more)
			}
			if err != nil {
				return fmt.Errorf("%s%s: %w\n%s", line, more, err, out)
			}
			return nil
		}
		if program == "scp" && run("") == nil { // rsync would list the whole home folder
			t.Error("scp does something without a path")
		}
		to := filepath.Join(dir, program+".txt")
		if err := run(from + " " + to); err != nil {
			t.Error(err)
		}
		if got, err := os.ReadFile(to); err != nil || string(got) != "content" {
			t.Errorf("%s: %q, %v", program, got, err)
		}
	}
	term.send("qq")
	term.exits()
}
