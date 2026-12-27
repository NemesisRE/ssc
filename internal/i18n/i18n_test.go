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

// TestEveryTextIsTranslated finds all literals passed to T and Tf in the code.
func TestEveryTextIsTranslated(t *testing.T) {
	used := map[string]bool{Usage: true}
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
			if _, ok := de[text]; !ok {
				t.Errorf("%s: no German text for %q", path, text)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for text := range de {
		if !used[text] {
			t.Errorf("unused translation %q", text)
		}
	}
}

func TestSamePlaceholders(t *testing.T) {
	verb := regexp.MustCompile(`%[a-z]`)
	for en, german := range de {
		if a, b := verb.FindAllString(en, -1), verb.FindAllString(german, -1); !slices.Equal(a, b) {
			t.Errorf("%q has %v, its translation has %v", en, a, b)
		}
	}
}

func TestIsGerman(t *testing.T) {
	for lang, want := range map[string]bool{"de_DE.UTF-8": true, "de-AT": true, "en_US.UTF-8": false, "C": false, "": false} {
		if isGerman(lang) != want {
			t.Errorf("isGerman(%q) = %v", lang, !want)
		}
	}
}
