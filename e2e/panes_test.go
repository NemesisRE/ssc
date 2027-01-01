package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/sshtest"
)

// threeHosts returns a config with web01 to web03, which all lead to one small server, and
// with a port where nothing answers as down.
func threeHosts(t *testing.T, dir string) (config string) {
	t.Helper()
	me, private := sshtest.Key(t, "")
	id := filepath.Join(dir, "id")
	writeFile(t, id, string(private))
	key, _ := sshtest.Key(t, "")
	port := sshtest.Serve(t, sshtest.Only(me.PublicKey(), nil), key, greet)
	known := filepath.Join(dir, "known_hosts")
	writeFile(t, known, knownhosts.Line([]string{fmt.Sprintf("127.0.0.1:%d", port)}, key.PublicKey())+"\n")
	config = filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host down
  Port %d
Host web01
Host web02
Host web03
Host *
  HostName 127.0.0.1
  Port %d
  User me
  IdentityFile "%s"
  IdentitiesOnly yes
  UserKnownHostsFile "%s"
`, freePort(t), port, filepath.ToSlash(id), filepath.ToSlash(known)))
	return config
}

// TestPanesInTmux opens several hosts at once, from outside and from inside of tmux, and types
// on one of them and on all.
func TestPanesInTmux(t *testing.T) {
	path, err := exec.LookPath("tmux")
	if err != nil {
		if os.Getenv("CI") != "" && os.Getenv("RUNNER_OS") == "Linux" {
			t.Fatal("tmux is missing: CI must run this test on Linux")
		}
		t.Skip("needs tmux")
	}
	dir := shortDir(t)
	config := threeHosts(t, dir)
	server := []string{"TMUX_TMPDIR=" + dir, "TMUX=", "ZELLIJ=", "KITTY_WINDOW_ID="}
	tmux := func(args ...string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Env = append(os.Environ(), server...)
		out, _ := cmd.CombinedOutput()
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { tmux("kill-server") })

	cmd := ssc(t, dir, config, offline)
	cmd.Env = append(cmd.Env, server...)
	term := open(t, cmd)
	term.sees("4 of 4", "web03")
	term.send("a", enter)
	term.sees("4 hosts selected")
	term.pick("M   connect in a window beside ssc (4)")
	term.sees("Connect to 4 hosts?", "This opens tmux here")
	term.pick("Connect")
	term.sees("[target-reached]", " web01 ", " web03 ", "Press Enter to close this window.")
	if out := tmux("list-panes", "-a", "-F", "#{@ssc_host} #{synchronize-panes}"); out != "down 0\nweb01 0\nweb02 0\nweb03 0" {
		t.Errorf("panes:\n%s", out)
	}
	pane := func(host string) string {
		for line := range strings.SplitSeq(tmux("list-panes", "-a", "-F", "#{@ssc_host} #{pane_id}"), "\n") {
			if name, id, _ := strings.Cut(line, " "); name == host {
				return id
			}
		}
		return ""
	}
	panes := func(n int) func() bool {
		return func() bool { return len(strings.Fields(tmux("list-panes", "-a", "-F", "#{pane_id}"))) == n }
	}
	tmux("send-keys", "-t", pane("web02"), "hello", "Enter")
	term.wait("the end of one session", panes(3))
	for _, host := range []string{"down", "web01", "web03"} {
		tmux("send-keys", "-t", pane(host), "hello", "Enter")
	}
	term.sees("4 selected", "web03") // back in ssc

	// From now on, ssc is in a window of tmux itself.
	term.send("q")
	term.exits()
	cmd = ssc(t, dir, config, offline)
	cmd.Env = append(cmd.Env, server...)
	cmd.Path, cmd.Args = path, append([]string{"tmux", "-f", os.DevNull, "new-session"}, cmd.Args...)
	term = open(t, cmd)
	term.sees("4 of 4", "web03")
	term.send("sweb", enter, "a", "M")
	term.sees("Connect to 3 hosts?", "This opens a new tab in tmux")
	term.pick("Connect and type on all hosts at once")
	term.sees("web01 [SYNC]", "web03 [SYNC]", "[target-reached]")
	term.wait("three sessions", func() bool { return strings.Count(term.emu.String(), "[target-reached]") == 3 })
	term.send("hello" + enter)
	term.wait("the end of all sessions", panes(1))
	term.sees("3 hosts: opened in tmux")
	term.send("q")
}

// TestPanesInZellij opens several hosts in a tab beside ssc and types on all of them.
func TestPanesInZellij(t *testing.T) {
	dir := shortDir(t)
	env, settings := zellij(t, dir)
	config := threeHosts(t, dir)
	cmd := ssc(t, dir, config, offline)
	layout := filepath.Join(dir, "layout.kdl")
	writeFile(t, layout, fmt.Sprintf("layout {\n  pane command=\"%s\" {\n    args \"-F\" \"%s\"\n  }\n}\n", filepath.ToSlash(cmd.Path), filepath.ToSlash(config)))
	path, err := exec.LookPath("zellij")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Path, cmd.Args = path, []string{"zellij", "--config", settings, "--session", "ssc", "--new-session-with-layout", layout}
	cmd.Env = append(append(cmd.Env, env...), "TMUX=")
	term := open(t, cmd)
	term.sees("4 of 4", "web03")
	term.send("sweb", enter, "a", "M")
	term.sees("Connect to 3 hosts?", "This opens a new tab in Zellij")
	defer diagnose(t, dir, env)
	term.pick("Connect and type on all hosts at once")
	term.wait("three sessions", func() bool { return strings.Count(term.emu.String(), "[target-reached]") == 3 })
	term.sees("web01", "web03", "3 hosts")
	term.send("hello" + enter)
	term.sees("3 hosts: opened in Zellij", "3 selected")
	term.send("q")
}

// TestPanesInOwnZellij starts Zellij only for the sessions. Without tmux, which would come first.
func TestPanesInOwnZellij(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has the Windows Terminal instead")
	}
	dir := shortDir(t)
	env, settings := zellij(t, dir)
	if err := os.Rename(settings, filepath.Join(dir, "config.kdl")); err != nil { // where Zellij looks by itself
		t.Fatal(err)
	}
	config := threeHosts(t, dir)
	programs := filepath.Join(dir, "bin")
	if err := os.Mkdir(programs, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"zellij", "ssh"} {
		path, err := exec.LookPath(name)
		if err == nil {
			err = os.Symlink(path, filepath.Join(programs, name))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	cmd := ssc(t, dir, config, offline)
	cmd.Env = append(append(cmd.Env, env...), "TMUX=", "ZELLIJ=", "KITTY_WINDOW_ID=", "PATH="+programs, "TMPDIR="+dir)
	term := open(t, cmd)
	term.sees("4 of 4", "web03")
	term.send("sweb", enter, "a", "M")
	term.sees("This opens Zellij here")
	term.pick("Connect")
	term.wait("three sessions", func() bool { return strings.Count(term.emu.String(), "[target-reached]") == 3 })
	for left := 2; left >= 0; left-- { // each session has its own input
		term.send("hello" + enter)
		if left > 0 {
			term.wait("the end of one session", func() bool { return strings.Count(term.emu.String(), "[target-reached]") == left })
		}
	}
	term.sees("3 selected")
	if files, _ := filepath.Glob(filepath.Join(dir, "ssc-*.kdl")); len(files) > 0 {
		t.Errorf("left behind: %v", files)
	}
	term.send("q")
	term.exits()
}

// diagnose is temporary.
func diagnose(t *testing.T, dir string, env []string) {
	if runtime.GOOS != "windows" {
		return
	}
	id := ""
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			t.Logf("file %s %d", path, info.Size())
			if filepath.Base(filepath.Dir(path)) == "contract_version_1" {
				id = filepath.Base(path)
			}
		}
		return nil
	})
	run := func(name string, args ...string) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Env = append(os.Environ(), env...)
		start := time.Now()
		out, err := cmd.CombinedOutput()
		t.Logf("%s %v: %v after %s\n%s", name, args, err, time.Since(start), out)
	}
	run("powershell", "-NoProfile", "-Command", `[System.IO.Directory]::GetFiles('\\.\pipe\') | Select-String zellij,contract,ssc`)
	run("powershell", "-NoProfile", "-Command", `Get-ChildItem -Recurse -Force "$env:LOCALAPPDATA\Zellij*" | Where-Object {-not $_.PSIsContainer} | ForEach-Object { "$($_.FullName) $($_.Length)" } | Select-Object -Last 40`)
	run("powershell", "-NoProfile", "-Command", `Get-ChildItem -Recurse "$env:TEMP\zellij*" -Filter *.log | ForEach-Object { $_.FullName; Get-Content $_.FullName -Tail 60 }`)
	run("zellij", "--session", id, "action", "query-tab-names")
	run("zellij", "--session", id, "action", "new-tab", "--name", "probe")
	run("zellij", "--session", "ssc", "action", "query-tab-names")
	run("zellij", "list-sessions", "-n")
}
