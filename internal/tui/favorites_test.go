package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/favorites"
	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/results"
	"github.com/NemesisRE/ssc/internal/state"
)

func TestFavoritesTogglePinAndPersist(t *testing.T) {
	const cfg = `Host alpha
  HostName alpha.example.com
Host gate
  HostName 192.0.2.1
Host zeta
  HostName zeta.example.com
  ProxyJump gate
Host web-tun
  HostName zeta.example.com
  ProxyJump gate
  LocalForward 8080 localhost:80
`
	m, _ := realConfig(t, mainText, cfg)
	addSnippets(t, m)

	nameCol := func(line, needle string) int {
		t.Helper()
		idx := strings.Index(line, needle)
		if idx < 0 {
			t.Fatalf("%q not found in line %q", needle, line)
		}
		return ansi.StringWidth(line[:idx])
	}
	findLine := func(needle string) string {
		t.Helper()
		for line := range strings.Lines(ansi.Strip(screen(m))) {
			left, _, _ := strings.Cut(line, "│ │")
			if strings.Contains(left, needle) {
				return left
			}
		}
		t.Fatalf("%q not found on screen:\n%s", needle, ansi.Strip(screen(m)))
		return ""
	}

	headerBefore := findLine("NAME ")
	alphaBefore := findLine("alpha")
	colBefore := nameCol(headerBefore, "NAME ")
	if got := nameCol(alphaBefore, "alpha"); got != colBefore {
		t.Fatalf("alpha column %d != header column %d before starring:\n%s\n%s", got, colBefore, headerBefore, alphaBefore)
	}

	// Host: favorite zeta pins it above alpha and shows star before the status dot.
	m.selectHost("zeta")
	typed(m, "F")
	if got := m.visible(tabHosts); m.survey.Hosts[got[0]].Name != "zeta" {
		t.Fatalf("expected zeta pinned first, got %q", m.survey.Hosts[got[0]].Name)
	}
	zetaLine := findLine("zeta")
	alphaLine := findLine("alpha")
	headerAfter := findLine("NAME ")
	if !strings.Contains(zetaLine, draw.FavMark) {
		t.Fatalf("expected star on zeta line %q", zetaLine)
	}
	if starPos, dotPos := strings.Index(zetaLine, strings.TrimSpace(draw.FavMark)), strings.Index(zetaLine, "zeta"); starPos < 0 || starPos >= dotPos-1 {
		t.Fatalf("expected star before status dot and name on %q", zetaLine)
	}
	if got := nameCol(headerAfter, "NAME "); got != colBefore {
		t.Fatalf("header shifted from %d to %d after starring", colBefore, got)
	}
	if got := nameCol(zetaLine, "zeta"); got != colBefore {
		t.Fatalf("starred zeta column %d != header column %d:\n%s\n%s", got, colBefore, headerAfter, zetaLine)
	}
	if got := nameCol(alphaLine, "alpha"); got != colBefore {
		t.Fatalf("unstarred alpha column %d != header column %d:\n%s\n%s", got, colBefore, headerAfter, alphaLine)
	}
	if current(m) != "zeta" {
		t.Fatalf("cursor must follow zeta after pinning, got %q", current(m))
	}

	// Undo reverts favorite toggle on hosts.
	if cmd := press(m, "ctrl+z"); cmd != nil {
		settle(m, cmd)
	}
	if m.favs.Has(favorites.Host, []string{"zeta"}) {
		t.Fatal("Ctrl+Z must undo favorite toggle")
	}
	// Favorite zeta again to test persistence.
	m.selectHost("zeta")
	typed(m, "F")

	// Bastion favorite (star before status dot).
	typed(m, "2", "F")
	gateLine := findLine("gate")
	if !strings.Contains(gateLine, draw.FavMark) || strings.Index(gateLine, draw.FavMark) >= strings.Index(gateLine, "gate")-1 {
		t.Fatalf("expected star before status dot on bastion gate: %q", gateLine)
	}

	// Tunnel favorite.
	typed(m, "3", "F")
	if !strings.Contains(ansi.Strip(screen(m)), draw.FavMark+"web-tun") {
		t.Fatalf("expected star on tunnel web-tun:\n%s", ansi.Strip(screen(m)))
	}

	// Snippet favorite pins uptime above reboot.
	typed(m, "5")
	if got := m.snippetRows()[m.visible(tabSnippets)[0]].Name; got != "reboot" {
		t.Fatalf("expected reboot first before starring uptime, got %q", got)
	}
	typed(m, "down", "F")
	if got := m.snippetRows()[m.visible(tabSnippets)[0]].Name; got != "uptime" {
		t.Fatalf("expected uptime pinned first, got %q", got)
	}
	if !strings.Contains(ansi.Strip(screen(m)), draw.FavMark+"uptime") {
		t.Fatalf("expected star on snippet uptime:\n%s", ansi.Strip(screen(m)))
	}

	// Snippet picker shows favorite snippet first with star.
	typed(m, "1", "J")
	if m.menu == nil || !strings.HasPrefix(m.menu.items[0].label, draw.FavMark+"uptime") {
		t.Fatalf("expected favorite snippet first in picker, got %+v", m.menu)
	}
	typed(m, "esc")

	// Reload from disk preserves all four kinds.
	m.openFavorites(m.favFile)
	if !m.favs.Has(favorites.Host, []string{"zeta"}) ||
		!m.favs.Has(favorites.Bastion, []string{"gate"}) ||
		!m.favs.Has(favorites.Tunnel, []string{"web-tun"}) ||
		!m.favs.HasSnippet("", "uptime") {
		t.Fatal("favorites must persist to disk across reload")
	}

	// Unfavorite zeta removes star.
	m.selectHost("zeta")
	typed(m, "F")
	if m.favs.Has(favorites.Host, []string{"zeta"}) {
		t.Fatal("second F must unfavorite zeta")
	}
}

