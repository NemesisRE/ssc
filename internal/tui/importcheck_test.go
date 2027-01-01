package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/archive"
	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/theme"
)

// answers delivers results for hosts of the import view.
func answers(m *model, state reach.State, hosts ...string) {
	m.reach.prepare()
	for _, r := range m.imports.rows {
		for _, h := range hosts {
			if r.Address == h {
				m.Update(reachMsg{host: h, target: r.target().target(), auto: true, result: reach.Result{State: state, Server: "OpenSSH", Err: reach.ErrNoAnswer}})
			}
		}
	}
}

func chosenNames(m *model) string {
	var out []string
	for _, r := range m.imports.rows {
		if r.picked {
			out = append(out, r.Name+r.Address)
		}
	}
	return strings.Join(out, " ")
}

func startImport(t *testing.T) *model {
	t.Helper()
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "Host gate\n  HostName 192.0.2.1\n  ControlPath /tmp/none-%C\nMatch host behind.example.com\n  ProxyJump gate\n")
	m.knownHosts = filepath.Join(dir, "known_hosts")
	text := "a.example.com ssh-ed25519 A\nb.example.com ssh-ed25519 A\nbehind.example.com ssh-ed25519 A\nc.example.com ssh-ed25519 A\n192.0.2.9 ssh-ed25519 A\n"
	if err := os.WriteFile(m.knownHosts, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "I")
	if m.rowCount() != 5 {
		t.Fatalf("%d rows, status %q", m.rowCount(), m.status)
	}
	return m
}

func TestImportSelectsHostsThatAnswer(t *testing.T) {
	m := startImport(t)
	if got := chosenNames(m); got != "" {
		t.Fatalf("selected without a check: %s", got)
	}
	answers(m, reach.Up, "a.example.com", "192.0.2.9")
	answers(m, reach.Down, "b.example.com")
	if got := chosenNames(m); got != "a.example.com" { // no patterns apply to an address
		t.Errorf("selected %q", got)
	}

	// What the user chooses stays, whatever a later check says.
	typed(m, "home", " ")
	answers(m, reach.Up, "a.example.com")
	typed(m, "down", " ")
	answers(m, reach.Down, "b.example.com")
	if got := chosenNames(m); got != "b.example.com" {
		t.Errorf("selected %q", got)
	}
	for _, want := range []int{2, 5, 0, 2} {
		typed(m, "a")
		if n := len(m.picked()); n != want {
			t.Errorf("a selected %d hosts, want %d", n, want)
		}
	}
}

func TestImportCheckAsksForJumpHost(t *testing.T) {
	m := startImport(t)
	typed(m, "home", "down", "down")
	if cmd := press(m, "p"); cmd != nil || m.status != "Connect gate first, with b." {
		t.Errorf("a jump host that may need a code must not be asked: %q", m.status)
	}
	press(m, "P")
	if n := len(m.reach.waiting); n != 4 || m.reach.waiting["behind.example.com"] {
		t.Errorf("%d hosts are checked: %v", n, m.reach.waiting)
	}
}

// The dot is the result, the box and the colour of the name the selection. Both must
// also be visible in the row with the cursor, and only that row has a background.
func TestImportRow(t *testing.T) {
	t.Cleanup(func() { draw.Use("", "", false) })
	m := startImport(t)
	answers(m, reach.Up, "a.example.com")
	answers(m, reach.Down, "b.example.com")
	for _, s := range theme.Styles() {
		draw.Use(s, "", s != theme.Plain)
		for cursor := range 3 {
			m.cursor[tabImport] = cursor
			plain := screen(m)
			for _, want := range []string{"● " + pickMark(true) + "a.example.com", "○ " + pickMark(false) + "b.example.com", "· " + pickMark(false) + "behind.example.com"} {
				if !strings.Contains(plain, want) {
					t.Errorf("%s: %q is missing:\n%s", s, want, plain)
				}
			}
			r, g, b, _ := draw.CursorBack.RGBA()
			if s == theme.Retro {
				r, g, b, _ = draw.Accent.GetForeground().RGBA()
			}
			back := fmt.Sprintf("48;2;%d;%d;%d", r>>8, g>>8, b>>8)
			first := 1 // the titles of the columns
			if m.layout().framed {
				first++
			}
			for i, l := range m.renderList() {
				if got, want := strings.Contains(l, back), i == cursor+first; got != want {
					t.Errorf("%s: cursor %d: background of line %d is %v: %q", s, cursor, i, got, l)
				}
			}
		}
	}
}

