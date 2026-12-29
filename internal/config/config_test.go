package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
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

func TestMigrate(t *testing.T) {
	path := file(t, "")
	old := filepath.Join(filepath.Dir(path), "config.toml")
	write := func(text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(old, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(path); err != nil {
		t.Fatal("without an old file:", err)
	}
	write("language = \"\"\"de\"\"\"\n")
	if err := Migrate(path); err == nil {
		t.Error("want an error for what is not the same in YAML")
	}
	if _, err := os.Stat(old); err != nil {
		t.Error("the old file must stay:", err)
	}
	write("# Mine\nlanguage = \"de\" # why\nnerd_font = true\nansible_inventory = 'a = b'\nsuggested_tags = [\n  \"ENV::prod\",\n  \"SVC:web\",\n]\n")
	if err := Migrate(path); err != nil {
		t.Fatal(err)
	}
	want := Config{Language: "de", NerdFont: true, AnsibleInventory: "a = b", SuggestedTags: []string{"ENV::prod", "SVC:web"}}
	if got, err := Load(path); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	if text, _ := os.ReadFile(path); !strings.HasPrefix(string(text), "# Mine\nlanguage: \"de\" # why\n") {
		t.Errorf("comments are gone: %s", text)
	}
	if _, err := os.Stat(old + ".old"); err != nil {
		t.Error(err)
	}
	write("language = \"en\"\n") // must not replace the new file
	if err := Migrate(path); err != nil {
		t.Fatal(err)
	}
	if got, _ := Load(path); got.Language != "de" {
		t.Errorf("replaced by %+v", got)
	}
}

func TestTeamLists(t *testing.T) {
	infra := TeamList{Name: "infra", Git: "https://git.example.com/infra.git"}
	db := TeamList{Name: "db", Git: "git@git.example.com:db.git", Path: "ssh/hosts.yaml"}
	win := TeamList{Name: "win", File: `C:\Users\me\it's: #1.yaml`}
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
		for _, l := range []TeamList{infra, db, win} {
			if err := AddTeamList(path, l); err != nil {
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
		if want := slices.Concat(had.TeamLists, []TeamList{infra, db, win}); err != nil || !reflect.DeepEqual(got.TeamLists, want) {
			t.Errorf("%q: %+v, %v", before, got.TeamLists, err)
		}
		if got.Language != had.Language || got.Theme != had.Theme {
			t.Errorf("%q: other settings have changed: %+v", before, got)
		}
		for _, name := range []string{"db", "infra", "win"} {
			if err := RemoveTeamList(path, name); err != nil {
				t.Errorf("%q: remove %s: %v", before, name, err)
			}
		}
		text, _ := os.ReadFile(path)
		if len(had.TeamLists) > 0 && string(text) != before {
			t.Errorf("%q became %q", before, text)
		}
		if got, err := Load(path); err != nil || !reflect.DeepEqual(got, had) {
			t.Errorf("%q: afterwards %+v, %v", before, got, err)
		}
	}
	got, err := Load(file(t, "lists:\n- {name: a, file: x}\n- {name: A, file: y}\n- {name: b}\n- {name: c, git: 'http://x/y'}\n"))
	if err == nil || len(got.TeamLists) != 1 {
		t.Errorf("%+v, %v", got.TeamLists, err)
	}
}

func TestFormats(t *testing.T) {
	got, err := Load(file(t, "date_format: \"%d.%m.%y\"\ntime_format: \"%d\"\nlanguage: de\n"))
	if err == nil || !strings.Contains(err.Error(), "time_format") || got.DateFormat != "%d.%m.%y" || got.TimeFormat != "" || got.Language != "de" {
		t.Errorf("%+v, %v", got, err)
	}
}
