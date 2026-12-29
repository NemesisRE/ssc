package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/sshtest"
)

// zellij skips the test without Zellij, but not in CI. It returns the environment for a
// Zellij with files of its own, and its config.
func zellij(t *testing.T, dir string) (env []string, config string) {
	t.Helper()
	if _, err := exec.LookPath("zellij"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("zellij is missing: CI must run this test")
		}
		t.Skip("needs zellij")
	}
	if v, _ := exec.Command("zellij", "--version").Output(); strings.Contains(string(v), " 0.46.0") || strings.Contains(string(v), " 0.46.1") {
		t.Skip("needs Zellij 0.46.2: the setup of this version cannot be switched off, and Enter would install it")
	}
	config = filepath.Join(dir, "zellij.kdl")
	writeFile(t, config, "show_startup_tips false\nshow_release_notes false\nsession_serialization false\nshow_setup_screen false\n")
	env = []string{"ZELLIJ_SOCKET_DIR=" + filepath.Join(dir, "z"), "ZELLIJ_CONFIG_DIR=" + dir}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		kill := exec.CommandContext(ctx, "zellij", "kill-all-sessions", "--yes")
		kill.Env = append(os.Environ(), env...)
		_ = kill.Run()
	})
	return env, config
}

// TestInZellij uses ssc in a pane of Zellij: keys, the mouse, a session and the way back.
func TestInZellij(t *testing.T) {
	dir := shortDir(t)
	env, settings := zellij(t, dir)
	me, private := sshtest.Key(t, "")
	id := filepath.Join(dir, "id")
	writeFile(t, id, string(private))
	key, _ := sshtest.Key(t, "")
	port := sshtest.Serve(t, sshtest.Only(me.PublicKey(), nil), key, greet)
	known := filepath.Join(dir, "known_hosts")
	writeFile(t, known, knownhosts.Line([]string{fmt.Sprintf("127.0.0.1:%d", port)}, key.PublicKey())+"\n")
	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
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
`, port, filepath.ToSlash(id), filepath.ToSlash(known)))

	cmd := ssc(t, dir, config, offline)
	layout := filepath.Join(dir, "layout.kdl")
	quote := func(s string) string { return `"` + filepath.ToSlash(s) + `"` }
	writeFile(t, layout, fmt.Sprintf("pane_frame_style \"full\"\nlayout {\n  pane command=%s {\n    args \"-F\" %s\n  }\n}\n", quote(cmd.Path), quote(config)))
	path, err := exec.LookPath("zellij")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Path, cmd.Args = path, []string{"zellij", "--config", settings, "--session", "ssc", "--new-session-with-layout", layout}
	cmd.Env = append(cmd.Env, env...)
	term := open(t, cmd)
	term.sees("3 of 3", "web03")
	term.send(down)
	term.sees("›· web02")
	term.click("web03")
	term.sees("›· web03")
	term.send("?")
	term.sees("Esc")
	term.esc()
	term.send("sweb01")
	term.sees("s web01")
	term.send(enter, enter)
	term.sees("[target-reached]")
	term.send("hello" + enter)
	term.sees("Connection to web01 closed.", "1 of 3")
	term.send("q")
	// Zellij keeps the pane and shows how ssc ended. It must not end with its last pane:
	// on Windows, Zellij 0.46.2 sometimes hangs then, long after ssc is gone.
	term.sees("EXIT CODE: 0")
}