func TestFavoritesBulkFilterAndSearch(t *testing.T) {
	m := start(t, 120, 30)
	// Select all hosts and bulk favorite.
	typed(m, "a", "F")
	for _, i := range m.hosts() {
		if !m.isFavorite(tabHosts, i) {
			t.Fatalf("host %q should be favorited by bulk F", m.survey.Hosts[i].Name)
		}
	}
	// Bulk unfavorite when all marked hosts are favorites.
	typed(m, "F")
	for _, i := range m.hosts() {
		if m.isFavorite(tabHosts, i) {
			t.Fatalf("host %q should be unfavorited by second bulk F", m.survey.Hosts[i].Name)
		}
	}
	typed(m, "a") // clear marks

	// Star one host, then filter via f menu and search with favorite=yes.
	m.selectHost("gate")
	typed(m, "F")
	typed(m, "f")
	pickItem(t, m, pickMark(false)+"only favorites (1)")
	typed(m, "esc")
	if got := names(m); got != "gate" {
		t.Fatalf("favorites filter expected gate, got %q", got)
	}
	// Clear filter via clicking the filter bar clear action.
	bar := m.filterPieces()
	if len(bar) == 0 || bar[len(bar)-1].Click == nil {
		t.Fatalf("expected clickable clear filter piece, got %+v", bar)
	}
	bar[len(bar)-1].Click()
	if len(m.visible(tabHosts)) != 3 {
		t.Fatalf("click clear filter expected 3 hosts, got %d", len(m.visible(tabHosts)))
	}

	// Search favorite=yes.
	typed(m, "s", "favorite=yes")
	if got := names(m); got != "gate" {
		t.Fatalf("search favorite=yes expected gate, got %q", got)
	}
	typed(m, "esc")

	// Broken favorites file must not be overwritten.
	bad := filepath.Join(t.TempDir(), "favorites.json")
	if err := os.WriteFile(bad, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.openFavorites(bad)
	if m.favs != nil || m.favErr == "" {
		t.Fatalf("expected broken favorites file error, got favs=%v err=%q", m.favs, m.favErr)
	}
	typed(m, "F")
	if data, _ := os.ReadFile(bad); string(data) != "{broken" {
		t.Fatalf("broken favorites file must not be overwritten, got %q", data)
	}
}

func TestFavoriteSurvivesHostRename(t *testing.T) {
	m, _ := realConfig(t, mainText, "Host zeta\n  HostName zeta.example.com\n")
	m.selectHost("zeta")
	typed(m, "F")
	if !m.favs.Has(favorites.Host, []string{"zeta"}) {
		t.Fatal("expected zeta favorited before rename")
	}
	typed(m, "e")
	for i, f := range m.form.fields {
		if f.label == "Short name" {
			m.form.cursor = i
			break
		}
	}
	typed(m, "ctrl+u", "zeta2")
	settle(m, m.replan())
	typed(m, "ctrl+s")
	if !m.favs.Has(favorites.Host, []string{"zeta2"}) {
		t.Fatalf("expected favorite moved to zeta2, status=%q", m.status)
	}
	if m.favs.Has(favorites.Host, []string{"zeta"}) {
		t.Fatal("expected old zeta favorite entry removed after rename")
	}
}

// A new name must not look like a host that nobody has ever used, and Ctrl+Z brings all of it back.
func TestHistorySurvivesHostRename(t *testing.T) {
	m, dir := realConfig(t, mainText, "Host zeta\n  HostName 192.0.2.9\n")
	m.connections, m.saved.dir = filepath.Join(dir, "connections.jsonl"), filepath.Join(dir, "results")
	at := m.now().Add(-time.Hour)
	if err := state.AddConnection(m.connections, m.path, "zeta", at); err != nil {
		t.Fatal(err)
	}
	if _, err := results.Save(m.saved.dir, results.Run{Config: m.path, Snippet: "uptime", At: at, Results: []fleet.Result{{Host: "zeta", State: fleet.Done, At: at}}}); err != nil {
		t.Fatal(err)
	}
	m.readConnections()
	m.readResults()
	m.selectHost("zeta")
	typed(m, "e")
	m.form.cursor = slices.IndexFunc(m.form.fields, func(f *input) bool { return f.label == "Short name" })
	typed(m, "ctrl+u", "omega")
	settle(m, m.replan())
	typed(m, "ctrl+s")
	check := func(name, gone string) {
		t.Helper()
		if len(m.last.Times(name)) != 1 || len(m.saved.byHost[name]) != 1 || len(m.last.Times(gone)) != 0 || len(m.saved.byHost[gone]) != 0 {
			t.Errorf("%s: connections %v, results %v, status %q", name, m.last, m.saved.byHost, m.status)
		}
	}
	check("omega", "zeta")
	typed(m, "ctrl+z")
	check("zeta", "omega")
	typed(m, "ctrl+y")
	check("omega", "zeta")

	m.connections = filepath.Join(dir, "config", "file") // not a folder
	if text := m.moveHistory([]string{"omega"}, []string{"other"}); text != "" {
		t.Errorf("another host has the name: %q", text)
	}
	m.last = state.Log{"gone": {at}}
	if text := m.moveHistory([]string{"gone"}, []string{"other"}); !strings.Contains(text, "but without its connections") {
		t.Errorf("got %q", text)
	}
}
