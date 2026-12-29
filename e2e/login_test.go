package e2e

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/sshtest"
)

// greet is a host that asks for one line. Windows sends its lines like a terminal.
func greet(_ string, in io.Reader, out io.Writer) uint32 {
	_, _ = io.WriteString(out, "[target-reached]\r\n")
	line, _ := bufio.NewReader(newlines{in}).ReadString('\n')
	_, _ = fmt.Fprintf(out, "[got %s]\r\n", strings.TrimSpace(line))
	return 3
}

type newlines struct{ io.Reader }

func (n newlines) Read(p []byte) (int, error) {
	count, err := n.Reader.Read(p)
	for i := range p[:count] {
		if p[i] == '\r' {
			p[i] = '\n'
		}
	}
	return count, err
}

// TestOneTimeCode uses a jump host that wants a key and a code. Each code works only
// once, so everything behind it has to share the first login: a session, a check
// and a tunnel, on Windows as well, where the ssh cannot do that. Sessions on the
// jump host itself share it too.
func TestOneTimeCode(t *testing.T) {
	dir := shortDir(t)
	me, private := sshtest.Key(t, "")
	id := filepath.Join(dir, "id")
	writeFile(t, id, string(private))

	var codes, logins atomic.Int32
	gateKey, _ := sshtest.Key(t, "")
	gate := sshtest.Serve(t, sshtest.Only(me.PublicKey(), func(code string) bool {
		codes.Add(1)
		return code == "123456" && logins.Add(1) == 1
	}), gateKey, greet)
	targetKey, _ := sshtest.Key(t, "")
	target := sshtest.Serve(t, sshtest.Only(me.PublicKey(), nil), targetKey, greet)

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
			_, _ = conn.Write([]byte("hello from the service"))
			_ = conn.Close()
		}
	}()

	known := filepath.Join(dir, "known_hosts")
	at := func(port int, key ssh.Signer) string {
		return knownhosts.Line([]string{fmt.Sprintf("127.0.0.1:%d", port)}, key.PublicKey()) + "\n"
	}
	writeFile(t, known, at(gate, gateKey)+at(target, targetKey))
	local := freePort(t)
	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host gate
  Port %d
  ControlPath "%s/cm-%%C"
Host service
  Port %d
  ProxyJump gate
  LocalForward %d %s
Host plain
  Port %d
  ControlPath "%s/cm-%%C"
Host web01
  Port %d
  ProxyJump gate
Host *
  HostName 127.0.0.1
  User me
  IdentityFile "%s"
  IdentitiesOnly yes
  UserKnownHostsFile "%s"
  StrictHostKeyChecking yes
`, gate, filepath.ToSlash(dir), target, local, service.Addr(), target, filepath.ToSlash(dir), target, filepath.ToSlash(id), filepath.ToSlash(known)))

	dbgFile := filepath.Join(dir, "dbg")
	t.Setenv("SSC_DBG", dbgFile)
	term := openSSC(t, dir, config)
	term.sees("4 of 4")
	term.send("2")
	term.sees("○ disconnected")
	term.send(enter)
	term.sees(strings.TrimSpace(sshtest.Prompt))
	term.send("123456" + enter)
	term.sees("gate connected, further connections need no new login")

	for _, extra := range [][]string{{"gate"}, {"-T", "gate"}, {"gate", "command"}, {"plain"}, {"-o", "ControlPath=none", "plain"}, {"-o", "ControlPath=C:/none/x", "plain"}} {
		_ = os.Remove(dbgFile)
		cmd := ssc(t, dir, config)
		cmd.Args = append(append(cmd.Args[:1], "ssh", "-v", "-F", config), extra...)
		x := open(t, cmd)
		ok := false
		for i := 0; i < 60 && !ok; i++ {
			time.Sleep(100 * time.Millisecond)
			x.mu.Lock()
			ok = strings.Contains(ansi.Strip(x.out.String()), "[target-reached]")
			x.mu.Unlock()
		}
		x.mu.Lock()
		out := ansi.Strip(x.out.String())
		x.mu.Unlock()
		b, _ := os.ReadFile(dbgFile)
		t.Logf("VARIANT %q %v\n%s\nOUT %s", extra, ok, b, out[max(0, len(out)-900):])
	}
	t.Fatal("done")
	term.send("1", "sweb")
	term.sees("1 of 3")
	term.send(enter, enter)
	term.sees("[target-reached]")
	term.send("hello" + enter)
	term.sees("Connection to web01 closed.", "1 of 3") // code 3 is no error of ssh
	term.esc()
	term.sees("3 of 3")
	term.send("p") // the host that was found stays selected
	term.sees("web01 reachable: yes")

	term.send("3")
	term.sees("○ stopped")
	term.send(enter)
	term.sees("Tunnel service is running")
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", local))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(conn)
	_ = conn.Close()
	if string(got) != "hello from the service" {
		t.Errorf("through the tunnel came %q", got)
	}
	term.send(enter)
	term.sees("Tunnel service stopped")

	// The login outlives ssc.
	term.send("q")
	term.exits()
	term = openSSC(t, dir, config)
	term.sees("Jump hosts (1/")
	term.send("2")
	term.sees("● connected")
	term.send(enter)
	term.sees("gate disconnected")
	term.send("q")
	term.exits()
	if n := codes.Load(); n != 1 {
		t.Errorf("the jump host asked for %d codes, want 1", n)
	}
}
