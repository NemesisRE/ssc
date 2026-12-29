package team

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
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
		"version: 1\nhosts: [{name: web, port: abc}]\n":                           "does not fit here",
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
	got := Combine([]Named{{Name: "a", List: a}, {Name: "b", List: b}, {Name: "c", List: c}}, func(n string) bool { return n == "own-bastion" })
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
	mine := func(n string) bool { return n == "mine.example.com" }
	text := Combine([]Named{{Name: "infra", List: l}}, mine).Render("infra", mine)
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

// Every list has a file of its own, and ssh still finds what the lists say together.
func TestRenderSeveral(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	first := parse(t, `version: 1
jump_hosts: [{name: gate, address: gate.example.com, domains: [example.com]}]
hosts:
  - {name: web01.example.com}
  - {name: shop.example.org}
`)
	second := parse(t, `version: 1
jump_hosts: [{name: inner, address: inner.example.net}]
hosts:
  - {name: db01.example.com, jump: inner}
  - {name: db02.example.com}
  - {name: mine.example.com, jump: inner}
  - {name: web01.example.com, port: 2222}
  - {name: shop.example.net}
`)
	own := func(n string) bool { return n == "mine.example.com" }
	all := Combine([]Named{{Name: "first", List: first}, {Name: "second", List: second}, {Name: "empty", List: List{}}}, own)
	one, two := all.Render("first", own), all.Render("second", own)
	if strings.Contains(one, "Host db01") || strings.Contains(two, "Host web01") || !strings.HasPrefix(two, "# Created by ssc from the shared list second.") {
		t.Errorf("hosts in the wrong file:\n%s\n%s", one, two)
	}
	if got := all.Render("empty", own); got != "" {
		t.Errorf("a file for nothing: %q", got)
	}
	file := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(file, []byte(one+two), 0o600); err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]string{
		"db01":             "proxyjump inner", // not the domain of the first list
		"db02":             "proxyjump gate",
		"web01":            "port 2222",
		"mine.example.com": "proxyjump gate",
		"shop_example.org": "hostname shop.example.org", // short names look at all lists
		"shop_example.net": "hostname shop.example.net",
	} {
		out, err := exec.Command("ssh", "-G", "-F", file, "--", host).CombinedOutput()
		if err != nil || !strings.Contains("\n"+string(out), "\n"+want) {
			t.Errorf("%s: no %q, %v\n%s", host, want, err, one+two)
		}
	}
}

