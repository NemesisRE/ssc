package tui

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/desktop"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// webForwards are the forwards of a tunnel that a browser on this computer can use.
func webForwards(s sshconfig.Settings) []sshconfig.Forward {
	var out []sshconfig.Forward
	for _, f := range s.Forwards {
		if f.Kind == sshconfig.LocalForward && localAddress(f.Listen) != "" {
			out = append(out, f)
		}
	}
	return out
}

// localAddress returns where a forward answers on this computer, or "" for a socket.
func localAddress(listen string) string {
	host, port := "", listen
	if strings.Contains(listen, ":") {
		var err error
		if host, port, err = net.SplitHostPort(listen); err != nil {
			return ""
		}
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return ""
	}
	if ip := net.ParseIP(host); host == "" || host == "*" || ip != nil && ip.IsUnspecified() {
		host = "localhost"
	}
	return net.JoinHostPort(host, port)
}

// openBrowser shows the service behind the selected tunnel.
func (m *model) openBrowser() tea.Cmd {
	i, ok := m.selected()
	if !ok {
		return nil
	}
	at := m.tunnels()[i]
	h, list := m.survey.Hosts[at], webForwards(m.survey.Settings[at])
	switch {
	case len(list) == 0:
		m.say(i18n.T("Only a tunnel to a service (-L) can be opened in the browser."), false)
		return nil
	case !m.open.tunnels[h.Name]:
		m.say(i18n.Tf("Tunnel %s is not running, Enter starts it", h.Name), true)
		return nil
	case len(list) == 1:
		return m.browse(list[0])
	}
	d := &menu{title: i18n.T("Open in the browser"), enter: i18n.T("open")}
	for _, f := range list {
		d.items = append(d.items, menuItem{label: sshconfig.Clean(f.Listen + " → " + f.Target), run: func() tea.Cmd {
			m.menu = nil
			return m.browse(f)
		}})
	}
	m.openMenu(d)
	return nil
}

func (m *model) browse(f sshconfig.Forward) tea.Cmd {
	m.say(i18n.Tf("Asking %s …", localAddress(f.Listen)), false)
	open := m.showURL
	if open == nil {
		open = desktop.Open
	}
	return func() tea.Msg {
		address := localAddress(f.Listen)
		scheme, err := desktop.WebScheme(m.ctx, address, f.Target)
		if err != nil {
			return actionMsg{err: err}
		}
		u := url.URL{Scheme: scheme, Host: address, Path: "/"}
		err = open(m.ctx, u.String())
		if errors.Is(err, desktop.ErrNoBrowser) {
			return actionMsg{done: i18n.Tf("There is no browser here. The address on this computer is %s", u.String())}
		}
		if err != nil {
			return actionMsg{err: errors.New(i18n.Tf("The browser does not start, please open %s: %v", u.String(), err))}
		}
		return actionMsg{done: i18n.Tf("%s opened in the browser", u.String())}
	}
}
