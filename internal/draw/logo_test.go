package draw

import (
	"strings"
	"testing"
)

func TestLogoSingleColorPerCell(t *testing.T) {
	for name, grid := range map[string][]string{"banner": logoBanner, "icon": logoIcon} {
		for y := 0; y < len(grid); y += 2 {
			top := grid[y]
			bot := strings.Repeat(".", len(top))
			if y+1 < len(grid) {
				bot = grid[y+1]
			}
			if len(top) != len(bot) {
				t.Fatalf("%s row %d width mismatch: %d vs %d", name, y, len(top), len(bot))
			}
			for x := range len(top) {
				if top[x] != '.' && bot[x] != '.' && top[x] != bot[x] {
					t.Fatalf("%s cell (%d,%d) mixes %q and %q", name, x, y, top[x], bot[x])
				}
			}
		}
	}
}

func TestLogoText(t *testing.T) {
	want := strings.Join([]string{
		"▄█▀▀▀▀  ▄█▀▀▀▀  ▄█▀▀▀▀",
		"▀█▄▄▄   ▀█▄▄▄   ██",
		"    ██      ██  ██",
		"▀▀▀▀▀   ▀▀▀▀▀    ▀▀▀▀▀",
		"▄▄▄      ▀█▄       ▄▄▄",
		"███▀▀▀▀▀▀ ▄█▀ ▀▀▀▀▀███",
		"         ▀▀",
	}, "\n")
	if got := LogoText(); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestLogoANSI(t *testing.T) {
	got := LogoANSI()
	for _, code := range []string{"\x1b[1m", "\x1b[34m", "\x1b[90m", "\x1b[33m", "\x1b[32m", "\x1b[0m"} {
		if !strings.Contains(got, code) {
			t.Errorf("ANSI output missing %q", code)
		}
	}
	if lines := strings.Split(got, "\n"); len(lines) != 7 {
		t.Fatalf("got %d lines, want 7", len(lines))
	}
}

func TestLogoLines(t *testing.T) {
	if got := LogoLines(); len(got) != 7 {
		t.Fatalf("LogoLines returned %d lines, want 7", len(got))
	}
	if got := LogoIconLines(); len(got) != 3 {
		t.Fatalf("LogoIconLines returned %d lines, want 3", len(got))
	}
}
