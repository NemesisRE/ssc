package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func lastLine(m *model) string {
	lines := strings.Split(screen(m), "\n")
	return lines[len(lines)-1]
}

func TestMessagesDisappear(t *testing.T) {
	m := start(t, 120, 24)
	var wait time.Duration
	var due tea.Msg
	m.after = func(d time.Duration, msg tea.Msg) tea.Cmd {
		wait, due = d, msg
		return nil
	}
	say := func(text string, bad bool) tea.Msg {
		m.say(text, bad)
		m.Update(nil) // nothing new is said there
		m.forget()
		return due
	}
	first := say("one", false)
	if wait != showDone {
		t.Errorf("a result stays for %v", wait)
	}
	second := say("two", true)
	if wait != showError {
		t.Errorf("an error stays for %v", wait)
	}
	if m.Update(first); m.status != "two" {
		t.Error("the end of an older message must not remove a newer one")
	}
	if m.Update(second); m.status != "" {
		t.Errorf("%q must be gone", m.status)
	}
	if say("Checking hosts …", false); wait != showBusy {
		t.Errorf("work that goes on stays for %v", wait)
	}

	// Every message that an event causes gets its time.
	due = nil
	if press(m, "1", "r"); due != nil {
		t.Error("no message, no time")
	}
	if m.Update(sessionMsg{host: "a", err: tea.ErrInterrupted}); due == nil {
		t.Error("the error must disappear later")
	}
}

func TestBottomLine(t *testing.T) {
	m := start(t, 120, 24)
	m.say("Tunnel a stopped", false)
	line := lastLine(m)
	if keys, text := strings.Index(line, "Enter"), strings.Index(line, "Tunnel a stopped"); keys < 0 || text < keys || !strings.Contains(line, "?") {
		t.Errorf("the message belongs behind the keys: %q", line)
	}
	m.say(strings.Repeat("long ", 23)+"end", true)
	if line = lastLine(m); !strings.Contains(line, "end") {
		t.Errorf("a long message needs the room of the keys: %q", line)
	}
	m.say(strings.Repeat("long ", 50), true)
	if line = lastLine(m); ansi.StringWidth(line) > 120 || !strings.Contains(line, "…") {
		t.Errorf("%q", line)
	}
}

// The menu of commands opens right above its line, like in other programs with one.
func TestMenusOpenAtTheBottom(t *testing.T) {
	for _, height := range []int{minHeight, 24, 50} {
		m := start(t, 100, height)
		var size [2]int
		for _, keys := range [][]string{{":"}, {"esc", ":", "sort"}, {"esc", "f"}, {"esc", "m"}, {"esc", ","}} {
			press(m, keys...)
			lines := strings.Split(screen(m), "\n")
			// Always the same size, whatever is in it.
			top := slices.IndexFunc(lines, func(l string) bool {
				return strings.HasPrefix(l, "╭") && strings.Index(l, "╮") == strings.Index(lines[height-2], "╯")
			})
			corner := strings.Index(lines[height-2], "╯")
			if at := [2]int{top, corner}; size == [2]int{} {
				size = at
			} else if size != at {
				t.Errorf("height %d, %q: the menu is at %v, others at %v", height, keys, at, size)
			}
			if l := lines[height-2]; !strings.HasPrefix(l, "╰") {
				t.Errorf("height %d, %q: no menu above the last line: %q", height, keys, l)
			}
			if keys[len(keys)-1] == "sort" && !strings.HasPrefix(lines[height-1], ": sort") {
				t.Errorf("%q", lines[height-1])
			}
		}
	}
}

func TestTabCountsConnectedJumpHosts(t *testing.T) {
	m := start(t, 160, 30)
	if s := screen(m); !strings.Contains(s, "Jump hosts (0/1)") {
		t.Errorf("no jump host is connected:\n%s", s)
	}
	m.open.bastions = map[string]bool{m.survey.Bastions[0].Dest: true}
	if s := screen(m); !strings.Contains(s, "Jump hosts (1/1)") {
		t.Errorf("one jump host is connected:\n%s", s)
	}
}
