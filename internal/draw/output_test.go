package draw

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestOutputKinds(t *testing.T) {
	for text, want := range map[string]string{
		"{\n  \"a\": 1\n}":                      "JSON",
		"[1, 2]":                                "JSON",
		"\n{\"a\": 1}\n{\"b\": 2}":              "JSON",
		"[  12.5] usb 1-1: new device":          "",
		"{not json}":                            "",
		"<?xml version=\"1.0\"?>\n<a/>":         "XML",
		"diff --git a/x b/x\n--- a/x":           "Diff",
		"--- a\n+++ b\n@@ -1 +1 @@\n-old\n+new": "Diff",
		"--- a list\nwith dashes":               "",
		"":                                      "",
		"\n \n":                                 "",
	} {
		if got := NewOutput(text).Kind; got != want {
			t.Errorf("%q is %q, not %q", text, got, want)
		}
	}
}

// Whatever the colours get wrong, nobody may miss a character.
func TestOutputKeepsTheText(t *testing.T) {
	for _, text := range []string{
		"Filesystem      Size  Used Avail Use% Mounted on\n/dev/sda1        40G   38G  2.0G  95% /\n\n  tail",
		"● nginx.service - \"a \"b\n   Active: failed (Result: exit-code) since Fri 2027-01-01 12:00:00 UTC; 3h ago",
		"a=b=c ==x = key: value:\n: \n\" open 世界 ümlaut ...\n((())) -- [::1]:22 fe80::1%eth0",
		"{\"a\": [1, null, \"x\"]}", "diff --git a/x b/x\n\n-old\n+new", "<?xml version=\"1.0\"?>\n\n<a b='c'>x</a>",
	} {
		s, want := NewOutput(text), strings.Split(text, "\n")
		if s.Len() != len(want) {
			t.Errorf("%q: %d lines", text, s.Len())
			continue
		}
		for i, w := range want {
			if got := textOf(s.Line(i)); got != w {
				t.Errorf("%q has become %q", w, got)
			}
		}
	}
}

func TestOutputColours(t *testing.T) {
	Use("", "", false)
	number := Base.Foreground(Palette[3])
	for _, c := range []struct {
		line, word string
		want       lipgloss.Style
	}{
		{"ssh.service loaded failed", "failed", Bad},
		{"ERROR: disk full", "ERROR", Bad},
		{"0 errors", "errors", Base},
		{"failed: 0", "failed", Base},
		{"app01 : ok=3 failed=0", "failed", Accent},
		{"Active: active (running) since", "Active", Accent},
		{"Active: active (running) since", "running", Good},
		{"it is not running", "running", Warn},
		{"ufw.service disabled", "disabled", Warn},
		{"# a comment", "# a comment", Dim},
		{"[… 12 KiB left out …]", "[… 12 KiB left out …]", Dim},
		{"listens on 192.0.2.1:443", "192.0.2.1:443", number},
		{"load 1,25 of 95%", "95%", number},
		{"host web01 answers", "web01", Base},
		{"2027-01-01 12:30:01 start", "12:30:01", Dim},
		{"see /var/log/syslog.", "/var/log/syslog", wildcardStyle()},
		{`PRETTY_NAME="Debian 13"`, "PRETTY_NAME", Accent},
	} {
		found := false
		for _, p := range NewOutput(c.line).Line(0) {
			if strings.Trim(p.Text, " ") == c.word {
				if found = true; p.Style.GetForeground() != c.want.GetForeground() {
					t.Errorf("%q in %q has the colour %v", c.word, c.line, p.Style.GetForeground())
				}
			}
		}
		if !found {
			t.Errorf("%q is no word of its own in %q", c.word, c.line)
		}
	}
	for _, table := range []string{"Filesystem  Size  Used\n/dev/sda1   40G   38G", "UNIT         LOAD    ACTIVE\nssh.service  loaded  active"} {
		if got := NewOutput(table).Line(0)[0].Style.GetForeground(); got != Heading.GetForeground() {
			t.Errorf("the head of %q has the colour %v", table, got)
		}
	}
}
