package tui

import (
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestSearchFor(t *testing.T) {
	const names = "k8s-app-worker-prod-10\nk8s-app-worker-prod-10.example.com"
	row := found{text: names + "\nbastion\n~/.ssh/config.d/10-own.conf\nENV::prod\na=b\n2001:db8::7", fields: map[string]string{
		"host": names, "tag": "ENV::prod\nSVC:shop", "jump": "gate",
	}}
	for query, want := range map[string]string{ // found, guessed or nothing
		"":                    "found",
		"worker":              "found",
		"WORKER bastion":      "found",
		"worker web":          "",
		"k8s*worker":          "found",
		"k8s*worker-prod-?0":  "found",
		"worker*k8s":          "",
		"prod-10*bastion":     "", // not across columns
		"k8s*worker gate":     "",
		"*":                   "found",
		"k8swor":              "guessed",
		"kawp10":              "guessed",
		"k8swor basti":        "guessed",
		"k8sorker":            "", // no word starts with orker
		"work8s":              "",
		"confown":             "", // only in the path
		`/^k8s-.*-\d+$`:       "found",
		`/K8S-app`:            "found",
		`/worker\.`:           "",
		`/prod-10\nk8s`:       "",
		"/":                   "found",
		"/(worker|master)-pr": "found",
		"/(worker":            "",
		"worker.prod":         "", // a dot is a dot

		"tag=prod":                   "found",
		"TAG=env::PROD host=k8s*-10": "found",
		"tag=prod host=web":          "",
		"tag=k8s":                    "",
		"jump=gate worker":           "found",
		"gate":                       "",
		"tag=":                       "found", // not complete yet
		"tag=/^svc:s":                "found",
		"tag=/^shop":                 "",
		"tag=/(":                     "",
		"host=k8swor":                "guessed",
		"env::prod":                  "found",
		"2001:db8::7":                "found",
		"a=b":                        "found",
		"b=a":                        "",
		"colour=red":                 "",
	} {
		s, got := newSearch(query, []string{"host", "tag", "jump"}), ""
		switch {
		case s.finds(row):
			got = "found"
		case s.canGuess() && s.guesses(row):
			got = "guessed"
		}
		if got != want {
			t.Errorf("%q: %q instead of %q", query, got, want)
		}
	}
	if s := newSearch("wp", nil); s.canGuess() {
		t.Error("two letters are too few to guess")
	}
	if startsOf(strings.Repeat("a", 60)+"b", strings.Repeat("a-", 200)) { // must not take forever
		t.Error("no b there")
	}
}

// Guessing only starts when nothing else fits, and never where a search removes all it found.
func TestSearchGuessesLast(t *testing.T) {
	m := start(t, 130, 30)
	names := func() string {
		var out []string
		for _, i := range m.visible(tabHosts) {
			out = append(out, m.survey.Hosts[i].Name)
		}
		return strings.Join(out, " ")
	}
	m.survey.Hosts = []sshconfig.Host{{Name: "k8s-worker-2"}, {Name: "k8s-worker-10"}, {Name: "k8sw-1"}}
	m.survey.Settings = make([]sshconfig.Settings, 3)
	m.repeats = make([]bool, 3)
	for query, want := range map[string]string{
		"k8sw":       "k8sw-1",
		"k8swo":      "k8s-worker-2 k8s-worker-10",
		"k8s*worker": "k8s-worker-2 k8s-worker-10",
		`/r-\d$`:     "k8s-worker-2",
	} {
		if m.query = query; names() != want {
			t.Errorf("%q finds %q instead of %q", query, names(), want)
		}
	}
	m.query = "/k8s("
	if s := screen(m); !strings.Contains(s, "expression not complete") || m.rowCount() != 0 {
		t.Errorf("%d rows\n%s", m.rowCount(), s)
	}
}

// Searching for a jump host finds itself, not everything behind it.
func TestSearchColumns(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	for _, tab := range []tab{tabHosts, tabBastions, tabTunnels, tabPatterns, tabKeys, tabMessages, tabShared, tabTeam, tabImport} {
		for name, at := range searchFields(tab) {
			if at >= len(m.header(tab)) {
				t.Errorf("%s= has no column in %s", name, m.tabTitles()[tab].name)
			}
		}
	}
	jump := ""
	for _, s := range m.survey.Settings {
		if v := jumpValue(s); v != noJump {
			jump = v
		}
	}
	count := func(query string) int { m.query = query; return m.rowCount() }
	if n, behind := count(jump), count("jump="+jump); jump == "" || n != 1 || behind == 0 {
		t.Errorf("%q finds %d hosts, with jump= %d", jump, n, behind)
	}
	if all, direct := count(""), count("jump=none"); direct == 0 || direct == all {
		t.Errorf("%d of %d are direct", direct, all)
	}
	host := m.survey.Hosts[0].Names()
	if err := m.tags.Set(host, []string{"ENV::prod", "SVC:shop"}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"tag=prod", "tag=ENV::prod", "tag=shop tag=prod", "tag=/^svc:"} {
		if count(q) != 1 {
			t.Errorf("%q finds %d", q, m.rowCount())
		}
	}
	if count("shop") != 0 || !strings.Contains(screen(m), "tag=") {
		t.Errorf("a tag needs its name:\n%s", screen(m))
	}
	if count("port=22") == 0 {
		t.Error("no port")
	}
}
