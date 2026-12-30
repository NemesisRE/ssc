package tui

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestRestoreBackup takes a deletion back.
func TestRestoreBackup(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, "B")
	if m.menu != nil || m.status != "There is no backup that differs from your files." {
		t.Fatalf("status %q", m.status)
	}
	n := len(m.survey.Hosts)
	typed(m, "D", "down", "enter")
	if len(m.survey.Hosts) != n-1 {
		t.Fatalf("not deleted: %q", m.status)
	}
	typed(m, "B", "enter")
	if got := screen(m); !regexp.MustCompile(` ⋮ +\d+ │Host `).MatchString(got) {
		t.Errorf("no number for the line that comes back:\n%s", got)
	}
	if typed(m, "enter"); m.menu == nil || m.menu.dialog {
		t.Fatal("Enter has to go back to the list")
	}
	if s := screen(m); !strings.Contains(s, "Enter/V  show changes") {
		t.Errorf("one hint for both keys:\n%s", s)
	}
	typed(m, "V", "down", "enter")
	if len(m.survey.Hosts) != n || !strings.HasPrefix(m.status, "Restored: "+filepath.FromSlash("config.d/10-work.conf")) {
		t.Errorf("%d hosts, %q", len(m.survey.Hosts), m.status)
	}
}