func TestDiff(t *testing.T) {
	old := parse(t, example)
	next := parse(t, strings.NewReplacer("bastion.example.com", "gate.example.com", "2222", "22").Replace(example)+"  - name: new.example.com\n")
	change := next.Diff(old)
	jumps, hosts := change.Jumps, change.Hosts
	if len(jumps) != 1 || !strings.Contains(jumps[0], "bastion.example.com") || !strings.Contains(jumps[0], "→ gate.example.com") {
		t.Errorf("jump hosts: %q", jumps)
	}
	if len(hosts) != 2 || !strings.HasPrefix(hosts[0], "~ web01") || hosts[1] != "+ new.example.com" {
		t.Errorf("hosts: %q", hosts)
	}
	if hosts = old.Diff(next).Hosts; hosts[len(hosts)-1] != "- new.example.com" {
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
	if err := s.Forget(false); err != nil {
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

func TestChange(t *testing.T) {
	const list = "version: 1\nhosts:\n- name: a # first\n  # why\n  port: 22 # odd\n- name: b\n\n# end\n"
	a, b := Host{Name: "a", Port: 22}, Host{Name: "b"}
	for _, c := range []struct {
		change Change
		want   string
	}{
		{Change{New: &Host{Name: "c", Tags: []string{"x"}}}, strings.Replace(list, "- name: b\n", "- name: b\n- name: c\n  tags: [x]\n", 1)},
		{Change{Old: &a, New: &Host{Name: "a", Port: 23, User: "u"}}, strings.Replace(list, "22 # odd\n", "23 # odd\n  user: u\n", 1)},
		{Change{Old: &a}, "version: 1\nhosts:\n- name: b\n\n# end\n"},
		{Change{Old: &b}, strings.Replace(list, "- name: b\n", "", 1)},
		{Change{Old: &b, New: &b, Jump: &JumpHost{Name: "j", Address: "j.example.com"}}, list + "jump_hosts:\n  - name: j\n    address: j.example.com\n"},
	} {
		got, err := c.change.Apply([]byte(list))
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n%s", c.change.Title(), err, got)
		}
	}
	for text, c := range map[string]Change{
		list:            {New: &a},               // twice
		list + "x: 1\n": {New: &Host{Name: "c"}}, // not valid before
		"version: 1\nhosts: [{name: a, port: 22}]\n": {Old: &a},                        // by hand
		"version: 1\nhosts:\n- name: b\n":            {Old: &a},                        // gone
		"version: 1\nhosts:\n- name: a\n":            {Old: &a, New: &Host{Name: "a"}}, // changed by somebody else
		"version: 1\n":                               {New: &Host{Name: "-x"}},
	} {
		if got, err := c.Apply([]byte(text)); err == nil {
			t.Errorf("%q: want an error, got\n%s", text, got)
		}
	}
}

func TestPublish(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "T", "GIT_AUTHOR_EMAIL": "t@example.com", "GIT_COMMITTER_NAME": "T", "GIT_COMMITTER_EMAIL": "t@example.com",
	} {
		t.Setenv(k, v)
	}
	ctx, dir := context.Background(), t.TempDir()
	repo, work := filepath.Join(dir, "team.git"), filepath.Join(dir, "work")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "--bare", "-b", "trunk", repo)
	git("clone", "-q", repo, work)
	git("-C", work, "checkout", "-q", "-B", "trunk")
	if err := os.MkdirAll(filepath.Join(work, "ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"ssh/list.yaml": "version: 1\n", "README": "keep me\n"} {
		if err := os.WriteFile(filepath.Join(work, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("-C", work, "add", "-A")
	git("-C", work, "-c", "commit.gpgsign=false", "commit", "-qm", "Start")
	git("-C", work, "push", "-q", "origin", "trunk")

	s := Source{Name: "team", Git: repo, Path: "ssh/list.yaml", Dir: filepath.Join(dir, "state")}
	var out strings.Builder
	publish := func(c Change, branch string) error { return s.Publish(ctx, c, branch, nil, &out, &out) }
	if err := publish(Change{New: &Host{Name: "a.example.com"}}, ""); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if l, err := s.Read(ctx); err != nil || len(l.Hosts) != 1 {
		t.Errorf("own state: %+v, %v", l, err)
	}
	if err := publish(Change{New: &Host{Name: "b.example.com"}}, "ssc/b"); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	show := func(ref string) string { return git("--git-dir="+repo, "show", ref+":ssh/list.yaml") }
	if text := show("trunk"); !strings.Contains(text, "a.example.com") || strings.Contains(text, "b.example.com") {
		t.Errorf("trunk: %s", text)
	}
	if text := show("ssc/b"); !strings.Contains(text, "a.example.com") || !strings.Contains(text, "b.example.com") {
		t.Errorf("branch: %s", text)
	}
	if text := git("--git-dir="+repo, "show", "trunk:README"); text != "keep me" {
		t.Errorf("other files: %s", text)
	}
	if text := git("--git-dir="+repo, "log", "--format=%s", "trunk"); text != "Add a.example.com\nStart" {
		t.Errorf("history: %s", text)
	}
	if err := publish(Change{Old: &Host{Name: "a.example.com", Port: 7}}, ""); err == nil {
		t.Error("an entry that is different by now must be reported")
	}
	// A protected branch.
	hook := filepath.Join(repo, "hooks", "update")
	if err := os.MkdirAll(filepath.Dir(hook), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := publish(Change{New: &Host{Name: "c.example.com"}}, ""); err == nil || !strings.Contains(err.Error(), "branch of its own") {
		t.Errorf("a refused push: %v", err)
	}
	if l, _ := s.Read(ctx); len(l.Hosts) != 1 {
		t.Error("a refused change must not count")
	}
}

func TestPublishNewList(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "team.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", repo).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	sources := []Source{ // an empty repository, then one without the second file
		{Name: "a", Git: repo, Dir: filepath.Join(dir, "a")},
		{Name: "b", Git: repo, Path: "other/hosts.yaml", Dir: filepath.Join(dir, "b")},
		{Name: "c", File: filepath.Join(dir, "new.yaml"), Dir: filepath.Join(dir, "c")},
	}
	for _, s := range sources {
		if err := s.Fetch(t.Context()); err != nil {
			t.Fatalf("%s: %v", s.Name, err)
		}
		if _, err := s.Read(t.Context()); !isMissing(err) {
			t.Fatalf("%s: got %v, want a missing file", s.Name, err)
		}
		var out strings.Builder
		if err := s.Publish(t.Context(), Change{New: &Host{Name: "web01.example.com"}}, "", nil, &out, &out); err != nil {
			t.Fatalf("%s: %v\n%s", s.Name, err, out.String())
		}
		if l, err := s.Read(t.Context()); err != nil || len(l.Hosts) != 1 {
			t.Errorf("%s: %+v, %v", s.Name, l, err)
		}
	}
}

func isMissing(err error) bool {
	var gone *MissingError
	return errors.As(err, &gone)
}

func TestDraft(t *testing.T) {
	text := "# Ours\nversion: 1\njump_hosts:\n  - name: gate # old name\n    address: gate.example.com\nhosts:\n  # first\n  - name: web01.example.com\n    jump: gate\n  - name: web02.example.com\n"
	base := parse(t, text)
	d := Draft{Base: base}
	gate, renamed := base.JumpHosts[0], JumpHost{Name: "bastion", Address: "gate.example.com", Domains: []string{"example.com"}}
	if err := d.Add(JumpChange{Old: &gate}); err == nil {
		t.Error("a jump host in use must stay")
	}
	for _, e := range []Edit{
		JumpChange{Old: &gate, New: &renamed},
		JumpChange{New: &JumpHost{Name: "second", Address: "192.0.2.9"}},
		Change{Old: &base.Hosts[1]},
		Change{New: &Host{Name: "web03.example.com", Jump: "second"}},
	} {
		if err := d.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Add(Change{New: &Host{Name: "WEB01.example.com"}}); err == nil || len(d.Edits) != 4 {
		t.Error("a change that does not work must not stay in the draft")
	}
	got, err := d.Apply([]byte(text))
	want := "# Ours\nversion: 1\njump_hosts:\n  - name: bastion # old name\n    address: gate.example.com\n    domains: [example.com]\n  - name: second\n    address: 192.0.2.9\nhosts:\n  # first\n  - name: web01.example.com\n    jump: bastion\n  - name: web03.example.com\n    jump: second\n"
	if err != nil || string(got) != want {
		t.Errorf("error %v, list:\n%s", err, got)
	}
	if title := d.Title(); !strings.HasPrefix(title, "Change 4 entries\n\n- Change jump host gate\n") || Slug(title) != "change-4-entries" {
		t.Errorf("title %q", title)
	}
	if _, err := d.Apply([]byte(strings.Replace(text, "web02.example.com", "web02.example.com\n    port: 7", 1))); err == nil {
		t.Error("a change of somebody else must be reported")
	}
	// The last jump host takes the key with it.
	none, err := JumpChange{Old: &JumpHost{Name: "gate", Address: "192.0.2.1"}}.Apply([]byte("version: 1\njump_hosts:\n  - name: gate\n    address: 192.0.2.1\nhosts:\n  - name: a\n"))
	if err != nil || string(none) != "version: 1\nhosts:\n  - name: a\n" {
		t.Errorf("error %v, list:\n%s", err, none)
	}
}

// remoteSource is a list "on another computer": a stand-in for ssh runs the
// command here, like the shell over there.
func remoteSource(t *testing.T, shell string) (s Source, file string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	path, err := exec.LookPath(shell)
	if err != nil {
		t.Skip("needs " + shell)
	}
	dir := t.TempDir()
	program := filepath.Join(dir, "ssh")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nfor a; do :; done\necho Welcome\nexec "+path+" -c \"$a\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(dir, "it's $(x) hosts.yaml")
	return Source{Name: "a", SSH: "gate", Path: file, Dir: filepath.Join(dir, "state"), Resolver: sshconfig.Resolver{SSH: program}}, file
}

func TestPublishRemote(t *testing.T) {
	for _, shell := range []string{"sh", "bash", "zsh", "fish", "tcsh", "csh"} {
		t.Run(shell, func(t *testing.T) {
			s, file := remoteSource(t, shell)
			publish := func(e Edit) error { return s.Publish(t.Context(), e, "", nil, nil, io.Discard) }
			read := func(name string) string { data, _ := os.ReadFile(name); return string(data) }
			add := func(name string) Edit { return Change{New: &Host{Name: name}} }
			if err := publish(add("a.example.com")); err != nil { // creates it
				t.Fatal(err)
			}
			first := "version: 1\nhosts:\n  - name: a.example.com\n"
			if got := read(file); got != first {
				t.Fatalf("file:\n%s", got)
			}
			if err := os.Chmod(file, 0o664); err != nil {
				t.Fatal(err)
			}
			if err := publish(add("b.example.com")); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o664 {
				t.Errorf("the mode must stay: %v, %v", info.Mode(), err)
			}
			if got := read(file + ".bak"); got != first {
				t.Errorf("backup:\n%s", got)
			}
			if l, err := s.Read(t.Context()); err != nil || len(l.Hosts) != 2 {
				t.Errorf("own state: %+v, %v", l, err)
			}
			before := read(file)
			if err := publish(add("a.example.com")); err == nil || !strings.Contains(err.Error(), "listed twice") {
				t.Errorf("a wrong change: %v", err)
			}
			if left, _ := filepath.Glob(file + ".lock*"); len(left) > 0 {
				t.Fatalf("the lock must be gone: %v", left)
			}
			if err := os.WriteFile(file+".lock", nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := publish(add("c.example.com")); err == nil || !strings.Contains(err.Error(), "right now") {
				t.Errorf("a locked list: %v", err)
			}
			_ = os.Remove(file + ".lock")
			if err := publish(during{add("c.example.com"), func() { _ = os.WriteFile(file, []byte("version: 1\n"), 0o600) }}); err == nil || !strings.Contains(err.Error(), "Somebody else") {
				t.Errorf("a change by somebody without ssc: %v", err)
			}
			if got := read(file); got != "version: 1\n" || before == got {
				t.Errorf("their change must stay:\n%s", got)
			}
		})
	}
}

// during does something between reading and saving.
type during struct {
	Edit
	do func()
}

func (d during) Apply(data []byte) ([]byte, error) { d.do(); return d.Edit.Apply(data) }

func TestPublishRemoteTogether(t *testing.T) {
	s, file := remoteSource(t, "sh")
	const people = 8
	var wg sync.WaitGroup
	var saved atomic.Int32
	for i := range people {
		wg.Go(func() {
			mine := s
			mine.Dir = filepath.Join(s.Dir, strconv.Itoa(i))
			for range 200 {
				err := mine.Publish(t.Context(), Change{New: &Host{Name: fmt.Sprintf("web%d.example.com", i)}}, "", nil, nil, io.Discard)
				if err == nil {
					saved.Add(1)
					return
				}
				if !strings.Contains(err.Error(), "right now") {
					t.Error(err)
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
	wg.Wait()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if l := parse(t, string(data)); saved.Load() != people || len(l.Hosts) != people {
		t.Errorf("%d saved, %d in the list", saved.Load(), len(l.Hosts))
	}
}

func TestPublishRemoteBroken(t *testing.T) {
	s, file := remoteSource(t, "sh")
	if err := os.WriteFile(file, []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The connection ends in the middle of the new text.
	cmd := exec.Command("sh", "-c", saveScript, "ssc", file)
	cmd.Stdin = strings.NewReader("version: 1\nhosts:\n")
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != exitIncomplete {
		t.Errorf("got %v", err)
	}
	if data, _ := os.ReadFile(file); string(data) != "version: 1\n" {
		t.Errorf("file:\n%s", data)
	}
	s.Path = filepath.Join(filepath.Dir(file), "nothing", "hosts.yaml")
	if err := s.Publish(t.Context(), Change{New: &Host{Name: "a"}}, "", nil, nil, io.Discard); err == nil || !strings.Contains(err.Error(), "may not write") {
		t.Errorf("no folder: %v", err)
	}
	if err := s.Fetch(t.Context()); !isMissing(err) {
		t.Errorf("got %v, want a missing file", err)
	}
}

func TestAdditions(t *testing.T) {
	a := Additions{
		JumpHosts: []JumpHost{{Name: "gate", Address: "gate.example.com"}, {Name: "new", Address: "new.example.com"}},
		Hosts:     []Host{{Name: "a.example.com", Jump: "gate"}, {Name: "b.example.com", Jump: "new"}, {Name: "192.0.2.7"}},
	}
	if a.Title() != "Add 3 hosts" || Slug(a.Title()) != "add-3-hosts" {
		t.Errorf("title %q", a.Title())
	}
	// Somebody else was faster with one host and one jump host.
	got, err := a.Apply([]byte("version: 1\njump_hosts:\n  - {name: gate, address: other.example.com} # keep\nhosts:\n  - name: A.example.com\n"))
	want := "version: 1\njump_hosts:\n  - {name: gate, address: other.example.com} # keep\n  - name: new\n    address: new.example.com\nhosts:\n  - name: A.example.com\n  - name: b.example.com\n    jump: new\n  - name: 192.0.2.7\n"
	if err != nil || string(got) != want {
		t.Errorf("error %v, list:\n%s", err, got)
	}
	if _, err := a.Apply(got); err == nil {
		t.Error("nothing to add must be an error")
	}
}

func TestRemote(t *testing.T) {
	for address, want := range map[string]string{
		"bastion:/srv/hosts.yaml":        "bastion /srv/hosts.yaml",
		"me@bastion:lists/hosts.yml":     "me@bastion lists/hosts.yml",
		`C:\lists\hosts.yaml`:            "",
		"C:/lists/hosts.yaml":            "",
		"./a:b/hosts.yaml":               "",
		"/srv/hosts.yaml":                "",
		"git@example.com:team/hosts.git": "",
		"ssh://git@example.com/x.yaml":   "",
	} {
		host, path, ok := SplitRemote(address)
		if got := strings.TrimSpace(host + " " + path); got != want || ok != (want != "") {
			t.Errorf("%s: %q, want %q", address, got, want)
		}
	}
	for _, s := range []Source{
		{Name: "a", SSH: "-oProxyCommand=x", Path: "/x"},
		{Name: "a", SSH: "a b", Path: "/x"},
		{Name: "a", SSH: "gate"},
		{Name: "a", SSH: "gate", Path: "/x\ny"},
		{Name: "a", SSH: "gate", Path: "/x", File: "y"},
	} {
		if s.Check() == nil {
			t.Errorf("%+v must be refused", s)
		}
	}
	s := Source{Name: "a", SSH: "gate", Path: "~/it's $(x).yaml", Dir: t.TempDir()}
	cmd, out, err := s.RemoteCommand(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(cmd.Args[len(cmd.Args)-3:], "|"), `--|gate|test -e 'it'\''s $(x).yaml' || exit 44; cat -- 'it'\''s $(x).yaml'`; got != want {
		t.Errorf("command %s, want %s", got, want)
	}
	if _, err := out.Write(make([]byte, maxFile+1)); err == nil {
		t.Error("a list without end must stop")
	}
}

func TestAliases(t *testing.T) {
	a := parse(t, `version: 1
jump_hosts: [{name: gate, address: gate.example.com}]
hosts:
  - {name: web01.example.com, aliases: [web01, shop, 192.0.2.7], jump: gate}
  - {name: web02.example.com, aliases: [x]}
`)
	b := parse(t, `version: 1
hosts:
  - {name: web01.example.com, aliases: [shop, store]}
  - {name: db.example.com, aliases: [x, gate.example.com, web02.example.com, db_only]}
`)
	got := Combine([]Named{{Name: "a", List: a}, {Name: "b", List: b}}, func(string) bool { return false })
	var all []string
	for _, h := range got.Hosts {
		all = append(all, strings.Join(h.Aliases, ","))
	}
	if want := "db_only web01,shop,192.0.2.7,store x"; strings.Join(all, " ") != want {
		t.Errorf("aliases %q", all)
	}
	if len(got.Notes) != 3 {
		t.Errorf("notes %q", got.Notes)
	}
	text := got.Render("a", func(n string) bool { return n == "store" })
	for _, want := range []string{
		"Host web01 web01.example.com shop 192.0.2.7\n", "Match final originalhost web01,web01.example.com,shop,192.0.2.7\n  ProxyJump gate\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	for _, bad := range []string{"{name: a, aliases: [b]}, {name: B}", "{name: a, aliases: [a]}", "{name: a, aliases: ['*']}", `{name: a, aliases: ["b\n  ProxyCommand x"]}`} {
		if _, err := Parse([]byte("version: 1\nhosts: [" + bad + "]\n")); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
	old := Host{Name: "web02.example.com", Aliases: []string{"x"}}
	list := "version: 1\nhosts:\n  - name: web02.example.com # two\n    aliases: [x]\n"
	for want, now := range map[string][]string{"    aliases: [x, z]\n": {"x", "z"}, "": nil} {
		data, err := Change{Old: &old, New: &Host{Name: old.Name, Aliases: now}}.Apply([]byte(list))
		if err != nil || string(data) != strings.Replace(list, "    aliases: [x]\n", want, 1) {
			t.Errorf("%v\n%s", err, data)
		}
	}
}
