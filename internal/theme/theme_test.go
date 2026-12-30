package theme

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func luminance(t *testing.T, hex string) float64 {
	t.Helper()
	n, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil || len(hex) != 7 {
		t.Fatalf("%q is not a colour", hex)
	}
	part := func(v uint64) float64 {
		c := float64(v&0xff) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*part(n>>16) + 0.7152*part(n>>8) + 0.0722*part(n)
}

func contrast(t *testing.T, a, b string) float64 {
	t.Helper()
	x, y := luminance(t, a), luminance(t, b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// Every text must be readable where it is shown. 4.5 is what WCAG AA asks for,
// 3 is its limit for large text and marks.
func TestContrast(t *testing.T) {
	for _, s := range Schemes() {
		text := append([]string{s.Foreground, s.Bright, s.Muted, s.Accent, s.Heading, s.Good, s.Bad}, s.Palette[:]...)
		for _, c := range text {
			for _, on := range []struct {
				name, colour string
				least        float64
			}{{"background", s.Background, 4.5}, {"panel", s.Panel, 4.5}, {"raised", s.Raised, 3}, {"row with the cursor", s.CursorRow(), 3}} {
				if got := contrast(t, c, on.colour); got < on.least {
					t.Errorf("%s: %s on %s has the contrast %.2f, want %.1f", s.ID, c, on.name, got, on.least)
				}
			}
		}
	}
}

func TestContrastOfChanges(t *testing.T) {
	for _, s := range Schemes() {
		added, addedPart := s.Added()
		removed, removedPart := s.Removed()
		for _, c := range append([]string{s.Foreground, s.Bright, s.Muted, s.Accent, s.Good, s.Bad}, s.Palette[:]...) {
			if got := contrast(t, c, added); got < 3 {
				t.Errorf("%s: %s in a new line has the contrast %.2f", s.ID, c, got)
			}
		}
		for _, on := range [][2]string{{s.Foreground, removed}, {s.Bad, removed}, {s.Bright, addedPart}, {s.Bright, removedPart}} {
			if got := contrast(t, on[0], on[1]); got < 3 {
				t.Errorf("%s: %s on %s has the contrast %.2f", s.ID, on[0], on[1], got)
			}
		}
	}
}

// An example in an empty field must be readable, but must not look like a value.
func TestFaint(t *testing.T) {
	for _, s := range Schemes() {
		got, value := contrast(t, s.Faint(), s.Panel), contrast(t, s.Bright, s.Panel)
		if got < 3 || got > value/2 {
			t.Errorf("%s: an example has the contrast %.2f, a value %.2f", s.ID, got, value)
		}
	}
}

func TestFind(t *testing.T) {
	if Find("").ID != "one-dark-pro" || Find("nord").ID != "nord" || len(SchemeIDs()) != len(Schemes()) {
		t.Error("Find must know all schemes and fall back to the default")
	}
}

// The page with the pictures must know every theme and every scheme.
func TestDocs(t *testing.T) {
	docs := filepath.Join("..", "..", "docs")
	page, err := os.ReadFile(filepath.Join(docs, "themes.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, style := range Styles() {
		if !strings.Contains(string(page), "### `"+style+"`") {
			t.Errorf("the theme %s is missing", style)
		}
	}
	for _, s := range Schemes() {
		if !strings.Contains(string(page), "### "+s.Name+"\n") || !strings.Contains(string(page), "`color_theme: "+s.ID+"`") {
			t.Errorf("the color scheme %s is missing", s.ID)
		}
	}
	for _, m := range regexp.MustCompile(`src="([^"]+)"`).FindAllStringSubmatch(string(page), -1) {
		if _, err := os.Stat(filepath.Join(docs, m[1])); err != nil {
			t.Error(err)
		}
	}
}
