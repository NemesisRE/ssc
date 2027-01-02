package fleet

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/sshtest"
)

// lab is an SSH config whose hosts are all on this computer.
type lab struct {
	t      *testing.T
	dir    string
	user   ssh.Signer
	config strings.Builder
	known  strings.Builder
}

func newLab(t *testing.T) *lab {
	l := &lab{t: t, dir: t.TempDir()}
	user, private := sshtest.Key(t, "")
	l.user = user
	l.write("id", string(private))
	fmt.Fprintf(&l.config, "Host *\n  User me\n  HostName 127.0.0.1\n  IdentityAgent none\n  IdentitiesOnly yes\n  IdentityFile \"%s\"\n  UserKnownHostsFile \"%s\"\n",
		filepath.ToSlash(filepath.Join(l.dir, "id")), filepath.ToSlash(filepath.Join(l.dir, "known")))
	return l
}

func (l *lab) write(name, text string) string {
	l.t.Helper()
	path := filepath.Join(l.dir, name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		l.t.Fatal(err)
	}
	return path
}

func (l *lab) host(name string, port int, more string) {
	fmt.Fprintf(&l.config, "Host %s\n  Port %d\n%s", name, port, more)
}

// serve starts a server that ssh trusts and returns its port.
func (l *lab) serve(session sshtest.Session) int {
	key, _ := sshtest.Key(l.t, "")
	port := sshtest.Serve(l.t, sshtest.Only(l.user.PublicKey(), nil), key, session)
	l.trust(port, key)
	return port
}

func (l *lab) trust(port int, key ssh.Signer) {
	l.known.WriteString(knownhosts.Line([]string{net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}, key.PublicKey()) + "\n")
}

func (l *lab) run(ctx context.Context, limit time.Duration, command string, targets ...Target) map[string]Result {
	l.t.Helper()
	l.write("known", l.known.String())
	r := Runner{SSH: sshconfig.Resolver{Config: l.write("config", l.config.String())}, Timeout: limit}
	run := r.Start(ctx, targets, command)
	out := map[string]Result{}
	for n := range run.Results {
		out[n.Host] = n
	}
	run.Wait()
	return out
}

