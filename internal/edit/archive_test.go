package edit

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func returns(taken []Taken) (out []Return) {
	for _, h := range taken {
		out = append(out, Return{Names: h.Host.Names(), Settings: h.Settings, Parts: h.Parts})
	}
	return out
}

// What was archived comes back as it was, byte by byte.
func TestTakeAndReturn(t *testing.T) {
	e, file := setup(t)
	put(t, file, strings.Replace(work, "# The database", "# The database\n# is old", 1))
	extra := filepath.Join(filepath.Dir(file), "20-more.conf")
	put(t, extra, "Host db01\n  Port 2222\n")
	e = editor(t, e.Path)
	before := get(t, file)

	p, taken, skipped, err := e.TakeHosts(ctx, e.hosts(t, "db01", "a.example.org", "gate"))
	if err != nil || len(skipped) != 1 || skipped[0].Name != "gate" || len(taken) != 2 || len(taken[0].Parts) != 2 {
		t.Fatalf("%v, skipped %v, taken %+v", err, skipped, taken)
	}
	if text := taken[0].Parts[0].Text; !strings.HasPrefix(text, "# The database\n# is old\nHost db01") || !strings.Contains(text, "# keep this") {
		t.Errorf("text %q", text)
	}
	if text := taken[1].Parts[0].Text; text != "Host a.example.org\n  User both" {
		t.Errorf("only its own name: %q", text)
	}
	now, _ := e.must(t, p, nil)
	if text := get(t, file); strings.Contains(text, "database") || strings.Contains(text, "a.example.org") || !strings.Contains(text, "Host b.example.org !c.example.org") {
		t.Errorf("left:\n%s", text)
	}

	p, notes, skipped, err := now.ReturnHosts(ctx, returns(taken[:1]))
	if err != nil || len(skipped) > 0 || len(notes) > 0 {
		t.Fatal(err, skipped, notes)
	}
	now, _ = now.must(t, p, nil)
	want := strings.Replace(before, "Host a.example.org b", "Host b", 1)
	if got := get(t, file); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if _, s := now.host(t, "db01"); s.Port != "2222" || s.ProxyJump != "gate" {
		t.Errorf("settings %+v", s)
	}
}

func TestReturnElsewhere(t *testing.T) {
	e, file := setup(t)
	extra := filepath.Join(filepath.Dir(file), "20-more.conf")
	put(t, extra, "Host old old.example.net\n  HostName old.example.net\nHost bare.example.net\n  User x\n")
	e = editor(t, e.Path)
	p, taken, _, err := e.TakeHosts(ctx, e.hosts(t, "old", "bare.example.net"))
	e, _ = e.must(t, p, err)
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	put(t, file, get(t, file)+"\nHost old\n  HostName 192.0.2.7\nHost old.example.net\n  User me\nHost *.example.net\n  User y\n  Port 7\n")
	e = editor(t, e.Path)

	all := returns(taken)
	if _, _, skipped, err := e.ReturnHosts(ctx, all[:1]); err != nil || len(skipped) != 1 || skipped[0].Why != ErrTaken.Error() {
		t.Errorf("skipped %v, %v", skipped, err)
	}
	all[0].Rename = "db01"
	if _, _, _, err := e.ReturnHosts(ctx, all[:1]); err == nil {
		t.Error("this name is taken as well")
	}
	all[0].Rename, all[1].Rename = "older", "bare2"
	p, notes, _, err := e.ReturnHosts(ctx, all)
	if err != nil {
		t.Fatal(err)
	}
	said := strings.Join(notes, "\n")
	for _, want := range []string{"does not read " + extra, "goes to", "name old.example.net now"} {
		if !strings.Contains(said, want) {
			t.Errorf("%q is missing in\n%s", want, said)
		}
	}
	now, _ := e.must(t, p, nil)
	if _, s := now.host(t, "older"); s.HostName != "old.example.net" {
		t.Errorf("address %q", s.HostName)
	}
	if _, s := now.host(t, "bare2"); s.HostName != "bare.example.net" || s.User != "x" {
		t.Errorf("settings %+v", s)
	}
	if got := get(t, filepath.Join(filepath.Dir(file), HostFile)); !strings.Contains(got, "Host older\n  HostName old.example.net\n") {
		t.Errorf("got\n%s", got)
	}
}

// The archive and the config change together, or not at all.
func TestDataChange(t *testing.T) {
	e, file := setup(t)
	data := filepath.Join(t.TempDir(), "new", "archive.yaml")
	p, _, _, err := e.TakeHosts(ctx, e.hosts(t, "db01"))
	if err != nil {
		t.Fatal(err)
	}
	p.Changes = append([]FileChange{DataChange(data, nil, false, []byte("kept"))}, p.Changes...)
	names := p.Names
	p.Names = nil
	bad := *p
	bad.Changes = append(slices.Clip(bad.Changes), FileChange{Path: filepath.Join(filepath.Dir(file), "30-bad.conf"), after: []byte("Nonsense yes\n")})
	if _, err := e.Apply(ctx, &bad); err == nil {
		t.Fatal("ssh must refuse it")
	}
	if _, err := os.Stat(data); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the archive stays: %v", err)
	}
	p.Names = names
	_, res := e.must(t, p, nil)
	if get(t, data) != "kept" || len(res.Backups) != 1 {
		t.Errorf("backups %v", res.Backups)
	}
	entries, _ := os.ReadDir(filepath.Join(filepath.Dir(e.Path), backupFolder))
	for _, f := range entries {
		if strings.Contains(f.Name(), "archive") {
			t.Errorf("a backup of ssc's own file: %s", f.Name())
		}
	}
}

