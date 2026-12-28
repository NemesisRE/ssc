//go:build !windows

package e2e

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/state"
)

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

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// terminal is a program running in a pseudo terminal.
type terminal struct {
	t    *testing.T
	pty  *os.File
	mu   sync.Mutex
	out  bytes.Buffer
	done chan error
}

func open(t *testing.T, cmd *exec.Cmd) *terminal {
	t.Helper()
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 30, Cols: 120})
	if err != nil {
		t.Fatal(err)
	}
	term := &terminal{t: t, pty: f, done: make(chan error, 1)}
	go func() { _, _ = io.Copy(term, f) }()
	// Not after the copy: a tunnel in the background keeps the terminal open.
	go func() { term.done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = f.Close()
	})
	return term
}

func (s *terminal) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out.Write(p)
}

func (s *terminal) send(keys string) {
	s.t.Helper()
	if _, err := s.pty.WriteString(keys); err != nil {
		s.t.Fatal(err)
	}
}

// expect waits for text and then forgets all output up to and including it.
func (s *terminal) expect(text string) {
	s.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		s.mu.Lock()
		screen := ansi.Strip(s.out.String())
		_, rest, found := strings.Cut(screen, text)
		if found {
			s.out.Reset()
			s.out.WriteString(rest)
		}
		s.mu.Unlock()
		if found {
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("%q did not appear in:\n%s", text, screen)
		}
	}
}

func (s *terminal) exits() {
	s.t.Helper()
	select {
	case err := <-s.done:
		if err != nil {
			s.t.Fatalf("ssc ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		s.t.Fatal("ssc did not end")
	}
}

// openSSC builds ssc as for a release and starts it in a terminal.
func openSSC(t *testing.T, dir, config string, more ...string) *terminal {
	t.Helper()
	bin := filepath.Join(dir, "ssc")
	build := exec.Command("go", "build", "-o", bin, "../cmd/ssc")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	// The plain theme redraws whole texts, which the tests wait for.
	settings := filepath.Join(dir, "settings", "ssc")
	if err := os.MkdirAll(settings, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(settings, "config.yaml"), "theme: plain\n"+strings.Join(more, ""))
	cmd := exec.CommandContext(ctx, bin, "-F", config)
	// ssc's own files go to the test directory. ssh does not look at HOME.
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "SSC_LANG=en",
		"HOME="+dir, "XDG_CONFIG_HOME="+filepath.Join(dir, "settings"), "XDG_DATA_HOME="+filepath.Join(dir, "data"), "XDG_STATE_HOME="+filepath.Join(dir, "state"), "XDG_RUNTIME_DIR="+filepath.Join(dir, "run"), "SSH_AUTH_SOCK=")
	return open(t, cmd)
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
Host *
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  StrictHostKeyChecking accept-new
`, bastion, target, closed, me.Username, key, filepath.Join(dir, "known_hosts")))

	term := openSSC(t, dir, config)

	term.expect("3 of 3")
	term.send("P")
	term.expect("2 reachable, 1 not")
	term.send("sweb")
	term.expect("1 of 3")
	term.send("\r")
	term.expect("[target-reached]")
	term.send("hello\r")
	term.expect("[got hello]")
	// The remote command ends with code 3, which is not an ssh error.
	term.expect("Connection to web01 closed.")
	connections := filepath.Join(dir, "state", "ssc", "connections.jsonl")
	if last := state.Connections(connections, config); last["web01"].IsZero() || len(last) != 1 {
		t.Errorf("connections %v", last)
	}

	term.send("\x1b")
	term.expect("3 of 3")
	term.send("sbroken")
	term.expect("1 of 3")
	term.send("\r")
	term.expect("Press Enter to return to ssc.")
	term.send("\r")
	term.expect("ended with an error")
	if last := state.Connections(connections, config); len(last) != 1 {
		t.Errorf("a failed connection was remembered: %v", last)
	}
	term.send("\x1b")
	term.expect("3 of 3")
	term.send("q")
	term.exits()
}

// TestBastionAndTunnel logs in to a bastion once, with a question on the
// terminal, and then runs a tunnel without another one.
func TestBastionAndTunnel(t *testing.T) {
	// Socket paths must be short, and the test folders of macOS are not.
	dir, err := os.MkdirTemp("/tmp", "ssc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	bastionKey, targetKey := keygen(t, dir, "bastion_id", "secret"), keygen(t, dir, "target_id", "")
	target := sshd(t, dir, "target", targetKey+".pub")
	bastion := sshd(t, dir, "bastion", bastionKey+".pub")

	service, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = service.Close() }()
	go func() {
		for {
			conn, err := service.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("hello from the service"))
			_ = conn.Close()
		}
	}()
	local := freePort(t)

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
`, bastion, bastionKey, dir, target, targetKey, local, service.Addr(), me.Username, filepath.Join(dir, "known_hosts")))

	t.Cleanup(func() { // in case the test ends early
		_ = exec.Command("ssh", "-F", config, "-O", "exit", "gate").Run()
	})

	term := openSSC(t, dir, config)
	term.expect("2 of 2")
	term.send("\x1b[Bp")
	term.expect("Connect gate first, with b.")
	term.send("3")
	term.expect("disconnected")
	term.send("\r")
	term.expect("Enter passphrase")
	term.send("secret\r")
	term.expect("gate connected")
	term.send("1")
	term.expect("Reachable     ● yes") // checked without being asked
	term.send("p")
	term.expect("web01 reachable: yes")
	term.send("3")

	term.send("4")
	term.expect("stopped")
	if reachable(local) {
		t.Fatal("the port is open before the tunnel is")
	}
	term.send("\r")
	term.expect("Tunnel web01 is running") // no second question for the passphrase
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", local))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(conn)
	_ = conn.Close()
	if string(got) != "hello from the service" {
		t.Fatalf("through the tunnel came %q", got)
	}

	// Both outlive ssc and are found again.
	term.send("q")
	term.exits()
	term = openSSC(t, dir, config)
	term.expect("(2)  7 Lists") // both are among the sockets
	term.send("4")
	term.expect("running")
	term.send("\r")
	term.expect("Tunnel web01 stopped")
	for deadline := time.Now().Add(5 * time.Second); reachable(local); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the port is still open after the tunnel was stopped")
		}
	}
	term.send("3")
	term.expect("connected")
	term.send("\r")
	term.expect("gate disconnected")
	term.send("q")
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

