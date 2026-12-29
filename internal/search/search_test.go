package search

import (
	"strings"
	"testing"
)

func TestSearchFor(t *testing.T) {
	const names = "k8s-app-worker-prod-10\nk8s-app-worker-prod-10.example.com"
	row := Row{Text: names + "\nbastion\n~/.ssh/config.d/10-own.conf\nENV::prod\na=b\n2001:db8::7", Fields: map[string]string{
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
		s, got := New(query, []string{"host", "tag", "jump"}), ""
		switch {
		case s.Finds(row):
			got = "found"
		case s.CanGuess() && s.Guesses(row):
			got = "guessed"
		}
		if got != want {
			t.Errorf("%q: %q instead of %q", query, got, want)
		}
	}
	key := Row{Text: "gate", Hash: "SHA256:k8sWebX4"}
	for query, want := range map[string]bool{"web": false, "webx4": false, "8swebx": true, "host=8swebx": false} {
		if got := New(query, []string{"host"}).Finds(key); got != want {
			t.Errorf("%q finds the hash: %v", query, got)
		}
	}
	if s := New("wp", nil); s.CanGuess() {
		t.Error("two letters are too few to guess")
	}
	if startsOf(strings.Repeat("a", 60)+"b", strings.Repeat("a-", 200)) { // must not take forever
		t.Error("no b there")
	}
}
