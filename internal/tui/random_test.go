package tui

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/panes"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/theme"
)

// fixedNames are the same in every language: from the config of the test, options of ssh, themes.
// The others are parts of file names. local is what a narrow field shows of localhost.
var fixedNames = strings.Fields("Host HostName archive shared file Compression ConnectTimeout ForwardAgent IdentitiesOnly LocalForward LogLevel ProxyJump ServerAliveInterval " +
	"admin config conf example gate hosts infra known local localhost prod English Deutsch PATH Light Dark ERROR root work yaml " +
	"echo uptime failed disk free reboot HOME snippets " + // for the snippets
	"corp networks name " + // for the networks, whose errors name the field of the file
	"kitty tmux Zellij " + // for the sessions side by side
	"Jump User " + // parts of options in a narrow window
	"exec " + // what the system says if a program is missing, in a narrow window
	"Session Console " + // product name next to the logo
	"address host jump network port source state target user favorite") // the columns for the search

func init() {
	for _, c := range sshconfig.Choices {
		fixedNames = append(append(fixedNames, c.Name), c.Values...)
	}
}

var english = regexp.MustCompile(`[A-Za-z]{4,}`)

// filePath is in no language, also if a part of it does not fit into the window.
var filePath = regexp.MustCompile(`\S*[/\\]\S*|\S+\.(jsonl?|yaml|conf)\b`)

