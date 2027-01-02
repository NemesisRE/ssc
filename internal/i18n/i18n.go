// Package i18n translates ssc's user-facing texts.
//
// The code contains the English texts, which are also the keys, as with gettext.
// Every other language is a file locales/<language>.json, such as de.json. A region or
// script is only part of the name where it matters, as in pt-BR.json or zh-Hant.json. A missing translation
// shows up in English instead of breaking anything; a test finds it.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/feature/plural"
	xlanguage "golang.org/x/text/language"
)

//go:embed locales/*.json
var locales embed.FS

// text is a translation. Where a number counts, a language can have more forms than
// English, by the plural categories of Unicode: zero, one, two, few, many, other.
type text struct {
	all   string
	forms map[string]string
}

// UnmarshalJSON reads a string, or an object with the forms.
func (t *text) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '{' {
		if err := json.Unmarshal(data, &t.forms); err != nil {
			return err
		}
		t.all = t.forms["other"]
		return nil
	}
	return json.Unmarshal(data, &t.all)
}

// language is the one of the interface.
type language struct {
	code  string
	texts map[string]text
}

var current = open(detect())

func open(lang string) language {
	code, _ := Match(lang)
	return language{code: code, texts: load(code)}
}

// detect returns the language the user wants, such as "de_DE.UTF-8".
func detect() string {
	for _, name := range []string{override, "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return systemLanguage()
}

// load returns the texts of a file, or nothing for English, which has none.
func load(code string) map[string]text {
	data, err := locales.ReadFile("locales/" + code + ".json")
	if err != nil {
		return nil
	}
	return parse(data)
}

// parse reads the file of a language. What has no translation yet is left out, so that it
// shows up in English for somebody who works on a new language.
func parse(data []byte) map[string]text {
	var texts map[string]text
	if err := json.Unmarshal(data, &texts); err != nil {
		return nil // a test keeps the files valid
	}
	none := func(_, s string) bool { return s == "" }
	maps.DeleteFunc(texts, func(_ string, t text) bool {
		maps.DeleteFunc(t.forms, none)
		return t.all == "" && len(t.forms) == 0
	})
	return texts
}

// Match returns the available language that fits best, such as "de" for "de_AT.UTF-8", and
// whether there is one. Otherwise it is English.
func Match(lang string) (string, bool) { return match(lang, Languages()) }

func match(lang string, available []string) (string, bool) {
	wanted, err := parseLocale(lang)
	if err != nil {
		return "en", false
	}
	// Only the same language counts. The matcher would also offer Russian for Armenian.
	base, _ := wanted.Base()
	var codes []string
	var tags []xlanguage.Tag
	for _, code := range available {
		tag := xlanguage.Make(code)
		if b, _ := tag.Base(); b == base {
			codes, tags = append(codes, code), append(tags, tag)
		}
	}
	if len(tags) == 0 {
		return "en", false
	}
	// Low would be another script that not everybody reads.
	_, i, confidence := xlanguage.NewMatcher(tags).Match(wanted)
	if confidence < xlanguage.High {
		return "en", false
	}
	return codes[i], true
}

// parseLocale reads "pt-BR" as well as the form of Unix, such as "sr_RS.UTF-8@latin".
func parseLocale(lang string) (xlanguage.Tag, error) {
	lang, modifier, _ := strings.Cut(lang, "@")
	lang, _, _ = strings.Cut(lang, ".")
	tag, err := xlanguage.Parse(lang)
	if err != nil {
		return tag, err
	}
	switch modifier {
	case "latin":
		return xlanguage.Compose(tag, xlanguage.MustParseScript("Latn"))
	case "cyrillic":
		return xlanguage.Compose(tag, xlanguage.MustParseScript("Cyrl"))
	}
	return tag, nil
}

// override is the variable that wins over the setting, for a single call.
const override = "SSC_LANG"

// Overridden reports whether SSC_LANG decides instead of the setting.
func Overridden() bool { return os.Getenv(override) != "" }

// Use applies the language from the settings, where empty follows the system.
func Use(lang string) {
	if lang == "" || Overridden() {
		lang = detect()
	}
	SetLanguage(lang)
}

// Languages lists the available languages, such as "de" and "en".
func Languages() []string {
	out := []string{"en"}
	files, _ := locales.ReadDir("locales") // embedded, cannot fail
	for _, f := range files {
		out = append(out, strings.TrimSuffix(f.Name(), ".json"))
	}
	slices.Sort(out)
	return out
}

// english is the key under which each translation has its own name.
const english = "English"

// Name returns the name of a language in that language.
func Name(lang string) string {
	if s, ok := load(lang)[english]; ok {
		return s.all
	}
	return english
}

// SetLanguage changes the language of all texts from now on.
func SetLanguage(lang string) { current = open(lang) }

// T returns the translation of an English text.
func T(text string) string {
	if pseudo {
		return widen(text)
	}
	if s, ok := current.texts[text]; ok {
		return s.all
	}
	return text
}

// Tf translates a format string and fills it in.
func Tf(format string, args ...any) string { return fmt.Sprintf(T(format), args...) }

// Count is Tf for a text that depends on the number n: one for 1, many otherwise. A
// translation of many can have all forms that its language needs.
func Count(n int, one, many string, args ...any) string {
	texts := current
	if pseudo || texts.texts == nil {
		texts.code = "en"
	}
	form := Category(texts.code, n)
	if t := texts.texts[many]; len(t.forms) > 0 {
		if s, ok := t.forms[form]; ok {
			return fmt.Sprintf(s, args...)
		}
		if t.all != "" {
			return fmt.Sprintf(t.all, args...)
		}
		return fmt.Sprintf(many, args...) // not translated yet
	}
	if form == "one" {
		return Tf(one, args...)
	}
	return Tf(many, args...)
}

// Category returns the plural category of Unicode that a number has in a language.
func Category(lang string, n int) string {
	return categories[plural.Cardinal.MatchPlural(xlanguage.Make(lang), n, 0, 0, 0, 0)]
}

var categories = map[plural.Form]string{
	plural.Zero: "zero", plural.One: "one", plural.Two: "two", plural.Few: "few", plural.Many: "many", plural.Other: "other",
}

// Error is an error with a text that is translated when somebody reads it. The language
// is not known yet when a program creates its fixed errors.
type Error string

func (e Error) Error() string { return T(string(e)) }

// System translates what the library of Go says about files, the network and options.
// What ssh, git and the system itself say stays as it is.
func System(message string) string {
	if current.texts == nil && !pseudo {
		return message
	}
	for _, s := range system() {
		if rest, ok := strings.CutSuffix(message, s.english); ok {
			return operation.ReplaceAllString(rest, "$1$2") + s.translated
		}
	}
	return message
}

// operation is the first word of an error about a file, such as "open".
var operation = regexp.MustCompile(`(^|[ :;(])(?:open|read|write|mkdir|rename|remove|unlinkat|unlink|stat|lstat|chmod|readlink|symlink|fork/exec) (/|[A-Za-z]:\\|~|\.)`)

type message struct{ english, translated string }

func system() []message {
	return []message{
		{"no such file or directory", T("there is no such file or folder")},
		{"file does not exist", T("there is no such file or folder")},
		{"file already exists", T("the file exists already")},
		{"file exists", T("the file exists already")},
		{"permission denied", T("no permission")},
		{"operation not permitted", T("no permission")},
		{"is a directory", T("that is a folder")},
		{"not a directory", T("that is not a folder")},
		{"directory not empty", T("the folder is not empty")},
		{"no space left on device", T("the disk is full")},
		{"read-only file system", T("nothing can be written there")},
		{"connection refused", T("connection refused")},
		{"connection reset by peer", T("the other side ended the connection")},
		{"no route to host", T("no route to the host")},
		{"network is unreachable", T("the network cannot be reached")},
		{"no such host", T("the name is not known")},
		{"i/o timeout", T("no answer in time")},
		{"context deadline exceeded", T("no answer in time")},
		{"context canceled", T("canceled")},
		{"executable file not found in $PATH", T("the program is not installed")},
		{"executable file not found in %PATH%", T("the program is not installed")},
		// The same from Windows.
		{"The system cannot find the file specified.", T("there is no such file or folder")},
		{"The system cannot find the path specified.", T("there is no such file or folder")},
		{"Cannot create a file when that file already exists.", T("the file exists already")},
		{"The file exists.", T("the file exists already")},
		{"Access is denied.", T("no permission")},
		{"The directory is not empty.", T("the folder is not empty")},
		{"There is not enough space on the disk.", T("the disk is full")},
		{"The process cannot access the file because it is being used by another process.", T("another program is using the file")},
		{"No connection could be made because the target machine actively refused it.", T("connection refused")},
		{"No such host is known.", T("the name is not known")},
	}
}
