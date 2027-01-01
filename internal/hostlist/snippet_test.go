package hostlist

import (
	"slices"
	"strings"
	"testing"
)

const snippetList = `version: 1
# What we often need.
snippets:
  - name: disk # the most used one
    description: Free space
    command: df -h
  # Several lines.
  - name: reboot-needed
    command: |
      # Debian and Ubuntu
      if [ -e /var/run/reboot-required ]; then

        echo yes
      fi

  - name: load
    command: "uptime"
hosts:
  - {name: web01.example.com}
`

func TestSnippets(t *testing.T) {
	l, err := Parse([]byte(snippetList))
	if err != nil || len(l.Snippets) != 3 {
		t.Fatalf("%v, %+v", err, l.Snippets)
	}
	reboot := l.Snippets[1]
	if want := "# Debian and Ubuntu\nif [ -e /var/run/reboot-required ]; then\n\n  echo yes\nfi\n"; reboot.Command != want {
		t.Fatalf("command %q", reboot.Command)
	}
	apply := func(c SnippetChange) string {
		t.Helper()
		out, err := c.Apply([]byte(snippetList))
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	// Everything around the change stays, in every direction.
	gone := apply(SnippetChange{Old: &reboot})
	if strings.Contains(gone, "Debian") || strings.Contains(gone, "fi\n") || !strings.Contains(gone, "- name: disk # the most used one\n") || !strings.Contains(gone, "- name: load") {
		t.Errorf("deleted:\n%s", gone)
	}
	next := reboot
	next.Command = "test -e /var/run/reboot-required\necho $?\n"
	changed := apply(SnippetChange{Old: &reboot, New: &next})
	if !strings.Contains(changed, "    command: |\n      test -e /var/run/reboot-required\n      echo $?\n") || !strings.Contains(changed, "  # Several lines.\n") || strings.Contains(changed, "Debian") {
		t.Errorf("changed:\n%s", changed)
	}
	last := l.Snippets[2]
	long := Snippet{Name: "new", Command: strings.Repeat("echo something long; ", 30) + "\ttabbed\nline  \n\nend"}
	for _, c := range []SnippetChange{{New: &long}, {Old: &last, New: &long}, {Old: &last}} {
		if out := apply(c); !strings.Contains(out, "\nhosts:\n  - {name: web01.example.com}\n") {
			t.Errorf("%s:\n%s", c.Title(), out)
		}
	}
	// Somebody else was faster.
	other := reboot
	other.Command = "true"
	if _, err := (SnippetChange{Old: &other}).Apply([]byte(snippetList)); err == nil {
		t.Error("a snippet that has changed was deleted")
	}
}

func TestSnippetCheck(t *testing.T) {
	for _, s := range []Snippet{
		{Name: "", Command: "true"},
		{Name: " a", Command: "true"},
		{Name: "a\u200bb", Command: "true"},
		{Name: strings.Repeat("a", 61), Command: "true"},
		{Name: "a", Description: "one\ntwo", Command: "true"},
		{Name: "a"},
		{Name: "a", Command: " \n"},
		{Name: "a", Command: "true\r\nrm x"},
		{Name: "a", Command: "echo \x1b[2K"},
		{Name: "a", Command: "echo \u202e"},
		{Name: "a", Command: "echo \u00a0"},
		{Name: "a", Command: "echo \u3164"},
		{Name: "a", Command: "echo \ufe0f"},
		{Name: "a", Command: strings.Repeat("a", maxCommand+1)},
	} {
		if len(s.Check()) == 0 {
			t.Errorf("%+v is accepted", s)
		}
	}
	if err := (Snippet{Name: "Größe prüfen", Description: "Für alle", Command: "du -sh /var\n\techo 'äöü €'"}).Check(); len(err) > 0 {
		t.Error(err)
	}
	if err := (Snippet{Name: "a", Command: "echo \u202e"}).Check(); !strings.Contains(err[0].Error(), "U+202E") {
		t.Error(err)
	}
	_, found := Check([]byte("version: 1\nsnippets:\n  - name: a\n    command: 'true'\n  - name: A\n    command: \"echo \\u202E\"\n"))
	if len(found) != 2 || found[0].Line != 5 || found[1].Line != 6 {
		t.Errorf("%+v", found)
	}
	if _, found := Check([]byte("version: 1\nsnippets:\n  - {name: a, command: ls}\n")); len(found) > 0 {
		t.Errorf("a list with nothing but snippets: %+v", found)
	}
}

// Nobody may take over a command without having seen all of it.
func TestSnippetDiff(t *testing.T) {
	a, b := Snippet{Name: "a", Command: "one\ntwo"}, Snippet{Name: "a", Command: "one\nthree"}
	lines := List{Snippets: []Snippet{b}}.Diff(List{Snippets: []Snippet{a, {Name: "gone", Command: "x"}}}).All()
	if want := []string{"~ a", "  - │ one", "  - │ two", "  + │ one", "  + │ three", "- gone"}; !slices.Equal(lines, want) {
		t.Errorf("%q", lines)
	}
	b = Snippet{Name: "a", Description: "new text", Command: a.Command}
	if lines := (SnippetChange{Old: &a, New: &b}).Diff().All(); !slices.Equal(lines, []string{"~ a: new text", "  │ one", "  │ two"}) {
		t.Errorf("%q", lines)
	}
}

func TestSnippetTitle(t *testing.T) {
	a, b := Snippet{Name: "a"}, Snippet{Name: "b"}
	for want, c := range map[string]SnippetChange{"Add snippet b": {New: &b}, "Remove snippet a": {Old: &a}, "Change snippet a": {Old: &a, New: &b}} {
		if got := c.Title(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestInteractiveSnippet(t *testing.T) {
	old := Snippet{Name: "a", Command: "pm2 status"}
	now := old
	now.Interactive = true
	c := SnippetChange{Old: &old, New: &now}
	if got := c.Diff().Snippets; len(got) != 2 || got[0] != "~ a (interactive shell)" {
		t.Errorf("nobody sees the change: %q", got)
	}
	data, err := c.Apply([]byte("version: 1\nsnippets:\n  - name: a # why\n    command: pm2 status\n"))
	if err != nil || !strings.Contains(string(data), "interactive: true") || !strings.Contains(string(data), "# why") {
		t.Fatalf("%v\n%s", err, data)
	}
	if data, err = (SnippetChange{Old: &now, New: &old}).Apply(data); err != nil || strings.Contains(string(data), "interactive") {
		t.Errorf("%v\n%s", err, data)
	}
}
