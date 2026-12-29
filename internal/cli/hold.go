package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/NemesisRE/ssc/internal/control"
	"github.com/NemesisRE/ssc/internal/hold"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// holdLogin logs in to a jump host and then keeps the login in the background.
func holdLogin(ctx context.Context, r sshconfig.Resolver, dest, name, file string) error {
	if dest == "" || name == "" || file == "" {
		return i18n.Error("internal command") // only ssc itself uses it
	}
	options, err := r.Options(ctx, dest)
	if err != nil {
		return err
	}
	client, err := hold.Login(ctx, dest, options, askTerminal)
	if err != nil {
		return err
	}
	l, err := hold.Listen(name)
	if err != nil {
		return errors.Join(err, client.Close())
	}
	server, err := hold.NewServer(client, file, control.Target(options))
	if err != nil {
		return errors.Join(err, l.Close(), client.Close())
	}
	defer func() { _ = os.Remove(file) }()
	hold.Detach()
	hold.Serve(ctx, server, l)
	return nil
}

func askTerminal(question string, visible bool) (string, error) {
	fmt.Print(question)
	if !visible && term.IsTerminal(int(os.Stdin.Fd())) {
		answer, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		return string(answer), err
	}
	var answer []byte
	for b := make([]byte, 1); ; {
		if _, err := io.ReadFull(os.Stdin, b); err != nil {
			return "", errors.New(i18n.T("The login was canceled."))
		}
		if b[0] == '\n' {
			return strings.TrimSuffix(string(answer), "\r"), nil
		}
		answer = append(answer, b[0])
	}
}

// cleanLines keeps the lines of a message.
func cleanLines(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = clean(lines[i])
	}
	return strings.Join(lines, "\n")
}
