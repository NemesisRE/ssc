package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/edit"
)

// What informs or asks opens in the middle, not where the lists are.
func TestDialogsAreCentered(t *testing.T) {
	for _, size := range [][2]int{{160, 40}, {100, 24}, {60, 12}} {
		m := start(t, size[0], size[1])
		for _, open := range []func(){func() { press(m, "?") }, func() { m.confirm("Really?", "Yes", &edit.Plan{Preview: "Host a"}, nil, nil) }} {
			open()
			if m.menu == nil {
				t.Fatalf("%v: nothing is open", size)
			}
			b := m.menuBox(m.menu)
			bottom := b.y + b.rows + b.note + len(b.foot) + 3
			if left, right := b.x, size[0]-b.x-b.width-4; left < 0 || right < 0 || left-right > 1 || right-left > 1 {
				t.Errorf("%v %s: %d cells on the left, %d on the right", size, m.menu.title, left, right)
			}
			if above, below := b.y, size[1]-1-bottom; above < 0 || below < 0 || above-below > 1 || below-above > 1 {
				t.Errorf("%v %s: %d lines above, %d below", size, m.menu.title, above, below)
			}
			for l := range strings.SplitSeq(screen(m), "\n") {
				if ansi.StringWidth(l) > size[0] {
					t.Errorf("%v: too wide: %q", size, l)
				}
			}
			press(m, "esc")
		}
	}
}

func TestToggleDetails(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	m := start(t, 140, 30)
	m.loadView(file)
	if s := screen(m); !strings.Contains(s, "Defined in") {
		t.Fatalf("no details:\n%s", s)
	}
	press(m, "d")
	if s := screen(m); strings.Contains(s, "Defined in") || m.listWidth() != 140 || m.menu != nil {
		t.Errorf("the details must close and leave their room to the list:\n%s", s)
	}
	again := start(t, 140, 30)
	if again.loadView(file); again.showsDetails() {
		t.Error("the next start must remember it")
	}
	if press(m, "d"); !m.showsDetails() {
		t.Error("d must open them again")
	}

	m = start(t, 80, 24)
	press(m, "d")
	if s := screen(m); m.menu == nil || !strings.Contains(s, "Connection") {
		t.Errorf("a narrow window shows the details in the middle:\n%s", s)
	}
	if press(m, "d"); m.menu != nil {
		t.Error("d must close them")
	}
}
