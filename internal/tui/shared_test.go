package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/sshtest"
)

// TestUnknownConnection shows everything that helps to recognize a connection.
func TestUnknownConnection(t *testing.T) {
	m, _ := realConfig(t, "Host web01\n  HostName 192.0.2.1\n", "")
	m.Update(tea.WindowSizeMsg{Width: 170, Height: 50})
	c := control.Connection{
		Socket: "/run/cm-" + strings.Repeat("a", 40), PID: 42,
		Process: control.Process{User: "me", Parent: "git", Folder: "/src/project"},
		Details: control.Details{Known: true, Local: "192.0.2.9:4000", Peer: "192.0.2.7:22"},
		Origin:  control.Origin{Names: []string{"claims.example.com"}},
		SameKey: []string{"git.example.com"},
	}
	show := func(want ...string) {
		t.Helper()
		m.Update(openMsg{turn: 99, shared: []control.Connection{c}})
		s := screen(m)
		for _, w := range want {
			if !strings.Contains(s, w) {
				t.Errorf("no %q:\n%s", w, s)
			}
		}
	}
	typed(m, "S")
	show("claims.example.com (not confirmed)", "git.example.com", "192.0.2.9:4000", "/src/project", "is a hash")
	if name := connectionName(c); name != "192.0.2.7:22" {
		t.Errorf("a name that is not confirmed must not stand for the connection: %s", name)
	}
	c.Origin.Confirmed = true
	if name := connectionName(c); name != "claims.example.com" {
		t.Errorf("name %s", name)
	}
	c.Origin = control.Origin{Service: "GitHub", Host: "github.com", Nameless: true}
	show("GitHub", "Probably opened by git", "no name")
	if name := connectionName(c); name != "github.com" {
		t.Errorf("name %s", name)
	}

	m.own.Lists = []config.List{{Name: "team", Git: "git@github.com:example/hosts.git"}, {Name: "file", File: "/x"}}
	c.Names = []string{"git@github.com"}
	c.Known = control.Known{Name: c.Names[0], Settings: sshconfig.Settings{User: "git", HostName: "github.com", Port: "22", ControlPersist: "30"}}
	show("or by ssc", "30 s after the last use", "192.0.2.7:22")
	c.Known.Settings.ControlPersist = "14400"
	show("4 h after the last use")
	c.Known.Settings.ControlPersist = "yes"
	show("until somebody ends it")
}

func TestGitLogin(t *testing.T) {
	for address, want := range map[string]string{
		"git@github.com:a/b.git":             "git@github.com",
		"github.com:a/b.git":                 "github.com",
		"ssh://git@git.example.com:2222/a/b": "git@git.example.com",
		"ssh://git.example.com/a/b":          "git.example.com",
		"https://github.com/a/b.git":         "",
		"/srv/git/a:b.git":                   "",
		`C:\git\a`:                           "",
		"":                                   "",
	} {
		if got := gitLogin(address); got != want {
			t.Errorf("%q: %q, want %q", address, got, want)
		}
	}
}

func TestSameKey(t *testing.T) {
	a, _ := sshtest.Key(t, "")
	b, _ := sshtest.Key(t, "")
	file := filepath.Join(t.TempDir(), "known_hosts")
	text := knownhosts.Line([]string{"git.example.com", "192.0.2.7"}, a.PublicKey()) + "\n" +
		knownhosts.Line([]string{"*.example.org"}, a.PublicKey()) + "\n" +
		knownhosts.Line([]string{"mirror.example.com"}, a.PublicKey()) + "\n" +
		knownhosts.Line([]string{"other.example.com"}, b.PublicKey()) + "\n" +
		knownhosts.Line([]string{"[192.0.2.7]:2222", "odd.example.com"}, b.PublicKey()) + "\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sameKey(file, "192.0.2.7:22"); !slices.Equal(got, []string{"git.example.com", "mirror.example.com"}) {
		t.Errorf("found %q", got)
	}
	if got := sameKey(file, "192.0.2.7:2222"); !slices.Equal(got, []string{"other.example.com", "odd.example.com"}) {
		t.Errorf("found %q", got)
	}
}
