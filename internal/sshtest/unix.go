package sshtest

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type stream struct {
	io.Reader
	io.Writer
}

func (stream) Close() error { return nil }

// Unix answers as a host of Unix with the files of this computer, with SFTP if wanted.
func Unix(withSFTP bool) Session {
	return func(command string, in io.Reader, out io.Writer) uint32 {
		if name, ok := strings.CutPrefix(command, Subsystem); ok {
			if !withSFTP || name != "sftp" {
				return 1
			}
			s, err := sftp.NewServer(stream{in, out})
			if err == nil {
				_ = s.Serve()
			}
			return 0
		}
		cmd := exec.Command("sh", "-c", command) //nolint:gosec,noctx // that is what a host does
		cmd.Stdout = out
		if c, ok := out.(ssh.Channel); ok {
			cmd.Stderr = c.Stderr()
		}
		stdin, err := cmd.StdinPipe()
		if err != nil || cmd.Start() != nil {
			return 127
		}
		go func() { _, _ = io.Copy(stdin, in); _ = stdin.Close() }()
		if err := cmd.Wait(); err != nil {
			if exit, ok := errors.AsType[*exec.ExitError](err); ok {
				return uint32(exit.ExitCode()) //nolint:gosec // 0 to 255, or -1 after a signal
			}
			return 127
		}
		return 0
	}
}

// Noisy is a host whose shell prints a text at each login, also before SFTP.
func Noisy(text string) Session {
	unix := Unix(true)
	return func(command string, in io.Reader, out io.Writer) uint32 {
		_, _ = io.WriteString(out, text)
		return unix(command, in, out)
	}
}

// Lab starts servers and returns a config for them, with the hosts web01 and web02 with SFTP,
// old without it, and off, where nobody answers. Those in noisy print a text at the login. All have the files of this computer.
func Lab(t testing.TB, noisy ...string) (config string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, text string) string {
		name = filepath.Join(dir, name)
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(name)
	}
	me, private := Key(t, "")
	key, _ := Key(t, "")
	var known strings.Builder
	serve := func(session Session) int {
		port := Serve(t, Only(me.PublicKey(), nil), key, session)
		known.WriteString(knownhosts.Line([]string{net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}, key.PublicKey()) + "\n")
		return port
	}
	web, old := serve(Unix(true)), serve(Unix(false))
	var more strings.Builder
	for _, name := range noisy {
		fmt.Fprintf(&more, "Host %s\n  Port %d\n", name, serve(Noisy("\n\x1b[1mWelcome\x1b[0m to "+name+"\nhave fun\n")))
	}
	return write("config", fmt.Sprintf(`Host web01 web02
  Port %d
Host old
  Port %d
Host off
  Port 1
%sHost *
  HostName 127.0.0.1
  User me
  IdentityAgent none
  IdentitiesOnly yes
  IdentityFile "%s"
  UserKnownHostsFile "%s"
`, web, old, more.String(), write("id", string(private)), write("known", known.String())))
}
