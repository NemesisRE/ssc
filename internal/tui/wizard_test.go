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
	m.settings, m.team.dir = filepath.Join(dir, "ssc.yaml"), filepath.Join(dir, "team")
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
	typed(m, "g", "n")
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
	if s := screen(m); m.tab != tabHosts || !strings.Contains(s, "0 of 2 selected") {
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
	if s := screen(m); !strings.Contains(s, "✓ db01") || strings.Contains(s, "web01.example.com  gate") {
		t.Errorf("only what was found:\n%s", s)
	}
	typed(m, "a", "esc")
	if s := screen(m); !strings.Contains(s, "0 of 2 selected") || !strings.Contains(s, "  web01.example.com  gate") {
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
	if own, err := config.Load(m.settings); err != nil || len(own.TeamLists) != 1 || own.TeamLists[0].File != file {
		t.Errorf("settings: %+v, %v", own.TeamLists, err)
	}
	if m.wizard != nil {
		t.Error("the wizard is over")
	}

	// The same file cannot be included twice, and an empty list opens at once.
	typed(m, "esc", "g", "n", "enter", "down", "down", "enter", file, "enter")
	if m.form == nil || !strings.Contains(m.form.err, "as team") {
		t.Errorf("used twice:\n%s", screen(m))
	}
	typed(m, "esc", "esc", "esc", "esc", "g", "n", "down", "enter", "down", "down", "enter", filepath.Join(filepath.Dir(file), "empty.yaml"), "enter", "down", "enter", "down", "enter")
	if m.tab != tabTeam || !strings.Contains(m.status, "List empty created") || m.team.lists[1].since.IsZero() {
		t.Errorf("status %q, screen:\n%s", m.status, screen(m))
	}
}

func TestWizardUsesFile(t *testing.T) {
	m, _ := wizardModel(t)
	file := filepath.Join(t.TempDir(), "ops.yaml")
	open := func() { t.Helper(); typed(m, "g", "n", "enter", "down", "down", "enter", file, "enter") }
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
	if !strings.Contains(m.status, "In use now: ops") || len(m.team.lists) != 1 || m.team.lists[0].next != nil {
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
	typed(m, "g", "down", "enter")
	if s := screen(m); !strings.Contains(s, "infra has the jump host inner, so take that over as well") {
		t.Errorf("nobody says which list is needed:\n%s", s)
	}
}

func TestWizardRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	m, dir := wizardModel(t)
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
	for name, text := range map[string]string{
		"infra.yaml":     "version: 1\njump_hosts: [{name: inner, address: inner.example.com, domains: [example.net]}]\nhosts: [{name: ns1.example.net, jump: inner}]\n",
		"customer1.yaml": "version: 1\nhosts: [{name: shop.example.org, jump: inner}]\n",
		"customer2.yaml": "version: 1\nhosts: [{name: mail.example.org}]\n",
		"broken.yaml":    "version: 1\nhosts: [{nme: x}]\n",
	} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	git("add", "-A")
	git("-c", "commit.gpgsign=false", "commit", "-qm", "x")

	typed(m, "g", "n", "enter", "enter", repo, "enter")
	wantTitle(t, m, "Which lists?")
	if s := screen(m); !strings.Contains(s, "infra.yaml  (1 jump hosts, 1 hosts)") || !strings.Contains(s, `unknown name "nme"`) {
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
	if len(m.team.lists) != 2 || !strings.Contains(m.status, "In use now: customer1, customer2") {
		t.Fatalf("status %q", m.status)
	}
	m.selectHost("shop")
	if i, _ := m.selected(); m.survey.Settings[i].ProxyJump != "inner" {
		t.Errorf("settings of shop: %+v", m.survey.Settings[i])
	}
	if copies, _ := os.ReadDir(filepath.Join(m.team.dir, ".repositories")); len(copies) != 1 {
		t.Errorf("%d copies of one repository", len(copies))
	}

	// One fetch updates both.
	typed(m, "g", "r")
	if !strings.Contains(m.status, "up to date") {
		t.Errorf("status %q", m.status)
	}

	// A new list in the same place. The jump host is there already.
	typed(m, "esc", "g", "n", "down", "enter", "enter", repo, "enter")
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
	if s := screen(m); !strings.Contains(s, "✓ Also add a pipeline") || !strings.Contains(s, ".gitlab-ci.yml checks all lists") {
		t.Fatalf("the pipeline:\n%s", s)
	}
	typed(m, "esc")
	wantTitle(t, m, "Which hosts")
	typed(m, "esc")
	wantTitle(t, m, "Name of the list")
	typed(m, "esc")
	wantTitle(t, m, "Address and access")
}
