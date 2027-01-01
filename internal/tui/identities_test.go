package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/identity"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/sshtest"
)

func TestIdentities(t *testing.T) {
	m, dir := realConfig(t, mainText, workText)
	m.width, m.height = 120, 60
	_, key := sshtest.Key(t, "secret")
	file := filepath.Join(dir, "id_work")
	if err := os.WriteFile(file, key, 0o600); err != nil {
		t.Fatal(err)
	}

	// The real way, with what ssh says.
	msg, ok := press(m, "K")().(identitiesMsg)
	if !ok || msg.err != nil || msg.name == "" {
		t.Fatalf("got %+v", msg)
	}
	// A jump host is asked about by the name that ssh uses.
	press(m, "2")
	if msg, ok := press(m, "K")().(identitiesMsg); !ok || msg.err != nil || msg.name != "gate" {
		t.Errorf("jump host: got %+v", msg)
	}
	press(m, "1")
	keys, err := identity.For(t.Context(), sshconfig.Options{"identityfile": {file, file + "-gone"}, "identityagent": {"none"}})
	if err != nil {
		t.Fatal(err)
	}
	show := func(k identity.Keys, want ...string) {
		t.Helper()
		m.menu = nil
		m.Update(identitiesMsg{name: "web01", home: dir, keys: k})
		s := screen(m)
		for _, w := range want {
			if !strings.Contains(s, filepath.FromSlash(w)) {
				t.Errorf("no %q:\n%s", w, s)
			}
		}
		if m.menu == nil {
			t.Fatal("no window")
		}
	}
	show(keys, "SSH keys for web01", "turned off by the config", "● 1  ~/id_work", "ED25519  SHA256:", "ssh asks for the passphrase",
		"○    ~/id_work-gone", "it does not exist", "W tries the login")
	checkPlaces(t, m, nil)

	many := identity.Keys{Agent: identity.AgentOn, Held: 7}
	for range 7 {
		many.Offered = append(many.Offered, identity.Key{Comment: "me@laptop", Type: "RSA", Fingerprint: "SHA256:x", InAgent: true})
	}
	many.Offered[0].Hardware = true
	many.Offered[1].Until = time.Date(2027, 1, 2, 3, 4, 0, 0, time.Local)
	show(many, "running, keys: 7", "7  me@laptop", "only in the agent", "has to be touched", "valid until 2027-01-02 03:04", "hang up after 6 keys", "IdentitiesOnly")
	show(identity.Keys{Off: true, Agent: identity.AgentSilent}, "does not answer", "PubkeyAuthentication is off")
	show(identity.Keys{}, "not running", "ssh has no key for this host")
	show(identity.Keys{Only: true, Agent: identity.AgentOn, Useless: []identity.Key{
		{File: "/k/a", State: identity.TooOpen}, {File: "/k/b", State: identity.PublicOnly}, {File: "/k/c", State: identity.Expired}, {File: "/k/d", State: identity.Unreadable},
	}}, "only those named in the config", "chmod 600 a", "only the public key is here", "is not valid now", "not a key that ssc can read")

	// An answer that comes too late opens nothing, and an error is told.
	m.Update(identitiesMsg{name: "late"})
	if strings.Contains(screen(m), "late") {
		t.Error("a late answer took the place of the open window")
	}
	typed(m, "esc")
	m.Update(identitiesMsg{name: "web01", err: errors.New("ssh broke")})
	if m.menu != nil || !m.statusBad || m.status != "ssh broke" {
		t.Errorf("status %q", m.status)
	}

	i18n.SetLanguage("de")
	t.Cleanup(func() { i18n.SetLanguage("en") })
	m.width, m.height = 80, 60
	show(many)
	for l := range strings.Lines(screen(m)) {
		if strings.Contains(l, "→") {
			t.Errorf("a line does not fit: %s", l)
		}
	}
}
