package edit

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func (e Editor) hosts(t *testing.T, names ...string) (out []sshconfig.Host) {
	t.Helper()
	for _, n := range names {
		h, _ := e.host(t, n)
		out = append(out, h)
	}
	return out
}

func TestEditHosts(t *testing.T) {
	e, file := setup(t)
	extra := filepath.Join(filepath.Dir(file), "20-more.conf")
	put(t, extra, "Host web01\n  HostName 192.0.2.7\n  User old\n  # stays\n")
	e = editor(t, e.Path)
	before := get(t, file)

	hosts := e.hosts(t, "gate", "db01", "web01")
	p, skipped, err := e.EditHosts(ctx, hosts, []Setting{{"User", "root"}, {"Port", "22"}})
	if err != nil || len(skipped) > 0 {
		t.Fatal(err, skipped)
	}
	if len(p.Changes) != 2 || !strings.Contains(p.Preview, "web01") || strings.Index(p.Preview, "gate") > strings.Index(p.Preview, "db01") {
		t.Fatalf("%d changes, preview:\n%s", len(p.Changes), p.Preview)
	}
	e, res := e.must(t, p, nil)
	for _, name := range []string{"gate", "db01", "web01"} {
		if _, s := e.host(t, name); s.User != "root" || s.Port != "22" {
			t.Errorf("%s: %s:%s", name, s.User, s.Port)
		}
	}
	for _, line := range []string{"# the bastion", "# keep this comment", "LocalForward 5432", "ServerAliveInterval 7"} {
		if !strings.Contains(get(t, file), line) {
			t.Errorf("%q is gone", line)
		}
	}
	if len(res.Backups) != 2 || filepath.Dir(res.Backups[0]) == "" {
		t.Errorf("backups %v", res.Backups)
	}

	// Removing gives the value back to the patterns, and leaves the rest alone.
	p, _, err = e.EditHosts(ctx, e.hosts(t, "gate", "db01", "web01"), []Setting{{"User", ""}, {"Port", ""}})
	e, _ = e.must(t, p, err)
	if text := get(t, extra); strings.Contains(text, "User") || !strings.Contains(text, "# stays") {
		t.Errorf("after removing:\n%s", text)
	}
	if text := get(t, file); strings.Contains(text, "root") || len(text) >= len(before) {
		t.Errorf("after removing:\n%s", text)
	}
}

func TestEditHostsSkips(t *testing.T) {
	e, file := setup(t)
	// a and b share a block: one alone cannot change.
	p, skipped, err := e.EditHosts(ctx, e.hosts(t, "a.example.org", "gate"), []Setting{{"User", "x"}})
	if err != nil || len(skipped) != 1 || !strings.Contains(skipped[0].Why, "b.example.org") || len(p.Changes) != 1 {
		t.Errorf("%v %v", skipped, err)
	}
	p, skipped, err = e.EditHosts(ctx, e.hosts(t, "a.example.org", "b.example.org"), []Setting{{"User", "x"}})
	if err != nil || len(skipped) != 0 || strings.Count(string(p.Changes[0].after), "User x") != 1 {
		t.Errorf("%v %v", skipped, err)
	}
	// No host becomes its own jump host.
	p, skipped, err = e.EditHosts(ctx, e.hosts(t, "gate", "db01"), []Setting{{"ProxyJump", "gate"}})
	if err != nil || len(skipped) != 1 || skipped[0].Name != "gate" || strings.Count(string(p.Changes[0].after), "ProxyJump gate") != 2 {
		t.Errorf("%v %v", skipped, err)
	}
	if _, _, err := e.EditHosts(ctx, e.hosts(t, "gate"), []Setting{{"Port", "99999"}}); err == nil {
		t.Error("accepted a bad port")
	}
	if get(t, file) != work {
		t.Error("planning changed the file")
	}
}

