package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/config"
)

func wizardModel(t *testing.T) (*model, string) {
	t.Helper()
	m, dir := realConfig(t, "Include @DIR@/config.d/*\n", `Host gate gate.example.com
  HostName gate.example.com
Host web01 web01.example.com
  HostName web01.example.com
  ProxyJump gate
Host db01 db01.example.com
  HostName db01.example.com
`)
	m.settings, m.lists.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "lists")
	return m, dir
}

func title(m *model) string {
	switch {
	case m.menu != nil:
		return m.menu.title
	case m.form != nil:
		return m.form.title
	}
	return ""
}

func wantTitle(t *testing.T, m *model, part string) {
	t.Helper()
	if !strings.Contains(title(m), part) {
		t.Fatalf("no %q, status %q, screen:\n%s", part, m.status, screen(m))
	}
}

func TestWizardCreatesList(t *testing.T) {
	m, _ := wizardModel(t)
	file := filepath.Join(t.TempDir(), "shared", "team.yaml")
	toLists(m)
	typed(m, "n")
	wantTitle(t, m, "step 1 of 5")
	typed(m, "down", "enter")
	wantTitle(t, m, "step 2 of 5")
	typed(m, "down", "down", "enter")
	wantTitle(t, m, "step 3 of 5")
	typed(m, "enter")
	if m.form == nil || !m.form.failed {
		t.Fatal("the address is missing")
	}
	typed(m, file, "enter")
	wantTitle(t, m, "ssc cannot write there") // the folder is missing
	typed(m, "esc")
	wantTitle(t, m, "Address and access")
	if got := m.form.fields[0].value(); got != file {
		t.Fatalf("the address is gone: %q", got)
	}
	typed(m, "esc")
	wantTitle(t, m, "step 2 of 5")
	if err := os.Mkdir(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	typed(m, "enter", "enter")
	wantTitle(t, m, "Which hosts?")
	typed(m, "enter")
	wantTitle(t, m, "Select the hosts")
	if s := screen(m); !strings.Contains(s, "0 of 2 selected") {
		t.Fatalf("no choice of hosts:\n%s", s)
	}
	checkPlaces(t, m, nil)
	typed(m, "enter")
	if wantTitle(t, m, "Select the hosts"); !strings.Contains(m.status, "Nothing is selected") {
		t.Errorf("status %q", m.status)
	}
	// All keys are text while searching. Enter keeps what was found, and Esc clears it.
	typed(m, "s", "q", "a")
	if s := screen(m); !strings.Contains(s, "Search: qa") || !strings.Contains(s, "no host fits") {
		t.Errorf("the search:\n%s", s)
	}
	typed(m, "backspace", "backspace", "d", "b", "enter", "a")
	if s := screen(m); !strings.Contains(s, "■ db01") || strings.Contains(s, "web01.example.com  gate") {
		t.Errorf("only what was found:\n%s", s)
	}
	typed(m, "a", "esc")
	if s := screen(m); !strings.Contains(s, "0 of 2 selected") || !strings.Contains(s, "□ web01.example.com  gate") {
		t.Errorf("everything again:\n%s", s)
	}
	typed(m, "esc") // back to the question, and in again
	wantTitle(t, m, "Which hosts?")
	typed(m, "enter", "end", " ", "enter")
	wantTitle(t, m, "Create the list team?")
	if s := screen(m); !strings.Contains(s, "+ gate: gate.example.com") || !strings.Contains(s, "+ web01.example.com") || strings.Contains(s, "+ db01") {
		t.Fatalf("the overview:\n%s", s)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("nothing may be written before the last step")
	}
	if _, err := os.Stat(m.settings); err == nil {
		t.Fatal("the settings must not change before the last step")
	}
	typed(m, "down", "enter")
	if data, err := os.ReadFile(file); err != nil || !strings.Contains(string(data), "web01.example.com") {
		t.Fatalf("%s, %v", data, err)
	}
	wantTitle(t, m, "Use the new version of team?")
	if own, err := config.Load(m.settings); err != nil || len(own.Lists) != 1 || own.Lists[0].File != file {
		t.Errorf("settings: %+v, %v", own.Lists, err)
	}
	if m.wizard != nil {
		t.Error("the wizard is over")
	}

	// The same file cannot be included twice, and an empty list opens at once.
	typed(m, "esc")
	toLists(m)
	typed(m, "n", "enter", "down", "down", "enter")
	wantTitle(t, m, "Which folder?")
	typed(m, "enter", "team.yaml", "enter")
	if m.form == nil || !strings.Contains(m.form.err, "as team") {
		t.Errorf("used twice:\n%s", screen(m))
	}
	typed(m, "esc", "esc", "esc", "esc", "esc", "7", "n", "down", "enter", "down", "down", "enter", "enter", "empty.yaml", "enter", "down", "enter", "down", "enter")
	if m.tab != tabList || !strings.Contains(m.status, "List empty created") || m.lists.all[1].since.IsZero() {
		t.Errorf("status %q, screen:\n%s", m.status, screen(m))
	}
}

func TestWizardUsesFile(t *testing.T) {
	m, _ := wizardModel(t)
	file := filepath.Join(t.TempDir(), "ops.yaml")
	open := func() { t.Helper(); typed(m, "7", "n", "enter", "down", "down", "enter", file, "enter") }
	open()
	wantTitle(t, m, "There is no list yet")
	typed(m, "esc", "esc", "esc", "esc", "esc")
	if err := os.WriteFile(file, []byte("version: 1\nhosts: [{nme: x}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	open()
	wantTitle(t, m, "This is no valid list")
	typed(m, "esc")
	if err := os.WriteFile(file, []byte("version: 1\nhosts: [{name: new.example.com}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(m, "enter")
	wantTitle(t, m, "Use the list ops?")
	typed(m, "down", "enter")
	if !strings.Contains(m.status, "In use now: ops") || len(m.lists.all) != 1 || m.lists.all[0].next != nil {
		t.Fatalf("status %q", m.status)
	}
	if m.selectHost("new"); current(m) != "new" {
		t.Errorf("the host is missing:\n%s", screen(m))
	}
}

func TestJumpHostOfAnotherList(t *testing.T) {
	m, dir := wizardModel(t)
	write := func(name, text string) string {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	addList(t, m, write("infra.yaml", "version: 1\njump_hosts: [{name: inner, address: inner.example.com}]\n"))
	addList(t, m, write("shop.yaml", "version: 1\nhosts: [{name: shop.example.org, jump: inner}]\n"))
	toLists(m)
	typed(m, "down", "down", "down", "enter")
	if s := screen(m); !strings.Contains(s, "infra has the jump host inner, so take that over as well") {
		t.Errorf("nobody says which list is needed:\n%s", s)
	}
}

// listRepository creates a Git repository with some files.
func listRepository(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	repo := filepath.Join(dir, "gitlab")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", args, out)
		}
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	git("add", "-A")
	git("-c", "commit.gpgsign=false", "commit", "-qm", "x")
	return repo
}

func TestWizardRepository(t *testing.T) {
	m, dir := wizardModel(t)
	repo := listRepository(t, dir, map[string]string{
		"infra.yaml":     "version: 1\njump_hosts: [{name: inner, address: inner.example.com, domains: [example.net]}]\nhosts: [{name: ns1.example.net, jump: inner}]\n",
		"customer1.yaml": "version: 1\nhosts: [{name: shop.example.org, jump: inner}]\n",
		"customer2.yaml": "version: 1\nhosts: [{name: mail.example.org}]\n",
		"broken.yaml":    "version: 1\nhosts: [{nme: x}]\n",
	})

	toLists(m)
	typed(m, "n", "enter", "enter", repo, "enter")
	wantTitle(t, m, "Which lists?")
	if s := screen(m); !strings.Contains(s, "infra.yaml  (jump hosts: 1, hosts: 1, tunnels: 0, snippets: 0)") || !strings.Contains(s, `unknown name "nme"`) {
		t.Fatalf("the lists:\n%s", s)
	}
	checkPlaces(t, m, nil)
	typed(m, "enter")
	wantTitle(t, m, "Which lists") // nothing is selected
	typed(m, "home", " ", "down", " ", "enter")
	wantTitle(t, m, "Use these lists? customer1, customer2")
	if s := screen(m); !strings.Contains(s, "+ inner: inner.example.com (*.example.net), from infra.yaml") || strings.Contains(s, "ns1") {
		t.Fatalf("where the jump host comes from:\n%s", s)
	}
	typed(m, "esc")
	wantTitle(t, m, "Which lists")
	typed(m, "n")
	wantTitle(t, m, "Name of the list")
	typed(m, "esc")
	wantTitle(t, m, "Which lists")
	typed(m, "enter", "down", "enter")
	if len(m.lists.all) != 2 || !strings.Contains(m.status, "In use now: customer1, customer2") {
		t.Fatalf("status %q", m.status)
	}
	leaveLists(m)
	m.selectHost("shop")
	if i, _ := m.selected(); m.survey.Settings[i].ProxyJump != "inner" {
		t.Errorf("settings of shop: %+v", m.survey.Settings[i])
	}
	if copies, _ := os.ReadDir(filepath.Join(m.lists.dir, ".repositories")); len(copies) != 1 {
		t.Errorf("%d copies of one repository", len(copies))
	}

	// One fetch updates both.
	toLists(m)
	typed(m, "r")
	if !strings.Contains(m.status, "up to date") {
		t.Errorf("status %q", m.status)
	}

	// A new list in the same place. The jump host is there already.
	typed(m, "esc")
	toLists(m)
	typed(m, "n", "down", "enter", "enter")
	wantTitle(t, m, "Which repository?")
	if s := screen(m); m.menu.items[0].label != repo || strings.Count(s, "In use:") != 1 || !strings.Contains(s, "In use: customer1, customer2") || !strings.Contains(s, "Another repository") {
		t.Fatalf("the known repositories:\n%s", s)
	}
	checkPlaces(t, m, nil)
	typed(m, "end", "enter")
	if wantTitle(t, m, "Address and access"); m.form.fields[0].value() != "" {
		t.Errorf("another repository has another address: %q", m.form.fields[0].value())
	}
	typed(m, "esc")
	wantTitle(t, m, "Which repository?")
	typed(m, "esc")
	wantTitle(t, m, "step 2 of 5: Where")
	typed(m, "enter", "home", "enter") // the address is known, so the check starts at once
	wantTitle(t, m, "Name of the list")
	typed(m, "infra.yaml", "enter")
	if m.form == nil || !strings.Contains(m.form.err, "exists already") {
		t.Fatalf("screen:\n%s", screen(m))
	}
	typed(m, "ctrl+u", "mgmt.yaml", "enter", "down", "enter")
	wantTitle(t, m, "Create the list mgmt?")
	if s := screen(m); !strings.Contains(s, "Also add a pipeline for GitLab") || strings.Contains(s, "GitHub") || !strings.Contains(s, "for a review") {
		t.Fatalf("the overview:\n%s", s)
	}
	typed(m, "end", " ")
	if s := screen(m); !strings.Contains(s, "■ Also add a pipeline") || !strings.Contains(s, ".gitlab-ci.yml checks all lists") {
		t.Fatalf("the pipeline:\n%s", s)
	}
	typed(m, "esc")
	wantTitle(t, m, "Which hosts")
	typed(m, "esc")
	wantTitle(t, m, "Name of the list")
	typed(m, "esc")
	wantTitle(t, m, "Which repository?")

	// The same for a list that exists. Only the unused one can be selected.
	typed(m, "esc", "esc", "home", "enter", "enter", "home", "enter")
	wantTitle(t, m, "Which lists?")
	if s := screen(m); !strings.Contains(s, "customer1.yaml: in use already, as customer1") || !strings.Contains(s, "■ infra.yaml") {
		t.Fatalf("the lists:\n%s", s)
	}
	typed(m, "esc")
	wantTitle(t, m, "Which repository?")
}

func TestWizardKnownFolderOnHost(t *testing.T) {
	m, _ := wizardModel(t)
	for _, l := range []config.List{
		{Name: "infra", SSH: "gate", Path: "/srv/ssc/infra.yaml"},
		{Name: "mgmt", SSH: "gate", Path: "/srv/ssc/mgmt.yaml"},
		{Name: "home", SSH: "gate", Path: "home.yaml"},
	} {
		if err := config.AddList(m.settings, l); err != nil {
			t.Fatal(err)
		}
	}
	m.reloadLists()
	toLists(m)
	typed(m, "n", "enter", "down", "enter")
	wantTitle(t, m, "Which computer and folder?")
	if s := screen(m); strings.Count(s, "gate:/srv/ssc/") != 1 || !strings.Contains(s, "In use: infra, mgmt") {
		t.Fatalf("the known folders:\n%s", s)
	}
	typed(m, "enter", "enter")
	if m.form == nil || !m.form.failed {
		t.Fatalf("a folder is no list:\n%s", screen(m))
	}
	typed(m, "mgmt.yaml", "enter")
	if m.form == nil || !strings.Contains(m.form.err, "as mgmt") {
		t.Errorf("only the name of the file is needed:\n%s", screen(m))
	}
	typed(m, "esc", "end", "enter")
	if f := m.form; f == nil || f.cursor != 0 || f.fields[1].value() != "/srv/ssc/mgmt.yaml" {
		t.Errorf("what was entered stays:\n%s", screen(m))
	}
}

func TestShowHostsOfList(t *testing.T) {
	m, dir := wizardModel(t)
	write := func(name, text string) string {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	// web01 is also in the own config, and mail also in the first list.
	addList(t, m, write("infra.yaml", "version: 1\nhosts: [{name: mail.example.org}, {name: ns1.example.org}]\n"))
	toLists(m)
	typed(m, "down", "down", "enter", "down", "enter")
	shop := write("shop.yaml", "version: 1\nhosts: [{name: mail.example.org}, {name: web01.example.com}]\n")
	addList(t, m, shop)
	toLists(m)
	typed(m, "end", "enter") // not in use yet, so it comes first
	wantTitle(t, m, "Use the new version of shop?")
	typed(m, "down", "enter")

	m.setQuery("")
	m.show(tabHosts)
	toLists(m)
	typed(m, "end", "enter")
	if s := screen(m); m.tab != tabHosts || m.menu != nil || names(m) != "mail web01" || !strings.Contains(s, "List: shop") {
		t.Fatalf("hosts %q:\n%s", names(m), s)
	}
	toLists(m)
	typed(m, "home", "down", "down", "enter")
	if names(m) != "mail ns1" {
		t.Errorf("the other list: %q", names(m))
	}

	// With a new version, Enter still shows the hosts, and V what changes.
	write("shop.yaml", "version: 1\nhosts: [{name: mail.example.org}]\n")
	toLists(m)
	typed(m, "r")
	toLists(m)
	typed(m, "end", "enter")
	if names(m) != "mail web01" {
		t.Errorf("with a new version: %q", names(m))
	}
	toLists(m)
	typed(m, "end", "V")
	wantTitle(t, m, "Use the new version of shop?")
	typed(m, "esc", "esc", "7", "home", "down", "down", "V")
	if m.menu != nil || m.status != "The list infra is up to date." {
		t.Errorf("infra has no new version:\n%s", screen(m))
	}

	// The selection goes away with its list, and everything is visible again.
	typed(m, "D", "down", "enter")
	if m.lists.only.any() || !strings.Contains(names(m), "db01") {
		t.Errorf("only %v, hosts %q", m.lists.only, names(m))
	}
}

// A list can have nothing but snippets, from finding it in a repository to using it.
func TestOnlySnippets(t *testing.T) {
	m, dir := wizardModel(t)
	repo := listRepository(t, dir, map[string]string{
		"infra.yaml": "version: 1\nhosts: [{name: ns1.example.net}]\n",
		"ops.yaml":   "version: 1\nsnippets: [{name: kernel, command: uname -r}]\n",
	})
	toLists(m)
	typed(m, "n", "enter", "enter", repo, "enter")
	if s := screen(m); !strings.Contains(s, "ops.yaml  (jump hosts: 0, hosts: 0, tunnels: 0, snippets: 1)") {
		t.Fatalf("the list is not offered:\n%s", s)
	}
	typed(m, "end", " ", "enter")
	if s := screen(m); !strings.Contains(s, "│ uname -r") || strings.Contains(s, "Changed hosts") {
		t.Fatalf("preview:\n%s", s)
	}
	typed(m, "down", "enter")
	if len(m.lists.all) != 1 || m.lists.all[0].since.IsZero() || len(m.snippetRows()) != 1 {
		t.Fatalf("status %q, screen:\n%s", m.status, screen(m))
	}
	toLists(m)
	typed(m, "down", "down", "enter") // the hosts of a list, or else its snippets
	if m.tab != tabSnippets || m.rowCount() != 1 || !strings.Contains(screen(m), "kernel") {
		t.Fatalf("status %q, screen:\n%s", m.status, screen(m))
	}
	toLists(m)
	typed(m, "r")
	if !strings.Contains(m.status, "up to date") {
		t.Errorf("status %q", m.status)
	}
}

// Whoever takes the wrong way, to use or to create a list, can change it where that shows.
func TestWizardChangesTheWay(t *testing.T) {
	m, _ := wizardModel(t)
	file := filepath.Join(t.TempDir(), "ops.yaml")
	toLists(m)
	typed(m, "n", "enter", "down", "down", "enter", file, "enter")
	wantTitle(t, m, "There is no list yet")
	pickItem(t, m, "Create it")
	wantTitle(t, m, "Which hosts?")
	typed(m, "esc", "esc", "esc", "esc", "esc")
	if _, err := os.Stat(file); err == nil {
		t.Error("nobody has agreed to a new file")
	}

	if err := os.WriteFile(file, []byte("version: 1\nhosts: [{name: new.example.com}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	toLists(m)
	typed(m, "n", "down", "enter", "down", "down", "enter", file, "enter")
	wantTitle(t, m, "There is a list already")
	pickItem(t, m, "Use it")
	wantTitle(t, m, "Use the list ops?")
	typed(m, "esc", "esc", "esc", "esc", "esc")

	repository := listRepository(t, t.TempDir(), map[string]string{"README.md": "nothing yet"})
	toLists(m)
	typed(m, "n", "enter", "enter", repository, "enter")
	wantTitle(t, m, "The repository has no lists yet")
	pickItem(t, m, "Create a list in it")
	if s := screen(m); strings.Contains(s, "has no lists yet") || m.menu == nil && m.form == nil {
		t.Errorf("status %q, screen:\n%s", m.status, s)
	}
}
