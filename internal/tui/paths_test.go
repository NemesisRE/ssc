package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestPaths(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	typed(m, ".")
	screen := ansi.Strip(m.render())
	for _, want := range []string{"Where ssc keeps its files", "Your settings and entries", "Enter  copy"} {
		if !strings.Contains(screen, want) {
			t.Errorf("%q is missing:\n%s", want, screen)
		}
	}
	for !strings.Contains(m.menu.items[m.menu.cursor].label, "tags.json") {
		before := m.menu.cursor
		if typed(m, "down"); m.menu.cursor == before {
			t.Fatal("the tags are not in the list")
		}
	}
	if label := m.menu.items[m.menu.cursor].label; !strings.HasSuffix(label, "tags (not there yet)") {
		t.Errorf("got %q", label)
	}
	cmd := press(m, "enter")
	if m.menu != nil || cmd == nil {
		t.Fatal("Enter has to copy the path and close the window")
	}
	// The whole path, although the window may shorten it.
	m.Update(copiedMsg{text: filepath.Join(data, "ssc", "tags.json"), sure: true})
	if !strings.Contains(m.status, filepath.Join(data, "ssc", "tags.json")) {
		t.Errorf("status %q", m.status)
	}
}