func reachable(port int) bool {
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err == nil {
		_ = conn.Close()
	}
	return err == nil
}

// TestTeamListOnBastion reads a list from the jump host: without a question if
// ssh can log in by itself, and otherwise as soon as there is a connection.
func TestTeamListOnBastion(t *testing.T) {
	for name, c := range map[string]struct{ passphrase, options string }{
		"key only":       {},
		"shared login":   {passphrase: "secret", options: "ControlPath @DIR@/cm-%C"},
		"asks each time": {passphrase: "secret"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, err := os.MkdirTemp("/tmp", "ssc") // short, for the socket
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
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

			term := openSSC(t, dir, config, fmt.Sprintf("team_lists:\n  - name: infra\n    ssh: gate\n    path: %q\n", list))
			term.expect("2 of 2")
			if c.passphrase != "" {
				term.send("gl")
				term.expect("Enter passphrase")
				term.send(c.passphrase + "\r")
			}
			term.expect("New version of the team lists: infra")
			term.send("\x1b")
			time.Sleep(200 * time.Millisecond) // or Esc and g would be Alt+g
			term.send("g\r")
			term.expect("db01.example.com")
			term.send("\x1b[B\r")
			term.expect("Team list infra taken over")

			// A change goes back the same way.
			term.send("7")
			term.expect("gate.example.com")
			term.send("n\r")
			term.expect("New host in the team list infra")
			term.send("db02.example.com\r")
			term.expect("w saves them")
			term.send("w")
			term.expect("Save on gate")
			term.send("\x1b[B\r")
			if name == "asks each time" {
				term.expect("Enter passphrase")
				term.send(c.passphrase + "\r")
			}
			term.expect("Use the new version of infra")
			term.send("\x1b[B\r")
			term.expect("Team list infra taken over")
			if data, err := os.ReadFile(list); err != nil || !strings.HasSuffix(string(data), "\n  - name: db02.example.com\n") && !strings.Contains(string(data), "  - name: db02.example.com\njump_hosts:") {
				t.Errorf("error %v, list:\n%s", err, data)
			}
			term.send("q")
			term.exits()
			if data, err := os.ReadFile(filepath.Join(dir, "config.d", "zz-ssc-team.conf")); err != nil || !strings.Contains(string(data), "db01.example.com") {
				t.Errorf("error %v, file:\n%s", err, data)
			}
		})
	}
}

// TestCheckWithoutLogin makes sure that a check that nobody has asked for never
// logs in, even if ssh could do it without a question.
func TestCheckWithoutLogin(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ssc") // short, for the socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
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
	dir, err := os.MkdirTemp("/tmp", "ssc") // short, for the socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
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
	term.expect("3 of 3")
	term.send("6")
	term.expect("2 of 2")
	term.expect("shared")
	term.send("\x1b[Bd")
	term.expect("Really disconnect gate at once?")
	term.expect("web01")
	term.send("\x1b[B\r")
	term.expect("gate disconnected")
	select {
	case err := <-done:
		if err == nil {
			t.Error("the session must be cut off, not end by itself")
		}
	case <-time.After(5 * time.Second):
		t.Error("the session must end")
	}
	_ = in.Close()
	term.send("q")
	term.exits()
}
