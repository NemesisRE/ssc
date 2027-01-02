// Command translate writes the file for a new language, with every text of ssc and room for
// its translation. In a file that exists already, it adds what is missing.
//
//	go run ./internal/i18n/translate fr
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	xlanguage "golang.org/x/text/language"

	"github.com/NemesisRE/ssc/internal/i18n"
)

func main() {
	if err := run(os.Args[1:], ".", os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run fills the file of one language in the repository at root.
func run(args []string, root string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: go run ./internal/i18n/translate <language>, for example fr or pt-BR")
	}
	tag, err := xlanguage.Parse(args[0])
	if _, sure := tag.Base(); err != nil || sure != xlanguage.Exact {
		return fmt.Errorf("%q is no language, it needs a code such as fr, pt-BR or zh-Hant", args[0])
	}
	lang := tag.String()
	if lang == "en" {
		return errors.New("the English texts are in the code")
	}
	texts, err := find(root)
	if err != nil {
		return err
	}
	path := filepath.Join(root, "internal", "i18n", "locales", lang+".json")
	old, err := os.ReadFile(path) // #nosec G304 G703 -- a language of the repository
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data, missing, unused, err := fill(old, lang, texts)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil { // #nosec G306 G703 -- part of the repository
		return err
	}
	_, _ = fmt.Fprintf(out, "%s: %d of %d texts need a translation\n", path, missing, len(texts))
	for _, text := range unused {
		_, _ = fmt.Fprintf(out, "not in the code any more, move or delete its translation: %q\n", text)
	}
	return nil
}

// fill adds the texts that a file does not have and counts those without a translation. It
// keeps those that the code does not have any more and returns them, because a text is often
// only worded differently.
func fill(old []byte, lang string, texts map[string]bool) (data []byte, missing int, unused []string, err error) {
	entries := map[string]any{}
	if len(old) > 0 {
		if err := json.Unmarshal(old, &entries); err != nil {
			return nil, 0, nil, err
		}
	}
	forms := pluralForms(lang)
	for text, counts := range texts {
		if _, ok := entries[text]; ok {
			continue
		}
		entries[text] = ""
		if counts && forms != nil {
			empty := map[string]any{}
			for _, form := range forms {
				empty[form] = ""
			}
			entries[text] = empty
		}
	}
	for text, entry := range entries {
		if _, ok := texts[text]; !ok {
			unused = append(unused, text)
		} else if untranslated(entry) {
			missing++
		}
	}
	slices.Sort(unused)
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	err = e.Encode(entries)
	return b.Bytes(), missing, unused, err
}

func untranslated(entry any) bool {
	forms, ok := entry.(map[string]any)
	if !ok {
		return entry == ""
	}
	for _, s := range forms {
		if s == "" {
			return true
		}
	}
	return false
}

// pluralForms returns the forms that a language needs for a text with a number, or nil if
// two texts are enough, one for 1 and one for everything else, as in English.
func pluralForms(lang string) []string {
	forms, more := []string{"other"}, false // the last resort, also for larger numbers
	for n := range 1000 {
		form := i18n.Category(lang, n)
		if !slices.Contains(forms, form) {
			forms = append(forms, form)
		}
		more = more || n > 1 && form != "other"
	}
	if !more {
		return nil
	}
	slices.Sort(forms)
	return forms
}

// find returns all texts in the code that are translated, and whether their number decides
// about the form.
func find(root string) (map[string]bool, error) {
	texts := map[string]bool{"English": false} // the name of the language, see i18n.Name
	err := eachNode(root, func(path string, n ast.Node) error {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return nil
		}
		for i, arg := range textArgs(call) {
			text, ok := literal(arg)
			if !ok {
				if strings.HasSuffix(path, "internal/i18n/i18n.go") {
					continue // there T gets what others pass on
				}
				return fmt.Errorf("%s: a text for i18n has to be written out in the call, otherwise nobody finds it", path)
			}
			texts[text] = texts[text] || i == 1
		}
		return nil
	})
	return texts, err
}

// eachNode calls visit for every node of the code that is part of ssc.
func eachNode(root string, visit func(path string, n ast.Node) error) error {
	return filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "sshtest" || d.Name() == "translate" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		files := token.NewFileSet()
		file, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return err
		}
		var failed error
		ast.Inspect(file, func(n ast.Node) bool {
			if n != nil && failed == nil {
				failed = visit(filepath.ToSlash(path), n)
			}
			return failed == nil
		})
		return failed
	})
}

// textArgs are the arguments of a call that are translated. Of two, the second is for many.
func textArgs(call *ast.CallExpr) []ast.Expr {
	name := ""
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		if p, ok := f.X.(*ast.Ident); ok && p.Name == "i18n" {
			name = f.Sel.Name
		}
	case *ast.Ident: // in the package i18n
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

func literal(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		text, err := strconv.Unquote(x.Value)
		return text, err == nil && x.Kind == token.STRING
	case *ast.BinaryExpr: // a long text in several parts
		a, ok := literal(x.X)
		b, also := literal(x.Y)
		return a + b, ok && also
	}
	return "", false
}