func TestResults(t *testing.T) {
	l := newLab(t)
	port := l.serve(func(command string, in io.Reader, out io.Writer) uint32 {
		if rest, _ := io.ReadAll(in); len(rest) > 0 {
			t.Errorf("input %q", rest)
		}
		_, _ = fmt.Fprintf(out, "ran %q\r\n", command)
		return map[string]uint32{"fail": 3, "lost": 255}[command]
	})
	l.host("web01 web02", port, "  RemoteCommand other\n  RequestTTY force\n  LocalForward 1 localhost:1\n")
	strange, _ := sshtest.Key(t, "")
	l.host("unknown", sshtest.Serve(t, sshtest.Only(l.user.PublicKey(), nil), strange, nil), "")
	nobody, _ := sshtest.Key(t, "")
	key, _ := sshtest.Key(t, "")
	refuses := sshtest.Serve(t, sshtest.Only(nobody.PublicKey(), nil), key, nil)
	l.trust(refuses, key)
	l.host("refused", refuses, "")
	hangs, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hangs.Close() })
	go func() {
		for {
			conn, err := hangs.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	l.host("hangup", hangs.Addr().(*net.TCPAddr).Port, "")
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l.host("closed", closed.Addr().(*net.TCPAddr).Port, "")
	_ = closed.Close()

	got := l.run(t.Context(), time.Minute, "uptime", Target{Host: "web01"}, Target{Host: "web02"}, Target{Host: "unknown"}, Target{Host: "closed"}, Target{Host: "refused"}, Target{Host: "hangup"})
	a, b := got["web01"], got["web02"]
	if a.State != Done || a.Text != `ran "uptime"` || !a.Same(b) {
		t.Errorf("web01 %+v, web02 %+v", a, b)
	}
	if r := got["unknown"]; r.State != Disconnected || !strings.Contains(r.Reason, "not known yet") {
		t.Errorf("a host key was trusted without a question: %+v", r)
	}
	if r := got["closed"]; r.State != Disconnected || strings.Contains(r.Reason, "port") || r.Reason == "" {
		t.Errorf("closed: %+v", r)
	}
	if r := got["refused"]; r.State != Disconnected || r.Reason != "the login does not work without a question (publickey)" {
		t.Errorf("refused: %+v", r)
	}
	if r := got["hangup"]; r.State != Disconnected || r.Reason != "the host has closed the connection" {
		t.Errorf("hangup: %+v", r)
	}
	if r := l.run(t.Context(), time.Minute, "fail", Target{Host: "web01"})["web01"]; r.State != Failed || r.Code != 3 || r.Same(a) {
		t.Errorf("%+v", r)
	}
	if r := l.run(t.Context(), time.Minute, "lost", Target{Host: "web01"})["web01"]; r.State != Failed || r.Code != 255 {
		t.Errorf("the command itself can return 255: %+v", r)
	}
	// This would start a program here if ssh took it for an option.
	evil := "-oProxyCommand=touch " + filepath.ToSlash(filepath.Join(l.dir, "evil"))
	if r := l.run(t.Context(), time.Minute, evil, Target{Host: "web01"})["web01"]; r.State != Done || !strings.Contains(r.Text, "ProxyCommand") {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(l.dir, "evil")); err == nil {
		t.Error("a command became an option of ssh")
	}
}

func TestLimitsAndStop(t *testing.T) {
	l := newLab(t)
	var now, most atomic.Int32
	quit := make(chan struct{})
	started := make(chan struct{}, 100)
	port := l.serve(func(command string, _ io.Reader, out io.Writer) uint32 {
		n := now.Add(1)
		defer now.Add(-1)
		for m := most.Load(); n > m; m = most.Load() {
			if most.CompareAndSwap(m, n) {
				break
			}
		}
		_, _ = io.WriteString(out, "begin\n")
		started <- struct{}{}
		if command == "hang" {
			<-quit
		} else {
			time.Sleep(200 * time.Millisecond)
		}
		return 0
	})
	t.Cleanup(func() { close(quit) })
	var direct, behind []Target
	for i := range 14 {
		name := fmt.Sprintf("web%02d", i)
		l.host(name, port, "")
		direct = append(direct, Target{Host: name})
	}
	gate := l.serve(nil)
	l.host("gate", gate, "")
	for i := range 8 {
		name := fmt.Sprintf("db%02d", i)
		l.host(name, port, "  ProxyJump gate\n")
		behind = append(behind, Target{Host: name, Jump: "gate"})
	}
	for host, r := range l.run(t.Context(), time.Minute, "x", direct...) {
		if r.State != Done {
			t.Errorf("%s: %+v", host, r)
		}
	}
	if n := most.Swap(0); n > atOnce {
		t.Errorf("%d at the same time", n)
	}
	for host, r := range l.run(t.Context(), time.Minute, "x", behind...) {
		if r.State != Done {
			t.Errorf("%s: %+v", host, r)
		}
	}
	if n := most.Swap(0); n > behindJump {
		t.Errorf("%d behind the jump host at the same time", n)
	}
	if r := l.run(t.Context(), 2*time.Second, "hang", direct[0])[direct[0].Host]; r.State != TooSlow || r.Text != "begin" {
		t.Errorf("time limit: %+v", r)
	}

	for len(started) > 0 {
		<-started
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-started; cancel() }()
	count := map[State]int{}
	for _, r := range l.run(ctx, time.Minute, "hang", direct...) {
		count[r.State]++
	}
	if count[Stopped] == 0 || count[Skipped] < len(direct)-atOnce || count[Stopped]+count[Skipped] != len(direct) {
		t.Errorf("after stopping: %v", count)
	}
}

// Whoever stops while the first host still logs in to the jump host waits for nobody else.
func TestStopBehindJumpHost(t *testing.T) {
	release := make(chan struct{})
	run := Each(t.Context(), []Target{{Host: "db01", Jump: "gate"}, {Host: "db02", Jump: "gate"}},
		func(_ context.Context, t Target, _ func(Result)) (Result, bool) {
			<-release
			return Result{Host: t.Host, State: Stopped}, false
		})
	if r := <-run.Results; r.Host != "db01" || r.State != Running {
		t.Errorf("first: %+v", r)
	}
	run.Stop()
	if r := <-run.Results; r.Host != "db02" || r.State != Skipped {
		t.Errorf("behind it: %+v", r)
	}
	close(release)
	run.Wait()
}

// A jump host that refuses the login must not be asked again for every host behind it.
func TestJumpHostRefuses(t *testing.T) {
	l := newLab(t)
	key, _ := sshtest.Key(t, "")
	var mu sync.Mutex
	logins := 0
	refuse := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
		mu.Lock()
		defer mu.Unlock()
		logins++
		return nil, fmt.Errorf("no")
	}}
	port := sshtest.Serve(t, refuse, key, nil)
	l.trust(port, key)
	l.host("gate", port, "")
	open := l.serve(nil)
	l.host("open", open, "")
	var targets []Target
	for i := range 4 {
		name := fmt.Sprintf("web%02d", i)
		l.host(name, 1, "  ProxyJump gate\n")
		targets = append(targets, Target{Host: name, Jump: "gate"})
	}
	l.host("far01 far02", 1, "  ProxyJump open\n")
	got := l.run(t.Context(), time.Minute, "x", append(targets, Target{Host: "far01", Jump: "open"}, Target{Host: "far02", Jump: "open"})...)
	if first := got["web00"]; first.State != Disconnected || !strings.Contains(first.Reason, "Permission denied") || first.Text != "" {
		t.Errorf("first: %+v", first)
	}
	for _, target := range targets[1:] {
		if r := got[target.Host]; r.State != Skipped || !strings.Contains(r.Reason, "gate") {
			t.Errorf("%+v", r)
		}
	}
	if logins != 1 {
		t.Errorf("%d logins", logins)
	}
	// Here only the hosts are at fault, so each of them gets its turn.
	if a, b := got["far01"], got["far02"]; a.State != Disconnected || !strings.Contains(a.Reason, "refused") || !a.Same(b) {
		t.Errorf("%+v, %+v", a, b)
	}
}

