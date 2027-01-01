package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestQuitTakesTwo(t *testing.T) {
	quits := func(cmd tea.Cmd) bool {
		if cmd == nil {
			return false
		}
		_, ok := cmd().(tea.QuitMsg)
		return ok
	}
	m := start(t, 130, 30)
	if quits(press(m, "q")) || !strings.Contains(bottomLine(m), "q again quits ssc.") {
		t.Fatalf("the first q only says what the second one does: %s", bottomLine(m))
	}
	if !quits(press(m, "q")) {
		t.Fatal("the second q must quit")
	}

	// Anything in between takes the first one back.
	for name, other := range map[string]func(){
		"another key":      func() { press(m, "down") },
		"a click":          func() { m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 3, Y: m.layout().rows}) },
		"the message ends": func() { m.Update(forgetMsg{said: m.said}) },
	} {
		press(m, "esc", "q")
		if other(); strings.Contains(bottomLine(m), "quits") {
			t.Errorf("%s: the message is still there", name)
		}
		if quits(press(m, "q")) {
			t.Errorf("%s: one q must not be enough afterwards", name)
		}
	}

	// The one that closes a menu does not count.
	press(m, "esc", "m")
	if quits(press(m, "q")) || m.menu != nil || quits(press(m, "q")) {
		t.Error("q in a menu only closes it, and the next one is the first of two")
	}
	if !quits(press(m, "q")) {
		t.Error("the second q after that must quit")
	}
}
