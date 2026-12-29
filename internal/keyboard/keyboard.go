// Package keyboard lets the keys of ssc work on keyboards without Latin letters: what
// counts is the place of a key, so й is q on a Russian keyboard.
//
// Latin letters always count as typed, also on layouts such as QWERTZ and AZERTY.
package keyboard

import (
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

const (
	usKeys    = "`1234567890-=qwertyuiop[]\\asdfghjkl;'zxcvbnm,./"
	usShifted = "~!@#$%^&*()_+QWERTYUIOP{}|ASDFGHJKL:\"ZXCVBNM<>?"
)

// Languages lists the languages whose layouts ssc knows.
func Languages() []string {
	var out []string
	for _, l := range layouts {
		out = append(out, l.lang)
	}
	slices.Sort(out)
	return out
}

// Keyboard translates keys.
type Keyboard struct {
	keys map[rune]rune

	// Expected tells that the user probably has a keyboard without Latin letters.
	Expected bool
}

// New prefers the layout of a language, such as "sr", where several could be meant.
// Without one, the language of the system decides.
func New(lang string) Keyboard {
	if lang == "" {
		for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
			if lang = os.Getenv(name); lang != "" {
				break
			}
		}
	}
	lang, _, _ = strings.Cut(strings.ToLower(strings.ReplaceAll(lang, "-", "_")), "_")
	k := Keyboard{keys: map[rune]rune{}}
	add := func(characters, keys string) {
		to := []rune(keys)
		for i, c := range []rune(characters) {
			if _, taken := k.keys[c]; !taken {
				k.keys[c] = to[i]
			}
		}
	}
	first := slices.IndexFunc(layouts, func(l layout) bool { return l.lang == lang })
	if k.Expected = first >= 0; k.Expected {
		add(layouts[first].plain, layouts[first].plainKeys)
		add(layouts[first].shifted, layouts[first].shiftedKeys)
	}
	for _, l := range layouts {
		add(l.plain, l.plainKeys)
		add(l.shifted, l.shiftedKeys)
	}
	return k
}

// Command returns the key press that is meant if it is a command, not text. foreign
// tells that the character is from a script without Latin letters.
func (k Keyboard) Command(msg tea.KeyPressMsg) (meant tea.KeyPressMsg, foreign bool) {
	typed := character(msg)
	if typed < utf8.RuneSelf || unicode.Is(unicode.Latin, typed) && !wide(typed) || !unicode.In(typed, unicode.L, unicode.M, unicode.N) && !wide(typed) {
		return msg, false
	}
	key, known := rune(0), false
	switch {
	case msg.BaseCode > ' ' && msg.BaseCode < unicode.MaxASCII: // the terminal knows better
		key, known = msg.BaseCode, true
		if msg.Mod.Contains(tea.ModShift) || unicode.IsUpper(typed) {
			key = shifted(key)
		}
	case wide(typed): // from an input method for Chinese or Japanese
		return press(msg, typed-'！'+'!'), false
	default:
		if key, known = digit(typed); !known {
			key, known = k.keys[typed]
		}
	}
	if !known {
		return msg, true
	}
	return press(msg, key), true
}

// character is what the key types, or 0 for a key such as Enter.
func character(msg tea.KeyPressMsg) rune {
	if msg.Text == "" {
		if msg.Mod&^tea.ModShift != 0 && msg.Code < tea.KeyExtended {
			return msg.Code // with Ctrl
		}
		return 0
	}
	if msg.Text == "\u0644\u0627" { // one key on Arabic keyboards
		return '\ufefb'
	}
	r, size := utf8.DecodeRuneInString(msg.Text)
	if size != len(msg.Text) {
		return 0
	}
	return r
}

// press is the key press for a key of the US layout.
func press(msg tea.KeyPressMsg, key rune) tea.KeyPressMsg {
	out := tea.KeyPressMsg{Code: unicode.ToLower(key), Mod: msg.Mod}
	if msg.Text != "" {
		out.Code, out.Text = key, string(key)
	}
	return out
}

func shifted(key rune) rune {
	if i := strings.IndexRune(usKeys, key); i >= 0 {
		return rune(usShifted[i])
	}
	return key
}

// wide reports whether the character is the wide form of an ASCII one.
func wide(r rune) bool { return r >= '！' && r <= '～' }

// digit returns the ASCII digit for one of another script. Unicode has them in blocks
// from 0 to 9.
func digit(r rune) (rune, bool) {
	for _, t := range unicode.Nd.R16 {
		if low, high := rune(t.Lo), rune(t.Hi); r >= low && r <= high {
			return '0' + (r-low)%10, true
		}
	}
	return 0, false
}
