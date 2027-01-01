package panes

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func job(hosts ...string) Job {
	return Job{Self: "/opt/my tools/ssc", Config: "/home/me/.ssh/config", Hosts: hosts, Title: "hosts", Width: 160, Height: 48}
}

func TestFind(t *testing.T) {
	all := []string{"tmux", "zellij", "wt.exe", "kitty"}
	for _, c := range []struct {
		name, system string
		env          []string
		installed    []string
		want         string // the best one first
	}{
		{"in tmux in kitty", "linux", []string{"TMUX", "KITTY_WINDOW_ID"}, all, "tmux inside, kitty"},
		{"in Zellij", "linux", []string{"ZELLIJ"}, all, "zellij inside"},
		{"in Zellij on Windows", "windows", []string{"ZELLIJ", "WT_SESSION"}, all, "zellij inside, windows-terminal inside"},
		{"in Windows Terminal", "windows", []string{"WT_SESSION"}, []string{"wt.exe"}, "windows-terminal inside"},
		{"in the old console", "windows", nil, []string{"wt.exe", "zellij"}, "windows-terminal, zellij"},
		{"in kitty", "darwin", []string{"KITTY_WINDOW_ID"}, all, "kitty, tmux, zellij"},
		{"kitty at the other end of ssh", "linux", []string{"KITTY_WINDOW_ID", "SSH_TTY", "DISPLAY"}, all, "tmux, zellij"},
		{"another terminal", "linux", []string{"WAYLAND_DISPLAY"}, all, "tmux, zellij, kitty"},
		{"without a desktop", "linux", nil, all, "tmux, zellij"},
		{"only Zellij", "linux", nil, []string{"zellij"}, "zellij"},
		{"Windows Terminal on Linux is WSL", "linux", []string{"WT_SESSION"}, []string{"wt.exe"}, ""},
		{"nothing", "linux", nil, nil, ""},
	} {
		places := find(c.system, func(name string) string {
			if slices.Contains(c.env, name) {
				return "1"
			}
			return ""
		}, func(program string) (string, error) {
			if slices.Contains(c.installed, program) {
				return program, nil
			}
			return "", errors.New("not found")
		})
		var got []string
		for _, p := range places {
			name := p.Kind.ID()
			if p.Inside {
				name += " inside"
			}
			got = append(got, name)
		}
		if strings.Join(got, ", ") != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// Nothing in the name of a host may become a part of a command.
func TestHostileNames(t *testing.T) {
	const bad = "-x';\"$(id)`\n\\;{#[%"
	j := job(bad)
	command := j.command(bad)
	host, config, err := Session(command[2])
	if host != bad || config != j.Config || err != nil {
		t.Errorf("%q, %q, %v", host, config, err)
	}
	for _, text := range []string{zellijLayout(j), Place{path: "kitty"}.kittySession(j, true), strings.Join(windowsTerminalArgs(j, true), " ")} {
		if strings.Contains(text, "$(") || strings.Contains(text, "`") || strings.Contains(text, "-x'") {
			t.Errorf("the name is in\n%s", text)
		}
	}
	for _, wrong := range []string{"", "!", "e30"} {
		if _, _, err := Session(wrong); err == nil {
			t.Errorf("%q has to be an error", wrong)
		}
	}
	if got := label("---"); got != "host" {
		t.Errorf("label %q", got)
	}
}

func TestGrid(t *testing.T) {
	for _, c := range []struct {
		n, width, height, columns, rows int
		ok                              bool
	}{
		{1, 80, 24, 1, 1, true},
		{2, 100, 60, 1, 2, true},
		{2, 200, 30, 2, 1, true},
		{6, 200, 60, 3, 2, true},
		{16, 80, 24, 4, 4, true},
		{17, 80, 24, 0, 0, false},
	} {
		if columns, rows, ok := grid(c.n, c.width, c.height); columns != c.columns || rows != c.rows || ok != c.ok {
			t.Errorf("%d in %dx%d: %dx%d, %v", c.n, c.width, c.height, columns, rows, ok)
		}
	}
	for layout, want := range map[string]int{"": 16, Grid: 16, Columns: 4, Rows: 4} {
		if got := Room(layout, 80, 24); got != want {
			t.Errorf("%q: room for %d", layout, got)
		}
	}
}

func TestLayouts(t *testing.T) {
	for layout, want := range map[string]string{"": "[[a b] [c d]]", Grid: "[[a b] [c d]]", Columns: "[[a b c d]]", Rows: "[[a] [b] [c] [d]]"} {
		j := job("a", "b", "c", "d")
		j.Layout = layout
		if got := fmt.Sprint(j.rowsOf()); got != want {
			t.Errorf("%q: %s", layout, got)
		}
	}
	j := job("a", "b", "c", "d", "e")
	j.Width, j.Height = 10, 4 // too small for any
	if got := fmt.Sprint(j.rowsOf()); got != "[[a b c] [d e]]" {
		t.Errorf("without room: %s", got)
	}
}

// The tab of Windows Terminal has the hosts in rows, also if the last row is shorter.
func TestWindowsTerminal(t *testing.T) {
	j := job("a", "b", "c", "d", "e")
	j.Self, j.Width, j.Height = `C:\my; tools\ssc.exe`, 200, 50
	var short []string
	for _, arg := range windowsTerminalArgs(j, true) {
		switch {
		case arg == "--title" || arg == "--suppressApplicationTitle" || arg == Command || strings.HasPrefix(arg, "ey"):
		case strings.HasSuffix(arg, "ssc.exe"):
			if arg != `C:\my\; tools\ssc.exe` {
				t.Errorf("path %q", arg)
			}
		default:
			short = append(short, arg)
		}
	}
	want := "-w 0 new-tab a ; split-pane -V --size 0.667 b ; split-pane -V --size 0.500 c" +
		" ; move-focus left ; split-pane -H --size 0.500 e ; move-focus left ; split-pane -H --size 0.500 d ; move-focus first"
	if got := strings.Join(short, " "); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := windowsTerminalArgs(job("a"), false); got[1] != "new" || slices.Contains(got, ";") {
		t.Errorf("one host: %q", got)
	}
}

func TestKittySession(t *testing.T) {
	j := job("web01", "web02")
	p := Place{Kind: Kitty, path: "/usr/bin/kitty"}
	if got := p.kittySession(j, true); strings.Contains(got, "remote-control") || !strings.Contains(got, "\nlayout grid\n") || strings.Count(got, "\nlaunch ") != 2 || !strings.Contains(got, "--title 'web01' '/opt/my tools/ssc' 'internal-pane' 'ey") {
		t.Errorf("session:\n%s", got)
	}
	// The field for all hosts is a low one at the bottom.
	j.TypeOnAll, j.Layout = true, Rows
	if got := p.kittySession(j, true); strings.Count(got, "--allow-remote-control") != 1 || !strings.Contains(got, "\nlayout vertical\n") || !strings.Contains(got, "\nlaunch --type=tab-dock --dock-edge bottom --dock-size 3 ") || !strings.HasSuffix(got, "+kitten broadcast --match env:SSC_PANE=1\nfocus\n") {
		t.Errorf("session:\n%s", got)
	}
	if got := p.kittySession(j, false); strings.Contains(got, "dock") || !strings.Contains(got, "mirrored=true\nlaunch --allow-remote-control") || !strings.Contains(got, "=1\nfocus\nlaunch --env") {
		t.Errorf("session for an old kitty:\n%s", got)
	}
	j.TypeOnAll, j.Layout = false, Columns
	if got := p.kittySession(j, false); !strings.Contains(got, "\nlayout horizontal\n") {
		t.Errorf("session:\n%s", got)
	}
}
