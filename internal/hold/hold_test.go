package hold

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/NemesisRE/ssc/internal/sshtest"
)

// jumpHost connects to a server whose channels the test answers itself.
func jumpHost(t *testing.T, a, b net.Conn) (*ssh.Client, *ssh.ServerConn, <-chan ssh.NewChannel) {
	t.Helper()
	key, _ := sshtest.Key(t, "")
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(key)
	type accepted struct {
		conn     *ssh.ServerConn
		channels <-chan ssh.NewChannel
		err      error
	}
	server := make(chan accepted, 1)
	go func() {
		conn, channels, requests, err := ssh.NewServerConn(b, config)
		if err == nil {
			go ssh.DiscardRequests(requests)
		}
		server <- accepted{conn, channels, err}
	}()
	conn, channels, requests, err := ssh.NewClientConn(a, "gate:22", &ssh.ClientConfig{HostKeyCallback: ssh.FixedHostKey(key.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	s := <-server
	if s.err != nil {
		t.Fatal(s.err)
	}
	client := ssh.NewClient(conn, channels, requests)
	t.Cleanup(func() { _ = client.Close(); _ = s.conn.Close() })
	return client, s.conn, s.channels
}

// tcp returns both ends of a connection. Unlike net.Pipe it has a buffer, which the
// greeting of SSH needs.
func tcp(t *testing.T) (a, b net.Conn) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if a, err = net.Dial("tcp", l.Addr().String()); err == nil {
		b, err = l.Accept()
	}
	if err != nil {
		t.Fatal(err)
	}
	return a, b
}

// held is a login that is served.
type held struct {
	name  string
	known string          // the file with the host key of its server
	ended <-chan struct{} // closed at the end
}

func holding(t *testing.T, client *ssh.Client, wrap ...func(net.Listener) net.Listener) held {
	t.Helper()
	dir, err := os.MkdirTemp("", "ssc") // a socket needs a short path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	name, err := Name(dir, []byte(filepath.Base(dir)))
	if err != nil {
		t.Fatal(err)
	}
	l, err := Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range wrap {
		l = w(l)
	}
	known := filepath.Join(dir, "known")
	s, err := NewServer(client, known, "me@gate:22")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	go func() { Serve(ctx, s, l); close(done) }()
	t.Cleanup(func() { cancel(); wait(t, done, "the end of the login") })
	return held{name, known, done}
}

func wait[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("waited in vain for %s", what)
		panic("not reached")
	}
}

// heldLogin is a login to a jump host that forwards and runs commands.
func heldLogin(t *testing.T, session sshtest.Session) held {
	t.Helper()
	user, _ := sshtest.Key(t, "")
	host, _ := sshtest.Key(t, "")
	port := sshtest.Serve(t, sshtest.Only(user.PublicKey(), nil), host, session)
	client, err := ssh.Dial("tcp", (&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}).String(), &ssh.ClientConfig{
		User: "me", Auth: []ssh.AuthMethod{ssh.PublicKeys(user)}, HostKeyCallback: ssh.FixedHostKey(host.PublicKey()),
	})
	if err != nil {
		t.Fatal(err)
	}
	return holding(t, client)
}

func TestConnect(t *testing.T) {
	login := heldLogin(t, nil)
	name, ended := login.name, login.ended
	if !Alive(t.Context(), name) {
		t.Fatal("the login is there")
	}
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		conn, err := target.Accept()
		if err != nil {
			return
		}
		// It speaks first, so nothing may get lost behind the answer of ssc.
		_, _ = io.WriteString(conn, "welcome\n")
		line, _ := bufio.NewReader(conn).ReadString('\n')
		_, _ = io.WriteString(conn, "got "+line)
		_ = conn.Close()
	}()
	in, typed := io.Pipe() // as from ssh, it stays open
	defer func() { _ = typed.Close() }()
	go func() { _, _ = io.WriteString(typed, "hello\n") }()
	var out bytes.Buffer
	if err := Proxy(t.Context(), name, target.Addr().String(), in, &out); err != nil || out.String() != "welcome\ngot hello\n" {
		t.Errorf("got %q, %v", out.String(), err)
	}

	_ = target.Close()
	if _, err := Dial(t.Context(), name, target.Addr().String()); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("the reason of the jump host is missing: %v", err)
	}
	if !Alive(t.Context(), name) {
		t.Error("a target that does not answer must not end the login")
	}
	if err := Exit(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	wait(t, ended, "the end of the login")
	if Alive(t.Context(), name) || Exit(t.Context(), name) == nil {
		t.Error("the login is still there")
	}
}

// slowEnd is a computer with too much to do.
type slowEnd struct{ net.Listener }

func (l slowEnd) Close() error {
	time.Sleep(200 * time.Millisecond)
	return l.Listener.Close()
}

