//go:build unix

package panes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// standIn is a program that notes how it was called, and then runs the script.
func standIn(t *testing.T, name, script string) (path string, calls func() string) {
	t.Helper()
	dir := t.TempDir()
	path = filepath.Join(dir, name)
	log := filepath.Join(dir, "calls")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho \"$*\" >> '"+log+"'\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path, func() string {
		data, _ := os.ReadFile(log)
		return string(data)
	}
}

func TestOpenZellij(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	j := job("web01", "web02")
	j.TypeOnAll = true
	path, calls := standIn(t, "zellij", "")
	if _, _, err := (Place{Kind: Zellij, Inside: true, path: path}).Open(t.Context(), j); err != nil || !strings.HasPrefix(calls(), "action new-tab --name hosts --layout ") || !strings.HasSuffix(calls(), "\naction toggle-active-sync-tab\n") {
		t.Errorf("%v, calls:\n%s", err, calls())
	}
	path, calls = standIn(t, "zellij", "echo 'no session' >&2\nexit 1\n")
	if _, _, err := (Place{Kind: Zellij, Inside: true, path: path}).Open(t.Context(), j); err == nil || !strings.Contains(err.Error(), "zellij: no session") || strings.Contains(calls(), "sync") {
		t.Errorf("%v, calls:\n%s", err, calls())
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "ssc-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestOpenKitty(t *testing.T) {
	got := filepath.Join(t.TempDir(), "session")
	path, calls := standIn(t, "kitty", "cat > '"+got+"'\n")
	if _, _, err := (Place{Kind: Kitty, path: path}).Open(t.Context(), job("web01")); err != nil || calls() != "--session -\n" {
		t.Errorf("%v, calls %q", err, calls())
	}
	if data, _ := os.ReadFile(got); !strings.Contains(string(data), "--title 'web01'") {
		t.Errorf("session %q", data)
	}
	path, _ = standIn(t, "kitty", "echo 'no display' >&2\nexit 1\n")
	if _, _, err := (Place{Kind: Kitty, path: path}).Open(t.Context(), job("web01")); err == nil || !strings.Contains(err.Error(), "kitty: no display") {
		t.Errorf("error %v", err)
	}
	for version, want := range map[string]bool{"0.49.2": false, "0.50.0": true, "1.0.0": true, "unknown": false} {
		path, _ = standIn(t, "kitty", "echo 'kitty "+version+" created by Kovid Goyal'\n")
		if docks := (Place{Kind: Kitty, path: path}).hasDocks(t.Context()); docks != want {
			t.Errorf("kitty %s: docks %v", version, docks)
		}
	}
	// A kitty that stays open must not hold up ssc.
	path, _ = standIn(t, "kitty", "exec sleep 5\n")
	start := time.Now()
	if _, _, err := (Place{Kind: Kitty, path: path}).Open(t.Context(), job("web01")); err != nil || time.Since(start) > 4*time.Second {
		t.Errorf("%v after %s", err, time.Since(start))
	}
}

// Half of the hosts would look like all of them, so tmux has to close the window again.
func TestTmuxWithoutRoom(t *testing.T) {
	path, calls := standIn(t, "tmux", "case \"$1\" in\nnew-window) echo '$1 @2 %3' ;;\nsplit-window) echo 'no space for new pane' >&2; exit 1 ;;\nesac\n")
	_, _, err := Place{Kind: Tmux, Inside: true, path: path}.Open(t.Context(), job("web01", "web02"))
	if err == nil || !strings.Contains(err.Error(), "no space for new pane") || !strings.HasSuffix(calls(), "kill-window -t @2\n") {
		t.Errorf("%v, calls:\n%s", err, calls())
	}
	path, _ = standIn(t, "tmux", "echo something else entirely\nexit 0\n")
	if _, _, err := (Place{Kind: Tmux, path: path}).Open(t.Context(), job("web01")); err == nil {
		t.Error("an answer without ids has to be an error")
	}
}

func TestTmuxLayouts(t *testing.T) {
	for layout, want := range map[string]string{"": "tiled", Columns: "even-horizontal", Rows: "even-vertical"} {
		path, calls := standIn(t, "tmux", "case \"$1\" in\nnew-window) echo '$1 @2 %3' ;;\nsplit-window) echo '%4' ;;\nesac\n")
		j := job("web01", "web02")
		j.Layout = layout
		if _, _, err := (Place{Kind: Tmux, Inside: true, path: path}).Open(t.Context(), j); err != nil || !strings.Contains(calls(), "select-layout -t @2 "+want+"\n") || !strings.HasSuffix(calls(), "select-window -t @2\n") {
			t.Errorf("%q: %v, calls:\n%s", layout, err, calls())
		}
	}
}

func TestOpenWindowsTerminal(t *testing.T) {
	path, calls := standIn(t, "wt.exe", "")
	if _, _, err := (Place{Kind: WindowsTerminal, Inside: true, path: path}).Open(t.Context(), job("web01")); err != nil || !strings.HasPrefix(calls(), "-w 0 new-tab --title web01") {
		t.Errorf("%v, calls %q", err, calls())
	}
}
