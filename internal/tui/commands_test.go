package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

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
	typed(m, "!", "D", "esc")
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