func TestOutput(t *testing.T) {
	for in, want := range map[string]string{
		"a\x1b[31mred\x1b[0m\r\nb\n\n": "ared\nb",
		"10%\r20%\r\n":                 "10%\n20%",
		"\x1b]0;title\a\x1b[2Jx":       "<U+001B>]0;title<U+0007>x",
		"a\u202eb \xff":                "a<U+202E>b \ufffd",
		"a\tb\n\tc":                    "a       b\n        c",
		"1\u00a0024":                   "1 024",
	} {
		if got := clean([]byte(in)); got != want {
			t.Errorf("%q became %q, not %q", in, got, want)
		}
	}
	write := func(size int, end string) Output {
		var c collector
		for _, part := range []string{strings.Repeat("ä", size), end} {
			for chunk := []byte(part); len(chunk) > 0; {
				n, _ := c.Write(chunk[:min(len(chunk), 32<<10-1)])
				chunk = chunk[n:]
			}
		}
		return c.output()
	}
	a, b := write(1<<20, "end"), write(1<<20+1, "end")
	if a.Sum == b.Sum || !strings.HasSuffix(a.Text, "äend") || !strings.Contains(a.Text, "ä\n[… 1921 KiB left out …]\nä") || len(a.Text) > 3*keepBytes || strings.Contains(a.Text, "\ufffd") {
		t.Errorf("%d bytes, %q", len(a.Text), a.Text[len(a.Text)-40:])
	}
	if c := write(40<<10, "end"); c.Text != strings.Repeat("ä", 40<<10)+"end" {
		t.Error("an output that fits is not complete")
	}
}

func TestReason(t *testing.T) {
	for log, want := range map[string]string{
		"packet.c:sshpkt_vfatal():1914 (pid=4048): Connection closed by 192.0.2.1 port 22\r\n":                  "the host has closed the connection",
		"packet.c:sshpkt_vfatal():2085 (bin=/usr/bin/ssh, pid=2187): Connection reset by 192.0.2.1 port 22\r\n": "the host has closed the connection",
		"ssh: connect to host 192.0.2.1 port 22: Connection timed out\n":                                        "no answer",
		"ssh: connect to host web01 port 22: No route to host\n":                                                "No route to host",
		"banner exchange: Connection to 192.0.2.1 port 22: Unknown error\r\n":                                   "the host has closed the connection",
		"banner exchange: Connection to UNKNOWN port -1: Connection refused\r\n":                                "Connection refused",
		"Connection timed out during banner exchange\nConnection to 192.0.2.1 port 22 timed out":                "no answer",
		"@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @\nHost key verification failed.\n":                 "the host key is not the known one, H compares them",
	} {
		if got := reason(log); got != want {
			t.Errorf("%q: %q", log, got)
		}
	}
	// The ssh of older systems says nothing about the end of a connection.
	refused := "me@gate: Permission denied (publickey)."
	if !noWay(Target{Jump: "gate"}, "", refused) || noWay(Target{Jump: "gate", Open: true}, "", refused) || noWay(Target{}, "", refused) {
		t.Error("a refused login to the jump host")
	}
}
