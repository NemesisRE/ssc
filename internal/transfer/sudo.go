package transfer

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"

	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
)

// With sudo, the SFTP server of the host runs as root, and everything else is as without it.
// The password goes to sudo over the connection, never into a command or a file.

var (
	// ErrPassword says that sudo wants a password.
	ErrPassword = i18n.Error("sudo wants a password")
	// ErrWrongPassword says that sudo has refused it.
	ErrWrongPassword = i18n.Error("wrong password")
)

// Sudo reports whether the session works as root on the hosts.
func (s *Session) Sudo() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sudo
}

// UseSudo says whether the session works as root from now on.
func (s *Session) UseSudo(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sudo = on; !on {
		s.passwords = nil
	}
}

// Like makes the session work as another one does.
func (s *Session) Like(other *Session) {
	other.mu.Lock()
	sudo, passwords := other.sudo, maps.Clone(other.passwords)
	other.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sudo, s.passwords = sudo, passwords
}

func (s *Session) password(host string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.passwords[host]
}

// TrySudo becomes root on some hosts and returns for each of them why that does not work. A
// password that works is kept until the session ends, because a lost connection needs it again.
func (s *Session) TrySudo(ctx context.Context, targets []fleet.Target, password string) map[string]error {
	var mu sync.Mutex
	out := map[string]error{}
	fleet.Each(ctx, targets, func(ctx context.Context, t fleet.Target, _ func(fleet.Result)) (fleet.Result, bool) {
		l := s.link(t.Host, true)
		l.mu.Lock()
		defer l.mu.Unlock()
		var err error
		if l.client == nil {
			err = s.On(t).openRoot(ctx, l, password)
		}
		if err == nil && password != "" {
			s.mu.Lock()
			if s.passwords == nil {
				s.passwords = map[string]string{}
			}
			s.passwords[t.Host] = password
			s.mu.Unlock()
		}
		mu.Lock()
		defer mu.Unlock()
		out[t.Host] = err
		return fleet.Result{Host: t.Host, State: fleet.Done}, false
	}).Wait()
	return out
}

const (
	// sudoPrompt is what sudo says when it waits for the password.
	sudoPrompt = "ssc-sudo:"
	rootReady  = "ssc-ready"
	rootNone   = "ssc-none"
)

// rootServer starts the SFTP server, which no system has in PATH. It says so before, because
// the shell of the login can have said something else.
const rootServer = "for p in /usr/lib/openssh/sftp-server /usr/libexec/openssh/sftp-server /usr/lib/ssh/sftp-server " +
	"/usr/libexec/sftp-server /usr/lib/misc/sftp-server /usr/libexec/ssh/sftp-server /usr/local/libexec/sftp-server " +
	"/run/current-system/sw/libexec/sftp-server; do test -x $p && echo " + rootReady + " && exec $p; done; echo " + rootNone

// needsPassword is how sudo, and the one written in Rust, refuse to go on without asking.
var needsPassword = regexp.MustCompile(`(?i)password is required|authentication is required`)

// sudoSays collects what sudo says and notices its questions.
type sudoSays struct {
	mu    sync.Mutex
	text  bytes.Buffer
	asks  int
	asked chan struct{}
}

func (w *sudoSays) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.text.Write(p)
	for n := strings.Count(w.text.String(), sudoPrompt); w.asks < n; w.asks++ {
		select {
		case w.asked <- struct{}{}:
		default: // it has asked often enough
		}
	}
	return len(p), nil
}

func (w *sudoSays) bytes() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return bytes.Clone(w.text.Bytes())
}

// openRoot starts an SFTP server with sudo. Without a password, sudo must not ask for one:
// a question without an answer would count as a wrong one.
func (r Remote) openRoot(ctx context.Context, l *link, password string) error {
	dir, err := os.MkdirTemp("", "ssc-sudo-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	log := filepath.Join(dir, "log")
	how := "-n"
	if password != "" {
		how = "-S -p " + sudoPrompt
	}
	life, stop := context.WithCancel(context.Background())
	cmd, err := r.command(life, append([]string{"-T", "-E", log, "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=4"}, fleet.Unattended()...),
		"env LC_ALL=C sudo "+how+" -- sh -c '"+rootServer+"'")
	if err != nil {
		stop()
		return err
	}
	said := &sudoSays{asked: make(chan struct{}, 2)}
	cmd.Stderr = said
	in, err := cmd.StdinPipe()
	if err != nil {
		stop()
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		stop()
		return err
	}
	if err := cmd.Start(); err != nil {
		stop()
		return err
	}
	end := func(err error) error {
		stop()
		_ = cmd.Wait()
		return err
	}
	type opened struct {
		client *sftp.Client
		line   string
		err    error
	}
	done := make(chan opened, 1)
	go func() {
		lines := bufio.NewReader(out)
		for {
			line, err := lines.ReadString('\n')
			if line = strings.TrimSpace(line); line == rootNone || err != nil {
				done <- opened{line: line, err: err}
				return
			}
			if line == rootReady {
				c, err := sftp.NewClientPipe(lines, in)
				done <- opened{client: c, line: line, err: err}
				return
			}
		}
	}()
	limit, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	for asks := 0; ; {
		select {
		case <-said.asked:
			if asks++; asks > 1 {
				return end(ErrWrongPassword)
			}
			if _, err := io.WriteString(in, password+"\n"); err != nil {
				return end(err)
			}
		case <-limit.Done():
			_ = end(nil)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return i18n.Error("sudo does not answer")
		case got := <-done:
			if got.err == nil && got.client != nil {
				l.client = got.client
				l.stop = func() { stop(); _ = cmd.Wait() }
				return nil
			}
			if got.line == rootNone {
				return end(i18n.Error("sudo works, but the host has no sftp-server that ssc knows"))
			}
			ended := time.AfterFunc(time.Second, stop)
			_ = in.Close()
			err := cmd.Wait()
			ended.Stop()
			stop()
			text, _ := os.ReadFile(log) //nolint:gosec // our own file
			return r.noSudo(err, text, said.bytes(), password != "")
		}
	}
}

// noSudo says why sudo has not become root.
func (r Remote) noSudo(err error, log, said []byte, answered bool) error {
	exit, _ := errors.AsType[*exec.ExitError](err)
	text := strings.ReplaceAll(fleet.Said(said).Text, sudoPrompt, "")
	switch {
	case needsPassword.MatchString(text) && answered, strings.Contains(text, "incorrect password"):
		return ErrWrongPassword
	case needsPassword.MatchString(text):
		return ErrPassword
	case exit != nil && exit.ExitCode() == 255:
		return r.noConnection(log, said)
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return errors.New(last)
	}
	return i18n.Error("the host has no sudo")
}
