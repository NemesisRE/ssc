package hold

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/sshtest"
)

// through is what the ssh of the user is for a held login: a client of its server.
func through(t *testing.T, login held) *ssh.Client {
	t.Helper()
	near, far := tcp(t)
	go func() {
		_ = ProxySession(t.Context(), login.name, far, far)
		_ = far.Close()
	}()
	check, err := knownhosts.New(login.known)
	if err != nil {
		t.Fatal(err)
	}
	conn, channels, requests, err := ssh.NewClientConn(near, ServerName+":22", &ssh.ClientConfig{User: "me", HostKeyCallback: check})
	if err != nil {
		t.Fatal(err)
	}
	client := ssh.NewClient(conn, channels, requests)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestSession(t *testing.T) {
	login := heldLogin(t, func(command string, in io.Reader, out io.Writer) uint32 {
		text, _ := io.ReadAll(in)
		_, _ = io.WriteString(out, command+": "+string(text))
		return 3
	})
	if !Room(t.Context(), login.name) {
		t.Error("the jump host allows more sessions")
	}
	for _, command := range []string{"first", "second"} {
		s, err := through(t, login).NewSession()
		if err != nil {
			t.Fatal(err)
		}
		s.Stdin = strings.NewReader("typed")
		out, err := s.Output(command)
		if e, ok := errors.AsType[*ssh.ExitError](err); !ok || e.ExitStatus() != 3 {
			t.Errorf("%s: want exit code 3, got %v", command, err)
		}
		if string(out) != command+": typed" {
			t.Errorf("got %q", out)
		}
	}
	if !Alive(t.Context(), login.name) {
		t.Error("the end of a session must not end the login")
	}
}

// ssh does not wait with its input until the command runs, and a server drops what
// comes too early.
func TestInputWaits(t *testing.T) {
	a, b := tcp(t)
	client, _, channels := jumpHost(t, a, b)
	login := holding(t, client)
	type side struct {
		ssh.Channel
		requests <-chan *ssh.Request
	}
	accepted := make(chan side, 1)
	go func() {
		for c := range channels {
			if ch, requests, err := c.Accept(); err == nil {
				accepted <- side{ch, requests}
			}
		}
	}()
	c, requests, err := through(t, login).OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(requests)
	if _, err := io.WriteString(c, "early"); err != nil {
		t.Fatal(err)
	}
	host := wait(t, accepted, "the session")
	read := make(chan string)
	go func() {
		text := make([]byte, 5)
		_, _ = io.ReadFull(host, text)
		read <- string(text)
	}()
	go func() { _, _ = c.SendRequest("env", true, ssh.Marshal(struct{ Name, Value string }{"LANG", "C"})) }()
	r := wait(t, host.requests, "the variable")
	time.Sleep(50 * time.Millisecond)
	select {
	case text := <-read:
		t.Fatalf("%q came before the command", text)
	default:
	}
	_ = r.Reply(true, nil)
	go func() { _, _ = c.SendRequest("shell", true, nil) }()
	if r = wait(t, host.requests, "the shell"); r.Type != "shell" {
		t.Fatalf("got the request %s", r.Type)
	}
	_ = r.Reply(true, nil)
	if text := wait(t, read, "the input"); text != "early" {
		t.Errorf("got %q", text)
	}
}

// A jump host can limit the sessions of a login. ssh has to see why it gets none.
func TestNoRoom(t *testing.T) {
	a, b := tcp(t)
	client, _, channels := jumpHost(t, a, b)
	login := holding(t, client)
	go func() {
		for c := range channels {
			_ = c.Reject(ssh.ResourceShortage, "too many sessions")
		}
	}()
	if Room(t.Context(), login.name) {
		t.Error("the jump host refuses more sessions")
	}
	_, err := through(t, login).NewSession()
	if e, ok := errors.AsType[*ssh.OpenChannelError](err); !ok || e.Reason != ssh.ResourceShortage || e.Message != "too many sessions" {
		t.Errorf("got %v", err)
	}
}

// The jump host only reaches the agent of a session that lends it, and only as long as
// this session is there.
func TestLendAgent(t *testing.T) {
	a, b := tcp(t)
	client, server, channels := jumpHost(t, a, b)
	login := holding(t, client)
	go func() {
		for c := range channels {
			ch, requests, err := c.Accept()
			if err != nil {
				return
			}
			go func() {
				for r := range requests {
					_ = r.Reply(true, nil)
				}
				_ = ch.Close()
			}()
		}
	}()
	reached := func() string { // the comment of the key in the agent
		c, requests, err := server.OpenChannel(agentChannel, nil)
		if err != nil {
			return err.Error()
		}
		defer func() { _ = c.Close() }()
		go ssh.DiscardRequests(requests)
		keys, err := agent.NewClient(c).List()
		if err != nil || len(keys) != 1 {
			t.Fatalf("%d keys, %v", len(keys), err)
		}
		return keys[0].Comment
	}
	session := func(comment string, lend bool) *ssh.Client {
		_, private := sshtest.Key(t, "")
		key, err := ssh.ParseRawPrivateKey(private)
		if err != nil {
			t.Fatal(err)
		}
		ring := agent.NewKeyring()
		if err := ring.Add(agent.AddedKey{PrivateKey: key, Comment: comment}); err != nil {
			t.Fatal(err)
		}
		c := through(t, login)
		if err := agent.ForwardToAgent(c, ring); err != nil {
			t.Fatal(err)
		}
		s, err := c.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		if lend {
			if err := agent.RequestAgentForwarding(s); err != nil {
				t.Fatal(err)
			}
		}
		return c
	}
	session("private", false)
	if got := reached(); !strings.Contains(got, "no agent") {
		t.Fatalf("nobody lends an agent, got %s", got)
	}
	session("first", true)
	second := session("second", true)
	if got := reached(); got != "second" {
		t.Errorf("want the latest session, got %s", got)
	}
	_ = second.Close()
	for got := ""; got != "first"; { // the end needs a moment to arrive
		select {
		case <-t.Context().Done():
			t.Fatal(got)
		default:
		}
		if got = reached(); got != "first" && got != "second" && !strings.Contains(got, "connect failed") {
			t.Fatalf("got %s", got)
		}
	}
}

func TestTarget(t *testing.T) {
	a, b := tcp(t)
	client, _, _ := jumpHost(t, a, b)
	file := filepath.Join(t.TempDir(), "new", "known")
	if _, err := NewServer(client, file, "me@gate.example.com:22"); err != nil {
		t.Fatal(err)
	}
	if got := Target(file); got != "me@gate.example.com:22" {
		t.Errorf("got %q", got)
	}
	if got := Target(file + "x"); got != "" {
		t.Errorf("no file, but %q", got)
	}
	if err := os.WriteFile(file, []byte("ssc-login ssh-ed25519 AAAA"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Target(file); got != "" {
		t.Errorf("a line without a target, but %q", got)
	}
}
