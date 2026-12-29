package control_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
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
	"github.com/NemesisRE/ssc/internal/sshtest"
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
	user, private := sshtest.Key(t, "secret")
	id := write("id", string(private))

	bastionKey, _ := sshtest.Key(t, "")
	bastion := sshtest.Serve(t, sshtest.Only(user.PublicKey(), func(code string) bool { return code == "123456" }), bastionKey, func(_ string, _ io.Reader, out io.Writer) uint32 {
		_, _ = io.WriteString(out, "hello from the jump host")
		return 0
	})
	targetKey, _ := sshtest.Key(t, "")
	target := sshtest.Serve(t, &ssh.ServerConfig{NoClientAuth: true}, targetKey, func(_ string, _ io.Reader, out io.Writer) uint32 {
		_, _ = io.WriteString(out, "hello from the target")
		return 0
	})

	at := func(port int) []string { return []string{fmt.Sprintf("127.0.0.1:%d", port)} }
	known := write("known", knownhosts.Line(at(target), targetKey.PublicKey())+"\n")
	config := write("config", fmt.Sprintf("Host gate\n  HostName 127.0.0.1\n  Port %d\n  IdentityFile \"%s\"\n  IdentitiesOnly yes\n  IdentityAgent none\nHost web01\n  HostName 127.0.0.1\n  Port %d\n  ProxyJump gate\nHost *\n  User me\n  UserKnownHostsFile \"%s\"\n",
		bastion, id, target, known))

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

	if out, ok := login("secret\n\n"); ok || !strings.Contains(out, ssh.FingerprintSHA256(bastionKey.PublicKey())) || !strings.Contains(out, "canceled") {
		t.Fatalf("a jump host with an unknown key was accepted: %v %s", ok, out)
	}
	if out, ok := login("yes\nsecret\n\n"); ok || !strings.Contains(out, "canceled") {
		t.Fatalf("no answer must cancel: %v %s", ok, out)
	}
	want := knownhosts.Line(at(target), targetKey.PublicKey()) + "\n" + knownhosts.Line(at(bastion), bastionKey.PublicKey()) + "\n"
	if got, err := os.ReadFile(filepath.FromSlash(known)); err != nil || string(got) != want {
		t.Fatalf("saved %q, %v, want %q", got, err, want)
	}
	write("known", knownhosts.Line(at(bastion), targetKey.PublicKey())+"\n")
	if out, ok := login("secret\n123456\n"); ok {
		t.Fatalf("a jump host with a wrong key was accepted: %s", out)
	}
	write("known", want)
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
	// The login counts for every name of the jump host.
	if via := m.Via(ctx, sshconfig.Settings{ProxyJump: "me@gate"}); via == nil {
		t.Error("another way to write the jump host needs a login of its own")
	}
	if via := m.Via(ctx, sshconfig.Settings{ProxyJump: "root@gate"}); via != nil {
		t.Errorf("another user got the login: %q", via)
	}
	options, err := r.Options(ctx, "gate")
	if err != nil {
		t.Fatal(err)
	}
	limited, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args = r.Args("gate", append(m.Share(ctx, options), "-vvv", "-o", "BatchMode=yes")...)
	out, err = exec.CommandContext(limited, "ssh", append(args, "a command")...).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "hello from the jump host") {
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
		if last := state.Connections(file, config); last.Last("web01").IsZero() {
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
