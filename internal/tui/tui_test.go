package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/panes"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/theme"
)

func survey() *sshconfig.Survey {
	return &sshconfig.Survey{
		Config: &sshconfig.Config{},
		Hosts: []sshconfig.Host{
			{Name: "db01", File: "/c/10-work.conf", Line: 3},
			{Name: "gate", File: "/c/10-work.conf", Line: 1},
			{Name: "web01_example", Aliases: []string{"web01.example.com"}, File: "/c/10-work.conf", Line: 5},
		},
		Settings: []sshconfig.Settings{
			{HostName: "db01.example.net", User: "me", Port: "22", ProxyJump: "gate"},
			{HostName: "192.0.2.1", User: "me", Port: "22"},
			{HostName: "web01.example.com", User: "admin", Port: "22", ProxyJump: "gate", Forwards: []sshconfig.Forward{
				{Kind: sshconfig.LocalForward, Listen: "8200", Target: "localhost:8200"},
				{Kind: sshconfig.DynamicForward, Listen: "*:1080"},
			}},
		},
		Bastions: []sshconfig.Bastion{{Name: "gate", Dest: "gate", Hosts: 2, Settings: sshconfig.Settings{HostName: "192.0.2.1", ControlPath: "/nope"}}},
		Patterns: []sshconfig.Block{{Patterns: []string{"*.example.com"}, File: "/c/10-work.conf", Line: 8}},
		Problems: []sshconfig.Problem{{Kind: sshconfig.BracketPattern, Severity: sshconfig.Error, Subject: "a[1-2]", File: "/c/x", Line: 1}},
	}
}

func start(t *testing.T, width, height int) *model {
	t.Helper()
	i18n.SetLanguage("en")
	draw.Use("", "", false)
	m := newModel(context.Background(), "/c/config", sshconfig.Resolver{})
	m.control.Children = false
	m.openTags(filepath.Join(t.TempDir(), "tags.json"))
	m.openFavorites(filepath.Join(t.TempDir(), "favorites.json"))
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	m.Update(surveyMsg{survey: survey()})
	return m
}