// Who has ended a login must not find it again, for example when asking right away
// whether it is still there, or when logging in anew.
func TestExitIsTheEnd(t *testing.T) {
	a, b := tcp(t)
	client, _, _ := jumpHost(t, a, b)
	name := holding(t, client, func(l net.Listener) net.Listener { return slowEnd{l} }).name
	if err := Exit(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	if Alive(t.Context(), name) {
		t.Error("the login is still there")
	}
}

// What is no request gets no answer, and does not disturb the others.
func TestNoRequest(t *testing.T) {
	name := heldLogin(t, nil).name
	for _, text := range []string{"hello\n", "\n", strings.Repeat("x", 2*maxLine)} {
		conn, err := dial(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		_, _ = io.WriteString(conn, text)
		if got, err := io.ReadAll(conn); len(got) > 0 || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("%.10q: answer %q, %v", text, got, err)
		}
		_ = conn.Close()
	}
	if !Alive(t.Context(), name) {
		t.Error("the login is gone")
	}
}

func TestReadLine(t *testing.T) {
	in := strings.NewReader("ok\r\nSSH-2.0-x\n")
	if line, err := readLine(in); line != "ok" || err != nil {
		t.Errorf("got %q, %v", line, err)
	}
	if rest, _ := io.ReadAll(in); string(rest) != "SSH-2.0-x\n" {
		t.Errorf("it took too much, left is %q", rest)
	}
	if _, err := readLine(strings.NewReader("ok")); err == nil {
		t.Error("a line without an end")
	}
	if _, err := readLine(strings.NewReader(strings.Repeat("x", maxLine+1))); !errors.Is(err, bufio.ErrTooLong) {
		t.Errorf("a line without an end: %v", err)
	}
}

// If the jump host goes away, the process must not stay.
func TestLostConnection(t *testing.T) {
	a, b := tcp(t)
	client, server, _ := jumpHost(t, a, b)
	login := holding(t, client)
	name, ended := login.name, login.ended
	_ = server.Close()
	wait(t, ended, "the end of the login")
	if Alive(t.Context(), name) {
		t.Error("the login is still there")
	}
}

// wire is a network in memory, so that a test can move the clock. What it sends gets
// lost once cut is set.
type wire struct {
	net.Conn // only for the rest of the interface
	in, out  chan []byte
	left     []byte
	cut      atomic.Bool
	closed   chan struct{}
	close    func()
}

func wires() (a, b *wire) {
	to, from := make(chan []byte, 100), make(chan []byte, 100)
	a, b = &wire{in: from, out: to, closed: make(chan struct{})}, &wire{in: to, out: from, closed: make(chan struct{})}
	for _, w := range []*wire{a, b} {
		w.close = sync.OnceFunc(func() { close(w.closed) })
	}
	return a, b
}

func (w *wire) Read(p []byte) (int, error) {
	if len(w.left) == 0 {
		select {
		case w.left = <-w.in:
		case <-w.closed:
			return 0, io.EOF
		}
	}
	n := copy(p, w.left)
	w.left = w.left[n:]
	return n, nil
}

func (w *wire) Write(p []byte) (int, error) {
	if !w.cut.Load() {
		w.out <- bytes.Clone(p)
	}
	return len(p), nil
}

func (w *wire) Close() error         { w.close(); return nil }
func (w *wire) LocalAddr() net.Addr  { return &net.TCPAddr{} }
func (w *wire) RemoteAddr() net.Addr { return &net.TCPAddr{} }

// After the computer slept, the network can be dead without anybody saying so.
func TestKeepAlive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := wires()
		client, _, _ := jumpHost(t, a, b)
		dead := make(chan struct{})
		go keepAlive(t.Context(), client, func() { close(dead) })
		time.Sleep(10 * time.Minute)
		select {
		case <-dead:
			t.Fatal("the jump host still answers")
		default:
		}
		a.cut.Store(true)
		start := time.Now()
		<-dead
		if took := time.Since(start); took > time.Minute {
			t.Errorf("noticed after %v", took)
		}
	})
}

// A login can be held although the jump host is gone. Only asking it tells.
func TestSilent(t *testing.T) {
	a, b := wires()
	client, _, _ := jumpHost(t, a, b)
	h := holding(t, client)
	if Silent(t.Context(), h.name, 10*time.Second) {
		t.Error("the jump host answers")
	}
	a.cut.Store(true)
	if !Alive(t.Context(), h.name) || !Silent(t.Context(), h.name, 100*time.Millisecond) {
		t.Error("the login is held, but the jump host does not answer")
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if Silent(stopped, h.name, time.Second) {
		t.Error("the user has stopped the question, which says nothing")
	}
	if Silent(t.Context(), h.name+"x", time.Second) {
		t.Error("there is no login")
	}
}
