//go:build !windows

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestLeavingWhileSaving quits, or closes the terminal, between writing a file and
// the check that takes it back. What ssh cannot use must never stay behind.
func TestLeavingWhileSaving(t *testing.T) {
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("needs ssh")
	}
	// A test runner may ignore this signal, and so would the ssc that it starts.
	ignored := make(chan os.Signal, 1)
	signal.Notify(ignored, syscall.SIGHUP)
	defer signal.Stop(ignored)

	// During the check of a new file, ssh is slow, and may not like what it finds.
	bin := t.TempDir()
	writeFile(t, filepath.Join(bin, "ssh"), fmt.Sprintf(`#!/bin/sh
if [ -e "$TEST_FILE" ]; then
  sleep 1
  if [ -n "$TEST_ERROR" ]; then echo "$TEST_ERROR" >&2; exit 255; fi
fi
exec %s "$@"
`, ssh))
	if err := os.Chmod(filepath.Join(bin, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	quit := func(s *terminal) { s.send(ctrlC) }
	hangUp := func(s *terminal) { _ = s.process.Signal(syscall.SIGHUP) } // as the system does for a closed terminal
	for name, c := range map[string]struct {
		problem string
		leave   func(*terminal)
	}{
		"quit":                              {"", quit},
		"quit with a problem":               {"Bad configuration option", quit},
		"close the terminal with a problem": {"Bad configuration option", hangUp},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			main, hosts := filepath.Join(dir, "config"), filepath.Join(dir, "config.d", "00-ssc-hosts.conf")
			if err := os.Mkdir(filepath.Dir(hosts), 0o700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, main, "Include "+dir+"/config.d/*\nHost gate\n  HostName 192.0.2.1\n")
			t.Setenv("TEST_FILE", hosts)
			t.Setenv("TEST_ERROR", c.problem)
			term := openSSC(t, dir, main, offline)
			term.sees("1 of 1")
			term.send("n")
			term.sees("New host")
			term.send("web01.example.com")
			term.sees("Host web01 web01.example.com")
			term.send(enter)
			for deadline := time.Now().Add(10 * time.Second); !exists(hosts); time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("nothing was written, the screen is:\n%s", term.screen())
				}
			}
			c.leave(term)
			if err := term.ends(); (err == nil) != (c.problem == "") {
				t.Errorf("ssc ended with %v", err)
			}
			if exists(hosts) != (c.problem == "") {
				t.Errorf("the new file exists: %v", exists(hosts))
			}
		})
	}
}