// TestRandomInput presses keys and clicks at random in windows of all sizes. ssc
// must never crash, and never draw more than fits.
func TestRandomInput(t *testing.T) {
	own, _ := realConfig(t, "Include @DIR@/config.d/*\n", `Host gate gate.example.com
  HostName gate.example.com
Host web01 web01.example.com
  HostName web01.example.com
  ProxyJump gate
  LocalForward 8080 localhost:80
  LocalForward 8443 localhost:443
Host db01 db02
  User admin
Host web[1-3].example.com *.example.net
  ProxyJump gate
`)
	texts, err := os.ReadFile("../i18n/locales/de.json")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir()) // for files that the wizard creates
	t.Setenv("PATH", "") // from here on, nothing may start
	keys := strings.Split("up down left right pgup pgdown home end tab shift+tab enter enter esc space backspace delete "+
		"ctrl+s ctrl+u ctrl+w ctrl+d ctrl+z ctrl+z ctrl+y shift+left shift+right shift+up shift+down left right 0 1 2 2 3 4 4 5 6 6 7 7 7 8 8 t a A b c C d D e E f F g G h H i j k K l L m M n o p P q r s t T u v w W x X I R R Z Z N N Y J J z z Q # d E B , : ? ? / / . ä - * @", " ")
	codes := map[string]tea.KeyPressMsg{
		"up": {Code: tea.KeyUp}, "down": {Code: tea.KeyDown}, "left": {Code: tea.KeyLeft}, "right": {Code: tea.KeyRight},
		"pgup": {Code: tea.KeyPgUp}, "pgdown": {Code: tea.KeyPgDown}, "home": {Code: tea.KeyHome}, "end": {Code: tea.KeyEnd},
		"tab": {Code: tea.KeyTab}, "shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift}, "enter": {Code: tea.KeyEnter},
		"esc": {Code: tea.KeyEscape}, "space": {Code: tea.KeySpace, Text: " "}, "backspace": {Code: tea.KeyBackspace},
		"shift+left": {Code: tea.KeyLeft, Mod: tea.ModShift}, "shift+right": {Code: tea.KeyRight, Mod: tea.ModShift},
		"shift+up": {Code: tea.KeyUp, Mod: tea.ModShift}, "shift+down": {Code: tea.KeyDown, Mod: tea.ModShift},
		"delete": {Code: tea.KeyDelete}, "ctrl+s": {Code: 's', Mod: tea.ModCtrl}, "ctrl+u": {Code: 'u', Mod: tea.ModCtrl}, "ctrl+w": {Code: 'w', Mod: tea.ModCtrl},
		"ctrl+d": {Code: 'd', Mod: tea.ModCtrl}, "ctrl+z": {Code: 'z', Mod: tea.ModCtrl}, "ctrl+y": {Code: 'y', Mod: tea.ModCtrl},
	}
	rounds := 24
	if testing.Short() {
		rounds = 10
	}
	missed, words := map[string]string{}, map[string]bool{}
	for _, w := range english.FindAllString(string(texts), -1) {
		// Not in any mixture of cases: that is what the random keys have typed.
		low := strings.ToLower(w)
		words[w], words[low], words[strings.ToUpper(w)], words[strings.ToUpper(low[:1])+low[1:]] = true, true, true, true
	}
	for _, w := range english.FindAllString(own.path, -1) { // Windows has Users and Local in it
		maps.DeleteFunc(words, func(known string, _ bool) bool { return strings.EqualFold(known, w) })
	}
	t.Cleanup(func() { i18n.Pseudo(false) })
	for seed := range uint64(rounds) {
		r := rand.New(rand.NewPCG(seed, 1))
		m := start(t, 40+r.IntN(120), 8+r.IntN(40))
		in(m, panes.Place{Kind: panes.Tmux}, panes.Place{Kind: panes.Kitty})
		if seed%3 > 0 {
			m.path, m.survey = own.path, nil
			m.Update(surveyMsg{survey: own.survey})
		}
		i18n.SetLanguage([]string{"en", "de"}[seed%2])
		i18n.Pseudo(seed%3 == 2) // wide letters, as in Chinese
		draw.Use(theme.Styles()[r.IntN(len(theme.Styles()))], "", r.IntN(2) == 0)
		m.lists.dir = t.TempDir()
		m.settings = filepath.Join(t.TempDir(), "config.yaml")
		m.own.Lists = []config.List{{Name: "infra", File: "/nope/infra.yaml"}, {Name: "ops", SSH: "gate", Path: "/srv/ops.yaml"}}
		m.openLists()
		m.Update(listsMsg{found: map[string]fetched{"infra": {list: hostlist.List{
			Networks:  []hostlist.Network{{Name: "corp", Subnets: []string{"192.0.2.0/24"}}},
			JumpHosts: []hostlist.JumpHost{{Name: "gate", Address: "gate.example.com", Domains: []string{"example.com"}}},
			Hosts:     []hostlist.Host{{Name: "web01.example.com", Jump: "gate", Tags: []string{"ENV::prod", "SVC:web"}}, {Name: "db01.example.com"}},
			Tunnels:   []hostlist.Tunnel{{Name: "grafana", Host: "db01.example.com", LocalPort: 3000, Target: "localhost:3000"}},
			Snippets:  []hostlist.Snippet{{Name: "disk", Command: "df -h | grep -v 'tmpfs'\necho \"$HOME\""}},
		}}}})
		m.imports = imports{done: true, rows: []importRow{
			{Address: "new01.example.com", Sources: []string{"known_hosts"}, picked: true},
			{Address: "192.0.2.9", Port: "2222", Sources: []string{"hosts"}},
		}}
		m.archive = archived{path: filepath.Join(t.TempDir(), "archive.yaml")}
		if err := os.WriteFile(m.archive.path, []byte(archiveText(m.path)), 0o600); err != nil {
			t.Fatal(err)
		}
		m.openArchive()
		addSnippets(t, m)
		addNetworks(t, m)
		if seed%2 == 0 {
			someResults(m)
		}
		addResults(t, m)
		someFiles(m)
		m.cleanup.since = m.now().AddDate(-1, 0, 0)
		m.cleanup.keys = map[string][]string{"gate": {"k"}, "db01": {"k"}, "web01": {"k"}}
		m.findSuspects()
		if seed%4 > 0 { // the columns are on their way for a while
			m.after = func(_ time.Duration, msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }
		}
		var log []string
		lists := map[[2]int]menuBox{}
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("seed %d, window %dx%d: %v after %s", seed, m.width, m.height, p, strings.Join(log[max(0, len(log)-15):], " "))
					panic(p)
				}
			}()
			for range 400 {
				var msg tea.Msg
				switch n := r.IntN(20); {
				case n == 0:
					msg = tea.WindowSizeMsg{Width: 1 + r.IntN(160), Height: 1 + r.IntN(50)}
				case n < 4:
					button := []tea.MouseButton{tea.MouseLeft, tea.MouseRight}[r.IntN(2)]
					msg = tea.MouseClickMsg{X: r.IntN(m.width), Y: r.IntN(m.height), Button: button}
				case n == 4:
					button := []tea.MouseButton{tea.MouseWheelUp, tea.MouseWheelDown, tea.MouseWheelLeft, tea.MouseWheelRight}[r.IntN(4)]
					msg = tea.MouseWheelMsg{Button: button}
				default:
					k := keys[r.IntN(len(keys))]
					if msg = codes[k]; codes[k].Code == 0 {
						msg = char([]rune(k)[0])
					}
				}
				if r.IntN(3) == 0 {
					m.Update(slideMsg{})
				}
				log = append(log, fmt.Sprint(msg))
				if m.prompt != nil && m.prompt.label == i18n.T("Write to this file:") {
					m.prompt = nil // would create one
				}
				before, isEsc := depth(m), fmt.Sprint(msg) == "esc"
				if m.form != nil && (m.form.saving || (m.form.drop == nil && m.form.dirty())) || m.menu != nil && m.menu.esc != "" || m.width < minWidth || m.height < minHeight { // no key works now, or Esc asks to discard or clears a search
					before = 0
				}
				_, cmd := m.Update(msg)
				if m.tab == tabFiles && m.files.sides[here].list == nil {
					someFiles(m)
				}
				if !slices.ContainsFunc(m.shownColumns(), func(c column) bool { return c.tab == m.tab }) {
					t.Fatalf("seed %d, window %dx%d: the keys are in no column after %s", seed, m.width, m.height, strings.Join(log[max(0, len(log)-15):], " "))
				}
				if after := depth(m); isEsc && before > 0 && after != before-1 {
					t.Fatalf("seed %d: Esc went from step %d to step %d after %s", seed, before, after, strings.Join(log[max(0, len(log)-15):], " "))
				}
				if isEsc && cmd != nil && before == 0 {
					if _, quits := cmd().(tea.QuitMsg); quits {
						t.Fatalf("seed %d: Esc ends ssc", seed)
					}
				}
				checkPlaces(t, m, lists)
				lines := strings.Split(m.render(), "\n")
				if m.width >= minWidth && m.height >= minHeight && len(lines) != m.height {
					t.Fatalf("seed %d: %d lines in a window of %d after %s", seed, len(lines), m.height, strings.Join(log[max(0, len(log)-15):], " "))
				}
				if seed%3 == 2 {
					for _, w := range english.FindAllString(filePath.ReplaceAllString(ansi.Strip(strings.Join(lines, "\n")), ""), -1) {
						if !words[w] || slices.Contains(fixedNames, w) {
							continue
						}
						missed[w] = strings.Join(log[max(0, len(log)-6):], " ")
					}
				}
				for _, l := range lines {
					if !draw.NerdFont && strings.ContainsFunc(l, func(r rune) bool { return unicode.Is(unicode.Co, r) }) {
						t.Fatalf("seed %d: needs a Nerd Font without being asked to: %q", seed, l)
					}
					if w := lineWidth(l); w > m.width {
						t.Fatalf("seed %d: a line of %d cells in a window of %d after %s:\n%s", seed, w, m.width, strings.Join(log[max(0, len(log)-15):], " "), l)
					}
				}
			}
		}()
	}
	for w, where := range missed {
		t.Errorf("%q is not translated, after %s", w, where)
	}
}
