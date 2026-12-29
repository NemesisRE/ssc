package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Every message has an answer, and what matters most comes first.
func TestMessages(t *testing.T) {
	m := start(t, 160, 30)
	m.survey.Problems = nil
	for _, k := range []sshconfig.Kind{sshconfig.NameTwice, sshconfig.JumpLoop, sshconfig.BracketPattern} {
		p := sshconfig.Problem{Kind: k, File: "/nope/config", Line: 7, Subject: "db[1-2]", Suggestions: []string{"db1 db2"}}
		if k != sshconfig.NameTwice {
			p.Severity = sshconfig.Error
		}
		m.survey.Problems = append(m.survey.Problems, p)
	}
	m.own.Lists = []config.List{{Name: "infra", File: "/nope/infra.yaml"}, {Name: "ops", File: "/nope/ops.yaml"}}
	m.lists.dir = t.TempDir()
	m.openLists()
	news := hostlist.List{Hosts: []hostlist.Host{{Name: "web01.example.com"}}}
	fetch := func(loud bool) {
		m.Update(listsMsg{loud: loud, found: map[string]fetched{"infra": {list: news}, "ops": {err: errors.New("no network")}}})
	}
	fetch(false)
	if !strings.Contains(m.status, "infra. 0 shows") {
		t.Errorf("status %q", m.status)
	}
	// The same again is no news, unless somebody asks.
	m.status = ""
	if fetch(false); m.status != "" {
		t.Errorf("said twice: %q", m.status)
	}
	if fetch(true); m.status == "" {
		t.Error("no answer")
	}

	last := levelError
	for _, n := range m.messages() {
		if n.level < last || n.run == nil || n.enter == "" || n.button == "" {
			t.Errorf("%+v", n)
		}
		last = n.level
	}
	press(m, "0")
	if s := screen(m); !strings.Contains(s, "0 Messages ✗2 !1 i2") || !strings.Contains(s, "✗ error") || !strings.Contains(s, "config:7") {
		t.Errorf("messages:\n%s", s)
	}
	// Enter does what the last line says. This config has no Include yet, which comes first.
	for _, step := range []struct{ enter, then string }{
		{"open in your editor", ""},
		{"correct", "Replace db[1-2] by"},
		{"open in your editor", ""},
		{"show changes", "Include"},
		{"try again", ""},
	} {
		if s := screen(m); !strings.Contains(s, "Enter  "+step.enter) {
			t.Errorf("no %q:\n%s", step.enter, s)
		}
		if step.then != "" {
			if press(m, "enter"); !strings.Contains(screen(m), step.then) {
				t.Errorf("Enter shows no %q:\n%s", step.then, screen(m))
			}
			press(m, "esc")
		}
		press(m, "down")
	}
	if press(m, "E"); !strings.Contains(m.status, "not about a file") {
		t.Errorf("status %q", m.status)
	}
}

func TestLookAgain(t *testing.T) {
	m := start(t, 120, 30)
	now := time.Now()
	m.now = func() time.Time { return now }
	m.own.Lists = []config.List{{Name: "infra", File: "/nope/infra.yaml"}}
	m.lists.dir = t.TempDir()
	m.openLists()
	if m.lookAgain() != nil {
		t.Error("the start has just looked")
	}
	now = now.Add(lookEvery - time.Second)
	if m.lookAgain() != nil {
		t.Error("too early")
	}
	now = now.Add(time.Second)
	if press(m, "?"); m.lookAgain() != nil {
		t.Error("a menu is open")
	}
	press(m, "esc")
	m.lists.all[0].tried = true
	if m.lookAgain() == nil || !m.lists.fetching || m.lists.all[0].tried {
		t.Error("ssc has to look")
	}
	if m.lists.fetching = false; m.lookAgain() != nil {
		t.Error("once an hour is enough")
	}
}
