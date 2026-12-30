//go:build unix

package e2e

import (
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/hold"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/sshtest"
)

// TestSharedLogin opens sessions on a jump host through a login that ssc holds, as on
// Windows, but with a real server and a real terminal.
func TestSharedLogin(t *testing.T) {
	dir := shortDir(t)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	key := keygen(t, dir, "id", "")
	// A connection of its own has no agent here, and MaxSessions counts for each one.
	port := sshd(t, dir, "gate", key+".pub", "MaxSessions 3", "AcceptEnv LC_TEST")
	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host gate bastion.example.com
  HostName 127.0.0.1
  Port %d
  ForwardAgent yes
Host web01
  ProxyJump gate
Host *
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
  StrictHostKeyChecking accept-new
`, port, me.Username, key, filepath.Join(dir, "known_hosts")))
	if out, err := exec.Command("ssh", "-F", config, "gate", "true").CombinedOutput(); err != nil { // saves the host key
		t.Fatalf("%v\n%s", err, out)
	}
	_, private := sshtest.Key(t, "")
	agent := filepath.Join(dir, "agent")
	sshtest.Agent(t, agent, map[string][]byte{"lent key": private}, "lent key")
	t.Setenv("SSH_AUTH_SOCK", agent)

	ctx := t.Context()
	r := sshconfig.Resolver{Config: config}
	m := control.New(r)
	m.Dir, m.Children, m.Self = filepath.Join(dir, "a b%h"), true, program(t)
	gate := sshconfig.Bastion{Name: "gate", Dest: "gate", Settings: r.Resolve(ctx, "gate")}
	options, err := r.Options(ctx, "bastion.example.com") // by another name
	if err != nil {
		t.Fatal(err)
	}
	if o := m.Share(ctx, options); o != nil {
		t.Fatalf("there is no login yet: %q", o)
	}
	login := m.OpenBastion(ctx, gate)
	login.Stderr = os.Stderr
	if err := login.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- login.Wait() }()
	t.Cleanup(func() { _ = login.Process.Kill() })
	var share []string
	for range 100 {
		if share = m.Share(ctx, options); share != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if share == nil {
		t.Fatal("the login is not shared")
	}
	// Every connection of its own would fail.
	if err := os.Rename(key, key+".gone"); err != nil {
		t.Fatal(err)
	}
	ssh := func(ctx context.Context, args ...string) *exec.Cmd {
		call := append([]string{"-F", config, "-o", "BatchMode=yes"}, share...)
		cmd := exec.CommandContext(ctx, "ssh", append(call, args...)...)
		cmd.Env = append(os.Environ(), "TERM=xterm-256color", "LC_TEST=from here", "TMUX_TMPDIR="+dir)
		return cmd
	}

	t.Run("commands", func(t *testing.T) {
		cmd := ssh(ctx, "-o", "SendEnv=LC_TEST", "gate", `cat; echo "$LC_TEST"; ssh-add -l; echo wrong >&2; exit 7`)
		cmd.Stdin = strings.NewReader(strings.Repeat("a long text\n", 50000))
		var errOut strings.Builder
		cmd.Stderr = &errOut
		out, _ := cmd.Output()
		text, end, _ := strings.Cut(string(out), "from here\n")
		if text != strings.Repeat("a long text\n", 50000) || !strings.Contains(end, "lent key") {
			t.Errorf("%d bytes and then %q", len(text), end)
		}
		if code := cmd.ProcessState.ExitCode(); code != 7 || errOut.String() != "wrong\n" {
			t.Errorf("exit code %d, %q", code, errOut.String())
		}
	})

	t.Run("terminals", func(t *testing.T) {
		var terms []*terminal
		for i := range 3 {
			term := open(t, ssh(ctx, "gate"))
			term.send("PS1='$ '; echo $((40+2)) $(stty size)\r")
			term.sees(fmt.Sprintf("42 %d %d", windowHeight, windowWidth))
			terms = append(terms, term)
			if i == 1 { // one more is allowed
				if m.Share(ctx, options) == nil {
					t.Error("the login takes one more session")
				}
			}
		}
		if o := m.Share(ctx, options); o != nil {
			t.Error("the login takes no more sessions, so ssh has to log in itself")
		}
		terms[0].resize(90, 20)
		terms[0].send("clear; stty size\r")
		terms[0].sees("20 90")
		terms[1].send("clear; echo wait; sleep 100\r")
		terms[1].sees("wait")
		terms[1].send(ctrlC)
		terms[1].sees("^C")
		terms[1].send("echo $((50+3)); exit 5\r")
		terms[1].sees("53")
		if err := terms[1].ends(); err == nil || !strings.Contains(err.Error(), "5") {
			t.Errorf("the session ended with %v", err)
		}
		for _, term := range []*terminal{terms[0], terms[2]} {
			term.send("exit\r")
			term.exits()
		}
	})

	t.Run("tmux", func(t *testing.T) {
		if _, err := exec.LookPath("tmux"); err != nil {
			if os.Getenv("CI") != "" && runtime.GOOS == "linux" {
				t.Fatal("tmux is missing: CI must run this test")
			}
			t.Skip("needs tmux")
		}
		tmux := "TMUX_TMPDIR=" + dir + " tmux -f /dev/null "
		t.Cleanup(func() { _ = ssh(context.Background(), "gate", tmux+"kill-server").Run() })
		// Without the name of the computer, which can contain the numbers below, and without
		// taking keys that come right after others for pasted text.
		one := open(t, ssh(ctx, "-t", "gate", tmux+`new -s work "PS1='$ ' sh" \; set status-right "" \; set assume-paste-time 0`))
		one.sees("[work]")
		one.send("echo $((40+2))\r")
		one.sees("42")
		one.send("\x02%") // two panes next to each other
		one.sees("│")
		one.send("PS1='$ '; clear; stty size\r")
		one.sees(fmt.Sprintf("%d %d", windowHeight-1, windowWidth/2-1))
		one.resize(100, 20)
		time.Sleep(500 * time.Millisecond)
		one.send("clear; stty size\r")
		one.sees("19 49")
		// A second window of the user shows the same.
		two := open(t, ssh(ctx, "-t", "gate", tmux+"attach -t work"))
		two.sees("│", "[work]")
		two.send("clear; echo $((70+7))\r")
		two.sees("77")
		one.sees("77")
		one.send("\x02d")
		one.expect("[detached (from session work)]")
		one.exits()
		two.send("clear; echo $((80+8))\r")
		two.sees("88")
		two.send("\x02d")
		two.exits()
	})

	t.Run("zellij", func(t *testing.T) {
		env, settings := zellij(t, dir)
		// Two panes, and no bar, which depends on the version.
		layout := filepath.Join(dir, "layout.kdl")
		writeFile(t, layout, "layout {\n  pane split_direction=\"vertical\" {\n    pane command=\"sh\"\n    pane command=\"sh\" focus=true\n  }\n}\n")
		call := "env PATH='" + os.Getenv("PATH") + "' " + strings.Join(env, " ") + " zellij --config " + settings
		one := open(t, ssh(ctx, "-t", "gate", call+" --session work --new-session-with-layout "+layout))
		one.sees("│")
		one.send("clear; echo $((40+2)) $(stty size)\r")
		one.sees(fmt.Sprintf("42 %d %d", windowHeight-1, windowWidth/2))
		one.resize(100, 20)
		time.Sleep(500 * time.Millisecond)
		one.send("clear; echo $((50+3)) $(stty size)\r")
		one.sees("53 19 50")
		// A second window of the user shows the same.
		two := open(t, ssh(ctx, "-t", "gate", call+" attach work"))
		two.sees("53 19 50")
		two.send("clear; echo $((70+7))\r")
		two.sees("77")
		one.sees("77")
		one.send("\x0fd") // Ctrl+O and d detach
		one.exits()
		two.send("clear; echo $((80+8))\r")
		two.sees("88")
		two.send("\x0fd")
		two.exits()
	})

	// What ssh starts as its ProxyCommand. ssh kills it at the end of a session, so only here
	// it can end by itself.
	name, err := hold.Name(m.Dir, loginID(t, m))
	if err != nil {
		t.Fatal(err)
	}
	proxy := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, m.Self, append([]string{control.ProxyCommand, name}, args...)...)
		in, err := cmd.StdinPipe() // stays open, as with ssh
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = in.Close() }()
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	service, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		if conn, err := service.Accept(); err == nil {
			_, _ = conn.Write([]byte("hello from the service"))
			_ = conn.Close()
		}
	}()
	host, number, _ := net.SplitHostPort(service.Addr().String())
	if out, err := proxy(host, number); err != nil || out != "hello from the service" {
		t.Errorf("got %q, %v", out, err)
	}
	_ = service.Close()
	if out, err := proxy(host, number); err == nil || !strings.HasPrefix(out, "ssc: ") || !strings.Contains(out, "refused") {
		t.Errorf("a closed port: %q, %v", out, err)
	}

	if err := m.CloseBastion(ctx, gate); err != nil {
		t.Error(err)
	}
	if o := m.Share(ctx, options); o != nil {
		t.Error("the login has ended")
	}
	if out, err := proxy(); err == nil || !strings.HasPrefix(out, "ssc: ") {
		t.Errorf("a session without a login: %q, %v", out, err)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("the process with the login ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the process with the login is still there")
	}
	if files, _ := filepath.Glob(filepath.Join(m.Dir, "*")); len(files) > 0 {
		t.Errorf("left over: %q", files)
	}
}

// loginID returns under which name the login is held: that of its only file.
func loginID(t *testing.T, m *control.Manager) []byte {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(m.Dir, "login-*"))
	if len(files) != 1 {
		t.Fatalf("the files of the login: %q", files)
	}
	out, err := hex.DecodeString(strings.TrimPrefix(filepath.Base(files[0]), "login-"))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (s *terminal) resize(width, height int) {
	s.t.Helper()
	s.mu.Lock()
	s.emu.Resize(width, height)
	s.mu.Unlock()
	if err := pty.Setsize(s.pty.(*os.File), &pty.Winsize{Rows: uint16(height), Cols: uint16(width)}); err != nil {
		s.t.Fatal(err)
	}
}
