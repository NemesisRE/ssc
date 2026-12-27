package config

import (
	"os"
	"path/filepath"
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

func TestSetLanguage(t *testing.T) {
	for _, c := range []struct{ before, after string }{
		{"", languageComment + "language = \"de\"\n"},
		{"# mine\nlanguage = 'en' # why\n", "# mine\nlanguage = \"de\" # why\n"},
		{"# mine\n[table]\nx = 1\n", languageComment + "language = \"de\"\n# mine\n[table]\nx = 1\n"},
	} {
		path := file(t, c.before)
		if err := SetLanguage(path, "de"); err != nil {
			t.Errorf("%q: %v", c.before, err)
		}
		if got, _ := os.ReadFile(path); string(got) != c.after {
			t.Errorf("%q became %q", c.before, got)
		}
	}
	for _, text := range []string{"language = \n", "[other]\nlanguage = \"en\"\n"} {
		path := file(t, text)
		if err := SetLanguage(path, "de"); err == nil {
			t.Errorf("%q: want an error", text)
		}
		if got, _ := os.ReadFile(path); string(got) != text {
			t.Errorf("%q was changed to %q", text, got)
		}
	}
}
