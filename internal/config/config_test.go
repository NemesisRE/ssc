package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func file(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ssc", "config.yaml")
	if text == "" {
		return path
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoad(t *testing.T) {
	for _, c := range []struct {
		text, lang string
		bad        bool
	}{
		{"", "", false},
		{"# nothing\n", "", false},
		{"language: 'de'", "de", false},
		{"language: \"en\"\n", "en", false},
		{"language: de\ntheme: plain\n", "de", false},
		{"language: xx\n", "", true},
		{"language: de_AT\n", "de_AT", false},
		{"language: de\nsessions_in: screen\n", "de", true},
		{"language: de\nsessions_layout: tiled\n", "de", true},
		{"language: de\nsessions_in: windows-terminal\n", "de", false},
		{"language = \"de\"\n", "", true},
		{"language: de\ncolour: en\n", "de", true},
		{"language: de\nnerd_font: 7\n", "de", true},
		{"language: de\n---\nlanguage: en\n", "de", true},
	} {
		got, err := Load(file(t, c.text))
		if got.Language != c.lang || (err != nil) != c.bad {
			t.Errorf("Load(%q) = %q, %v", c.text, got.Language, err)
		}
	}
}

func TestSet(t *testing.T) {
	for _, c := range []struct{ before, after string }{
		{"", comments["language"] + "language: de\n"},
		{"# mine\nlanguage: 'en' # why\n\ntheme: plain\n", "# mine\nlanguage: de # why\n\ntheme: plain\n"},
		{"language: en\r\ntheme: plain\r\n", "language: de\r\ntheme: plain\r\n"},
		{"language: # todo\n", "language: de # todo\n"},
		{"language:\n", "language: de\n"},
		{"language: \"\"", "language: de"},
		{"# mine\ntable:\n  language: 1", "# mine\ntable:\n  language: 1\n" + comments["language"] + "language: de\n"},
	} {
		path := file(t, c.before)
		if err := Set(path, "language", "de"); err != nil {
			t.Errorf("%q: %v", c.before, err)
		}
		if got, _ := os.ReadFile(path); string(got) != c.after {
			t.Errorf("%q became %q", c.before, got)
		}
	}
	for _, text := range []string{"language: [\n", "{language: en}\n", "language: |\n  en\n"} {
		path := file(t, text)
		if err := Set(path, "language", "de"); err == nil {
			t.Errorf("%q: want an error", text)
		}
		if got, _ := os.ReadFile(path); string(got) != text {
			t.Errorf("%q was changed to %q", text, got)
		}
	}
}

func TestLook(t *testing.T) {
	path := file(t, "")
	for _, s := range []struct {
		key   string
		value any
	}{{"theme", "p10k"}, {"color_theme", "nord"}, {"nerd_font", false}, {"nerd_font", true}} {
		if err := Set(path, s.key, s.value); err != nil {
			t.Fatal(err)
		}
	}
	want := Config{Theme: "p10k", ColorTheme: "nord", NerdFont: true}
	if got, err := Load(path); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	// What is right still counts, next to a mistake.
	got, err := Load(file(t, "theme: p10\ncolor_theme: nord\n"))
	if err == nil || got.Theme != "" || got.ColorTheme != "nord" {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestSuggestedTags(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
		bad  bool
	}{
		{"", nil, false},
		{"suggested_tags: []", []string{}, false},
		{"suggested_tags: [\"ENV::prod\", \"important\"]", []string{"ENV::prod", "important"}, false},
		{"suggested_tags: [\"ENV::\", \"SVC:web\"]", []string{"SVC:web"}, true},
	} {
		got, err := Load(file(t, c.text))
		if !reflect.DeepEqual(got.SuggestedTags, c.want) || (err != nil) != c.bad {
			t.Errorf("%q: %q, %v", c.text, got.SuggestedTags, err)
		}
	}
}

func TestProductionTags(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
		bad  bool
	}{
		{"", []string{"ENV::prod"}, false},
		{"production_tags: []", []string{}, false}, // turned off
		{"production_tags: [critical, \"ENV::\"]", []string{"critical"}, true},
	} {
		got, err := Load(file(t, c.text))
		if !reflect.DeepEqual(got.Production(), c.want) || (err != nil) != c.bad {
			t.Errorf("%q: %q, %v", c.text, got.Production(), err)
		}
	}
}

func TestSetText(t *testing.T) {
	for _, value := range []string{"", "yes", "1", `C:\Users\me\hosts`, "~/a b/#c", "it's: \"x\"", "*"} {
		path := file(t, "")
		for range 2 { // new, then in place of the first one
			if err := Set(path, "ansible_inventory", value); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := Load(path); err != nil || got.AnsibleInventory != value {
			t.Errorf("%q became %q, %v", value, got.AnsibleInventory, err)
		}
	}
}

func TestLists(t *testing.T) {
	infra := List{Name: "infra", Git: "https://git.example.com/infra.git"}
	db := List{Name: "db", Git: "git@git.example.com:db.git", Path: "ssh/hosts.yaml"}
	win := List{Name: "win", File: `C:\Users\me\it's: #1.yaml`}
	for _, before := range []string{
		"",
		"language: de",
		"lists:\n",
		"lists: []\n# end\n",
		"# Mine\nlists:\n# first\n- name: old\n  file: ~/old.yaml # here\n\n# colours\ntheme: plain\n",
		"# Mine\nlanguage: de # why\nlists:\n# first\n- name: old\n  file: ~/old.yaml # here\n\n# colours\ntheme: plain\n",
		"lists:\n    - name: old\n      file: old.yaml\n",
	} {
		path := file(t, before)
		had, _ := Load(path)
		for _, l := range []List{infra, db, win} {
			if err := AddList(path, l); err != nil {
				if before == "lists: []\n# end\n" {
					break // has to be changed by hand
				}
				t.Fatalf("%q: %v", before, err)
			}
		}
		if before == "lists: []\n# end\n" {
			if got, _ := os.ReadFile(path); string(got) != before {
				t.Errorf("changed to %q", got)
			}
			continue
		}
		got, err := Load(path)
		if want := slices.Concat(had.Lists, []List{infra, db, win}); err != nil || !reflect.DeepEqual(got.Lists, want) {
			t.Errorf("%q: %+v, %v", before, got.Lists, err)
		}
		if got.Language != had.Language || got.Theme != had.Theme {
			t.Errorf("%q: other settings have changed: %+v", before, got)
		}
		for _, name := range []string{"db", "infra", "win"} {
			if err := RemoveList(path, name); err != nil {
				t.Errorf("%q: remove %s: %v", before, name, err)
			}
		}
		text, _ := os.ReadFile(path)
		if len(had.Lists) > 0 && string(text) != before {
			t.Errorf("%q became %q", before, text)
		}
		if got, err := Load(path); err != nil || !reflect.DeepEqual(got, had) {
			t.Errorf("%q: afterwards %+v, %v", before, got, err)
		}
	}
	got, err := Load(file(t, "lists:\n- {name: a, file: x}\n- {name: A, file: y}\n- {name: b}\n- {name: c, git: 'http://x/y'}\n"))
	if err == nil || len(got.Lists) != 1 {
		t.Errorf("%+v, %v", got.Lists, err)
	}
}

func TestFormats(t *testing.T) {
	got, err := Load(file(t, "date_format: \"%d.%m.%y\"\ntime_format: \"%d\"\nlanguage: de\n"))
	if err == nil || !strings.Contains(err.Error(), "time_format") || got.DateFormat != "%d.%m.%y" || got.TimeFormat != "" || got.Language != "de" {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestSnippetTimeout(t *testing.T) {
	for _, c := range []struct {
		text string
		want time.Duration
		bad  bool
	}{
		{"", time.Minute, false},
		{"snippet_timeout: 300\n", 5 * time.Minute, false},
		{"snippet_timeout: 86400\n", 24 * time.Hour, false},
		{"snippet_timeout: 86401\n", time.Minute, true},
		{"snippet_timeout: -1\n", time.Minute, true},
	} {
		got, err := Load(file(t, c.text))
		if got.SnippetTimeout() != c.want || (err != nil) != c.bad {
			t.Errorf("Load(%q) = %v, %v", c.text, got.SnippetTimeout(), err)
		}
	}
}

func TestKeepResults(t *testing.T) {
	for _, c := range []struct {
		text string
		want int
		bad  bool
	}{
		{"", 7, false},
		{"keep_results: 0\n", 0, false},
		{"keep_results: 365\n", 365, false},
		{"keep_results: 366\n", 7, true},
		{"keep_results: -1\n", 7, true},
	} {
		got, err := Load(file(t, c.text))
		if got.KeepResults() != c.want || (err != nil) != c.bad {
			t.Errorf("Load(%q) = %v, %v", c.text, got.KeepResults(), err)
		}
	}
}
