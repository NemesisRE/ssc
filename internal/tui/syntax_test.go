package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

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
