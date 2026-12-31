package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/favorites"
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

	// Host: favorite zeta pins it above alpha and shows star.
	m.selectHost("zeta")
	typed(m, "F")
	if got := m.visible(tabHosts); m.survey.Hosts[got[0]].Name != "zeta" {
		t.Fatalf("expected zeta pinned first, got %q", m.survey.Hosts[got[0]].Name)
	}
	if !strings.Contains(ansi.Strip(screen(m)), draw.FavMark+"zeta") {
		t.Fatalf("expected star next to zeta:\n%s", ansi.Strip(screen(m)))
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

	// Bastion favorite.
	typed(m, "2", "F")
	if !strings.Contains(ansi.Strip(screen(m)), draw.FavMark+"gate") {
		t.Fatalf("expected star on bastion gate:\n%s", ansi.Strip(screen(m)))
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
