package tui

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/detach"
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
		open = showURL
	}
	return func() tea.Msg {
		address := localAddress(f.Listen)
		scheme, err := webScheme(m.ctx, address, f.Target)
		if err != nil {
			return actionMsg{err: err}
		}
		u := url.URL{Scheme: scheme, Host: address, Path: "/"}
		err = open(m.ctx, u.String())
		if errors.Is(err, errNoBrowser) {
			return actionMsg{done: i18n.Tf("There is no browser here. The address on this computer is %s", u.String())}
		}
		if err != nil {
			return actionMsg{err: errors.New(i18n.Tf("The browser does not start, please open %s: %v", u.String(), err))}
		}
		return actionMsg{done: i18n.Tf("%s opened in the browser", u.String())}
	}
}

const askWeb = 5 * time.Second

// webScheme finds out whether a service speaks HTTPS or HTTP. target is where the tunnel
// leads, a proxy there may only know that name.
func webScheme(ctx context.Context, address, target string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, askWeb)
	defer cancel()
	ask := func(talk func(net.Conn) bool) (bool, error) {
		conn, err := new(net.Dialer).DialContext(ctx, "tcp", address)
		if err != nil {
			return false, err
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(askWeb / 2))
		return talk(conn), nil
	}
	// TLS first: many servers answer HTTP on their port for HTTPS, but only with an error.
	secure, err := ask(func(conn net.Conn) bool {
		name, _, _ := net.SplitHostPort(target)
		// This only looks who answers. The browser checks the certificate.
		err := tls.Client(conn, &tls.Config{ServerName: name, InsecureSkipVerify: true}).HandshakeContext(ctx) //nolint:gosec // see above
		var alert *net.OpError
		return err == nil || errors.As(err, &alert) && alert.Op == "remote error" // only TLS sends an alert
	})
	if err != nil {
		return "", err
	}
	if secure {
		return "https", nil
	}
	plain, err := ask(func(conn net.Conn) bool {
		answer := make([]byte, 5)
		_, err := io.WriteString(conn, "HEAD / HTTP/1.1\r\nHost: "+address+"\r\nConnection: close\r\n\r\n")
		if err == nil {
			_, err = io.ReadFull(conn, answer)
		}
		return err == nil && string(answer) == "HTTP/"
	})
	switch {
	case err != nil:
		return "", err
	case !plain:
		return "", errors.New(i18n.Tf("%s answers neither with HTTP nor with HTTPS, so ssc does not open the browser", target))
	}
	return "http", nil
}

var errNoBrowser = i18n.Error("There is no browser here.")

// showURL starts the browser of the user.
func showURL(ctx context.Context, address string) error {
	command := browserCommand(runtime.GOOS, os.Getenv, exec.LookPath)
	if command == nil {
		return errNoBrowser
	}
	// The first window of a browser is this very process, so it must not end with ssc.
	cmd := exec.CommandContext(context.WithoutCancel(ctx), command[0], append(command[1:], address)...) //nolint:gosec // one of a few fixed programs, no shell
	detach.FromTerminal(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		return nil
	}
}

// browserCommand returns the program that opens an address, without the address. Over ssh
// there is none, because the user sits at another computer.
func browserCommand(system string, env func(string) string, find func(string) (string, error)) []string {
	if env("SSH_CONNECTION") != "" || env("SSH_TTY") != "" {
		return nil
	}
	var list [][]string
	switch system {
	case "windows":
		list = [][]string{{"rundll32", "url.dll,FileProtocolHandler"}}
	case "darwin":
		list = [][]string{{"open"}}
	default:
		if env("WSL_DISTRO_NAME") != "" { // the browser of Windows
			list = append(list, []string{"wslview"})
		}
		if env("DISPLAY") != "" || env("WAYLAND_DISPLAY") != "" {
			list = append(list, []string{"xdg-open"})
		}
	}
	for _, command := range list {
		if path, err := find(command[0]); err == nil {
			return append([]string{path}, command[1:]...)
		}
	}
	return nil
}