func TestAutoReachChecksOpenImport(t *testing.T) {
	m := startImport(t)
	m.reach.file = filepath.Join(t.TempDir(), "checks.json")
	has := func(name string) bool {
		for _, r := range m.dueForReach() {
			if r.name == name {
				return true
			}
		}
		return false
	}
	if !has("a.example.com") || has("behind.example.com") {
		t.Error("only hosts without a login are due")
	}
	press(m, "1")
	if has("a.example.com") {
		t.Error("nobody looks at the import view")
	}
	press(m, "I")
	off := false
	m.own = config.Config{CheckReachability: &off}
	if m.autoReach() != nil {
		t.Error("the setting must turn it off")
	}
}

// A new inventory must not get lost if the first scan is still running.
func TestInventoryWhileScanning(t *testing.T) {
	m := start(t, 130, 30)
	scan := m.scanImports(false)
	if scan == nil {
		t.Fatal("no scan")
	}
	m.own.AnsibleInventory = filepath.Join(t.TempDir(), "inventory")
	if err := os.WriteFile(m.own.AnsibleInventory, []byte("[web]\nnew01.example.org\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if m.scanImports(false) != nil {
		t.Error("two scans at once")
	}
	if cmd := m.imported(scan().(importMsg)); cmd == nil {
		t.Fatal("the new inventory is not read")
	} else if m.imported(cmd().(importMsg)); len(m.imports.rows) != 1 {
		t.Errorf("rows %+v", m.imports.rows)
	}
}

// The import and each target of the export keep their own selection, and a scan that
// ends after a change of the view does not get in the way.
func TestImportAndExportAreApart(t *testing.T) {
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", "Host web01\n  HostName web01.example.com\n")
	m.knownHosts = filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(m.knownHosts, []byte("mail01.example.com ssh-ed25519 A\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "I", "a")
	if m.tab != tabImport || m.rowCount() != 1 || len(m.picked()) != 1 {
		t.Fatalf("import: %d rows, %d selected", m.rowCount(), len(m.picked()))
	}
	typed(m, "X") // there is only a file to choose
	if m.tab != tabExport || m.menu != nil || m.rowCount() != 2 || len(m.picked()) != 0 {
		t.Fatalf("export: %d rows, %d selected, menu %v", m.rowCount(), len(m.picked()), m.menu)
	}
	typed(m, "a", "I")
	if m.rowCount() != 1 || len(m.picked()) != 1 {
		t.Errorf("import again: %d rows, %d selected", m.rowCount(), len(m.picked()))
	}
	typed(m, "X")
	if m.rowCount() != 2 || len(m.picked()) != 2 {
		t.Errorf("export again: %d rows, %d selected", m.rowCount(), len(m.picked()))
	}

	m.imports, m.kept = imports{}, nil
	m.show(tabHosts)
	late := m.show(tabImport)
	if m.show(tabExport) != nil {
		t.Fatal("only one scan at a time")
	}
	_, next := m.Update(late())
	if m.imports.done || next == nil {
		t.Fatal("the result for the import is not for the export")
	}
	m.Update(next())
	if !m.imports.done || m.rowCount() != 2 {
		t.Errorf("%d rows after the second scan", m.rowCount())
	}
}

// Who has archived a host does not want it back with the next import.
func TestImportShowsArchivedHosts(t *testing.T) {
	m := startImport(t)
	m.archive.path = filepath.Join(t.TempDir(), "archive.yaml")
	text := fmt.Sprintf("version: 1\nhosts:\n  - name: a\n    aliases: [a.example.com]\n    archived: 2026-05-01T10:00:00Z\n    config: %q\n    address: 192.0.2.50\n    entries: []\n", archive.Key(m.path))
	if err := os.WriteFile(m.archive.path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "r")
	answers(m, reach.Up, "a.example.com", "b.example.com")
	if got := chosenNames(m); got != "b.example.com" {
		t.Errorf("selected %q", got)
	}
	if typed(m, "end"); !strings.HasPrefix(m.imports.rows[4].Address, "a.") || !strings.Contains(screen(m), "archived, known_hosts") {
		t.Errorf("status %q\n%s", m.status, screen(m))
	}
	typed(m, "a", "a", "a")
	if m.imports.rows[4].picked {
		t.Error("a must not select it")
	}
	if typed(m, " "); !m.imports.rows[4].picked {
		t.Error("the user can still select it")
	}
}
