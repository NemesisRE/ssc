package tui

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// copiedMsg tells that a text was sent to the clipboard. Only a program can tell
// that it is there, a terminal gives no answer.
type copiedMsg struct {
	text string
	sure bool
}

// destination returns what ssh gets for the selected host or jump host.
func (m *model) destination() (dest string, s sshconfig.Settings, ok bool) {
	i, ok := m.selected()
	switch {
	case !ok:
	case m.tab == tabHosts:
		return m.survey.Hosts[i].Name, m.survey.Settings[i], true
	case m.tab == tabBastions:
		return m.survey.Bastions[i].Dest, m.survey.Bastions[i].Settings, true
	}
	return "", sshconfig.Settings{}, false
}

// sftp hands the terminal to sftp, which starts ssh with the same config.
func (m *model) sftp(dest string, s sshconfig.Settings) tea.Cmd {
	if m.refuseLoop(s) {
		return nil
	}
	program, err := exec.LookPath("sftp")
	if err != nil {
		m.say(i18n.T("sftp cannot be found. It usually comes with ssh."), true)
		return nil
	}
	args := m.control.Via(m.ctx, s)
	if m.resolver.Config != "" {
		args = append(args, "-F", m.resolver.Config)
	}
	cmd := exec.CommandContext(m.ctx, program, append(args, "--", sftpDestination(dest))...) //nolint:gosec // no shell, host follows "--"
	return m.foreground(&session{cmd: cmd}, i18n.Tf("Connection to %s closed.", dest), dest)
}

// sftpDestination writes a destination of ssh the way sftp reads it. There, a path
// can follow after a colon.
func sftpDestination(dest string) string {
	if rest, ok := strings.CutPrefix(dest, "ssh://"); ok {
		return "sftp://" + rest
	}
	at := strings.LastIndex(dest, "@") + 1
	if strings.Contains(dest[at:], ":") && !strings.HasPrefix(dest[at:], "[") {
		return dest[:at] + "[" + dest[at:] + "]"
	}
	return dest
}

// askCopy lists what can be copied for the selected row.
func (m *model) askCopy() {
	dest, s, ok := m.destination()
	if !ok {
		return
	}
	command := []string{"ssh"}
	if m.resolver.Config != "" {
		command = append(command, "-F", m.resolver.Config)
	}
	if strings.HasPrefix(dest, "-") {
		command = append(command, "--")
	}
	name := dest
	if u, err := url.Parse(dest); err == nil && u.Scheme == "ssh" {
		name = u.Hostname()
	}
	d := &menu{title: i18n.Tf("Copy from %s", sshconfig.Clean(dest)), enter: i18n.T("copy")}
	choices := [][2]string{{i18n.T("SSH command"), shellLine(append(command, dest))}, {i18n.T("Name"), name}}
	if s.HostName != name {
		choices = append(choices, [2]string{i18n.T("Address"), s.HostName})
	}
	width := 0
	for _, c := range choices {
		width = max(width, ansi.StringWidth(c[0]))
	}
	for _, c := range choices {
		// A line break in the clipboard would run the command in a shell at once.
		text := sshconfig.Clean(c[1])
		if text == "" {
			continue
		}
		label := c[0] + strings.Repeat(" ", width-ansi.StringWidth(c[0])+2) + text
		d.items = append(d.items, menuItem{label: label, run: func() tea.Cmd {
			m.menu = nil
			return m.copyText(text)
		}})
	}
	m.openMenu(d)
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./+@:%,=~\[\]-]+$`)

// shellLine joins words so that a shell reads the same ones again. Names can come
// from a shared list, so they must not run anything after pasting.
func shellLine(words []string) string {
	out := make([]string, len(words))
	for i, w := range words {
		switch {
		case plainWord.MatchString(w) && !strings.ContainsAny(w, "~[]"):
			out[i] = w
		case runtime.GOOS == "windows": // the same in PowerShell, where '' stands for one
			out[i] = "'" + strings.ReplaceAll(w, "'", "''") + "'"
		default:
			out[i] = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
		}
	}
	return strings.Join(out, " ")
}

// copyText uses the terminal, which also works over ssh, and a program for the
// terminals that cannot do it.
func (m *model) copyText(text string) tea.Cmd {
	program := func() tea.Msg {
		command := clipboardCommand(runtime.GOOS, os.Getenv, exec.LookPath)
		if command == nil {
			return copiedMsg{text: text}
		}
		ctx, cancel := context.WithTimeout(m.ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, command[0], command[1:]...) //nolint:gosec // one of a few fixed programs
		cmd.Stdin = strings.NewReader(text)
		return copiedMsg{text: text, sure: cmd.Run() == nil}
	}
	return tea.Batch(tea.SetClipboard(text), program)
}

func (m *model) copied(msg copiedMsg) {
	if msg.sure {
		m.say(i18n.Tf("Copied: %s", msg.text), false)
		return
	}
	m.say(i18n.Tf("Copied, if your terminal can do it: %s", msg.text), false)
}

// clipboardCommand returns a program that fills the clipboard from its input. Over
// ssh there is none: it would fill the clipboard of the wrong computer.
func clipboardCommand(system string, env func(string) string, find func(string) (string, error)) []string {
	if env("SSH_CONNECTION") != "" || env("SSH_TTY") != "" {
		return nil
	}
	var list [][]string
	switch system {
	case "windows":
		list = [][]string{{"clip"}}
	case "darwin":
		list = [][]string{{"pbcopy"}}
	default:
		if env("WAYLAND_DISPLAY") != "" {
			list = append(list, []string{"wl-copy"})
		}
		if env("DISPLAY") != "" {
			list = append(list, []string{"xclip", "-selection", "clipboard"}, []string{"xsel", "--clipboard", "--input"})
		}
	}
	for _, command := range list {
		if path, err := find(command[0]); err == nil {
			return append([]string{path}, command[1:]...)
		}
	}
	return nil
}
