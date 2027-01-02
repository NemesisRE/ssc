package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	xlanguage "golang.org/x/text/language"
)

const root = "../../.."

// TestTranslations checks every language: it has exactly the texts of the code, each one
// once and with a translation that fits.
func TestTranslations(t *testing.T) {
	texts, err := find(root)
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(root + "/internal/i18n/locales/*")
	if err != nil || len(files) == 0 {
		t.Fatal("no translations", err)
	}
	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			lang := strings.TrimSuffix(filepath.Base(path), ".json")
			if tag, err := xlanguage.Parse(lang); err != nil || tag.String() != lang {
				t.Errorf("the name has to be a language such as fr.json or pt-BR.json: %v, %v", tag, err)
			}
			problems := check(data, lang, texts)
			for i, p := range problems {
				if i == 20 {
					t.Errorf("and %d more", len(problems)-i)
					break
				}
				t.Error(p)
			}
		})
	}
}

// check returns what is wrong with the file of a language.
func check(data []byte, lang string, texts map[string]bool) []string {
	var entries map[string]any
	if err := json.Unmarshal(data, &entries); err != nil {
		return []string{err.Error()}
	}
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	needed := pluralForms(lang)
	for text, counts := range texts {
		switch got := entries[text].(type) {
		case nil:
			add("%q is missing, \"go run ./internal/i18n/translate %s\" adds it", text, lang)
		case string:
			if got == "" {
				add("%q has no translation", text)
			} else if a, b := arguments(text), arguments(got); !slices.Equal(a, b) {
				add("%q uses %v, its translation %v", text, a, b)
			}
			if counts && needed != nil {
				add("%q needs the forms %v", text, needed)
			}
		case map[string]any:
			if !counts {
				add("%q has forms, but does not depend on a number", text)
			}
			for _, form := range needed {
				if s, _ := got[form].(string); s == "" {
					add("%q has no translation for the form %q", text, form)
				}
			}
			for form, value := range got {
				s, ok := value.(string)
				if !ok || !slices.Contains([]string{"zero", "one", "two", "few", "many", "other"}, form) {
					add("%q has the unknown form %q", text, form)
				} else if a, b := arguments(text), arguments(s); s != "" && !slices.Equal(a, b) {
					add("%q uses %v, its form %q %v", text, a, form, b)
				}
			}
			if got["other"] == nil {
				add("%q needs the form \"other\"", text)
			}
		default:
			add("%q is neither a text nor an object with forms", text)
		}
	}
	for text := range entries {
		if _, ok := texts[text]; !ok {
			add("%q is not in the code any more", text)
		}
	}
	if len(problems) == 0 {
		// Nothing is missing, so this only sorts. It also finds a text that is there twice.
		if same, _, _, err := fill(data, lang, texts); err != nil || !bytes.Equal(same, data) {
			add("a text is there twice or the order is wrong, \"go run ./internal/i18n/translate %s\" corrects it", lang)
		}
	}
	slices.Sort(problems)
	return problems
}

var verb = regexp.MustCompile(`%[+# 0-]*(?:\[(\d+)\])?[0-9.]*(?:\[(\d+)\])?([a-zA-Z%])`)

