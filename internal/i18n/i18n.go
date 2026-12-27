// Package i18n translates ssc's user-facing texts.
//
// English texts are the keys, as with gettext. A missing translation therefore
// shows up in English instead of breaking anything; a test finds it.
package i18n

import (
	"fmt"
	"os"
	"strings"
)

var german = detect()

func detect() bool {
	for _, name := range []string{"SSC_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(name); v != "" {
			return isGerman(v)
		}
	}
	return isGerman(systemLanguage())
}

func isGerman(lang string) bool {
	return strings.HasPrefix(strings.ToLower(lang), "de")
}

// SetLanguage overrides the detected language, for tests.
func SetLanguage(lang string) { german = isGerman(lang) }

// T returns the translation of an English text.
func T(text string) string {
	if german {
		if s, ok := de[text]; ok {
			return s
		}
	}
	return text
}

// Tf translates a format string and fills it in.
func Tf(format string, args ...any) string { return fmt.Sprintf(T(format), args...) }
