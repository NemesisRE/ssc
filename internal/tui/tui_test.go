package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func survey() *sshconfig.Survey {
	return &sshconfig.Survey{
		Config: &sshconfig.Config{},
		Hosts: []sshconfig.Host{
			{Name: "db01", File: "/c/10-work.conf", Line: 3},
			{Name: "gate", File: "/c/10-work.conf", Line: 1},
			{Name: "web01_kunde", Aliases: []string{"web01.kunde.de"}, File: "/c/10-work.conf", Line: 5},
		},
		Settings: []sshconfig.Settings{
			{HostName: "db01.firma.net", User: "me", Port: "22", ProxyJump: "gate"},
			{HostName: "192.0.2.1", User: "me", Port: "22"},
			{HostName: "web01.kunde.de", User: "admin", Port: "22", ProxyJump: "gate"},
		},
		Patterns: []sshconfig.Block{{Patterns: []string{"*.kunde.de"}, File: "/c/10-work.conf", Line: 8}},
		Problems: []sshconfig.Problem{{Kind: sshconfig.BracketPattern, Severity: sshconfig.Error, Subject: "a[1-2]", File: "/c/x", Line: 1}},
	}
}

func start(t *testing.T, width, height int) *model {
	t.Helper()
	i18n.SetLanguage("en")
	m := newModel(context.Background(), "/c/config", sshconfig.Resolver{})
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	m.Update(surveyMsg{survey: survey()})
	return m
}

func press(m *model, keys ...string) (cmd tea.Cmd) {
	special := map[string]rune{
		"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "up": tea.KeyUp,
		"down": tea.KeyDown, "backspace": tea.KeyBackspace, "end": tea.KeyEnd,
	}
	for _, k := range keys {
		msg := tea.KeyPressMsg{Code: special[k]}
		if msg.Code == 0 {
			msg = char([]rune(k)[0])
		}
		_, cmd = m.Update(msg)
	}
	return cmd
}

func current(m *model) string {
	h, _ := m.selectedHost()
	return h.Name
}

func TestKeyboardNavigation(t *testing.T) {
	m := start(t, 120, 20)
	for _, step := range []struct{ key, want string }{
		{"up", "db01"}, {"down", "gate"}, {"j", "web01_kunde"}, {"j", "web01_kunde"}, {"k", "gate"}, {"end", "web01_kunde"},
	} {
		press(m, step.key)
		if current(m) != step.want {
			t.Errorf("after %s: %s, want %s", step.key, current(m), step.want)
		}
	}
}

func TestSearch(t *testing.T) {
	m := start(t, 120, 20)
	press(m, "s", "w", "e", "b")
	if m.rowCount() != 1 || current(m) != "web01_kunde" {
		t.Errorf("search for web: %d rows, %q", m.rowCount(), current(m))
	}
	if cmd := press(m, "enter"); cmd == nil {
		t.Error("Enter must connect to the only match")
	}
	press(m, "q") // a letter, not "quit", while searching
	if m.query != "webq" {
		t.Errorf("query = %q", m.query)
	}
	if cmd := press(m, "enter"); cmd != nil {
		t.Error("Enter without a match must not connect to a hidden host")
	}
	press(m, "backspace")
	if m.rowCount() != 1 {
		t.Error("backspace must widen the search")
	}
	press(m, "esc")
	if m.searching || m.rowCount() != 3 {
		t.Error("Esc must end the search")
	}
}

func TestOnlyHostsConnect(t *testing.T) {
	m := start(t, 120, 20)
	press(m, "2")
	if m.tab != tabPatterns || press(m, "enter") != nil {
		t.Error("Enter must do nothing outside the host list")
	}
}

func TestMouse(t *testing.T) {
	m := start(t, 120, 20)
	clock := time.Unix(0, 0)
	m.now = func() time.Time { return clock }
	click := func(x, y int) tea.Cmd {
		_, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		return cmd
	}
	if click(3, firstRow+1) != nil || current(m) != "gate" {
		t.Error("one click selects")
	}
	if click(3, firstRow+1) == nil {
		t.Error("a double click connects")
	}
	clock = clock.Add(time.Minute)
	click(3, firstRow+2)
	clock = clock.Add(2 * doubleClick)
	if click(3, firstRow+2) != nil {
		t.Error("two slow clicks must not connect")
	}
	if click(3, firstRow+9) != nil || current(m) != "web01_kunde" {
		t.Error("a click below the list does nothing")
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if current(m) != "gate" {
		t.Error("the wheel moves the selection")
	}
	x := strings.Index(ansi.Strip(strings.Split(m.render(), "\n")[0]), "2 Patterns")
	click(x+3, 0)
	if m.tab != tabPatterns {
		t.Error("a click on a tab opens it")
	}
	click(0, searchLine)
	if !m.searching {
		t.Error("a click on the search starts it")
	}
}

// TestLayout checks that no line is wider and the screen no higher than the
// terminal: either would break the picture and the mouse positions.
func TestLayout(t *testing.T) {
	for _, size := range [][2]int{{40, 8}, {60, 12}, {80, 24}, {109, 30}, {110, 30}, {200, 50}} {
		for tab := range tabCount {
			m := start(t, size[0], size[1])
			m.show(tab)
			lines := strings.Split(m.render(), "\n")
			if len(lines) != size[1] {
				t.Errorf("%v tab %d: %d lines", size, tab, len(lines))
			}
			for i, l := range lines {
				if w := ansi.StringWidth(l); w > size[0] {
					t.Errorf("%v tab %d line %d is %d wide: %q", size, tab, i, w, ansi.Strip(l))
				}
			}
		}
	}
	if m := start(t, 30, 5); !strings.Contains(m.render(), "too small") {
		t.Error("a tiny window needs a message")
	}
}

func TestScrollKeepsSelectionVisible(t *testing.T) {
	m := start(t, 60, minHeight)
	press(m, "end")
	if !strings.Contains(ansi.Strip(m.render()), "web01_kunde") {
		t.Error("the selected row must be on the screen")
	}
}

func TestReloadKeepsSelection(t *testing.T) {
	m := start(t, 120, 20)
	press(m, "down")
	s := survey()
	s.Hosts, s.Settings = s.Hosts[1:], s.Settings[1:]
	m.Update(surveyMsg{survey: s, reload: true})
	if current(m) != "gate" {
		t.Errorf("selected %s after reload", current(m))
	}
}

func TestDetailShowsPlainCommand(t *testing.T) {
	m := start(t, 120, 24)
	press(m, "end")
	screen := ansi.Strip(m.render())
	for _, want := range []string{"ssh web01_kunde", "gate → target", "web01.kunde.de"} {
		if !strings.Contains(screen, want) {
			t.Errorf("%q is missing in\n%s", want, screen)
		}
	}
}

func TestEscapeSequencesAreHarmless(t *testing.T) {
	m := start(t, 120, 24)
	m.survey.Hosts[0].Name = "a\x1b]0;x\x07"
	if s := m.render(); strings.Contains(s, "\x1b]0;") {
		t.Error("control characters from the config reached the screen")
	}
}

// TestSelectionWithoutColours covers NO_COLOR and simple terminals.
func TestSelectionWithoutColours(t *testing.T) {
	m := start(t, 120, 24)
	press(m, "down")
	if !strings.Contains(ansi.Strip(m.render()), "\n› gate ") {
		t.Error("the selected row has no marker")
	}
}