// arguments returns which values a format uses and how. A translation can need another
// order, which it writes as "%[2]s %[1]d".
func arguments(format string) []string {
	var out []string
	next := 1
	for _, m := range verb.FindAllStringSubmatch(format, -1) {
		if m[3] == "%" {
			continue
		}
		if n, err := strconv.Atoi(m[1] + m[2]); err == nil {
			next = n
		}
		out = append(out, fmt.Sprintf("%d%s", next, m[3]))
		next++
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestCheck(t *testing.T) {
	texts := map[string]bool{"%d of %s": false, "%d hosts": true}
	const host = `"%d hosts": "%d Hosts"`
	for _, c := range []struct{ lang, file, want string }{
		{"de", "{\n  \"%d hosts\": \"%d Hosts\",\n  \"%d of %s\": \"%[2]s: %[1]d\"\n}\n", ""},
		{"de", `{` + host + `}`, `"%d of %s" is missing`},
		{"de", `{` + host + `, "%d of %s": ""}`, "no translation"},
		{"de", `{` + host + `, "%d of %s": "%s: %d"}`, "uses [1d 2s], its translation [1s 2d]"},
		{"de", `{` + host + `, "%d of %s": "%d"}`, "uses [1d 2s]"},
		{"de", `{` + host + `, "%d of %s": {"other": "%d %s"}}`, "does not depend on a number"},
		{"de", `{` + host + `, "%d of %s": 1}`, "neither"},
		{"de", `{` + host + `, "%d of %s": "%d %s", "old": "alt"}`, `"old" is not in the code`},
		{"de", `{` + host + `, "%d of %s": "a %d %s", "%d of %s": "%d %s"}`, "twice"},
		{"de", `{"%d hosts": {"one": "%d"}, "%d of %s": "%d %s"}`, `needs the form "other"`},
		{"de", `{"%d hosts": {"other": "%d", "some": "%d"}, "%d of %s": "%d %s"}`, `unknown form "some"`},
		{"de", `{"%d hosts": {"other": "viele"}, "%d of %s": "%d %s"}`, `uses [1d], its form "other" []`},
		{"ru", `{` + host + `, "%d of %s": "%d %s"}`, "needs the forms [few many one other]"},
		{"ru", `{"%d hosts": {"one": "%d", "few": "", "many": "%d", "other": "%d"}, "%d of %s": "%d %s"}`, `form "few"`},
		{"de", `{`, "JSON"},
	} {
		got := strings.Join(check([]byte(c.file), c.lang, texts), "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.file, got, c.want)
		}
	}
}

func TestPluralForms(t *testing.T) {
	for lang, want := range map[string]string{
		"de": "[]", "fr": "[]", "ja": "[]", "pl": "[few many one other]", "ar": "[few many one other two zero]",
	} {
		if got := fmt.Sprint(pluralForms(lang)); got != want {
			t.Errorf("%s: %s, want %s", lang, got, want)
		}
	}
}

// project is a small repository with some texts.
func project(t *testing.T, code string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "internal", "i18n", "locales"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "internal", "a.go"), []byte("package a\n"+code), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRun(t *testing.T) {
	dir := project(t, `var _ = i18n.T("a <b> " + "c") + i18n.Count(n, "%d host", "%d hosts", n)`)
	path := filepath.Join(dir, "internal", "i18n", "locales", "pl.json")
	translate := func() (string, string) {
		t.Helper()
		var out strings.Builder
		if err := run([]string{"pl"}, dir, &out); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data), out.String()
	}
	forms := "{\n    \"few\": \"\",\n    \"many\": \"\",\n    \"one\": \"\",\n    \"other\": \"\"\n  }"
	file, out := translate()
	if want := "{\n  \"%d host\": \"\",\n  \"%d hosts\": " + forms + ",\n  \"English\": \"\",\n  \"a <b> c\": \"\"\n}\n"; file != want {
		t.Errorf("new file:\n%s", file)
	}
	if !strings.Contains(out, "4 of 4 texts") {
		t.Errorf("got %q", out)
	}

	// A file that is there keeps its translations, also of a text that has changed.
	if err := os.WriteFile(path, []byte(`{"English": "Polski", "old": "stary"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	file, out = translate()
	if !strings.Contains(file, `"English": "Polski"`) || !strings.Contains(file, `"old": "stary"`) || !strings.Contains(file, `"a <b> c": ""`) {
		t.Errorf("filled file:\n%s", file)
	}
	if !strings.Contains(out, "3 of 4 texts") || !strings.Contains(out, `"old"`) {
		t.Errorf("got %q", out)
	}
}

// TestRunRegion expects one name for a file, however somebody writes the language.
func TestRunRegion(t *testing.T) {
	dir := project(t, "")
	for _, lang := range []string{"pt_br", "ZH-hant"} {
		if err := run([]string{lang}, dir, &strings.Builder{}); err != nil {
			t.Error(err)
		}
	}
	files, err := filepath.Glob(filepath.Join(dir, "internal", "i18n", "locales", "*"))
	if err != nil || len(files) != 2 || filepath.Base(files[0]) != "pt-BR.json" || filepath.Base(files[1]) != "zh-Hant.json" {
		t.Errorf("got %v, %v", files, err)
	}
}

func TestRunErrors(t *testing.T) {
	good := project(t, "")
	broken := project(t, "")
	if err := os.WriteFile(filepath.Join(broken, "internal", "i18n", "locales", "fr.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		root, want string
		args       []string
	}{
		{good, "usage", nil},
		{good, "no language", []string{"../x"}},
		{good, "no language", []string{"und"}},
		{good, "in the code", []string{"en"}},
		{broken, "fr.json", []string{"fr"}},
		{project(t, "var _ = i18n.T(name)"), "written out", []string{"fr"}},
		{project(t, "var"), "a.go", []string{"fr"}},
		{t.TempDir(), "internal", []string{"fr"}},
	} {
		if err := run(c.args, c.root, &strings.Builder{}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: got %v, want %q", c.args, err, c.want)
		}
	}
	if files, _ := os.ReadDir(filepath.Join(good, "internal", "i18n", "locales")); len(files) != 0 {
		t.Error("an error has left a file")
	}
}

// TestNoFixedErrors expects that errors are texts, too: people read them.
func TestNoFixedErrors(t *testing.T) {
	word := regexp.MustCompile(`[a-z]{3}`)
	err := eachNode(root, func(path string, n ast.Node) error {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return nil
		}
		f, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return nil
		}
		p, ok := f.X.(*ast.Ident)
		if !ok || p.Name+"."+f.Sel.Name != "errors.New" && p.Name+"."+f.Sel.Name != "fmt.Errorf" {
			return nil
		}
		if text, ok := literal(call.Args[0]); ok && word.MatchString(text) && text != "seen" { // that one stays inside
			t.Errorf("%s: %q needs i18n.Error or i18n.Tf", path, text)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
