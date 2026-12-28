package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestTransfers(t *testing.T) {
	for _, c := range []struct{ dest, config, scp, rsync string }{
		{"web01", "", "scp -r web01:", "rsync -av web01:"},
		{"web01", "/c", "scp -r -F /c web01:", "rsync -av -e ssh -F /c web01:"},
		{"web01", "/my c", "scp -r -F /my c web01:", "rsync -av -e ssh -F '/my c' web01:"},
		{"ssh://me@gate:2222", "", "scp -r -P 2222 me@gate:", "rsync -av -e ssh -p 2222 me@gate:"},
		{"me@2001:db8::1", "", "scp -r me@[2001:db8::1]:", "rsync -av me@[2001:db8::1]:"},
		{"ssh://[2001:db8::1]", "", "scp -r [2001:db8::1]:", "rsync -av [2001:db8::1]:"},
		{"-x", "", "scp -r -- -x:", "rsync -av -- -x:"},
	} {
		scp, rsync := transfers(c.dest, c.config, true)
		if got := strings.Join(scp, " "); got != c.scp {
			t.Errorf("%q: %q", c.dest, got)
		}
		if got := strings.Join(rsync, " "); got != c.rsync {
			t.Errorf("%q: %q", c.dest, got)
		}
	}
	if _, rsync := transfers("web01", "", false); rsync != nil {
		t.Error("rsync is not installed")
	}
}

func TestShellLine(t *testing.T) {
	for word, want := range map[string]string{
		"web01.example.com": "web01.example.com", "a;reboot": "'a;reboot'", "$(reboot)": "'$(reboot)'", "/home/me/my config": "'/home/me/my config'", "~root": "'~root'",
	} {
		if got := shellLine([]string{"ssh", word}); got != "ssh "+want {
			t.Errorf("%q: got %q", word, got)
		}
	}
}

func TestClipboardCommand(t *testing.T) {
	for _, c := range []struct{ system, env, programs, want string }{
		{"linux", "", "xclip", ""},
		{"linux", "DISPLAY", "xclip xsel", "xclip -selection clipboard"},
		{"linux", "DISPLAY WAYLAND_DISPLAY", "xclip wl-copy", "wl-copy"},
		{"linux", "DISPLAY WAYLAND_DISPLAY", "xsel", "xsel --clipboard --input"},
		{"linux", "DISPLAY SSH_CONNECTION", "xclip", ""},
		{"darwin", "", "pbcopy", "pbcopy"},
		{"darwin", "SSH_TTY", "pbcopy", ""},
		{"windows", "", "clip", "clip"},
	} {
		has := func(list, what string) bool { return slices.Contains(strings.Fields(list), what) }
		env := func(name string) string {
			if has(c.env, name) {
				return "set"
			}
			return ""
		}
		find := func(program string) (string, error) {
			if has(c.programs, program) {
				return program, nil
			}
			return "", errors.New("missing")
		}
		if got := strings.Join(clipboardCommand(c.system, env, find), " "); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}

func TestCopy(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	m.resolver.Config = ""
	m.show(tabHosts)
	h, _ := m.selectedHost()
	typed(m, "y")
	if m.menu == nil || !strings.HasSuffix(m.menu.items[0].label, "ssh "+h.Name) {
		t.Fatalf("%+v", m.menu)
	}
	if typed(m, "enter"); m.menu != nil {
		t.Error("the menu has to close")
	}
	m.Update(copiedMsg{text: "ssh " + h.Name})
	if want := "Copied, if your terminal can do it: ssh " + h.Name; m.status != want {
		t.Errorf("status %q", m.status)
	}

	// A text from a list must not press Enter in the shell where it is pasted.
	m.survey.Settings[slices.IndexFunc(m.survey.Hosts, func(o sshconfig.Host) bool { return o.Name == h.Name })].HostName = "a\nreboot\n"
	typed(m, "y")
	for _, i := range m.menu.items {
		if strings.Contains(i.label, "\n") {
			t.Errorf("%q", i.label)
		}
	}
}
