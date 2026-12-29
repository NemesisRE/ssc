package i18n

import (
	"encoding/json"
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
func languages(t *testing.T) map[string]map[string]text {
	t.Helper()
	files, err := locales.ReadDir("locales")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]text{}
	for _, f := range files {
		lang := strings.TrimSuffix(f.Name(), ".json")
		if out[lang] = load(lang); len(out[lang]) == 0 {
			t.Errorf("%s is empty or not valid", f.Name())
		}
	}
	return out
}

// eachFile calls visit for every node of the code that is not a test.
func eachFile(t *testing.T, visit func(path string, n ast.Node) bool) {
	t.Helper()
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "sshtest") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool { return n == nil || visit(filepath.ToSlash(path), n) })
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func literal(t *testing.T, e ast.Expr) (string, bool) {
	t.Helper()
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return "", false
		}
		text, err := strconv.Unquote(x.Value)
		if err != nil {
			t.Error(err)
		}
		return text, true
	case *ast.BinaryExpr: // a long text in several parts
		a, ok := literal(t, x.X)
		b, also := literal(t, x.Y)
		return a + b, ok && also
	}
	return "", false
}

// texts are the arguments of a call that are translated.
func textArgs(call *ast.CallExpr) []ast.Expr {
	name := ""
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		if p, ok := f.X.(*ast.Ident); ok && p.Name == "i18n" {
			name = f.Sel.Name
		}
	case *ast.Ident: // in this package
		name = f.Name
	}
	switch {
	case (name == "T" || name == "Tf" || name == "Error") && len(call.Args) > 0:
		return call.Args[:1]
	case name == "Count" && len(call.Args) > 2:
		return call.Args[1:3]
	}
	return nil
}

// TestEveryTextIsTranslated finds all texts in the code that are for people.
func TestEveryTextIsTranslated(t *testing.T) {
	used := map[string]bool{english: true}
	eachFile(t, func(_ string, n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			for _, arg := range textArgs(call) {
				if text, ok := literal(t, arg); ok {
					used[text] = true
				}
			}
		}
		return true
	})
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

// TestNoFixedErrors expects that errors are texts, too: people read them.
func TestNoFixedErrors(t *testing.T) {
	word := regexp.MustCompile(`[a-z]{3}`)
	eachFile(t, func(path string, n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		f, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		p, ok := f.X.(*ast.Ident)
		if !ok || p.Name+"."+f.Sel.Name != "errors.New" && p.Name+"."+f.Sel.Name != "fmt.Errorf" {
			return true
		}
		if text, ok := literal(t, call.Args[0]); ok && word.MatchString(text) && text != "seen" { // that one stays inside
			t.Errorf("%s: %q needs i18n.Error or i18n.Tf", path, text)
		}
		return true
	})
}

func TestSamePlaceholders(t *testing.T) {
	verb := regexp.MustCompile(`%[a-z]`)
	for lang, texts := range languages(t) {
		for en, text := range texts {
			all := []string{text.all}
			for _, form := range text.forms {
				all = append(all, form)
			}
			for _, s := range all {
				if a, b := verb.FindAllString(en, -1), verb.FindAllString(s, -1); !slices.Equal(a, b) {
					t.Errorf("%s: %q has %v, its translation has %v", lang, en, a, b)
				}
			}
		}
	}
}

func TestCount(t *testing.T) {
	t.Cleanup(func() { SetLanguage("en") })
	count := func(n int) string { return Count(n, "%d host created", "%d hosts created", n) }
	for lang, want := range map[string][3]string{
		"en": {"0 hosts created", "1 host created", "2 hosts created"},
		"de": {"0 Hosts angelegt", "1 Host angelegt", "2 Hosts angelegt"},
	} {
		SetLanguage(lang)
		if got := [3]string{count(0), count(1), count(2)}; got != want {
			t.Errorf("%s: %q", lang, got)
		}
	}
	// A language with more forms.
	var many text
	if err := json.Unmarshal([]byte(`{"one": "%d узел", "few": "%d узла", "many": "%d узлов", "other": "%d узла"}`), &many); err != nil {
		t.Fatal(err)
	}
	current = language{code: "ru", texts: map[string]text{"%d hosts created": many}}
	for n, want := range map[int]string{1: "1 узел", 21: "21 узел", 3: "3 узла", 5: "5 узлов", 11: "11 узлов"} {
		if got := count(n); got != want {
			t.Errorf("ru: %q, want %q", got, want)
		}
	}
}

func TestSystem(t *testing.T) {
	t.Cleanup(func() { SetLanguage("en") })
	const message = "Nothing was changed. open /etc/x: permission denied"
	SetLanguage("en")
	if got := System(message); got != message {
		t.Errorf("en: %q", got)
	}
	SetLanguage("de")
	for in, want := range map[string]string{
		message:                                "Nothing was changed. /etc/x: keine Berechtigung",
		"open /nix: no such file or directory": "/nix: Datei oder Ordner gibt es nicht",
		"dial tcp 192.0.2.1:22: connection refused":                      "dial tcp 192.0.2.1:22: Verbindung abgelehnt",
		`open C:\Users\me\x: The system cannot find the file specified.`: `C:\Users\me\x: Datei oder Ordner gibt es nicht`,
		`rename C:\a C:\b: Access is denied.`:                            `C:\a C:\b: keine Berechtigung`,
		"me@host: Permission denied (publickey).":                        "me@host: Permission denied (publickey).",
	} {
		if got := System(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
	if err := error(Error("no answer")); err.Error() != "keine Antwort" {
		t.Errorf("got %q", err)
	}
}

func TestPseudo(t *testing.T) {
	Pseudo(true)
	defer Pseudo(false)
	if got := Tf("%d of %q", 1, "a") + Count(2, "%d a", "%d b", 2); got != `1 ｏｆ "a"2 ｂ` {
		t.Errorf("got %q", got)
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
