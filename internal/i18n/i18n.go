// Package i18n translates ssc's user-facing texts.
//
// The code contains the English texts, which are also the keys, as with gettext.
// Every other language is a file locales/<language>.json. A missing translation
// shows up in English instead of breaking anything; a test finds it.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

//go:embed locales/*.json
var locales embed.FS

var current = load(detect())

// detect returns the language the user wants, such as "de_DE.UTF-8".
func detect() string {
	for _, name := range []string{override, "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return systemLanguage()
}

// load returns the texts of a language, or nothing for English and for
// languages without a translation.
func load(lang string) map[string]string {
	data, err := locales.ReadFile("locales/" + code(lang) + ".json")
	if err != nil {
		return nil
	}
	var texts map[string]string
	if err := json.Unmarshal(data, &texts); err != nil {
		return nil // a test keeps the files valid
	}
	return texts
}

// code reduces "de_DE.UTF-8" or "de-AT" to "de".
func code(lang string) string {
	if i := strings.IndexAny(lang, "_-.@"); i >= 0 {
		lang = lang[:i]
	}
	return strings.ToLower(lang)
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

// Supported reports whether ssc has texts for a language.
func Supported(lang string) bool { return slices.Contains(Languages(), code(lang)) }

// english is the key under which each translation has its own name.
const english = "English"

// Name returns the name of a language in that language.
func Name(lang string) string {
	if s, ok := load(lang)[english]; ok {
		return s
	}
	return english
}

// SetLanguage changes the language of all texts from now on.
func SetLanguage(lang string) { current = load(lang) }

// T returns the translation of an English text.
func T(text string) string {
	if s, ok := current[text]; ok {
		return s
	}
	return text
}

// Tf translates a format string and fills it in.
func Tf(format string, args ...any) string { return fmt.Sprintf(T(format), args...) }
