package tui

import (
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/identity"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// identitiesMsg brings the keys that ssh offers to a host.
type identitiesMsg struct {
	name string
	keys identity.Keys
	home string
	err  error
}

// askIdentities looks which keys ssh offers to the selected host. That needs no
// connection.
func (m *model) askIdentities() tea.Cmd {
	name, _, ok := m.keyTarget()
	if !ok {
		return nil
	}
	dest := name
	if m.tab == tabBastions {
		i, _ := m.selected()
		dest = m.survey.Bastions[i].Dest
	}
	return func() tea.Msg {
		msg := identitiesMsg{name: name}
		options, err := m.resolver.Options(m.ctx, dest)
		if err == nil {
			msg.keys, err = identity.For(m.ctx, options)
		}
		msg.home, _ = sshconfig.HomeDir()
		msg.err = err
		return msg
	}
}

func (m *model) gotIdentities(msg identitiesMsg) {
	if msg.err != nil {
		m.say(sshconfig.Clean(oneLine(msg.err.Error())), true)
		return
	}
	if m.menu != nil || m.form != nil || m.prompt != nil {
		return // the user went on meanwhile
	}
	d := &menu{title: i18n.Tf("SSH keys for %s", msg.name), info: true}
	line := func(pieces ...draw.Piece) { d.items = append(d.items, menuItem{heading: true, pieces: pieces}) }
	text := func(indent int, s string) {
		for _, l := range draw.WrapWords(s, whyWidth) {
			line(draw.Piece{Text: strings.Repeat(" ", indent) + l, Style: draw.Dim})
		}
	}
	k := msg.keys
	key := func(mark draw.Piece, number string, i identity.Key) {
		line(mark, draw.Piece{Text: number, Style: draw.Dim}, draw.Piece{Text: sshconfig.Clean(identityName(i, msg.home)), Style: draw.Strong})
		if i.Fingerprint != "" {
			line(draw.Piece{Text: "     " + i.Type + "  " + i.Fingerprint, Style: draw.Base})
		}
	}

	line(draw.Piece{Text: i18n.T("Agent") + "  ", Style: draw.Heading}, draw.Piece{Text: agentText(k), Style: draw.Base})
	line()
	switch {
	case k.Off:
		line(draw.Piece{Text: i18n.T("PubkeyAuthentication is off, so ssh offers no key."), Style: draw.Bad})
	case len(k.Offered) == 0:
		line(draw.Piece{Text: i18n.T("ssh has no key for this host."), Style: draw.Bad})
		text(0, i18n.T("Create one with ssh-keygen, or name yours with IdentityFile, e opens the form."))
	default:
		line(draw.Piece{Text: i18n.T("ssh offers these keys, in this order:"), Style: draw.Heading})
		for at, i := range k.Offered {
			mark := draw.Piece{Text: draw.StateMark(true), Style: draw.Good}
			if i.State == identity.Locked {
				mark.Style = draw.Heading
			}
			key(mark, draw.Pad(strconv.Itoa(at+1), 3), i)
			text(5, identityState(i, k.AddKeys))
			if at == identity.ServerLimit {
				text(5, i18n.Tf("Most servers hang up after %d keys, so this one and the ones below may never be tried.", identity.ServerLimit))
			}
		}
	}
	if len(k.Useless) > 0 {
		line()
		line(draw.Piece{Text: i18n.T("ssh cannot log in with these:"), Style: draw.Heading})
		for _, i := range k.Useless {
			key(draw.Piece{Text: draw.StateMark(false), Style: draw.Bad}, "   ", i)
			text(5, identityProblem(i))
		}
	}
	if !k.Off && len(k.Offered) > 0 {
		line()
		if len(k.Offered) >= identity.ServerLimit && !k.Only {
			text(0, i18n.T("With IdentityFile and IdentitiesOnly, ssh offers only the key that fits, e sets both."))
		}
		text(0, i18n.T("Offered does not mean accepted: W tries the login and tells whether the host takes one of them."))
	}
	m.openMenu(d)
}

func agentText(k identity.Keys) string {
	switch k.Agent {
	case identity.AgentOff:
		return i18n.T("turned off by the config (IdentityAgent)")
	case identity.AgentSilent:
		return i18n.T("does not answer")
	case identity.NoAgent:
		return i18n.T("not running")
	}
	text := i18n.Tf("running, keys: %d", k.Held)
	if k.Only {
		text += ", " + i18n.T("only those named in the config count (IdentitiesOnly)")
	}
	return text
}

func identityName(k identity.Key, home string) string {
	switch {
	case k.File == "" && k.Comment == "":
		return i18n.T("key without a name")
	case k.File == "":
		return k.Comment
	}
	return fromHome(k.File, home)
}

// fromHome shortens a path in the home directory.
func fromHome(path, home string) string {
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok && home != "" {
		return "~" + string(filepath.Separator) + rest
	}
	return path
}

// identityState tells what happens if the host accepts the key.
func identityState(k identity.Key, addKeys bool) string {
	var parts []string
	switch {
	case k.InAgent && k.File == "":
		parts = append(parts, i18n.T("only in the agent"))
	case k.InAgent:
		parts = append(parts, i18n.T("in the agent"))
	case k.State == identity.Locked && addKeys:
		parts = append(parts, i18n.T("not in the agent, ssh asks for the passphrase once and then adds it"))
	case k.State == identity.Locked:
		parts = append(parts, i18n.T("not in the agent, ssh asks for the passphrase. ssh-add adds it"))
	default:
		parts = append(parts, i18n.T("not in the agent, the file has no passphrase"))
	}
	if k.Hardware {
		parts = append(parts, i18n.T("the security key has to be touched"))
	}
	if !k.Until.IsZero() {
		parts = append(parts, i18n.Tf("valid until %s", i18n.DateTime(k.Until)))
	}
	return strings.Join(parts, ", ")
}

func identityProblem(k identity.Key) string {
	switch k.State {
	case identity.Missing:
		return i18n.T("the config names this file, but it does not exist")
	case identity.PublicOnly:
		return i18n.T("only the public key is here, and the agent does not have the private one")
	case identity.TooOpen:
		return i18n.T("others may read the file, so ssh ignores it. This helps:") + " chmod 600 " + filepath.Base(k.File)
	case identity.Expired:
		if !k.Until.IsZero() {
			return i18n.Tf("the certificate is not valid now, it ends on %s", i18n.DateTime(k.Until))
		}
		return i18n.T("the certificate is not valid now")
	}
	return i18n.T("not a key that ssc can read, or no access to the file")
}
