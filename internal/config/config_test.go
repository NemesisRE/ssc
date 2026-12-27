package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func file(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ssc", "config.toml")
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
		{"language = 'de'", "de", false},
		{"language = \"en\"\n", "en", false},
		{"language = \"xx\"\n", "", true},
		{"language = de\n", "", true},
		{"language = \"de\"\ncolour = \"en\"\n", "de", true},
	} {
		got, err := Load(file(t, c.text))
		if got.Language != c.lang || (err != nil) != c.bad {
			t.Errorf("Load(%q) = %q, %v", c.text, got.Language, err)
		}
	}
}

func TestSet(t *testing.T) {
	for _, c := range []struct{ before, after string }{
		{"", comments["language"] + "language = \"de\"\n"},
		{"# mine\nlanguage = 'en' # why\n", "# mine\nlanguage = \"de\" # why\n"},
		{"# mine\n[table]\nx = 1\n", comments["language"] + "language = \"de\"\n# mine\n[table]\nx = 1\n"},
	} {
		path := file(t, c.before)
		if err := Set(path, "language", "de"); err != nil {
			t.Errorf("%q: %v", c.before, err)
		}
		if got, _ := os.ReadFile(path); string(got) != c.after {
			t.Errorf("%q became %q", c.before, got)
		}
	}
	for _, text := range []string{"language = \n", "[other]\nlanguage = \"en\"\n"} {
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
	got, err := Load(file(t, "theme = \"p10\"\ncolor_theme = \"nord\"\n"))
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
		{"suggested_tags = []", []string{}, false},
		{"suggested_tags = [\"ENV::prod\", \"important\"]", []string{"ENV::prod", "important"}, false},
		{"suggested_tags = [\"ENV::\", \"SVC:web\"]", []string{"SVC:web"}, true},
	} {
		got, err := Load(file(t, c.text))
		if !reflect.DeepEqual(got.SuggestedTags, c.want) || (err != nil) != c.bad {
			t.Errorf("%q: %q, %v", c.text, got.SuggestedTags, err)
		}
	}
}
