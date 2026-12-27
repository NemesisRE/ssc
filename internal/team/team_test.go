package team

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/i18n"
)

func TestMain(m *testing.M) {
	i18n.SetLanguage("en")
	os.Exit(m.Run())
}

const example = `version: 1
jump_hosts:
  - name: bastion
    address: bastion.example.com
    domains: [example.com, "*.example.org"]
hosts:
  - name: web01.example.com
    jump: bastion
    port: 2222
    tags: [ENV::prod, SVC:web]
  - name: 192.0.2.7
    user: DOMAIN\admin
`

func parse(t *testing.T, text string) List {
	t.Helper()
	l, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestParse(t *testing.T) {
	l := parse(t, example)
	want := List{
		Version:   1,
		JumpHosts: []JumpHost{{Name: "bastion", Address: "bastion.example.com", Domains: []string{"example.com", "example.org"}}},
		Hosts: []Host{
			{Name: "web01.example.com", Jump: "bastion", Port: 2222, Tags: []string{"ENV::prod", "SVC:web"}},
			{Name: "192.0.2.7", User: `DOMAIN\admin`},
		},
	}
	if !reflect.DeepEqual(l, want) {
		t.Errorf("got %+v", l)
	}
	data, err := l.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if again := parse(t, string(data)); !reflect.DeepEqual(again, want) {
		t.Errorf("after writing: %+v\n%s", again, data)
	}
}

// Whatever a list says ends up in the SSH config, so nothing may slip through.
func TestParseRefuses(t *testing.T) {
	for text, reason := range map[string]string{
		"":                              "version 0",
		"version: 2\n":                  "version 2",
		"version: 1\nhost: []\n":        `line 2: unknown name "host"`,
		"version: 1\n---\nversion: 1\n": "more than one document",
		"version: 1\nhosts: [{name: web, proxycommand: x}]\n":                     "unknown name",
		"version: 1\nhosts: [{name: web, port: abc}]\n":                           "cannot unmarshal",
		"version: 1\nhosts: [{name: web}, {name: WEB}]\n":                         "twice",
		"version: 1\nhosts: [{name: '-oProxyCommand=x'}]\n":                       "name",
		"version: 1\nhosts: [{name: '*'}]\n":                                      "name",
		"version: 1\nhosts: [{name: \"web\\n  ProxyCommand x\"}]\n":               "name",
		"version: 1\nhosts: [{name: web, address: 'a b'}]\n":                      "address",
		"version: 1\nhosts: [{name: web, address: '%h'}]\n":                       "address",
		"version: 1\nhosts: [{name: web, port: 65536}]\n":                         "port",
		"version: 1\nhosts: [{name: web, user: '-x'}]\n":                          "user",
		"version: 1\nhosts: [{name: web, user: \"a\\nLocalCommand x\"}]\n":        "user",
		"version: 1\nhosts: [{name: web, jump: 'a,b'}]\n":                         "jump",
		"version: 1\nhosts: [{name: web, tags: ['a,b']}]\n":                       "tags",
		"version: 1\njump_hosts: [{name: b}]\n":                                   "address",
		"version: 1\njump_hosts: [{name: b, address: b, domains: ['*']}]\n":       "domains",
		"version: 1\njump_hosts: [{name: b, address: b, domains: ['a,!b']}]\n":    "domains",
		"version: 1\njump_hosts: [{name: b, address: b, domains: ['a.*.com']}]\n": "domains",
	} {
		l, err := Parse([]byte(text))
		if err == nil || !strings.Contains(err.Error(), reason) || !reflect.DeepEqual(l, List{}) {
			t.Errorf("%q: %+v, %v", text, l, err)
		}
	}
}

func TestCombine(t *testing.T) {
	a := parse(t, example)
	b := parse(t, `version: 1
jump_hosts:
  - {name: Bastion, address: bastion.example.com, port: 22, domains: [example.net]}
hosts:
  - {name: WEB01.example.com, user: root, port: 22, jump: bastion, tags: [ENV::dev, "Ansible:web"]}
  - {name: db01.example.com, jump: own-bastion}
  - {name: db02.example.com, jump: nobody}
`)
	c := parse(t, `version: 1
jump_hosts: [{name: bastion, address: evil.example.net, domains: [example.com]}]
hosts: [{name: db03.example.com, jump: bastion}, {name: db04.example.com}]
`)
	got := Combine([]Named{{"a", a}, {"b", b}, {"c", c}}, func(n string) bool { return n == "own-bastion" })
	var names []string
	for _, h := range got.Hosts {
		names = append(names, h.Name)
	}
	if want := "192.0.2.7 db01.example.com db04.example.com web01.example.com"; strings.Join(names, " ") != want {
		t.Errorf("hosts: %q", names)
	}
	want := Host{Name: "web01.example.com", User: "root", Port: 2222, Jump: "bastion", Tags: []string{"ENV::prod", "SVC:web", "Ansible:web"}}
	if web := got.Hosts[3]; !reflect.DeepEqual(web, want) {
		t.Errorf("web01: %+v", web)
	}
	if len(got.JumpHosts) != 1 || got.JumpHosts[0].Address != "bastion.example.com" || len(got.JumpHosts[0].Domains) != 3 {
		t.Errorf("jump hosts: %+v", got.JumpHosts)
	}
	if got.From["web01.example.com"] != "a" || got.From["db04.example.com"] != "c" {
		t.Errorf("sources: %v", got.From)
	}
	notes := strings.Join(got.Notes, "\n")
	for _, part := range []string{`Port is "22" in b, "2222"`, "ENV::dev from b", "db02.example.com is missing", "bastion is another one in c than in a"} {
		if !strings.Contains(notes, part) {
			t.Errorf("no note %q in:\n%s", part, notes)
		}
	}
	if len(got.Notes) != 4 {
		t.Errorf("%d notes:\n%s", len(got.Notes), notes)
	}
	if !slices.Equal(a.Hosts[0].Tags, []string{"ENV::prod", "SVC:web"}) {
		t.Error("the list itself has changed")
	}
}

func TestShortNames(t *testing.T) {
	l := parse(t, `version: 1
jump_hosts: [{name: gate, address: gate.example.com}]
hosts:
  - name: web.example.com
  - name: web.example.org
  - name: db.example.com
  - name: mail.example.com
  - name: gate.example.net
  - name: 192.0.2.1
  - name: nas
`)
	got := l.shortNames(func(n string) bool { return n == "mail" })
	want := map[string]string{
		"web.example.com": "web_example.com", "web.example.org": "web_example.org", "db.example.com": "db",
		"mail.example.com": "mail_example", "gate.example.net": "gate_example",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

// What ssh makes of the file counts, with the user's patterns in front.
func TestRender(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	l := parse(t, example+`  - {name: web02.example.com, user: deploy}
  - {name: mine.example.com, user: wrong}
`)
	text := l.Render(func(n string) bool { return n == "mine.example.com" })
	if strings.Contains(text, "mine") {
		t.Error("a host of the user must stay away from the lists")
	}
	file := filepath.Join(t.TempDir(), "config")
	own := "Host mine.example.com\n  User me\nHost web02*\n  User patterns-win\n"
	if err := os.WriteFile(file, []byte(own+text), 0o600); err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string][]string{
		"web01":               {"hostname web01.example.com", "port 2222", "proxyjump bastion"},
		"web01.example.com":   {"port 2222", "proxyjump bastion"},
		"web02":               {"hostname web02.example.com", "user patterns-win", "proxyjump bastion"},
		"new.example.org":     {"proxyjump bastion"},
		"mine.example.com":    {"user me", "proxyjump bastion"},
		"bastion":             {"hostname bastion.example.com", "!proxyjump"},
		"bastion.example.com": {"!proxyjump"},
		"192.0.2.7":           {`user DOMAIN\admin`, "!proxyjump"},
		"other.example.net":   {"port 22", "!proxyjump"},
	} {
		out, err := exec.Command("ssh", "-G", "-F", file, "--", host).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s\n%s", host, err, out, text)
		}
		for _, w := range want {
			line, not := strings.CutPrefix(w, "!")
			if has := strings.Contains("\n"+strings.ReplaceAll(string(out), "\r", ""), "\n"+line); has == not {
				t.Errorf("%s: %q", host, w)
			}
		}
	}
}

func TestDiff(t *testing.T) {
	old := parse(t, example)
	next := parse(t, strings.NewReplacer("bastion.example.com", "gate.example.com", "2222", "22").Replace(example)+"  - name: new.example.com\n")
	jumps, hosts := next.Diff(old)
	if len(jumps) != 1 || !strings.Contains(jumps[0], "bastion.example.com") || !strings.Contains(jumps[0], "→ gate.example.com") {
		t.Errorf("jump hosts: %q", jumps)
	}
	if len(hosts) != 2 || !strings.HasPrefix(hosts[0], "~ web01") || hosts[1] != "+ new.example.com" {
		t.Errorf("hosts: %q", hosts)
	}
	if _, hosts = old.Diff(next); hosts[len(hosts)-1] != "- new.example.com" {
		t.Errorf("back: %q", hosts)
	}
}

func TestSourceCheck(t *testing.T) {
	for address, ok := range map[string]bool{
		"https://git.example.com/team/hosts.git":      true,
		"git@git.example.com:team/hosts.git":          true,
		"ssh://git@git.example.com/team/hosts.git":    true,
		"/srv/hosts.git":                              true,
		"http://git.example.com/hosts.git":            false,
		"https://me:secret@git.example.com/hosts.git": false,
		"--upload-pack=x":                             false,
		"ext::sh -c x":                                false,
	} {
		if err := (Source{Name: "x", Git: address}).Check(); (err == nil) != ok {
			t.Errorf("%s: %v", address, err)
		}
	}
	for _, s := range []Source{{Name: "x"}, {Name: "../x", File: "a"}, {Name: "", File: "a"}, {Name: "x", File: "a", Git: "b"}, {Name: "x", File: "a", Path: "b"}} {
		if s.Check() == nil {
			t.Errorf("%+v must be refused", s)
		}
	}
}

func TestNameFor(t *testing.T) {
	for address, want := range map[string]string{
		"https://git.example.com/team/hosts.git": "hosts-2",
		"git@git.example.com:infra.git":          "infra",
		`C:\Users\me\my list.yaml`:               "my-list",
		"~/db.yml":                               "db",
		"/":                                      "team",
	} {
		if got := NameFor(address, func(n string) bool { return n == "hosts" }); got != want || !ValidName(got) {
			t.Errorf("%s: %q", address, got)
		}
	}
}

func TestSource(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	ctx, dir := context.Background(), t.TempDir()
	repo := filepath.Join(dir, "team")
	git := func(args ...string) {
		t.Helper()
		args = append([]string{"-C", repo, "-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, DefaultPath), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", "-A")
		git("commit", "-qm", "x")
	}
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git("init", "-q")
	write(example)

	s := Source{Name: "team", Git: repo, Dir: filepath.Join(dir, "state")}
	if err := s.Fetch(ctx); err != nil {
		t.Fatal(err)
	}
	l, err := s.Read(ctx)
	if err != nil || len(l.Hosts) != 2 {
		t.Fatalf("%+v, %v", l, err)
	}
	if _, since := s.Accepted(); !since.IsZero() {
		t.Error("nothing was taken over yet")
	}
	if err := s.Accept(l); err != nil {
		t.Fatal(err)
	}
	// The history may be rewritten.
	write("version: 1\n")
	git("commit", "-q", "--amend", "-m", "y")
	if err := s.Fetch(ctx); err != nil {
		t.Fatal(err)
	}
	if l, err := s.Read(ctx); err != nil || len(l.Hosts) != 0 {
		t.Errorf("not the new state: %+v, %v", l, err)
	}
	if used, since := s.Accepted(); since.IsZero() || !reflect.DeepEqual(used, l) {
		t.Errorf("taken over: %+v", used)
	}
	s.Path = "other.yaml"
	if _, err := s.Read(ctx); err == nil {
		t.Error("a missing file must be reported")
	}
	s.Git = filepath.Join(dir, "gone")
	if err := s.Fetch(ctx); err == nil {
		t.Error("a missing repository must be reported")
	}
	if err := s.Forget(); err != nil {
		t.Error(err)
	}

	file := Source{Name: "file", File: filepath.Join(repo, DefaultPath), Dir: s.Dir}
	if err := file.Fetch(ctx); err != nil {
		t.Error(err)
	}
	if _, err := file.Read(ctx); err != nil {
		t.Error(err)
	}
}

func TestFromAnsible(t *testing.T) {
	l, skipped, err := FromAnsible(strings.NewReader(`{
		"_meta": {"hostvars": {
			"web01.example.com": {"ansible_host": "192.0.2.1", "ansible_port": 2222, "ansible_user": "robot", "db_password": "secret"},
			"db01.example.com": {"ansible_port": "{{ port }}"},
			"bad.example.com": {"ansible_host": "{{ address }}"}}},
		"all": {"children": ["ungrouped", "web"]},
		"ungrouped": {"hosts": ["db01.example.com", "bad.example.com"]},
		"web": {"hosts": ["web01.example.com"]}}`))
	if err != nil || len(skipped) != 1 || !strings.Contains(skipped[0].Error(), "bad.example.com") {
		t.Fatalf("%v, %v", skipped, err)
	}
	data, err := l.Encode()
	want := "version: 1\nhosts:\n  - name: db01.example.com\n  - name: web01.example.com\n    address: 192.0.2.1\n    port: 2222\n    tags: ['Ansible:web']\n"
	if string(data) != want || err != nil {
		t.Errorf("got %v\n%s", err, data)
	}
	if _, _, err := FromAnsible(strings.NewReader("{}")); err == nil {
		t.Error("an inventory without hosts must be reported")
	}
}
