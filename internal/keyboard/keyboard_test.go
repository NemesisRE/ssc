package keyboard

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestLayouts(t *testing.T) {
	for _, l := range layouts {
		for _, p := range [][2]string{{l.plain, l.plainKeys}, {l.shifted, l.shiftedKeys}} {
			if utf8.RuneCountInString(p[0]) != len(p[1]) {
				t.Errorf("%s: %q has not as many characters as %q", l.lang, p[0], p[1])
			}
		}
		for _, r := range l.plainKeys {
			if !strings.ContainsRune(usKeys, r) {
				t.Errorf("%s: %q is no key", l.lang, r)
			}
		}
	}
	if len(usKeys) != len(usShifted) || !slices.IsSorted(Languages()) {
		t.Error("the rows do not fit")
	}
}

func text(s string) tea.KeyPressMsg {
	r, _ := utf8.DecodeRuneInString(s)
	return tea.KeyPressMsg{Code: r, Text: s}
}

func TestCommand(t *testing.T) {
	for _, name := range []string{"LC_ALL", "LC_CTYPE"} {
		t.Setenv(name, "")
	}
	t.Setenv("LANG", "de_DE.UTF-8")
	for _, c := range []struct{ lang, typed, want string }{
		// Latin letters count as typed, whatever the layout.
		{"", "q", "q"},
		{"", "Z", "Z"},
		{"", "é", "é"},
		{"", "ß", "ß"},
		{"", "ą", "ą"},
		{"", "§", "§"},
		{"", "€", "€"},
		{"ru", "?", "?"},
		{"", "й", "q"},
		{"", "Й", "Q"},
		{"", "Ж", ":"},
		{"", "б", ","},
		{"", "ы", "s"},
		{"", "і", "s"},
		{"uk", "и", "b"},
		{"", "љ", "q"},
		{"sr", "з", "y"},
		{"sr_RS.UTF-8", "р", "r"},
		{"", "р", "h"},
		{"mk", "з", "z"},
		{"bg", "у", "w"},
		{"", "δ", "d"},
		{"", "Σ", "S"},
		{"", "ש", "a"},
		{"", "ض", "q"},
		{"", "لا", "b"},
		{"fa", "ی", "d"},
		{"", "ๆ", "q"},
		{"", "ქ", "q"},
		{"", "ջ", "a"},
		{"", "ौ", "q"},
		{"", "ㅂ", "q"},
		{"", "ㅃ", "Q"},
		{"", "٣", "3"},
		{"", "۵", "5"},
		{"", "०", "0"},
		{"", "ｑ", "q"},
		{"", "？", "?"},
		{"", "漢", "漢"},
		{"", "", ""},
	} {
		if got, _ := New(c.lang).Command(text(c.typed)); got.Text != c.want {
			t.Errorf("%s: %q is %q, not %q", c.lang, c.typed, got.Text, c.want)
		}
	}
	t.Setenv("LANG", "sr_RS.UTF-8")
	if got, _ := New("").Command(text("з")); got.String() != "y" {
		t.Errorf("the language of the system does not count: %s", got)
	}
}

// TestTerminals sends what terminals send.
func TestTerminals(t *testing.T) {
	k := New("ru")
	for _, c := range []struct {
		name, sent, want string
		foreign          bool
	}{
		{"kitty, Bulgarian phonetic я on q", "\x1b[1103::113;;1103u", "q", true},
		{"kitty, with Shift", "\x1b[1103:1071:113;2;1071u", "Q", true},
		{"kitty, Ctrl+С in Russian", "\x1b[1089::99;5u", "ctrl+c", true},
		{"kitty, a on AZERTY is q in the US", "\x1b[97::113;;97u", "a", false},
		{"kitty, z on QWERTZ", "\x1b[122::121;;122u", "z", false},
		{"kitty, Ctrl+Z on QWERTZ", "\x1b[122::121;5u", "ctrl+z", false},
		{"kitty, ö", "\x1b[246::59;;246u", "ö", false},
		{"kitty, Enter", "\x1b[13u", "enter", false},
		{"any other, й", "й", "q", true},
	} {
		var d uv.EventDecoder
		_, event := d.Decode([]byte(c.sent))
		key, ok := event.(uv.KeyPressEvent)
		if !ok {
			t.Fatalf("%s: got %T", c.name, event)
		}
		got, foreign := k.Command(tea.KeyPressMsg(key))
		if got.String() != c.want || foreign != c.foreign {
			t.Errorf("%s: got %q %v, want %q %v", c.name, got.String(), foreign, c.want, c.foreign)
		}
	}
	// Windows names the key itself.
	if got, _ := k.Command(tea.KeyPressMsg{Code: 'я', BaseCode: 'q', Text: "я"}); got.String() != "q" {
		t.Errorf("Windows: %s", got)
	}
}
