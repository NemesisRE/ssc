package edit

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

var ctx = context.Background()

const work = `# Work hosts

Host gate gate.example.com
	HostName gate.example.com   # the bastion
	User me
	ProxyJump none

# The database
Host db01 db01.example.com
  HostName db01.example.com
  # keep this comment
  LocalForward 5432 localhost:5432
  ServerAliveInterval 7

Host a.example.org b.example.org !c.example.org
  User both

Host mgmt0[1-2]
  User admin

Host *.example.com
  ProxyJump gate
`

// setup writes a config with one included file and returns an editor for it.
func setup(t *testing.T) (Editor, string) {
	t.Helper()
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	dir := t.TempDir()
	put(t, filepath.Join(dir, "config"), "Include \""+filepath.ToSlash(dir)+"/config.d/*\"\nMatch final all\n")
	file := filepath.Join(dir, "config.d", "10-work.conf")
	put(t, file, work)
	return editor(t, filepath.Join(dir, "config")), file
}

func editor(t *testing.T, config string) Editor {
	t.Helper()
	r := sshconfig.Resolver{Config: config}
	s, err := sshconfig.Take(ctx, config, r)
	if err != nil {
		t.Fatal(err)
	}
	return Editor{Survey: s, Path: config, Resolver: r}
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (e Editor) host(t *testing.T, name string) (sshconfig.Host, sshconfig.Settings) {
	t.Helper()
	for i, h := range e.Survey.Hosts {
		if h.Name == name {
			return h, e.Survey.Settings[i]
		}
	}
	t.Fatalf("no host %s", name)
	return sshconfig.Host{}, sshconfig.Settings{}
}

// must applies a plan and returns an editor for the new config.
func (e Editor) must(t *testing.T, p *Plan, err error) (Editor, *Result) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.Apply(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	e.Survey = res.Survey
	return e, res
}

func TestNewHost(t *testing.T) {
	e, file := setup(t)
	p, err := e.NewHost(ctx, Entry{Address: "web01.example.com"}, false)
	e, res := e.must(t, p, err)
	if len(res.Backups) != 0 || get(t, file) != work {
		t.Error("a new host must not touch other files")
	}
	if _, s := e.host(t, "web01"); s.HostName != "web01.example.com" || s.ProxyJump != "gate" {
		t.Errorf("settings %+v", s)
	}
	p, err = e.NewHost(ctx, Entry{Address: "web01.example.net", Jump: "gate", User: "admin", Port: "2222", More: "ForwardAgent yes; Compression yes"}, false)
	e, res = e.must(t, p, err)
	if len(res.Backups) != 1 {
		t.Errorf("backups %q", res.Backups)
	}
	_, s := e.host(t, "web01_example")
	if s.User != "admin" || s.Port != "2222" || !s.ForwardAgent {
		t.Errorf("settings %+v", s)
	}
	want := `# Created by ssc. You can edit this file.

Host web01 web01.example.com
  HostName web01.example.com

Host web01_example web01.example.net
  HostName web01.example.net
  ProxyJump gate
  User admin
  Port 2222
  ForwardAgent yes
  Compression yes
`
	if got := get(t, e.Survey.Config.IncludedFile(HostFile)); got != want {
		t.Errorf("got\n%s", got)
	}
	for _, v := range []Entry{
		{},
		{Address: "web01.example.com"},
		{Address: "a b"},
		{Address: "-oProxyCommand=x"},
		{Address: "*.x"},
		{Address: "n.x", Name: "db01"},
		{Address: "n.x", Port: "70000"},
		{Address: "n.x", User: "a b"},
		{Address: "n.x", Jump: "unknown"},
		{Address: "n.x", More: "Host *"},
		{Address: "n.x", More: "User me"},
		{Address: "n.x", User: "x\nProxyCommand"},
	} {
		if _, err := e.NewHost(ctx, v, false); err == nil {
			t.Errorf("%+v must be refused", v)
		}
	}
}

// Without a second pass, ssc writes out what the short name would miss.
func TestNewHostWithoutSecondPass(t *testing.T) {
	e, _ := setup(t)
	put(t, e.Path, strings.ReplaceAll(get(t, e.Path), "Match final all\n", ""))
	e = editor(t, e.Path)
	p, err := e.NewHost(ctx, Entry{Address: "web01.example.com"}, false)
	e, _ = e.must(t, p, err)
	if _, s := e.host(t, "web01"); s.ProxyJump != "gate" {
		t.Errorf("settings %+v", s)
	}
}

func TestInvalidOptionIsTakenBack(t *testing.T) {
	e, file := setup(t)
	h, _ := e.host(t, "db01")
	b := e.Blocks(h)[0]
	v, err := e.Read(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	v.More += "; FooBar yes"
	p, err := e.EditHost(ctx, h, b, v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.Apply(ctx, p); err == nil || !strings.Contains(strings.ToLower(err.Error()), "foobar") {
		t.Errorf("error %v", err)
	}
	if get(t, file) != work {
		t.Error("the old content must be back")
	}
}

func TestEditHost(t *testing.T) {
	e, file := setup(t)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(file, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	h, _ := e.host(t, "db01")
	b := e.Blocks(h)[0]
	v, err := e.Read(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if v.Name != "db01" || v.Address != "db01.example.com" || v.More != "LocalForward 5432 localhost:5432; ServerAliveInterval 7" {
		t.Errorf("read %+v", v)
	}
	v.Name, v.User, v.More = "database", "postgres", "LocalForward 5432 localhost:5432"
	p, err := e.EditHost(ctx, h, b, v)
	e, res := e.must(t, p, err)
	want := strings.Replace(work, "Host db01 db01", "Host database db01", 1)
	want = strings.Replace(want, "  ServerAliveInterval 7\n", "  User postgres\n", 1)
	if got := get(t, file); got != want {
		t.Errorf("got\n%s", got)
	}
	if len(res.Backups) != 1 || get(t, res.Backups[0]) != work {
		t.Errorf("backups %q", res.Backups)
	}
	if info, _ := os.Stat(file); runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", info.Mode())
	}
	if _, s := e.host(t, "database"); s.User != "postgres" || s.ProxyJump != "gate" {
		t.Errorf("settings %+v", s)
	}
}

func TestFileChangedMeanwhile(t *testing.T) {
	e, file := setup(t)
	h, _ := e.host(t, "db01")
	p, err := e.DeleteHost(ctx, h)
	if err != nil {
		t.Fatal(err)
	}
	put(t, file, "# new\n"+work)
	if _, err := e.Apply(ctx, p); err == nil {
		t.Error("a change by someone else must not be lost")
	}
	if _, err := e.DeleteHost(ctx, h); err == nil {
		t.Error("the lines are not where they were")
	}
}

func TestDeleteHost(t *testing.T) {
	e, file := setup(t)
	h, _ := e.host(t, "gate")
	if _, err := e.DeleteHost(ctx, h); err == nil {
		t.Error("a jump host in use must stay")
	}
	h, _ = e.host(t, "a.example.org")
	p, err := e.DeleteHost(ctx, h)
	e, _ = e.must(t, p, err)
	h, _ = e.host(t, "db01")
	p, err = e.DeleteHost(ctx, h)
	e.must(t, p, err)
	want := strings.Replace(work, "Host a.example.org b", "Host b", 1)
	from, to := strings.Index(want, "Host db01"), strings.Index(want, "Host b.example.org")
	if got := get(t, file); got != want[:from]+want[to:] {
		t.Errorf("got\n%s", got)
	}
}

func TestBastion(t *testing.T) {
	e, _ := setup(t)
	p, err := e.NewHost(ctx, Entry{Name: "gate2", Address: "gate2.example.net", Domains: "*.example.net"}, true)
	e, _ = e.must(t, p, err)
	if _, s := e.host(t, "gate2"); s.ProxyJump != "" && s.ProxyJump != "none" {
		t.Errorf("the jump host must not go through itself: %+v", s)
	}
	if !slices.ContainsFunc(e.Survey.Bastions, func(b sshconfig.Bastion) bool { return b.Name == "gate2" }) {
		t.Error("a new jump host must be listed")
	}
	p, err = e.NewHost(ctx, Entry{Address: "app.example.net"}, false)
	e, _ = e.must(t, p, err)
	if _, s := e.host(t, "app"); s.ProxyJump != "gate2" {
		t.Errorf("settings %+v", s)
	}
}

func TestPatterns(t *testing.T) {
	e, file := setup(t)
	// Would send the jump host through itself.
	put(t, file, strings.Replace(work, "\tProxyJump none\n", "", 1))
	put(t, file, strings.Replace(get(t, file), "Host *.example.com\n  ProxyJump gate\n", "", 1))
	e = editor(t, e.Path)
	before := get(t, file)
	p, err := e.NewPattern(ctx, Entry{Name: "*.example.com", Jump: "gate"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(ctx, p); err == nil {
		t.Error("a loop must be refused")
	}
	if _, err := os.Stat(e.Survey.Config.IncludedFile(PatternFile)); !errors.Is(err, os.ErrNotExist) || get(t, file) != before {
		t.Error("nothing may remain")
	}
	p, err = e.NewPattern(ctx, Entry{Name: "db*.example.com", User: "dba"})
	e, res := e.must(t, p, err)
	if !slices.Equal(res.Changed, []string{"db01"}) {
		t.Errorf("changed %q", res.Changed)
	}
	b := e.Survey.Patterns[slices.IndexFunc(e.Survey.Patterns, func(b sshconfig.Block) bool { return b.Patterns[0] == "db*.example.com" })]
	p, err = e.EditPattern(ctx, b, Entry{Name: "db*.example.com !dbx.example.com", User: "root", Port: "2200"})
	e, _ = e.must(t, p, err)
	if _, s := e.host(t, "db01"); s.User != "root" || s.Port != "2200" {
		t.Errorf("settings %+v", s)
	}
	for _, name := range []string{"", "web", "!*.x", "web[12]", "a;b*", "db*.example.com !dbx.example.com"} {
		if _, err := e.NewPattern(ctx, Entry{Name: name, User: "x"}); err == nil {
			t.Errorf("%q must be refused", name)
		}
	}
}

func TestFixPattern(t *testing.T) {
	e, file := setup(t)
	at := slices.IndexFunc(e.Survey.Problems, func(p sshconfig.Problem) bool { return p.Kind == sshconfig.BracketPattern })
	problem := e.Survey.Problems[at]
	p, err := e.FixPattern(ctx, problem, problem.Suggestions[0])
	e, _ = e.must(t, p, err)
	if !strings.Contains(get(t, file), "\nHost mgmt01 mgmt02\n  User admin\n") {
		t.Errorf("got\n%s", get(t, file))
	}
	if _, s := e.host(t, "mgmt02"); s.User != "admin" {
		t.Errorf("settings %+v", s)
	}
}

func TestDeletePattern(t *testing.T) {
	e, file := setup(t)
	p, err := e.DeletePattern(ctx, e.blockOf(t, "*.example.com"))
	e, res := e.must(t, p, err)
	if got := get(t, file); got != strings.TrimSuffix(work, "\nHost *.example.com\n  ProxyJump gate\n") {
		t.Errorf("got\n%s", got)
	}
	// Whoever loses its jump host has to be named.
	if _, s := e.host(t, "db01"); s.ProxyJump != "" || !slices.Equal(res.Changed, []string{"db01"}) {
		t.Errorf("changed %q, settings %+v", res.Changed, s)
	}
}

// The form does not show the address of a pattern, so an edit must not lose it.
func TestEditPatternKeepsTheAddress(t *testing.T) {
	e, file := setup(t)
	put(t, file, "Host db-*\n  HostName %h.example.com\n  User x\n")
	e = editor(t, e.Path)
	p, err := e.EditPattern(ctx, e.blockOf(t, "db-*"), Entry{Name: "db-*", User: "y"})
	e.must(t, p, err)
	if got := get(t, file); got != "Host db-*\n  HostName %h.example.com\n  User y\n" {
		t.Errorf("got\n%s", got)
	}
}

// Without a second pass, a pattern knows only the full name. The short one has to get
// everything that decides about the connection.
func TestShortNameGetsEverything(t *testing.T) {
	e, file := setup(t)
	put(t, e.Path, strings.Replace(get(t, e.Path), "Match final all\n", "", 1))
	put(t, file, "Host gate\n  HostName 192.0.2.1\nHost *.example.com\n  User admin\n  Port 2200\n  ForwardAgent yes\n  ProxyJump gate\n")
	e = editor(t, e.Path)
	p, err := e.NewHost(ctx, Entry{Address: "web.example.com"}, false)
	e, _ = e.must(t, p, err)
	if _, s := e.host(t, "web"); s.User != "admin" || s.Port != "2200" || !s.ForwardAgent || s.ProxyJump != "gate" {
		t.Errorf("settings %+v", s)
	}
	// "direct" in the form means that no pattern may add a jump host.
	p, err = e.NewHost(ctx, Entry{Address: "lan.example.com", Jump: "direct"}, false)
	e, _ = e.must(t, p, err)
	for _, name := range []string{"lan", "lan.example.com"} {
		if s := e.Resolver.Resolve(ctx, name); len(sshconfig.JumpHosts(s.ProxyJump)) != 0 {
			t.Errorf("%s goes through %s", name, s.ProxyJump)
		}
	}
}

func TestTunnel(t *testing.T) {
	e, file := setup(t)
	p, _, err := e.NewTunnel(ctx, Tunnel{Host: "db01", Kind: sshconfig.LocalForward, Listen: "8080", Target: "localhost:80"})
	if err != nil || p.Note == "" {
		t.Errorf("the forward of db01 itself needs a note: %+v, %v", p, err)
	}
	p, err = e.NewHost(ctx, Entry{Address: "web01.example.com", User: "admin"}, false)
	e, _ = e.must(t, p, err)
	p, name, err := e.NewTunnel(ctx, Tunnel{Host: "web01", Kind: sshconfig.LocalForward, Listen: "8080", Target: "localhost:80"})
	e, _ = e.must(t, p, err)
	h, s := e.host(t, name)
	if name != "web01-8080" || p.Note != "" || s.User != "admin" || s.HostName != "web01.example.com" || s.ProxyJump != "gate" || len(s.Forwards) != 1 {
		t.Errorf("%s: %+v", name, s)
	}
	list, blocks := e.ReadTunnels(h)
	p, err = e.EditTunnel(ctx, h, blocks[0], list[0], &Tunnel{Kind: sshconfig.LocalForward, Listen: "8081", Target: "localhost:81"})
	e, _ = e.must(t, p, err)
	h, s = e.host(t, name)
	if len(s.Forwards) != 1 || s.Forwards[0].Listen != "8081" {
		t.Errorf("%+v", s.Forwards)
	}
	// A new name keeps the way to the host, even if other patterns know it.
	list, blocks = e.ReadTunnels(h)
	change := list[0]
	for _, bad := range []string{"db01", "a b", "-x", "web*"} {
		change.Name = bad
		if _, err := e.EditTunnel(ctx, h, blocks[0], list[0], &change); err == nil {
			t.Errorf("accepted the name %q", bad)
		}
	}
	name, change.Name = "shop.example.org", " shop.example.org "
	p, err = e.EditTunnel(ctx, h, blocks[0], list[0], &change)
	e, _ = e.must(t, p, err)
	h, s = e.host(t, name)
	if p.Names[0] != name || s.User != "admin" || s.HostName != "web01.example.com" || s.ProxyJump != "gate" || len(e.Survey.Hosts) != 6 {
		t.Errorf("%q, %d hosts: %+v", p.Names, len(e.Survey.Hosts), s)
	}
	list, blocks = e.ReadTunnels(h)
	p, err = e.EditTunnel(ctx, h, blocks[0], list[0], nil)
	e, _ = e.must(t, p, err)
	if slices.ContainsFunc(e.Survey.Hosts, func(h sshconfig.Host) bool { return h.Name == name }) {
		t.Error("the entry must be gone")
	}
	// In the block of a host, only the forward goes away.
	h, _ = e.host(t, "db01")
	list, blocks = e.ReadTunnels(h)
	p, err = e.EditTunnel(ctx, h, blocks[0], list[0], nil)
	e.must(t, p, err)
	if got := get(t, file); got != strings.Replace(work, "  LocalForward 5432 localhost:5432\n", "", 1) {
		t.Errorf("got\n%s", got)
	}
	for _, v := range []Tunnel{{Host: "x", Listen: "1", Target: "a:1"}, {Host: "db01", Listen: "0", Target: "a:1"}, {Host: "db01", Listen: "80", Target: "a"}, {Host: "db01", Listen: "80", Target: "a:1", Name: "gate"}} {
		if _, _, err := e.NewTunnel(ctx, v); err == nil {
			t.Errorf("%+v must be refused", v)
		}
	}
}

// The suggested name of a second tunnel must not hide the first one.
func TestSecondTunnel(t *testing.T) {
	e, _ := setup(t)
	for _, want := range []string{"gate-8080", "gate-8080-2", "gate-8080-3"} {
		p, name, err := e.NewTunnel(ctx, Tunnel{Host: "gate", Kind: sshconfig.LocalForward, Listen: "8080", Target: "localhost:80"})
		if e, _ = e.must(t, p, err); name != want {
			t.Errorf("got %s, want %s", name, want)
		}
	}
	// Only the case is different.
	h, _ := e.host(t, "gate-8080")
	list, blocks := e.ReadTunnels(h)
	change := list[0]
	change.Name, change.Listen = "Gate-8080", "8081"
	p, err := e.EditTunnel(ctx, h, blocks[0], list[0], &change)
	e, _ = e.must(t, p, err)
	if _, s := e.host(t, "Gate-8080"); len(s.Forwards) != 1 || s.Forwards[0].Listen != "8081" {
		t.Errorf("%+v", s)
	}
	change.Target = "nonsense"
	if _, err := e.EditTunnel(ctx, h, blocks[0], list[0], &change); err == nil {
		t.Error("a target without a port")
	}
}

func TestSetup(t *testing.T) {
	e, _ := setup(t)
	if p, err := e.Setup(ctx); p != nil || err != nil {
		t.Errorf("nothing to do: %+v, %v", p, err)
	}
	include := "Include " + quote(filepath.ToSlash(filepath.Dir(e.Path))+"/config.d/*") + "\n"
	for before, after := range map[string]string{
		"# My config\n\nHost x\n  User y\n":                    "# My config\n\n" + include + "\nHost x\n  User y\n",
		"Host x\n  User y\n" + include:                         include + "\nHost x\n  User y\n",
		"Host *\n  User y\n" + include + "Host z\n  Port 23\n": include + "\nHost *\n  User y\nHost z\n  Port 23\n",
		"Host x\r\n  User y\r\n":                               strings.ReplaceAll(include, "\n", "\r\n") + "\r\nHost x\r\n  User y\r\n",
	} {
		put(t, e.Path, before)
		e = editor(t, e.Path)
		p, err := e.Setup(ctx)
		e, _ = e.must(t, p, err)
		if got := get(t, e.Path); got != after {
			t.Errorf("%q became\n%q, want\n%q", before, got, after)
		}
		if p, err := e.Setup(ctx); p != nil || err != nil {
			t.Errorf("%q: still not right: %v", before, err)
		}
	}
	// Without any config.
	path := filepath.Join(t.TempDir(), "new", "config")
	e = Editor{Path: path, Resolver: sshconfig.Resolver{Config: path}}
	p, err := e.Setup(ctx)
	e, _ = e.must(t, p, err)
	p, err = e.NewHost(ctx, Entry{Address: "web.example.com"}, false)
	e.must(t, p, err)
}

func TestFilesOfOthers(t *testing.T) {
	e, _ := setup(t)
	outside := filepath.Join(t.TempDir(), "config")
	if err := e.Editable(ctx, outside); err == nil {
		t.Error("a file elsewhere must be left alone")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the fake chezmoi is a shell script")
	}
	chezmoi(t, "case \"$3\" in\n*/config) echo /src/private_config.tmpl;;\n*/config.override) echo /src/create_private_config.override;;\n*) exit 1;;\nesac")
	folder := filepath.Dir(e.Path)
	if err := e.Editable(ctx, e.Path); err == nil {
		t.Error("chezmoi would overwrite this file")
	}
	for _, name := range []string{"config.override", "config.d/10-work.conf"} {
		if err := e.Editable(ctx, filepath.Join(folder, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// General values then go to the override file.
	put(t, e.Path, "Include \""+filepath.ToSlash(folder)+"/config.d/*\"\nInclude \""+filepath.ToSlash(folder)+"/config.override\"\nHost *\n  Port 22\n")
	e = editor(t, e.Path)
	p, err := e.EditGlobal(ctx, Entry{Port: "2022"})
	e, _ = e.must(t, p, err)
	if _, s := e.host(t, "db01"); s.Port != "2022" {
		t.Errorf("settings %+v", s)
	}
	p, err = e.EditGlobal(ctx, Entry{Port: "2023"})
	e.must(t, p, err)
	if got := get(t, filepath.Join(folder, "config.override")); strings.Count(got, "Host *") != 1 || !strings.Contains(got, "Port 2023") {
		t.Errorf("got\n%s", got)
	}
}

func TestBackupsArePruned(t *testing.T) {
	folder := t.TempDir()
	for i := range keepBackups + 5 {
		put(t, filepath.Join(folder, "config."+"20270101-0000"+string(rune('0'+i/10))+string(rune('0'+i%10))+".000000"), "")
	}
	put(t, filepath.Join(folder, "config.mine"), "")
	prune(folder, "config.")
	entries, _ := os.ReadDir(folder)
	if len(entries) != keepBackups+1 || entries[0].Name() != "config.20270101-000005.000000" {
		t.Errorf("%d files, first %s", len(entries), entries[0].Name())
	}
}

func TestNewHosts(t *testing.T) {
	e, file := setup(t)
	p, err := e.NewHosts(ctx, []Entry{
		{Address: "web01.example.com"},
		{Address: "web01.example.org", Port: "2222"},
		{Name: "gate", Address: "other.example.org"}, // the name is taken
		{Name: "nas", Address: "192.0.2.7"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `Host web01 web01.example.com
  HostName web01.example.com
  ProxyJump gate

Host web01_example web01.example.org
  HostName web01.example.org
  Port 2222

Host other other.example.org
  HostName other.example.org

Host nas 192.0.2.7
  HostName 192.0.2.7`
	if p.Preview != want {
		// "Match final" already gives the short name its jump host.
		if short := strings.Replace(want, "  ProxyJump gate\n", "", 1); p.Preview != short {
			t.Errorf("preview:\n%s", p.Preview)
		}
	}
	res, err := e.Apply(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	for i, h := range res.Survey.Hosts {
		if h.Name == "web01" && res.Survey.Settings[i].ProxyJump != "gate" {
			t.Errorf("web01 has no jump host: %+v", res.Survey.Settings[i])
		}
	}
	if _, err := e.NewHosts(ctx, []Entry{{Address: "nas2.example.org"}, {Address: "nas3.example.org", Aliases: "nas2.example.org"}}); err == nil {
		t.Error("an alias that belongs to a new host must be an error")
	}
	if _, err := e.NewHosts(ctx, []Entry{{Address: "a b"}}); err == nil {
		t.Error("an invalid address must be an error")
	}
	if data, _ := os.ReadFile(file); string(data) != work {
		t.Error("the other file must stay as it is")
	}
}

// 22 is what ssh takes anyway, unless a pattern says something else.
func TestStandardPort(t *testing.T) {
	e, file := setup(t)
	put(t, file, strings.Replace(work, "  ProxyJump gate\n", "  ProxyJump gate\n  Port 2222\n", 1))
	e = editor(t, e.Path)
	port := func(names ...string) {
		t.Helper()
		for _, n := range names {
			if s := e.Resolver.Resolve(ctx, n); s.Port != "22" {
				t.Errorf("%s has port %s", n, s.Port)
			}
		}
	}

	p, err := e.NewHost(ctx, Entry{Address: "web01.example.com", Port: "22"}, false)
	e, _ = e.must(t, p, err)
	port("web01", "web01.example.com")
	p, err = e.NewHost(ctx, Entry{Address: "web02.example.net", Port: "22"}, false)
	e, _ = e.must(t, p, err)
	if port("web02"); strings.Contains(p.Preview, "Port") {
		t.Errorf("no pattern sets a port here:\n%s", p.Preview)
	}
	p, err = e.NewHosts(ctx, []Entry{{Address: "web03.example.com", Port: "22"}, {Address: "web04.example.net", Port: "22"}, {Address: "web05.example.com"}})
	e, _ = e.must(t, p, err)
	if port("web03", "web03.example.com", "web04"); strings.Count(p.Preview, "Port 22\n") != 1 {
		t.Errorf("preview:\n%s", p.Preview)
	}
	if _, s := e.host(t, "web05"); s.Port != "2222" {
		t.Errorf("without a port of its own, the pattern counts: %+v", s)
	}

	h, _ := e.host(t, "db01")
	b := e.Blocks(h)[0]
	v, err := e.Read(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	v.Port = "22"
	p, err = e.EditHost(ctx, h, b, v)
	e, _ = e.must(t, p, err)
	port("db01", "db01.example.com")

	p, err = e.NewPattern(ctx, Entry{Name: "old*.example.com", Port: "22"})
	if err != nil || !strings.Contains(p.Preview, "Port 22") {
		t.Errorf("in a pattern, 22 is worth a line: %+v, %v", p, err)
	}
}

// An entry can stand for several machines. Its names stay, everything else changes for all.
func TestEditSharedEntry(t *testing.T) {
	e, file := setup(t)
	h, _ := e.host(t, "a.example.org")
	b := e.Blocks(h)[0]
	v, err := e.Read(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	v.User, v.Name = "new", "ignored"
	p, err := e.EditHost(ctx, h, b, v)
	e, res := e.must(t, p, err)
	if got := get(t, file); got != strings.Replace(work, "User both", "User new", 1) {
		t.Errorf("got\n%s", got)
	}
	for _, name := range []string{"a.example.org", "b.example.org"} {
		if _, s := e.host(t, name); s.User != "new" || s.HostName != name {
			t.Errorf("%s: %+v", name, s)
		}
	}
	if len(res.Changed) > 0 {
		t.Errorf("both belong to the change: %q", res.Changed)
	}
}

func TestAliases(t *testing.T) {
	e, file := setup(t)
	// Without a second pass, an alias misses what the patterns say.
	put(t, e.Path, strings.Replace(get(t, e.Path), "Match final all\n", "", 1))
	e = editor(t, e.Path)
	same := func(want sshconfig.Settings, names ...string) {
		t.Helper()
		for _, n := range names {
			if s := e.Resolver.Resolve(ctx, n); s.HostName != want.HostName || s.ProxyJump != want.ProxyJump || s.User != want.User {
				t.Errorf("%s: %+v", n, s)
			}
		}
	}

	p, err := e.NewHost(ctx, Entry{Address: "test.example.com", Aliases: "test_example, 192.0.2.7 test TEST_example"}, false)
	e, _ = e.must(t, p, err)
	if !strings.HasPrefix(p.Preview, "Host test test.example.com test_example 192.0.2.7\n") {
		t.Errorf("preview:\n%s", p.Preview)
	}
	_, s := e.host(t, "test")
	if s.ProxyJump != "gate" {
		t.Errorf("settings %+v", s)
	}
	same(s, "test.example.com", "test_example", "192.0.2.7")

	// The full name decides, even if the address is an IP.
	p, err = e.NewHost(ctx, Entry{Name: "ip", Address: "192.0.2.8", Aliases: "ip.example.com"}, false)
	e, _ = e.must(t, p, err)
	if _, s = e.host(t, "ip"); s.ProxyJump != "gate" || s.HostName != "192.0.2.8" {
		t.Errorf("settings %+v", s)
	}
	same(s, "ip.example.com", "192.0.2.8")

	for alias, want := range map[string]string{
		"db01": "name of db01", "192.0.2.8": "name of ip", "gate.example.com": "name of gate", "*.x": "must be", "-x": "must be",
	} {
		if _, err := e.NewHost(ctx, Entry{Address: "new.example.com", Aliases: alias}, false); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", alias, err)
		}
	}

	// Editing keeps what is there.
	edit := func(name string, change func(*Entry)) string {
		t.Helper()
		h, _ := e.host(t, name)
		b := e.Blocks(h)[0]
		v, err := e.Read(ctx, b)
		if err != nil {
			t.Fatal(err)
		}
		change(&v)
		p, err := e.EditHost(ctx, h, b, v)
		e, _ = e.must(t, p, err)
		return p.Preview
	}
	if got := edit("test", func(v *Entry) { v.User = "x" }); !strings.HasPrefix(got, "Host test test.example.com test_example 192.0.2.7\n") {
		t.Errorf("aliases are gone:\n%s", got)
	}
	edit("db01", func(v *Entry) { v.Aliases = "postgres" })
	if got := get(t, file); !strings.Contains(got, "Host db01 db01.example.com postgres\n") || !strings.Contains(got, "# keep this comment") {
		t.Errorf("got\n%s", got)
	}
	_, s = e.host(t, "db01")
	same(s, "postgres") // like the name that ssc uses
	// An option that is taken out in the same step must not come back.
	if got := edit("test", func(v *Entry) { v.User, v.Aliases = "", v.Aliases+" new" }); strings.Contains(got, "User") || !strings.Contains(got, "192.0.2.7 new\n") {
		t.Errorf("got\n%s", got)
	}
	if got := edit("test", func(v *Entry) { v.Name, v.Aliases = "new", "test" }); !strings.HasPrefix(got, "Host new test.example.com test\n") {
		t.Errorf("got\n%s", got)
	}
	if got := edit("new", func(v *Entry) { v.Aliases = "" }); !strings.HasPrefix(got, "Host new test.example.com\n") {
		t.Errorf("got\n%s", got)
	}
}

// The check takes a while. Whoever saves a file in that time keeps that state.
func TestUndoLeavesNewerFiles(t *testing.T) {
	dir := t.TempDir()
	mine, theirs, fresh := filepath.Join(dir, "mine"), filepath.Join(dir, "theirs"), filepath.Join(dir, "fresh")
	put(t, mine, "after")
	put(t, theirs, "newer")
	put(t, fresh, "after")
	err := undo([]FileChange{
		{Path: mine, before: []byte("before"), after: []byte("after"), exists: true},
		{Path: theirs, before: []byte("before"), after: []byte("after"), exists: true},
		{Path: fresh, after: []byte("after")},
	})
	if err == nil || !strings.Contains(err.Error(), theirs) || strings.Contains(err.Error(), mine) {
		t.Errorf("error %v", err)
	}
	if get(t, mine) != "before" || get(t, theirs) != "newer" {
		t.Errorf("restored %q, left %q", get(t, mine), get(t, theirs))
	}
	if _, err := os.Stat(fresh); err == nil {
		t.Error("a new file must be gone again")
	}
}

func TestMixedLineEnds(t *testing.T) {
	for _, s := range []string{"a\r\nb\r\n", "a\nb\r\nc\n", "a\nb\n"} {
		if got := string(parseText([]byte(s)).bytes()); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}

func TestAddressCannotCarryOptions(t *testing.T) {
	e, _ := setup(t)
	for _, bad := range []string{"%h\n  ProxyCommand x", "%h x", "-%h"} {
		if _, err := e.NewHost(ctx, Entry{Name: "web01", Address: bad}, false); err == nil {
			t.Errorf("the address %q was accepted", bad)
		}
	}
}
