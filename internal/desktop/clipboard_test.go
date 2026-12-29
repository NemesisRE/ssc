package desktop

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestClipboardCommand(t *testing.T) {
	for _, c := range []struct{ system, env, programs, want string }{
		{"linux", "", "xclip", ""},
		{"linux", "DISPLAY", "xclip xsel", "xclip -selection clipboard"},
		{"linux", "DISPLAY WAYLAND_DISPLAY", "xclip wl-copy", "wl-copy"},
		{"linux", "DISPLAY WAYLAND_DISPLAY", "xsel", "xsel --clipboard --input"},
		{"linux", "DISPLAY SSH_CONNECTION", "xclip", ""},
		{"darwin", "", "pbcopy", "pbcopy"},
		{"darwin", "SSH_TTY", "pbcopy", ""},
		{"windows", "", "clip", "clip"},
	} {
		has := func(list, what string) bool { return slices.Contains(strings.Fields(list), what) }
		env := func(name string) string {
			if has(c.env, name) {
				return "set"
			}
			return ""
		}
		find := func(program string) (string, error) {
			if has(c.programs, program) {
				return program, nil
			}
			return "", errors.New("missing")
		}
		if got := strings.Join(clipboardCommand(c.system, env, find), " "); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}
