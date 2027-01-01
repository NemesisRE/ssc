package connect

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestKitten(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there is no kitty")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kitten"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for more, want := range map[string]bool{"": true, "TERM": false, "KITTY_WINDOW_ID": false, "TMUX": false, "SSH_CONNECTION": false} {
		env := map[string]string{"TERM": "xterm-kitty", "KITTY_WINDOW_ID": "1"}
		if _, there := env[more]; there {
			env[more] = ""
		} else {
			env[more] = "x"
		}
		if got := Kitten(func(key string) string { return env[key] }); (got != "") != want {
			t.Errorf("%q: %q", more, got)
		}
	}
}

// kitten must use the connections of the user's config, and nothing but a shell goes through it.
func TestCommandWithKitten(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("needs ssh")
	}
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cfg := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(cfg, []byte("Host gate\n  ControlMaster auto\n  ControlPath /tmp/no-socket-100%%\n  ControlPersist 60\n"+
		"Host script\n  RemoteCommand uptime\nHost notty\n  RequestTTY no\nHost *\n  ServerAliveInterval 15\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (bool, []string) {
		t.Helper()
		args = append([]string{"-F", cfg}, args...)
		program, argv, _, err := Command(t.Context(), "ssc", "/opt/kitten", args)
		if err != nil || !slices.Equal(argv[len(argv)-len(args):], args) {
			t.Errorf("%q, %v", argv, err)
		}
		return program == "/opt/kitten" && argv[0] == "ssh", argv
	}
	_, argv := run("gate")
	line := strings.Join(argv, " ")
	for _, want := range []string{"ControlMaster=auto", "ControlPath=/tmp/no-socket-100%% ", "ControlPersist=60", "ServerAliveInterval=15"} {
		if !strings.Contains(line, want) {
			t.Errorf("%s is missing: %s", want, line)
		}
	}
	if _, argv := run("--", "web"); !slices.Contains(argv, "ControlPath=none") {
		t.Errorf("kitten would share the connection: %q", argv)
	}
	for args, want := range map[string]bool{
		"web": true, "-v web -A": true, "-- web": true, "script": false, "notty": false,
		"web uptime": false, "-- web uptime": false, "-N web": false, "-T web": false, "-G web": false, "web -fN": false,
	} {
		if got, _ := run(strings.Fields(args)...); got != want {
			t.Errorf("%s: kitten %v", args, got)
		}
	}
}
