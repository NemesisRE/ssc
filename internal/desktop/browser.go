// Package desktop reaches the programs around the terminal: the browser and the clipboard.
package desktop

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/NemesisRE/ssc/internal/detach"
	"github.com/NemesisRE/ssc/internal/i18n"
)

const askWeb = 5 * time.Second

// WebScheme finds out whether a service speaks HTTPS or HTTP. target is where the tunnel
// leads, a proxy there may only know that name.
func WebScheme(ctx context.Context, address, target string) (string, error) {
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
		// This only looks who answers, and the browser checks the certificate. So ssc trusts
		// nobody: whoever shows a certificate speaks TLS, and the connection ends there.
		err := tls.Client(conn, &tls.Config{ServerName: cmp.Or(name, "localhost"), RootCAs: x509.NewCertPool()}).HandshakeContext(ctx)
		var refused *tls.CertificateVerificationError
		var alert *net.OpError
		return err == nil || errors.As(err, &refused) ||
			errors.As(err, &alert) && alert.Op == "remote error" // only TLS sends an alert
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

// ErrNoBrowser means that the user has to open the address somewhere else.
var ErrNoBrowser = i18n.Error("There is no browser here.")

// Open starts the browser of the user.
func Open(ctx context.Context, address string) error {
	command := browserCommand(runtime.GOOS, os.Getenv, exec.LookPath)
	if command == nil {
		return ErrNoBrowser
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
