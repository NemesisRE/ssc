//go:build !windows

package e2e

import (
	"bytes"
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
	hostKey := keygen(t, dir, name+"_host")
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

func keygen(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", path).CombinedOutput(); err != nil {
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
	go func() {
		_, _ = io.Copy(term, f)
		term.done <- cmd.Wait()
	}()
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

// TestSessionThroughBastion opens a shell on a target that only the bastion
// can reach by name, then returns to ssc.
func TestSessionThroughBastion(t *testing.T) {
	dir := t.TempDir()
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := keygen(t, dir, "id")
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

	bin := filepath.Join(dir, "ssc")
	build := exec.Command("go", "build", "-o", bin, "../cmd/ssc")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-F", config)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "SSC_LANG=en")
	term := open(t, cmd)

	term.expect("3 of 3")
	term.send("sweb")
	term.expect("1 of 3")
	term.send("\r")
	term.expect("[target-reached]")
	term.send("hello\r")
	term.expect("[got hello]")
	// The remote command ends with code 3, which is not an ssh error.
	term.expect("Connection to web01 closed.")

	term.send("\x1b")
	term.expect("3 of 3")
	term.send("sbroken")
	term.expect("1 of 3")
	term.send("\r")
	term.expect("Press Enter to return to ssc.")
	term.send("\r")
	term.expect("ended with an error")
	term.send("\x1b")
	term.expect("3 of 3")
	term.send("q")
	term.exits()
}
