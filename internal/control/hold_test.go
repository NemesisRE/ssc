package control_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/cli"
	"github.com/NemesisRE/ssc/internal/connect"
	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/state"
)

// TestMain lets the test program take the place of ssc, which starts itself to
// hold a login and as a ProxyCommand.
func TestMain(m *testing.M) {
	for _, a := range os.Args {
		if a == control.HoldCommand || a == control.ProxyCommand || a == connect.ConnectedCommand {
			os.Exit(cli.Run(context.Background(), "test", os.Args[1:], os.Stdout, os.Stderr))
		}
	}
	os.Exit(m.Run())
}

func newKey(t *testing.T) (ssh.Signer, ed25519.PrivateKey) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return signer, private
}

// serve runs a small SSH server that forwards connections and answers every
// command with greeting.
func serve(t *testing.T, config *ssh.ServerConfig, greeting string) string {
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
			go func() {
				_, channels, requests, err := ssh.NewServerConn(conn, config)
				if err != nil {
					_ = conn.Close()
					return
				}
				go ssh.DiscardRequests(requests)
				for c := range channels {
					go channel(c, greeting)
				}
			}()
		}
	}()
	return l.Addr().String()
}

func channel(c ssh.NewChannel, greeting string) {
	if c.ChannelType() == "direct-tcpip" {
		var to struct {
			Host     string
			Port     uint32
			From     string
			FromPort uint32
		}
		_ = ssh.Unmarshal(c.ExtraData(), &to)
		conn, err := net.Dial("tcp", net.JoinHostPort(to.Host, fmt.Sprint(to.Port)))
		if err != nil {
			_ = c.Reject(ssh.ConnectionFailed, "Connection refused")
			return
		}
		ch, requests, err := c.Accept()
		if err != nil {
			return
		}
		go ssh.DiscardRequests(requests)
		go func() { _, _ = io.Copy(conn, ch); _ = conn.Close() }()
		_, _ = io.Copy(ch, conn)
		_ = ch.Close()
		return
	}
	ch, requests, err := c.Accept()
	if err != nil {
		return
	}
	for r := range requests {
		_ = r.Reply(r.Type == "exec", nil)
		if r.Type == "exec" {
			_, _ = io.WriteString(ch, greeting)
			_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
			_ = ch.Close()
		}
	}
}

// TestHold logs in to a jump host with a key that has a passphrase and a code,
// and then uses this login with the real ssh. This is what happens on Windows.
func TestHold(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	// The path of a user name can have a space, and sockets need a short one.
	dir, err := os.MkdirTemp("", "ssc x")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(path)
	}
	user, private := newKey(t)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(private, "", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	id := write("id", string(pem.EncodeToMemory(block)))

	bastionKey, _ := newKey(t)
	bastionConfig := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if !bytes.Equal(key.Marshal(), user.PublicKey().Marshal()) {
			return nil, errors.New("unknown key")
		}
		return nil, &ssh.PartialSuccessError{Next: ssh.ServerAuthCallbacks{
			KeyboardInteractiveCallback: func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
				a, err := ask("", "", []string{"Verification code: "}, []bool{false})
				if err != nil || len(a) != 1 || a[0] != "123456" {
					return nil, errors.New("wrong code")
				}
				return nil, nil
			},
		}}
	}}
	bastionConfig.AddHostKey(bastionKey)
	bastion := serve(t, bastionConfig, "")
	targetKey, _ := newKey(t)
	targetConfig := &ssh.ServerConfig{NoClientAuth: true}
	targetConfig.AddHostKey(targetKey)
	target := serve(t, targetConfig, "hello from the target")

	port := func(address string) string { _, p, _ := net.SplitHostPort(address); return p }
	known := write("known", knownhosts.Line([]string{target}, targetKey.PublicKey())+"\n")
	config := write("config", fmt.Sprintf("Host gate\n  HostName 127.0.0.1\n  Port %s\n  IdentityFile \"%s\"\n  IdentitiesOnly yes\n  IdentityAgent none\nHost web01\n  HostName 127.0.0.1\n  Port %s\n  ProxyJump gate\nHost *\n  User me\n  UserKnownHostsFile \"%s\"\n",
		port(bastion), id, port(target), known))

	ctx := context.Background()
	r := sshconfig.Resolver{Config: config}
	m := control.New(r)
	m.Dir, m.Children = dir, true
	gate := sshconfig.Bastion{Dest: "gate", Settings: r.Resolve(ctx, "gate")}
	web := r.Resolve(ctx, "web01")
	if web.Err != nil || !m.CanShare(gate.Settings) {
		t.Fatalf("settings %+v, %+v", gate.Settings, web)
	}
	login := func(input string) (string, bool) {
		cmd := m.OpenBastion(ctx, gate)
		var out bytes.Buffer
		cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(input), &out, &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
		for range 200 {
			select {
			case <-done:
				return out.String(), false
			case <-time.After(50 * time.Millisecond):
				if m.BastionOpen(ctx, gate) {
					return "", true
				}
			}
		}
		t.Fatal("the login neither works nor fails")
		return "", false
	}

	if out, ok := login("secret\n123456\n"); ok || !strings.Contains(out, "not known yet") {
		t.Fatalf("a jump host with an unknown key was accepted: %v %s", ok, out)
	}
	write("known", knownhosts.Line([]string{bastion}, targetKey.PublicKey())+"\n")
	if out, ok := login("secret\n123456\n"); ok {
		t.Fatalf("a jump host with a wrong key was accepted: %s", out)
	}
	write("known", knownhosts.Line([]string{bastion}, bastionKey.PublicKey())+"\n"+knownhosts.Line([]string{target}, targetKey.PublicKey())+"\n")
	if out, ok := login("secret\n\n"); ok || !strings.Contains(out, "canceled") {
		t.Fatalf("no answer must cancel: %v %s", ok, out)
	}
	if m.Via(ctx, web) != nil {
		t.Error("there is no login yet")
	}
	if out, ok := login("wrong\nsecret\n123456\n"); !ok {
		t.Fatalf("the login failed: %s", out)
	}

	args := r.Args("web01", append(m.Via(ctx, web), "-o", "BatchMode=yes")...)
	out, err := exec.Command("ssh", append(args, "a command")...).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "hello from the target") {
		t.Errorf("ssh %q: %v\n%s", args, err, out)
	}
	// The same call by ssc remembers the connection.
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	program, args, env, err := connect.Command(ctx, m.Self, r.Args("web01"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program, append(args, "a command")...)
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); runtime.GOOS == "windows" && err != nil {
		t.Errorf("%q: %v\n%s", args, err, out)
	} else if runtime.GOOS == "windows" {
		file, _ := state.ConnectionsPath()
		if last := state.Connections(file, config); last["web01"].IsZero() {
			t.Errorf("the connection was not remembered: %v, ssh said %s", last, out)
		}
	}
	c := reach.Checker{SSH: r, Timeout: 5 * time.Second, Dial: m.Dial}
	if got := c.Check(ctx, web); got.State != reach.Up {
		t.Errorf("the target is up, got %+v", got)
	}
	closed := web
	closed.Port = "1"
	if got := c.Check(ctx, closed); got.State != reach.Down {
		t.Errorf("a closed port, got %+v", got)
	}

	if err := m.CloseBastion(ctx, gate); err != nil {
		t.Error(err)
	}
	for range 40 {
		if !m.BastionOpen(ctx, gate) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("the login is still open")
}