func press(m *model, keys ...string) (cmd tea.Cmd) {
	special := map[string]rune{
		"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "up": tea.KeyUp,
		"down": tea.KeyDown, "backspace": tea.KeyBackspace, "end": tea.KeyEnd, "home": tea.KeyHome,
		"left": tea.KeyLeft, "right": tea.KeyRight, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown,
	}
	for _, k := range keys {
		if letter, ok := strings.CutPrefix(k, "ctrl+"); ok {
			_, cmd = m.Update(tea.KeyPressMsg{Code: rune(letter[0]), Mod: tea.ModCtrl})
			continue
		}
		if name, shift := strings.CutPrefix(k, "shift+"); special[name] != 0 {
			msg := tea.KeyPressMsg{Code: special[name]}
			if shift {
				msg.Mod = tea.ModShift
			}
			_, cmd = m.Update(msg)
			continue
		}
		for _, r := range k {
			_, cmd = m.Update(char(r))
		}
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
		{"up", "db01"}, {"down", "gate"}, {"j", "web01_example"}, {"j", "web01_example"}, {"k", "gate"}, {"end", "web01_example"},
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
	if m.rowCount() != 1 || current(m) != "web01_example" {
		t.Errorf("search for web: %d rows, %q", m.rowCount(), current(m))
	}
	if cmd := press(m, "enter"); cmd != nil || m.searching || m.query != "web" {
		t.Error("the first Enter must only leave the search line and keep the search")
	}
	if press(m, "m"); m.menu == nil {
		t.Error("the keys must work with what was found")
	}
	press(m, "esc")
	if cmd := press(m, "enter"); cmd == nil {
		t.Error("the second Enter must connect to the only match")
	}
	press(m, "s", "q") // a letter, not "quit", while searching
	if m.query != "webq" {
		t.Errorf("query = %q", m.query)
	}
	if cmd := press(m, "enter", "enter"); cmd != nil {
		t.Error("Enter without a match must not connect to a hidden host")
	}
	press(m, "s", "backspace")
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
	press(m, "4")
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
	if click(3, m.layout().rows+1) != nil || current(m) != "gate" {
		t.Error("one click selects")
	}
	if click(3, m.layout().rows+1) == nil {
		t.Error("a double click connects")
	}
	clock = clock.Add(time.Minute)
	click(3, m.layout().rows+2)
	clock = clock.Add(2 * doubleClick)
	if click(3, m.layout().rows+2) != nil {
		t.Error("two slow clicks must not connect")
	}
	if click(3, m.layout().rows+9) != nil || current(m) != "web01_example" {
		t.Error("a click below the list does nothing")
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if current(m) != "gate" {
		t.Error("the wheel moves the selection")
	}
	x := strings.Index(ansi.Strip(strings.Split(m.render(), "\n")[0]), "4 Patterns")
	click(x+3, 0)
	if m.tab != tabPatterns {
		t.Error("a click on a tab opens it")
	}
	click(5, m.layout().search)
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
	if !strings.Contains(ansi.Strip(m.render()), "web01_example") {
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
	m := start(t, 120, 30)
	press(m, "end")
	screen := ansi.Strip(m.render())
	for _, want := range []string{"ssh web01_example", "gate → target", "web01.example.com"} {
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
	if !strings.Contains(ansi.Strip(m.render()), "\n│▌  · gate ") {
		t.Error("the selected row has no marker")
	}
}

func names(m *model) string {
	var out []string
	for _, i := range m.visible(tabHosts) {
		out = append(out, m.survey.Hosts[i].Name)
	}
	return strings.Join(out, " ")
}

func TestTags(t *testing.T) {
	m := start(t, 120, 30)
	press(m, "t", "n", "Env::Prod", "enter", "n", "Service:Web", "enter", "esc")
	if got := m.tagsOf(0); strings.Join(got, "|") != "Env::Prod|Service:Web" {
		t.Fatalf("tags = %q, status %q", got, m.status)
	}
	if screen := ansi.Strip(m.render()); !strings.Contains(screen, "Prod, Web") {
		t.Errorf("the table lacks the tags at width 120:\n%s", screen)
	}
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 30})
	if screen := ansi.Strip(m.render()); !strings.Contains(screen, "Prod, Web") {
		t.Errorf("the table lacks the full tags with spare room:\n%s", screen)
	}
	m.Update(tea.WindowSizeMsg{Width: 59, Height: 30})
	if screen := ansi.Strip(m.render()); !strings.Contains(screen, "Prod +1") {
		t.Errorf("the table should fall back to +1 when tight:\n%s", screen)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	// A second value of a scoped group asks first.
	press(m, "t", "n", "env::Test", "enter")
	if m.menu == nil || !strings.Contains(m.menu.title, "Env::Prod") {
		t.Fatal("no question about the conflict")
	}
	press(m, "enter")
	if m.tagsOf(0)[0] != "Env::Prod" {
		t.Error("the tag changed although it should be kept")
	}
	press(m, "n", "env::Test", "enter", "down", "enter")
	if m.tagsOf(0)[0] != "Env::Test" || m.menu == nil {
		t.Errorf("not replaced: %q", m.tagsOf(0))
	}

	// Editing keeps the place, and a tag does not conflict with itself.
	press(m, "e")
	if m.prompt == nil || m.prompt.value() != "Env::Test" {
		t.Fatal("the old text must be offered for editing")
	}
	press(m, "backspace", "backspace", "backspace", "backspace", "Dev", "enter")
	if got := strings.Join(m.tagsOf(0), "|"); got != "Env::Dev|Service:Web" {
		t.Errorf("after editing: %q, status %q", got, m.status)
	}

	press(m, "n", "a:", "enter")
	if m.prompt == nil || m.prompt.err == "" {
		t.Error("an invalid tag needs an explanation")
	}
	press(m, "esc", "D")
	if got := m.tagsOf(0); len(got) != 1 || got[0] != "Service:Web" {
		t.Errorf("after removal: %q", got)
	}

	press(m, "esc", "down", "t", "n", "ser", "tab", "enter", "esc")
	if got := m.tagsOf(1); len(got) != 1 || got[0] != "Service:Web" {
		t.Errorf("Tab must complete a known tag: %q", got)
	}
	press(m, "s", "tag=service:web")
	if names(m) != "db01 gate" {
		t.Errorf("search by tag found %q", names(m))
	}
}

func TestFilter(t *testing.T) {
	m := start(t, 120, 30)
	press(m, "t", "n", "Env::Prod", "enter", "esc", "down", "down", "t", "n", "Env::Test", "enter", "esc")
	pick := func(label string) {
		t.Helper()
		for i, it := range m.menu.items {
			if !it.heading && strings.Contains(it.label, " "+label+" (") {
				m.menu.cursor = i
				press(m, "enter")
				return
			}
		}
		t.Fatalf("no %q in the menu", label)
	}
	press(m, "f")
	pick("Prod")
	if m.menu == nil || names(m) != "db01" {
		t.Errorf("Env Prod: %q", names(m))
	}
	pick("Test") // the same field: or
	if names(m) != "db01 web01_example" {
		t.Errorf("Env Prod or Test: %q", names(m))
	}
	pick("direct") // another field: and
	if names(m) != "" {
		t.Errorf("and direct: %q", names(m))
	}
	press(m, "esc")
	if press(m, "enter") != nil {
		t.Error("Enter must not connect to a filtered host")
	}
	if !strings.Contains(ansi.Strip(m.render()), "# Env: Prod, Test") {
		t.Error("the active filter must be visible")
	}
	press(m, "f")
	pickItem(t, m, "Clear filter")
	if len(m.visible(tabHosts)) != 3 {
		t.Error("Clear filter must clear the filter")
	}
}

func TestBrokenTagFileIsNotOverwritten(t *testing.T) {
	m := start(t, 120, 30)
	path := filepath.Join(t.TempDir(), "tags.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.openTags(path)
	press(m, "t", "x", "enter")
	if data, _ := os.ReadFile(path); string(data) != "{broken" || m.prompt != nil || !m.statusBad {
		t.Error("ssc must leave a broken file alone and say so")
	}
}

func TestJumpHostsAndTunnels(t *testing.T) {
	m := start(t, 130, 30)
	m.Update(openMsg{bastions: map[string]bool{"gate": true}, tunnels: map[string]bool{}})
	if top := strings.Split(ansi.Strip(m.render()), "\n")[1]; !strings.Contains(top, "2 Jump hosts (1/1)") {
		t.Errorf("header = %q", top)
	}
	press(m, "2")
	if screen := ansi.Strip(m.render()); !strings.Contains(screen, "connected") || !strings.Contains(screen, "web01_example") {
		t.Errorf("jump hosts:\n%s", screen)
	}
	press(m, "3")
	screen := ansi.Strip(m.render())
	for _, want := range []string{"8200 → localhost:8200", "SOCKS", "Other computers", "ssh -N web01_example", "stopped"} {
		if !strings.Contains(screen, want) {
			t.Errorf("%q is missing in\n%s", want, screen)
		}
	}
	m.survey.Bastions[0].Settings.ControlPath = ""
	m.open = openMsg{}
	press(m, "2")
	if press(m, "enter") != nil || !strings.Contains(m.status, "ControlPath") {
		t.Errorf("status = %q", m.status)
	}
}

func TestMenuMouse(t *testing.T) {
	m := start(t, 120, 30)
	press(m, "f")
	lines := strings.Split(ansi.Strip(m.render()), "\n")
	if len(lines) != 30 {
		t.Fatalf("%d lines with a menu", len(lines))
	}
	for y, l := range lines {
		if strings.Contains(l, "□ direct (1)") {
			m.Update(tea.MouseClickMsg{X: 8, Y: y, Button: tea.MouseLeft})
		}
	}
	if names(m) != "gate" {
		t.Errorf("a click on a value filters: %q", names(m))
	}
	m.Update(tea.MouseClickMsg{X: 100, Y: 25, Button: tea.MouseLeft})
	if m.menu != nil {
		t.Error("a click outside closes the menu")
	}
}

func TestSettingsMenu(t *testing.T) {
	m := start(t, 160, 40)
	t.Cleanup(func() { i18n.SetLanguage("en"); draw.Use("", "", false) })
	t.Setenv("SSC_LANG", "")
	t.Setenv("LC_ALL", "C")
	m.settings = filepath.Join(t.TempDir(), "ssc", "config.yaml")
	focus := func(label string) int {
		t.Helper()
		for i, f := range m.form.fields {
			if f.label == label {
				m.form.cursor = i
				return i
			}
		}
		t.Fatalf("no field %q", label)
		return -1
	}
	choose := func(field, option string) {
		t.Helper()
		idx := focus(field)
		in := m.form.fields[idx]
		at := slices.Index(in.choices, option)
		if at < 0 {
			t.Fatalf("no choice %q in %q (have %v)", option, field, in.choices)
		}
		if in.dropdown {
			press(m, "enter")
			if m.form.drop == nil || m.form.drop.field != idx {
				t.Fatalf("expected dropdown open for %q", field)
			}
			m.form.drop.cursor = at
			ensureDropScroll(m.form.drop, len(in.choices))
			press(m, "enter")
		} else {
			for range len(in.choices) {
				if in.chosen == at {
					break
				}
				press(m, " ")
			}
		}
		if m.statusBad {
			t.Errorf("%s=%s: status %q", field, option, m.status)
		}
		if m.form.fields[idx].chosen != at {
			t.Errorf("%s: chosen=%d, want %d", field, m.form.fields[idx].chosen, at)
		}
	}
	in(m, panes.Place{Kind: panes.Kitty})
	press(m, ",")
	if m.form == nil || !m.form.live {
		t.Fatal("expected live settings form")
	}
	choose("Theme", "Segments like p10k")
	choose("Colors", "Nord")
	choose("Icons", "on")
	choose("Clean up", "180 days")
	choose("Snippet timeout", "5 minutes")
	choose("Results", "do not save")
	choose("Side by side", "kitty")
	choose("Arrangement", "Rows")
	choose("Language", "Deutsch")
	none := 0
	want := config.Config{KeepResultsDays: &none, Theme: "p10k", ColorTheme: "nord", NerdFont: true, UnusedAfterDays: 180, SnippetSeconds: 300, SessionsIn: "kitty", SessionsLayout: "rows", Language: "de"}
	if got, err := config.Load(m.settings); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("settings: %+v, %v", got, err)
	}
	if draw.Style != "p10k" || !draw.NerdFont || i18n.T("quit") != "beenden" {
		t.Error("a change must show at once")
	}
	choose("Sprache", "Wie das System")
	press(m, "esc")
	if i18n.T("quit") != "quit" || m.form != nil {
		t.Error("the language must follow the system again")
	}
}

// TestSettingsRegion expects the language that is in use, also if the file names a region.
func TestSettingsRegion(t *testing.T) {
	m := start(t, 160, 40)
	for lang, want := range map[string]string{"de_AT": "Deutsch", "en-GB": "English", "": "Same as the system"} {
		m.own.Language = lang
		for _, f := range m.settingsForm(0).fields {
			if f.label == "Language" && f.choices[f.chosen] != want {
				t.Errorf("%q: %s is chosen, want %s", lang, f.choices[f.chosen], want)
			}
		}
	}
}

func TestSettingsDropdownLivePreview(t *testing.T) {
	m := start(t, 160, 40)
	t.Cleanup(func() { i18n.SetLanguage("en"); draw.Use("", "", false) })
	draw.Use(theme.Frames, "", false)
	m.settings = filepath.Join(t.TempDir(), "ssc", "config.yaml")
	m.own.Theme = theme.Frames
	m.own.ColorTheme = theme.Find("").ID

	startStyle := draw.Style
	startColors := draw.Background
	press(m, ",")

	// Theme preview on Down without persisting, reverted on Esc.
	press(m, "enter", "down")
	if draw.Style == startStyle {
		t.Fatalf("expected Theme dropdown navigation to preview another style, still %q", draw.Style)
	}
	if _, err := os.Stat(m.settings); err == nil {
		t.Fatal("preview must not write settings file")
	}
	press(m, "esc")
	if draw.Style != startStyle {
		t.Fatalf("expected Esc to restore theme %q, got %q", startStyle, draw.Style)
	}

	// Theme preview reverted on Tab.
	press(m, "enter", "down")
	if draw.Style == startStyle {
		t.Fatalf("expected Theme preview before Tab, still %q", draw.Style)
	}
	press(m, "tab")
	if draw.Style != startStyle {
		t.Fatalf("expected Tab to restore theme %q, got %q", startStyle, draw.Style)
	}
	if m.form.fields[m.form.cursor].label != "Colors" {
		t.Fatalf("expected Tab to move to Colors, got %q", m.form.fields[m.form.cursor].label)
	}

	// Colors preview via keyboard Down and mouse wheel, reverted on Esc.
	press(m, "enter", "down")
	if draw.Background == startColors {
		t.Fatal("expected Colors dropdown navigation to preview another color scheme")
	}
	afterFirst := draw.Background
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if draw.Background == afterFirst {
		t.Fatal("expected mouse wheel in Colors dropdown to preview next color scheme")
	}
	if _, err := os.Stat(m.settings); err == nil {
		t.Fatal("color preview must not write settings file")
	}
	press(m, "esc")
	if draw.Background != startColors {
		t.Fatal("expected Esc to restore original color scheme")
	}

	// Clicking another field row while previewing restores the original theme/colors.
	press(m, "enter", "down")
	if draw.Background == startColors {
		t.Fatal("expected Colors preview before clicking another field")
	}
	_, at, _ := m.formLines()
	left, top, _, _ := m.formArea()
	m.Update(tea.MouseClickMsg{X: left + 1, Y: top + at[0], Button: tea.MouseLeft})
	if draw.Background != startColors {
		t.Fatal("expected clicking another field row to restore original color scheme")
	}

	// Clicking outside the form while previewing closes the dropdown and restores the original color scheme.
	press(m, "tab", "enter", "down")
	if draw.Background == startColors {
		t.Fatal("expected Colors preview before clicking outside the form")
	}
	m.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if m.form.drop != nil || draw.Background != startColors {
		t.Fatal("expected clicking outside the form to close dropdown and restore original color scheme")
	}

	// Clicking an inline choice (Icons) while previewing restores the original theme/colors.
	press(m, "enter", "down")
	if draw.Background == startColors {
		t.Fatal("expected Colors preview before clicking Icons inline choice")
	}
	_, at, _ = m.formLines()
	left, top, _, _ = m.formArea()
	iconsZones := m.zonesOf(strip{x: left + m.labelWidth() + 4, y: top + at[2], pieces: m.choicePieces(2)})
	if len(iconsZones) == 0 {
		t.Fatal("expected clickable zone for Icons inline choice")
	}
	m.Update(tea.MouseClickMsg{X: iconsZones[0].from, Y: iconsZones[0].y, Button: tea.MouseLeft})
	if m.form.drop != nil || draw.Background != startColors {
		t.Fatal("expected clicking an inline choice to close dropdown and restore original color scheme")
	}

	// Confirming with Enter persists the previewed color scheme.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	press(m, "enter", "down", "enter")
	if draw.Background == startColors {
		t.Fatal("expected Enter to commit previewed color scheme")
	}
	got, err := config.Load(m.settings)
	if err != nil || got.ColorTheme == "" {
		t.Fatalf("expected committed color scheme persisted to disk, got %+v, err=%v", got, err)
	}
}

// Every look must fill the window exactly, and a click must hit what is drawn.
func TestLooks(t *testing.T) {
	t.Cleanup(func() { draw.Use("", "", false) })
	sizes := [][2]int{{40, 8}, {60, 14}, {80, 24}, {110, 27}, {130, 28}, {200, 50}}
	for _, name := range theme.Styles() {
		for _, icons := range []bool{false, true} {
			for _, size := range sizes {
				m := start(t, size[0], size[1])
				draw.Use(name, "", icons)
				press(m, "t", "n", "Env::Prod", "enter", "n", "Service:Web", "enter", "esc")
				if !icons && strings.ContainsFunc(m.render(), func(r rune) bool { return r >= 0xe000 && r < 0xf900 || r >= 0xf0000 }) {
					t.Errorf("%s: an icon without a Nerd Font", name)
				}
				for _, keys := range []string{"", "1", "2", "3", "4", "5", "S", "I", "X", "0", "1f", "n", ","} {
					m.menu, m.form = nil, nil
					press(m, keys)
					lines := strings.Split(m.render(), "\n")
					if len(lines) != size[1] {
						t.Errorf("%s %v %q: %d lines", name, size, keys, len(lines))
					}
					for _, l := range lines {
						if ansi.StringWidth(l) > size[0] {
							t.Errorf("%s %v %q: too wide: %q", name, size, keys, ansi.Strip(l))
						}
					}
				}
				m.menu, m.form = nil, nil
				m.filter = map[string][]string{"jump": {"gate"}}
				m.clamp()
				press(m, "1")
				lines := strings.Split(ansi.Strip(m.render()), "\n")
				l := m.layout()
				if !strings.Contains(lines[l.head], "NAME") || !strings.Contains(lines[l.rows], "db01") || !strings.Contains(lines[l.filter], "gate") {
					t.Errorf("%s %v: the layout does not fit the drawing:\n%s", name, size, strings.Join(lines, "\n"))
				}
				for _, s := range append(m.top(), m.bottom(), m.buttons()) {
					x := s.x
					for _, p := range s.pieces {
						w := ansi.StringWidth(p.Text)
						if (p.Click != nil || p.Key.Code != 0) && x+w <= size[0] {
							if got := ansi.Cut(lines[s.y], x, x+w); got != p.Text {
								t.Errorf("%s %v: %q is at the place of %q", name, size, got, p.Text)
							}
						}
						x += w
					}
				}
			}
		}
	}
}

func TestFixShortNames(t *testing.T) {
	m := start(t, 160, 24)
	file := filepath.Join(t.TempDir(), "zz-ssc.conf")
	m.survey.ShortNames = &sshconfig.ShortNames{
		File:    file,
		Changes: []sshconfig.Change{{Name: "web01", Options: []string{"User admin"}}},
	}
	m.survey.Problems = []sshconfig.Problem{{Kind: sshconfig.ShortNamesDiffer}}
	press(m, "0", "c")
	if m.menu == nil || !strings.Contains(m.View().Content, "web01: User admin") {
		t.Fatal("the changes must be shown first")
	}
	press(m, "esc")
	if _, err := os.Stat(file); err == nil {
		t.Fatal("Esc must not create the file")
	}
	if cmd := press(m, "c", "down", "enter"); cmd == nil {
		t.Error("the config must be read again")
	}
	if data, _ := os.ReadFile(file); string(data) != sshconfig.ShortNameText {
		t.Errorf("file: %q", data)
	}
	m.survey.ShortNames.Loops = []string{"gate"}
	press(m, "c")
	if m.menu != nil || !m.statusBad {
		t.Error("a loop must be solved first")
	}
}

func TestSortAndRemember(t *testing.T) {
	m := start(t, 160, 24)
	file := filepath.Join(t.TempDir(), "ssc", "state.json")
	m.loadView(file)
	press(m, "down") // gate
	press(m, "o", "down", "enter")
	if names(m) != "gate db01 web01_example" || current(m) != "gate" {
		t.Errorf("by address: %q, selected %s", names(m), current(m))
	}
	press(m, "enter", "esc") // again: the other way round
	if names(m) != "web01_example db01 gate" {
		t.Errorf("by address, descending: %q", names(m))
	}
	head := strings.Split(ansi.Strip(m.render()), "\n")[m.layout().head]
	if !strings.Contains(head, "ADDRESS ▼") {
		t.Errorf("header %q", head)
	}
	m.toggleFilter("jump", "gate")

	i18n.SetLanguage("de") // the state does not depend on the language
	t.Cleanup(func() { i18n.SetLanguage("en") })
	next := newModel(context.Background(), "/c/config", sshconfig.Resolver{})
	next.control.Children = false
	next.loadView(file)
	next.Update(tea.WindowSizeMsg{Width: 160, Height: 24})
	next.Update(surveyMsg{survey: survey()})
	if names(next) != "web01_example db01 gate" {
		t.Errorf("after a restart: %q", names(next))
	}
	if got := next.filterText(); got != "" {
		t.Errorf("a filter would hide hosts at the next start: %q", got)
	}
	i18n.SetLanguage("en")
	next.Update(tea.MouseClickMsg{X: next.layout().left + ansi.StringWidth(next.beforeRow()), Y: next.layout().head, Button: tea.MouseLeft})
	if names(next) != "db01 gate web01_example" {
		t.Errorf("a click on NAME: %q", names(next))
	}
}

func TestTabTitles(t *testing.T) {
	t.Cleanup(func() { draw.Use("", "", false) })
	for _, name := range theme.Styles() {
		m := start(t, 130, 30)
		draw.Use(name, "", false)
		if s := ansi.Strip(m.render()); !strings.Contains(s, "1 Hosts (3)") {
			t.Errorf("%s: the key and the number of hosts must differ:\n%s", name, s)
		}
		// All views stay visible in a small window, the numbers may go.
		i18n.SetLanguage("de")
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		if s := ansi.Strip(m.render()); !strings.Contains(s, "0 Meld") {
			t.Errorf("%s: a view is missing:\n%s", name, s)
		}
		i18n.SetLanguage("en")
	}
}

func TestTagSuggestions(t *testing.T) {
	m := start(t, 120, 30)
	press(m, "t", "n")
	if s := ansi.Strip(m.render()); !strings.Contains(s, "ENV::prod") || !strings.Contains(s, "SVC:web") {
		t.Fatalf("the standard tags are missing:\n%s", s)
	}
	press(m, "down", "down", "enter")
	press(m, "n", "db", "down", "enter")
	if got := strings.Join(m.tagsOf(0), "|"); got != "ENV::staging|SVC:db" {
		t.Errorf("chosen: %q, status %q", got, m.status)
	}
	// What is typed counts, as long as nothing is selected.
	press(m, "n", "we", "enter")
	if got := m.tagsOf(0); len(got) != 3 || got[2] != "we" {
		t.Errorf("typed: %q", got)
	}
	// A second value of a scoped group asks, also when it was suggested.
	press(m, "n", "::prod", "tab", "enter")
	if m.menu == nil || !strings.Contains(m.menu.title, "ENV::staging") {
		t.Error("no question about the conflict")
	}
	press(m, "esc", "esc")

	// Tags in use keep their spelling. Those without a group are the last.
	m.own.SuggestedTags = []string{"important", "svc:DB"}
	if got := strings.Join(m.suggestTags(nil), "|"); got != "SVC:db|ENV::staging|important|we" {
		t.Errorf("own suggestions: %q", got)
	}
	if got := strings.Join(m.suggestTags([]string{"we"}), "|"); got != "SVC:db|ENV::staging|important" {
		t.Errorf("the host has that tag already: %q", got)
	}

	// With the mouse.
	press(m, "down", "t", "n")
	for y, l := range strings.Split(ansi.Strip(m.render()), "\n") {
		if strings.Contains(l, "important") {
			m.Update(tea.MouseClickMsg{X: 8, Y: y, Button: tea.MouseLeft})
			break
		}
	}
	if got := m.tagsOf(1); len(got) != 1 || got[0] != "important" {
		t.Errorf("clicked: %q", got)
	}
	press(m, "n")
	m.Update(tea.MouseClickMsg{X: 100, Y: 20, Button: tea.MouseLeft})
	if m.prompt != nil {
		t.Error("a click elsewhere must close the prompt")
	}

	// A click on the title of the list is no choice, and the text stays.
	press(m, "t", "n", "nothing like it")
	s := ansi.Strip(m.render())
	if !strings.Contains(s, "no suggestion fits") {
		t.Errorf("nobody says that nothing fits:\n%s", s)
	}
	for y, l := range strings.Split(s, "\n") {
		if strings.Contains(l, "no suggestion fits") {
			m.Update(tea.MouseClickMsg{X: 8, Y: y, Button: tea.MouseLeft})
		}
	}
	if m.prompt == nil || m.prompt.value() != "nothing like it" {
		t.Error("the prompt must stay open with its text")
	}

	// Up leads from the suggestions back to the text.
	press(m, "esc", "n", "ENV", "down", "up", "enter")
	if got := m.tagsOf(1); !slices.Contains(got, "ENV") {
		t.Errorf("the typed text counts again: %q", got)
	}
}

// A tag that is not possible says why, next to what was typed.
func TestWrongTagSaysWhy(t *testing.T) {
	m := start(t, 120, 30)
	press(m, "t", "n", "::", "enter")
	if m.prompt == nil || m.prompt.err == "" || !strings.Contains(lastLine(m), m.prompt.err) {
		t.Errorf("no reason in the last line: %q", lastLine(m))
	}
}

// c is only for patterns that ssh never matches.
func TestPatternThatNeedsNoCorrection(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	for row, want := range []string{"Replace mgmt0[1-2] by", ""} {
		typed(m, "4", "home")
		for range row {
			typed(m, "down")
		}
		typed(m, "c")
		switch {
		case want != "" && (m.menu == nil || m.menu.title != want):
			t.Errorf("row %d: no correction:\n%s", row, screen(m))
		case want == "" && (m.menu != nil || m.status != "This pattern needs no correction"):
			t.Errorf("row %d: status %q", row, m.status)
		}
		typed(m, "esc")
	}
}

// Whoever finds a host and then clears the search or filter wants to go on with it.
func TestFoundRowStaysSelected(t *testing.T) {
	m := start(t, 120, 30)
	typed(m, "s", "web", "esc")
	if got := current(m); got != "web01_example" || m.rowCount() != 3 {
		t.Errorf("after the search %q is selected", got)
	}
	m.selectHost("gate")
	m.filter = map[string][]string{"jump": {noJump}}
	m.clamp()
	typed(m, "f")
	pickItem(t, m, "Clear filter")
	if got := current(m); got != "gate" || m.rowCount() != 3 {
		t.Errorf("after the filter %q is selected", got)
	}
}

// A lookup from before a tunnel was started may end after a later one.
func TestOldLookupIsIgnored(t *testing.T) {
	m := start(t, 120, 30)
	on := map[string]bool{"web01_example": true}
	m.Update(openMsg{turn: 2, tunnels: on, done: "running"})
	m.Update(openMsg{turn: 1})
	if !m.open.tunnels["web01_example"] || m.status != "running" {
		t.Errorf("tunnels %v, status %q", m.open.tunnels, m.status)
	}
	if got, want := m.tabTitles()[tabTunnels], fmt.Sprintf(" (1/%d)", len(m.tunnels())); got.count != want || !got.good {
		t.Errorf("the tab counts %q instead of %q", got.count, want)
	}
	m.Update(openMsg{turn: 3})
	if len(m.open.tunnels) != 0 {
		t.Error("a newer lookup counts")
	}
}

func TestButtonsWhileSearching(t *testing.T) {
	m := start(t, 140, 30)
	press(m, "s", "w", "e", "b")
	for _, z := range m.zonesOf(m.buttons()) {
		m.click(z.from, z.y, false) // Connect, Edit, Tags
		if m.query != "web" || m.searching {
			t.Errorf("query = %q, still typing: %v", m.query, m.searching)
		}
		m.menu, m.form, m.prompt, m.searching = nil, nil, nil, true
	}
}

// How often a group may occur is a rule for editing and does not change how a tag looks.
func TestGroupsLookTheSame(t *testing.T) {
	start(t, 100, 30)
	was := draw.NerdFont
	t.Cleanup(func() { draw.NerdFont = was })
	for _, draw.NerdFont = range []bool{false, true} {
		if one, two := draw.Tag("SVC:web"), draw.Tag("SVC::web"); one != two || strings.Contains(ansi.Strip(one), ":") {
			t.Errorf("nerd font %v: %q and %q", draw.NerdFont, one, two)
		}
		if plain := ansi.Strip(draw.Tag("important")); !strings.Contains(plain, "important") {
			t.Errorf("got %q", plain)
		}
	}
}

func TestFilterOtherViews(t *testing.T) {
	m := start(t, 120, 30)
	typed(m, "3", "f")
	sees(t, m, "Jump host", "gate (1)")
	pickItem(t, m, "□ gate (1)")
	if typed(m, "esc"); len(m.visible(tabTunnels)) != 1 || len(m.filterOf(tabTunnels)) != 1 {
		t.Errorf("the tunnel goes over gate:\n%s", screen(m))
	}
	// A view without anything has nothing to choose, and no key does harm there.
	m.snippets.path = filepath.Join(t.TempDir(), "snippets.yaml")
	typed(m, "5", "f")
	sees(t, m, "Nothing found.")
	typed(m, "esc", "e", "D", "L")
	if m.tab != tabSnippets || m.form != nil || m.menu != nil {
		t.Errorf("there is no snippet to change:\n%s", screen(m))
	}
}

// These keys have nothing to act on, so they say why instead of doing nothing.
func TestKeySaysWhyNot(t *testing.T) {
	m, _ := realConfig(t, mainText, "Host gate\n  HostName 192.0.2.1\n\nHost *-tun\n  LocalForward 8080 localhost:80\n\nHost web-tun\n  HostName 192.0.2.2\n")
	m.selectHost("gate")
	if typed(m, "b"); m.status != "gate uses no jump host" {
		t.Errorf("status %q", m.status)
	}
	for _, key := range []string{"e", "D"} {
		m.status = ""
		if typed(m, "3", key); m.status != "This forward comes from a pattern, change it there" || m.menu != nil || m.form != nil {
			t.Errorf("%s: status %q", key, m.status)
		}
	}
}

// Without the Include, ssh would never read the imported hosts.
func TestImportNeedsInclude(t *testing.T) {
	m, dir := realConfig(t, "Host gate\n  HostName 192.0.2.1\n", "")
	m.knownHosts, m.hostsFile = filepath.Join(dir, "known_hosts"), filepath.Join(dir, "hosts")
	if err := os.WriteFile(m.hostsFile, []byte("192.0.2.7 new01.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "I", " ")
	before := len(m.picked())
	typed(m, "enter")
	if before != 1 || m.menu == nil || !strings.Contains(screen(m), "Put at the top of your SSH config") {
		t.Errorf("%d selected, status %q, screen:\n%s", before, m.status, screen(m))
	}
}