func TestDeleteHosts(t *testing.T) {
	e, file := setup(t)
	_, skipped, err := e.DeleteHosts(ctx, e.hosts(t, "gate", "a.example.org"))
	if err != nil || len(skipped) != 1 || skipped[0].Name != "gate" {
		t.Errorf("%v %v", skipped, err)
	}
	// Together with the hosts behind it, a jump host can go.
	p, skipped, err := e.DeleteHosts(ctx, e.hosts(t, "gate", "db01", "a.example.org"))
	if len(skipped) > 0 {
		t.Fatal(skipped)
	}
	e, _ = e.must(t, p, err)
	text := get(t, file)
	if strings.Contains(text, "db01") || strings.Contains(text, "a.example.org") || !strings.Contains(text, "b.example.org") {
		t.Errorf("left:\n%s", text)
	}
	if len(e.Survey.Hosts) != 1 {
		t.Errorf("%d hosts left", len(e.Survey.Hosts))
	}
}

func TestEditHostsMore(t *testing.T) {
	e, file := setup(t)
	p, _, err := e.EditHosts(ctx, e.hosts(t, "db01"), []Setting{{"BatchMode", "yes"}})
	e, _ = e.must(t, p, err)
	// Reject own fields, switch fields, and invalid syntax.
	for _, bad := range []string{"Port 22", "Compression yes", "Host evil"} {
		if _, _, err := e.EditHosts(ctx, e.hosts(t, "gate", "db01"), []Setting{{MoreKey, bad}}); err == nil {
			t.Errorf("expected %q to be rejected for MoreKey", bad)
		}
	}
	// Set further options across multiple hosts while preserving own and switch fields.
	p, skipped, err := e.EditHosts(ctx, e.hosts(t, "gate", "db01"), []Setting{{MoreKey, "ConnectTimeout 10; EscapeChar none"}})
	if err != nil || len(skipped) > 0 {
		t.Fatal(err, skipped)
	}
	e, _ = e.must(t, p, nil)
	text := get(t, file)
	if strings.Count(text, "ConnectTimeout 10") != 2 || strings.Count(text, "EscapeChar none") != 2 {
		t.Fatalf("expected further options on both hosts:\n%s", text)
	}
	if !strings.Contains(text, "BatchMode yes") {
		t.Fatalf("switch option must be preserved:\n%s", text)
	}
	// Replace and remove further options.
	p, _, err = e.EditHosts(ctx, e.hosts(t, "gate", "db01"), []Setting{{MoreKey, "EscapeChar ~"}})
	e, _ = e.must(t, p, err)
	if text = get(t, file); strings.Contains(text, "ConnectTimeout") || strings.Count(text, "EscapeChar ~") != 2 {
		t.Fatalf("expected ConnectTimeout replaced by EscapeChar ~:\n%s", text)
	}
	p, _, err = e.EditHosts(ctx, e.hosts(t, "gate", "db01"), []Setting{{MoreKey, ""}})
	e.must(t, p, err)
	if text = get(t, file); strings.Contains(text, "EscapeChar") || !strings.Contains(text, "BatchMode yes") {
		t.Fatalf("expected further options removed while switch stays:\n%s", text)
	}
}

// ssh refuses an unknown option that comes before IgnoreUnknown.
func TestIgnoreUnknownComesFirst(t *testing.T) {
	e, file := setup(t)
	p, _, err := e.EditHosts(ctx, e.hosts(t, "db01"), []Setting{{MoreKey, "SendEnv LANG; IgnoreUnknown UseKeychain"}})
	e.must(t, p, err)
	text := get(t, file)
	_, entry, _ := strings.Cut(text, "Host db01")
	_, after, _ := strings.Cut(entry, "\n")
	if !strings.HasPrefix(strings.TrimSpace(after), "IgnoreUnknown UseKeychain\n") || !strings.Contains(after, "  SendEnv LANG\n") {
		t.Errorf("file\n%s", text)
	}
}
