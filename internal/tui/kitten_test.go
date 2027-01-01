package tui

import (
	"path/filepath"
	"testing"
)

func TestKittenSetting(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "")
	m, dir := realConfig(t, mainText, workText)
	m.settings = filepath.Join(dir, "config.yaml")
	has := func() (found bool) {
		for _, in := range m.settingsForm(0).fields {
			found = found || in.label == "kitten ssh"
		}
		return found
	}
	if has() {
		t.Error("outside of kitty, nobody needs the setting")
	}
	m.set("kitten_ssh", true)
	if !m.own.KittenSSH || !has() {
		t.Errorf("status %q: whoever has turned it on must be able to turn it off", m.status)
	}
}
