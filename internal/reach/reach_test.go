package reach

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// server answers every connection with text and returns its settings.
func server(t *testing.T, text string) sshconfig.Settings {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte(text))
			t.Cleanup(func() { _ = conn.Close() }) // it stays open until then
		}
	}()
	host, port, _ := net.SplitHostPort(l.Addr().String())
	return sshconfig.Settings{HostName: host, Port: port}
}

func TestDirect(t *testing.T) {
	c := Checker{Timeout: 300 * time.Millisecond}
	up := c.Check(context.Background(), server(t, "Welcome\r\nSSH-2.0-OpenSSH_9.6p1 Ubuntu-3\r\n"))
	if up.State != Up || up.Server != "OpenSSH_9.6p1" {
		t.Errorf("got %+v", up)
	}
	if silent := c.Check(context.Background(), server(t, "")); silent.State != Down || !errors.Is(silent.Err, ErrNoAnswer) {
		t.Errorf("a server that says nothing: %+v", silent)
	}
	closed := server(t, "")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, closed.Port, _ = net.SplitHostPort(l.Addr().String())
	_ = l.Close()
	if r := c.Check(context.Background(), closed); r.State != Down || r.Err == nil {
		t.Errorf("a closed port: %+v", r)
	}
	if r := c.Check(context.Background(), sshconfig.Settings{ProxyCommand: "nc %h %p"}); r.State != Unknown {
		t.Errorf("a ProxyCommand: %+v", r)
	}
}

func TestFailure(t *testing.T) {
	for stderr, want := range map[string]struct {
		state State
		text  string
	}{
		"channel 0: open failed: connect failed: Connection refused\r\nstdio forwarding failed\r\n":   {Down, "Connection refused"},
		"channel 0: open failed: administratively prohibited: open failed\r\nstdio forwarding failed": {Unknown, "allow"},
		"Stdio forwarding request failed: Session open refused by peer":                               {Down, "cannot connect"},
		"me@192.0.2.1: Permission denied (publickey,keyboard-interactive).":                           {Unknown, "Permission denied"},
		"": {Down, "no answer"},
	} {
		if got := Failure(stderr); got.State != want.state || !strings.Contains(got.Err.Error(), want.text) {
			t.Errorf("%q: got %+v", stderr, got)
		}
	}
}

// Behind a jump host, ssh knows more than the error while reading.
func TestWhy(t *testing.T) {
	broken := errors.New("broken pipe")
	p := &process{}
	p.stderr.WriteString("channel 0: open failed: connect failed: Connection refused\r\n")
	if got := Why(t.Context(), p, broken); !errors.Is(got, broken) {
		t.Errorf("ssh has not ended the connection, but the reason is %v", got)
	}
	p.ended.Store(true)
	if got := Why(t.Context(), p, broken); got == nil || got.Error() != "Connection refused" {
		t.Errorf("the reason of ssh is missing: %v", got)
	}
	late, cancel := context.WithCancel(t.Context())
	cancel()
	if got := Why(late, p, broken); !errors.Is(got, ErrNoAnswer) {
		t.Errorf("out of time, but the reason is %v", got)
	}
}

func TestStuckWithoutSSH(t *testing.T) {
	c := Checker{SSH: sshconfig.Resolver{SSH: filepath.Join(t.TempDir(), "ssh")}, Timeout: Timeout}
	if c.Stuck(t.Context(), "gate") {
		t.Error("an ssh that does not start says nothing about the jump host")
	}
}