func TestNamedByPattern(t *testing.T) {
	e, _ := setup(t)
	if got := e.NamedByPattern([]string{"db01", "db01.example.com"}); len(got) != 1 || got[0] != "db01.example.com" {
		t.Errorf("got %v", got)
	}
}

const twins = `# the web server
Host web01 web01.example.com
  HostName web01.example.com
  User root
  LocalForward 8080 localhost:80
  LogLevel ERROR

Host other
  HostName 192.0.2.9

# also the shop
Host www www.example.com
  HostName web01.example.com
  User admin
  Compression yes
  LocalForward 8443 localhost:443
  LogLevel DEBUG

Host plain.example.org
  User plain

Host copy
  HostName 192.0.2.8
  Port 2222
Host *.example.com
  Port 2022
`

func twinEditor(t *testing.T) (Editor, string) {
	t.Helper()
	e, file := setup(t)
	put(t, file, twins)
	return editor(t, e.Path), file
}

func TestMerge(t *testing.T) {
	e, file := twinEditor(t)
	h := e.hosts(t, "web01", "www")
	list, err := e.MergeChoices(h[0], h[1])
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i, c := range list {
		got = append(got, c.Key+" "+strings.Join(c.A, "+")+"|"+strings.Join(c.B, "+"))
		if c.Key == "LogLevel" {
			list[i].Pick = PickB
		}
	}
	if want := "User root|admin, LocalForward 8080 localhost:80|8443 localhost:443, LogLevel ERROR|DEBUG, Compression |yes"; strings.Join(got, ", ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, ", "), want)
	}
	p, err := e.Merge(ctx, h[0], h[1], list)
	now, _ := e.must(t, p, err)
	want := `# the web server
# also the shop
Host web01 web01.example.com www www.example.com
  HostName web01.example.com
  User root
  LogLevel DEBUG
  LocalForward 8080 localhost:80
  LocalForward 8443 localhost:443
  Compression yes
`
	text := get(t, file)
	if !strings.HasPrefix(text, want+"\nHost other") || strings.Count(text, "www") != 2 {
		t.Errorf("got\n%s", text)
	}
	for _, name := range []string{"web01", "www", "www.example.com"} {
		if s := now.Resolver.Resolve(ctx, name); s.HostName != "web01.example.com" || s.User != "root" || s.Port != "2022" || len(s.Forwards) != 2 {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

// Without a HostName, each name would lead to another address.
func TestMergeKeepsTheAddress(t *testing.T) {
	e, _ := twinEditor(t)
	h := e.hosts(t, "plain.example.org", "copy")
	for _, pick := range []Pick{PickA, PickB} {
		list, err := e.MergeChoices(h[0], h[1])
		if err != nil || len(list) != 3 || list[0].Key != "HostName" {
			t.Fatalf("%+v, %v", list, err)
		}
		for i := range list {
			list[i].Pick = pick
		}
		p, err := e.Merge(ctx, h[0], h[1], list)
		if err != nil {
			t.Fatal(err)
		}
		r, done, err := e.Resolver.Trial(e.Path, map[string][]byte{p.Changes[0].Path: p.Changes[0].after})
		if err != nil {
			t.Fatal(err)
		}
		want := map[Pick][2]string{PickA: {"plain.example.org", "22"}, PickB: {"192.0.2.8", "2222"}}[pick]
		for _, n := range []string{"plain.example.org", "copy"} {
			if s := r.Resolve(ctx, n); s.HostName != want[0] || s.Port != want[1] {
				t.Errorf("%d: %s leads to %s:%s", pick, n, s.HostName, s.Port)
			}
		}
		done()
	}
}

func TestMergeRefuses(t *testing.T) {
	e, file := twinEditor(t)
	put(t, file, "Host a b\n  User x\nHost c d\n  User y\nHost e\n  HostName c\n")
	e = editor(t, e.Path)
	for _, pair := range [][2]string{{"a", "b"}, {"c", "e"}} {
		h := e.hosts(t, pair[0], pair[1])
		if _, err := e.Merge(ctx, h[0], h[1], nil); err == nil {
			t.Errorf("%v", pair)
		}
	}
	// An entry of others may lose a name.
	h := e.hosts(t, "e", "c")
	list, err := e.MergeChoices(h[0], h[1])
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.Merge(ctx, h[0], h[1], list)
	e.must(t, p, err)
	if text := get(t, file); !strings.Contains(text, "Host d\n") || !strings.Contains(text, "Host e c\n") {
		t.Errorf("got\n%s", text)
	}
}
