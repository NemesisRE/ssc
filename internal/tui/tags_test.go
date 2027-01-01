package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Hosts take over the tags of their patterns, and what they say themselves wins.
func TestTagsOfPatterns(t *testing.T) {
	m, _ := realConfig(t, "Host web01.example.com db01.example.com\n  User me\nHost other.example.org\n  User me\n"+
		"Host *.example.com\n  Port 2222\nMatch exec \"true\"\n  Compression yes\nHost *\n  ServerAliveInterval 9\n", "")
	of := func(name string) string {
		i := slices.IndexFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return containsFold(h.Names(), name) })
		return strings.Join(m.tagsOf(i), " ")
	}
	on := func(pattern string) {
		t.Helper()
		typed(m, "4")
		m.cursor[tabPatterns] = slices.IndexFunc(m.survey.Patterns, func(b sshconfig.Block) bool { return b.Patterns[0] == pattern })
	}
	want := func(web, other string) {
		t.Helper()
		if of("web01.example.com") != web || of("other.example.org") != other {
			t.Errorf("web01 %q, other %q, want %q, %q, status %q", of("web01.example.com"), of("other.example.org"), web, other, m.status)
		}
	}
	on("*")
	typed(m, "t", "n", "ENV::dev", "enter", "n", "everywhere", "enter", "esc")
	on("*.example.com")
	typed(m, "t", "n", "ENV::prod", "enter")
	if s := screen(m); !strings.Contains(s, "Tags of Host *.example.com") {
		t.Errorf("the menu is gone:\n%s", s)
	}
	typed(m, "esc")
	want("ENV::prod everywhere", "ENV::dev everywhere")
	if s := screen(m); !strings.Contains(s, "prod") {
		t.Errorf("the details have no tags:\n%s", s)
	}

	typed(m, "1")
	m.selectHost("web01.example.com")
	typed(m, "t")
	if s := screen(m); !strings.Contains(s, "From a pattern") || !strings.Contains(s, "ENV::prod  (Host *.example.com)") || strings.Contains(s, "ENV::dev") {
		t.Errorf("the menu of the host:\n%s", s)
	}
	typed(m, "n", "ENV::test", "enter", "esc")
	want("ENV::test everywhere", "ENV::dev everywhere")
	typed(m, "ctrl+z")
	want("ENV::prod everywhere", "ENV::dev everywhere")

	// The tags follow a pattern that changes in ssc, and go with it.
	on("*.example.com")
	typed(m, "e", "ctrl+u", "*.example.org", "ctrl+s")
	want("ENV::dev everywhere", "ENV::prod everywhere")
	on("*.example.org")
	typed(m, "D")
	pickItem(t, m, "Delete")
	want("ENV::dev everywhere", "ENV::dev everywhere")
	typed(m, "ctrl+z")
	want("ENV::dev everywhere", "ENV::prod everywhere")

	on("exec")
	typed(m, "t")
	if m.menu != nil || !strings.Contains(m.status, "Only ssh knows") {
		t.Errorf("status %q", m.status)
	}
}
