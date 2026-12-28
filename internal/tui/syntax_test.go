package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestRenderOption(t *testing.T) {
	const width = 41
	for _, c := range []struct{ key, value, want string }{
		{"User", "me", "  User me"},
		{"CanonicalDomains", "local ops.example.com example.com lab.example.org", "  CanonicalDomains local ops.example.com\n    example.com lab.example.org"},
		{"Ciphers", "+aes256-gcm@openssh.com,aes128-gcm@openssh.com", "  Ciphers +aes256-gcm@openssh.com,\n    aes128-gcm@openssh.com"},
		{"ProxyCommand", `ssh -W "%h:%p" gate`, `  ProxyCommand ssh -W "%h:%p" gate`},
		{"RemoteCommand", "a\x1b[31mb", "  RemoteCommand a\ufffd[31mb"},
		{"LocalForward", "", "  LocalForward"},
		{"IdentityFile", "~/" + strings.Repeat("ü", 60), ""},
	} {
		lines := renderOption(sshconfig.Option{Key: c.key, Value: c.value}, width)
		text := ansi.Strip(strings.Join(lines, "\n"))
		if c.want != "" && text != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", c.key, text, c.want)
		}
		for _, l := range lines {
			if ansi.StringWidth(l) > width {
				t.Errorf("%s: %q is too long", c.key, l)
			}
		}
		// Nothing may get lost, however long a word is.
		bare := strings.NewReplacer(" ", "", "\n", "")
		if got, want := bare.Replace(text), bare.Replace(c.key+sshconfig.Clean(c.value)); got != want {
			t.Errorf("%s became %s", want, got)
		}
	}
}

func TestSyntaxColours(t *testing.T) {
	useLook("", "", false)
	line := func(key, value string) string {
		return strings.Join(renderOption(sshconfig.Option{Key: key, Value: value}, 80), "\n")
	}
	orange := base.Foreground(palette[3])
	for _, c := range []struct{ got, want string }{
		{line("Compression", "yes"), orange.Render("yes")},
		{line("ControlPersist", "4h"), orange.Render("4h")},
		{line("ControlPath", "~/.ssh/%C"), good.Render("~/.ssh/") + wildcardStyle().Render("%C")},
		{line("HostKeyAlgorithms", "+ssh-rsa"), keywordStyle().Render("+") + base.Render("ssh-rsa")},
		{line("User", "deploy"), accent.Render("  User")},
		{strings.Join(renderBlockTitle(sshconfig.Block{Patterns: []string{"*.example.com", "!gate"}}, 80), ""), wildcardStyle().Render("*") + strong.Render(".example.com")},
		{strings.Join(renderBlockTitle(sshconfig.Block{Match: true, Patterns: []string{"final", "host", "web"}}, 80), ""), accent.Render("host") + " " + strong.Render("web")},
	} {
		if !strings.Contains(c.got, c.want) {
			t.Errorf("%q is missing in %q", c.want, c.got)
		}
	}
}

func TestConfigPieces(t *testing.T) {
	useLook("", "", false)
	for _, line := range []string{
		"Host web01 *.example.com", "  HostName web01.example.com", "  Port=22", "  Port = 22", "", "   ", "# a comment",
		`  ProxyCommand ssh  -W "%h:%p" gate`, "Match final host web", "  Ciphers +aes256-gcm@openssh.com,aes128-gcm@openssh.com", "\tUser me",
	} {
		pieces := configPieces(line)
		if got, want := ansi.Strip(renderPieces(pieces, 200)), strings.ReplaceAll(line, "\t", "  "); got != want {
			t.Errorf("%q became %q", want, got)
		}
	}
	if got := renderPieces(configPieces("  ForwardAgent yes"), 80); !strings.Contains(got, accent.Render("ForwardAgent")) || !strings.Contains(got, base.Foreground(palette[3]).Render("yes")) {
		t.Errorf("no colours: %q", got)
	}
}

// Whatever writes SSH config shows it with the same colours as the details.
func TestPreviewsHaveColours(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	keyword := base.Foreground(palette[3]).Render("yes")
	typed(m, "n", "web01.example.com", "tab", "tab", "tab", "tab", "tab", "tab", "tab", "right")
	if lines, _ := m.formLines(); !strings.Contains(strings.Join(lines, "\n"), keyword) || !m.form.preview.Syntax {
		t.Errorf("the form has no colours:\n%s", strings.Join(lines, "\n"))
	}
	typed(m, "esc")
	m.confirm("Really?", "Save", &edit.Plan{Preview: "Host a\n  Compression yes", Syntax: true}, nil, nil)
	if n := len(m.menu.items); m.menu.items[n-1].pieces == nil || m.menu.items[n-1].pieces[2].style.GetForeground() != accent.GetForeground() {
		t.Errorf("the question has no colours: %+v", m.menu.items[n-1])
	}
}
