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
	"strings"
)

//go:embed locales/*.json
var locales embed.FS

var current = load(detect())

// detect returns the language the user wants, such as "de_DE.UTF-8".
func detect() string {
	for _, name := range []string{"SSC_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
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

// SetLanguage overrides the detected language, for tests.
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
