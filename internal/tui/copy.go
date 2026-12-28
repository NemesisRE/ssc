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

// transfers returns the start of commands that copy files, for the clipboard. The
// path on the host belongs right behind the colon. Without any path, scp only
// explains itself and rsync only lists files, so nothing is copied by accident.
func transfers(dest, config string, rsync bool) (scp, sync []string) {
	host, port := dest, ""
	if u, err := url.Parse(dest); err == nil && u.Scheme == "ssh" {
		if host, port = u.Hostname(), u.Port(); strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		if u.User != nil {
			host = u.User.Username() + "@" + host
		}
	} else if at := strings.LastIndex(dest, "@") + 1; strings.Contains(dest[at:], ":") && !strings.HasPrefix(dest[at:], "[") {
		host = dest[:at] + "[" + dest[at:] + "]" // an IPv6 address
	}
	scp, sync = []string{"scp", "-r"}, []string{"rsync", "-av"}
	var ssh []string
	if config != "" {
		file := config
		if !plainWord.MatchString(file) { // quoted as rsync reads it
			file = "'" + strings.ReplaceAll(file, "'", "''") + "'"
		}
		scp, ssh = append(scp, "-F", config), append(ssh, "-F", file)
	}
	if port != "" {
		scp, ssh = append(scp, "-P", port), append(ssh, "-p", port)
	}
	if ssh != nil {
		sync = append(sync, "-e", "ssh "+strings.Join(ssh, " "))
	}
	if strings.HasPrefix(host, "-") {
		scp, sync = append(scp, "--"), append(sync, "--")
	}
	if !rsync {
		return append(scp, host+":"), nil
	}
	return append(scp, host+":"), append(sync, host+":")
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
	_, err := exec.LookPath("rsync")
	scp, sync := transfers(dest, m.resolver.Config, err == nil)
	choices = append(choices, [2]string{"scp", shellLine(scp)})
	if sync != nil {
		choices = append(choices, [2]string{"rsync", shellLine(sync)})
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
