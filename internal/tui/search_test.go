package tui

import (
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestSearchFor(t *testing.T) {
	const row = "ct-app-worker-prod-10\nct-app-worker-prod-10.example.com\nbastion\n~/.ssh/config.d/10-own.conf"
	for query, want := range map[string]string{ // found, guessed or nothing
		"":                    "found",
		"worker":              "found",
		"WORKER bastion":      "found",
		"worker web":          "",
		"ct*worker":           "found",
		"ct*worker-prod-?0":   "found",
		"worker*ct":           "",
		"prod-10*bastion":     "", // not across columns
		"ct*worker gate":      "",
		"*":                   "found",
		"ctwor":               "guessed",
		"cawp10":              "guessed",
		"ctwor basti":         "guessed",
		"ctorker":             "", // no word starts with orker
		"worct":               "",
		"confown":             "", // only in the path
		`/^ct-.*-\d+$`:        "found",
		`/CT-app`:             "found",
		`/worker\.`:           "",
		`/prod-10\nct`:        "",
		"/":                   "found",
		"/(worker|master)-pr": "found",
		"/(worker":            "",
		"worker.prod":         "", // a dot is a dot
	} {
		s, got := newSearch(query), ""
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
	if s := newSearch("wp"); s.canGuess() {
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
	m.survey.Hosts = []sshconfig.Host{{Name: "ct-worker-2"}, {Name: "ct-worker-10"}, {Name: "ctw-1"}}
	m.survey.Settings = make([]sshconfig.Settings, 3)
	m.repeats = make([]bool, 3)
	for query, want := range map[string]string{
		"ctw":       "ctw-1",
		"ctwo":      "ct-worker-2 ct-worker-10",
		"ct*worker": "ct-worker-2 ct-worker-10",
		`/r-\d$`:    "ct-worker-2",
	} {
		if m.query = query; names() != want {
			t.Errorf("%q finds %q instead of %q", query, names(), want)
		}
	}
	m.query = "/ct("
	if s := screen(m); !strings.Contains(s, "expression not complete") || m.rowCount() != 0 {
		t.Errorf("%d rows\n%s", m.rowCount(), s)
	}
}
