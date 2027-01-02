package tui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Every field of every form is explained, in a window of any size.
func TestHelpForEveryForm(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.settings = filepath.Join(dir, "ssc.yaml")
	addNetworks(t, m)
	addSnippets(t, m)
	tunnel := func(k sshconfig.ForwardKind) func() {
		return func() { m.tunnelForm(nil, nil, edit.Tunnel{Kind: k}) }
	}
	forms := map[string]func(){
		"host":      func() { m.hostForm(nil, false, "") },
		"jump host": func() { m.hostForm(nil, true, "") },
		"pattern":   func() { m.patternForm(nil) },
		"local":     tunnel(sshconfig.LocalForward),
		"remote":    tunnel(sshconfig.RemoteForward),
		"socks":     tunnel(sshconfig.DynamicForward),
		"command":   func() { m.commandForm(0, nil) },
		"settings":  func() { m.openForm(m.settingsForm(0)) },
		"snippet":   func() { m.ownSnippetForm(nil) },
		"network":   func() { m.ownNetworkForm(nil) },
		"list host": func() { m.listHostForm(sharedList{}, hostlist.List{}, nil, hostlist.Host{}, nil) },
		"list tunnel": func() {
			m.listTunnelForm(sharedList{}, hostlist.List{}, nil, hostlist.Tunnel{}, nil)
		},
		"port": func() {
			m.lists.all = []sharedList{{}}
			m.portForm(0, hostlist.Tunnel{})
		},
		"git":      func() { m.askAccess(&listWizard{place: inGit}) },
		"on host":  func() { m.askAccess(&listWizard{place: onHost}) },
		"new file": func() { m.askNewFile(&listWizard{}, nil) },
	}
	for name, open := range forms {
		for _, width := range []int{minWidth, 130} {
			m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
			if open(); m.form == nil {
				t.Fatalf("no form %s, status %q", name, m.status)
			}
			known := fieldHelp()
			for _, in := range m.form.fields {
				if !in.button && in.helpText(known) == "" {
					t.Errorf("%s: no help for %s", name, in.label)
				}
			}
			m.openHelp(m.form)
			for l := range strings.SplitSeq(m.render(), "\n") {
				if w := ansi.StringWidth(l); w > width {
					t.Errorf("%s: %d cells wide: %q", name, w, ansi.Strip(l))
				}
			}
			typed(m, "?")
			if m.form == nil || m.menu != nil {
				t.Fatalf("%s: the second ? leads back to the form", name)
			}
			m.form = nil
		}
	}
}

// The help starts with the current field, and the form is as before after it.
func TestHelpForForm(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 60})
	typed(m, "e", "down", "x")
	fieldAt(t, m, "Options")
	if s := screen(m); !strings.Contains(s, "?  help") {
		t.Errorf("the last line does not name the key:\n%s", s)
	}
	f := m.form
	typed(m, "?")
	s := screen(m)
	for _, want := range []string{"Help: Edit db01", "This field", "You can also add any other option", "The other fields", "Example:", "button below the fields"} {
		if !strings.Contains(s, want) {
			t.Errorf("%q is missing:\n%s", want, s)
		}
	}
	if strings.Index(s, "Options ") > strings.Index(s, "Key file ") {
		t.Errorf("the current field comes first:\n%s", s)
	}
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 20})
	before := screen(m)
	if typed(m, "pgdown"); screen(m) == before {
		t.Error("a long help does not scroll")
	}
	m.Update(tea.PasteMsg{Content: "lost"})
	for _, key := range []string{"?", "enter", "esc", "q"} {
		if typed(m, key); m.menu != nil || m.form != f || !f.dirty() || f.fields[f.cursor].label != "Options" {
			t.Fatalf("%s must lead back to the form as it was:\n%s", key, screen(m))
		}
		typed(m, "?")
	}
	typed(m, "esc", "esc")
	if m.menu == nil || m.menu.title != "Discard changes?" {
		t.Error("the changes are lost without a question")
	}
}

// Where a ? can be meant as text, it is text.
func TestQuestionMarkAsText(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	addSnippets(t, m)
	typed(m, "4", "n", "?")
	if m.form == nil || m.form.fields[0].value() != "?" || strings.Contains(screen(m), "?  help") {
		t.Fatalf("a pattern can begin with it:\n%s", screen(m))
	}
	typed(m, "tab", "?")
	if m.menu == nil {
		t.Error("no help in the field for the jump host")
	}
	typed(m, "?")
	_, s := toOptions(t, m)
	typed(m, "SetEnv A=b?c")
	if s.text() != "SetEnv A=b?c" {
		t.Errorf("an option can have one: %q", s.text())
	}
	typed(m, "enter", "?")
	if m.menu == nil {
		t.Error("no help in the empty line")
	}
	typed(m, "?")
	if m.form.drop == nil {
		t.Error("the open field is closed after the help")
	}
	option(t, m, "BatchMode")
	if typed(m, "?"); m.menu == nil {
		t.Error("no help for an option with fixed values")
	}

	m.menu, m.form = nil, nil
	m.ownSnippetForm(nil)
	fieldAt(t, m, "Command")
	if typed(m, "ls web?"); m.form == nil || m.form.fields[m.form.cursor].value() != "ls web?" {
		t.Error("a command can have one")
	}
	m.form.fields[m.form.cursor] = &input{label: "Password", secret: true}
	if typed(m, "?"); m.form == nil {
		t.Error("a password can begin with it")
	}
	m.form.saving = true
	if m.form.asksHelp() {
		t.Error("no help while the form is being saved")
	}
}

// Neither the clipboard nor a key changes a field that is locked or has fixed values.
func TestPasteIntoFixedField(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	typed(m, ",")
	fixed := m.form.fields[m.form.cursor]
	m.Update(tea.PasteMsg{Content: "x"})
	locked := newInput("Port", "", "")
	lockField(locked)
	locked.paste("22")
	locked.insert("22")
	if len(fixed.text)+len(locked.text) > 0 {
		t.Errorf("%+v, %+v", fixed, locked)
	}
}
