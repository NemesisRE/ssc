package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// languages returns the texts of every translation.
func languages(t *testing.T) map[string]map[string]string {
	t.Helper()
	files, err := locales.ReadDir("locales")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]string{}
	for _, f := range files {
		lang := strings.TrimSuffix(f.Name(), ".json")
		if out[lang] = load(lang); len(out[lang]) == 0 {
			t.Errorf("%s is empty or not valid", f.Name())
		}
	}
	return out
}

// TestEveryTextIsTranslated finds all literals passed to T and Tf in the code.
func TestEveryTextIsTranslated(t *testing.T) {
	used := map[string]bool{Usage: true, english: true}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "T" && sel.Sel.Name != "Tf") {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok {
				return true
			}
			text, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Error(err)
			}
			used[text] = true
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for lang, texts := range languages(t) {
		for text := range used {
			if _, ok := texts[text]; !ok {
				t.Errorf("%s: no translation for %q", lang, text)
			}
		}
		for text := range texts {
			if !used[text] {
				t.Errorf("%s: unused translation %q", lang, text)
			}
		}
	}
}

func TestSamePlaceholders(t *testing.T) {
	verb := regexp.MustCompile(`%[a-z]`)
	for lang, texts := range languages(t) {
		for en, text := range texts {
			if a, b := verb.FindAllString(en, -1), verb.FindAllString(text, -1); !slices.Equal(a, b) {
				t.Errorf("%s: %q has %v, its translation has %v", lang, en, a, b)
			}
		}
	}
}

func TestCode(t *testing.T) {
	for lang, want := range map[string]string{"de_DE.UTF-8": "de", "de-AT": "de", "DE": "de", "C": "c", "C.UTF-8": "c", "": ""} {
		if got := code(lang); got != want {
			t.Errorf("code(%q) = %q, want %q", lang, got, want)
		}
	}
	if load("en_US.UTF-8") != nil || load("../de") != nil {
		t.Error("English and unknown languages have no file")
	}
}

func TestUse(t *testing.T) {
	t.Cleanup(func() { SetLanguage("en") })
	for _, c := range []struct{ env, system, setting, want string }{
		{"", "de_DE.UTF-8", "", "Deutsch"},
		{"", "de_DE.UTF-8", "en", "English"},
		{"", "en_US.UTF-8", "de", "Deutsch"},
		{"en", "de_DE.UTF-8", "de", "English"},
	} {
		t.Setenv("SSC_LANG", c.env)
		t.Setenv("LC_ALL", c.system)
		if Use(c.setting); T(english) != c.want {
			t.Errorf("%+v: got %s", c, T(english))
		}
	}
	if Name("de") != "Deutsch" || Name("en") != "English" || !Supported("de") || Supported("xx") {
		t.Error("wrong list of languages")
	}
}
