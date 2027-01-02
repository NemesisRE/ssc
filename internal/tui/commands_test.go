package tui

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs touch and false")
	}
	m, dir := realConfig(t, "Host web01\n  HostName 192.0.2.1\n  User me\nHost web02\n  User me\n", "")
	m.settings = filepath.Join(dir, "config.yaml")
	m.selectHost("web01")
	typed(m, "!")
	if s := screen(m); !strings.Contains(s, "No command yet") {
		t.Fatalf("no way to the first command:\n%s", s)
	}
	out := filepath.Join(dir, "{{name}} {{address}}")
	typed(m, "enter", "mark", "tab", "touch {{address}}")
	settle(m, m.replan())
	if s := screen(m); !strings.Contains(s, "touch 192.0.2.1") {
		t.Errorf("no preview:\n%s", s)
	}
	typed(m, "ctrl+u", `touch "`+out+`"`, "ctrl+s")
	if len(m.own.Commands) != 1 || m.menu == nil {
		t.Fatalf("status %q", m.status)
	}
	typed(m, "enter")
	if _, err := os.Stat(filepath.Join(dir, "web01 192.0.2.1")); err != nil {
		t.Errorf("%v, status %q", err, m.status)
	}
	if m.status != "mark started for web01" {
		t.Errorf("status %q", m.status)
	}

	typed(m, "!", "n", "mark", "tab", "false", "ctrl+s")
	if m.form == nil || !strings.Contains(m.form.err, "two commands") {
		t.Fatal("the same name twice")
	}
	typed(m, "esc", "esc", "esc")
	m.form, m.menu = nil, nil
	typed(m, "!", "e", "ctrl+u", "broken", "tab", "ctrl+u", "false", "ctrl+s", "enter")
	if !strings.Contains(m.status, "broken for web01 ended with an error") {
		t.Errorf("status %q", m.status)
	}
	typed(m, "!", "D", "down", "enter", "esc")
	if len(m.own.Commands) != 0 {
		t.Error("not deleted")
	}
	typed(m, "ctrl+z", "!")
	if s := screen(m); len(m.own.Commands) != 1 || !strings.Contains(s, "broken") {
		t.Errorf("not back, status %q\n%s", m.status, s)
	}
	typed(m, "esc", " ", "!")
	if m.menu != nil || !strings.Contains(m.status, "for one host") {
		t.Errorf("status %q", m.status)
	}
	if v := commandValues(sshconfig.Host{}, sshconfig.Settings{ProxyJump: "none"}); v["jump"] != "" {
		t.Errorf("%v", v)
	}
}

func TestCommandProblems(t *testing.T) {
	m, dir := realConfig(t, "Host web01\n  HostName 192.0.2.1\n  User me\n", "")
	typed(m, "!", "n")
	if m.form != nil || !strings.Contains(m.status, "no folder for the settings") {
		t.Errorf("without a settings file: status %q", m.status)
	}
	m.menu = nil
	m.settings = filepath.Join(dir, "config.yaml")
	m.own.Commands = []config.Command{{Name: "jump", Run: "a {{jump}}"}, {Name: "gone", Run: "ssc-no-such-program"}, {Name: "shell", Run: "ssc-no-such-program {{name}}", Terminal: true}}
	for keys, want := range map[string]string{"": "no value for {{jump}}", "down": "ssc-no-such-program"} {
		typed(m, "!")
		if keys != "" {
			typed(m, keys)
		}
		if typed(m, "enter"); !strings.Contains(m.status, want) {
			t.Errorf("status %q, want %q", m.status, want)
		}
		m.menu = nil
	}
	if cmd := m.startCommand(m.own.Commands[2], "web01", []string{"ssc-no-such-program"}); cmd == nil || m.status != "" {
		t.Errorf("it does not get the terminal, status %q", m.status)
	}
	m.Update(commandMsg{"shell", "web01", errors.New("exit status 3")})
	if !strings.Contains(m.status, "shell for web01 ended with an error: exit status 3") {
		t.Errorf("status %q", m.status)
	}

	// The form starts with what is there, and explains what is missing.
	typed(m, "!", "down", "down", "e")
	if m.form == nil || m.form.fields[2].chosen != 1 {
		t.Fatal("the form does not know that it needs the terminal")
	}
	typed(m, "ctrl+s") // another window has deleted it in the file
	if m.status == "" || strings.Contains(m.status, "saved") {
		t.Errorf("status %q", m.status)
	}
	m.form, m.menu = nil, nil
	for text, want := range map[string]string{"": "needs a name and a command", "a {{host}}": "there is no {{host}}"} {
		typed(m, "!", "n", "x", "tab")
		if text != "" {
			typed(m, text)
		}
		if typed(m, "ctrl+s"); m.form == nil || !strings.Contains(m.form.err, want) {
			t.Errorf("%q is accepted, status %q", text, m.status)
		}
		m.form, m.menu = nil, nil
	}
	typed(m, "!", "n", "x", "tab", "a {{jump}}")
	settle(m, m.replan())
	if s := screen(m); !strings.Contains(s, "no value for {{jump}}") {
		t.Errorf("the preview does not say what this host lacks:\n%s", s)
	}
}
