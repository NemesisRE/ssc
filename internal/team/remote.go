package team

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/NemesisRE/ssc/internal/detach"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// A list can also be a file on another computer, usually a jump host. ssh reads
// it with the settings and the login of the user.

// ExitMissing is the exit code of RemoteCommand if the file does not exist.
const ExitMissing = 44

// SplitRemote takes an address like that of scp apart, such as
// bastion:/srv/ssc/hosts.yaml. ok is false for repositories and local files.
func SplitRemote(address string) (host, path string, ok bool) {
	host, path, ok = strings.Cut(address, ":")
	if !ok || IsGit(address) || len(host) < 2 || strings.ContainsAny(host, `/\`) { // C: is a drive
		return "", "", false
	}
	return host, path, true
}

func (s Source) checkRemote() error {
	bad := func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }
	if strings.HasPrefix(s.SSH, "-") || strings.ContainsFunc(s.SSH, bad) {
		return errors.New(i18n.Tf("%q is not the name of a host.", s.SSH))
	}
	if s.Path == "" || strings.ContainsFunc(s.Path, unicode.IsControl) {
		return errors.New(i18n.Tf("The list %s needs the path of the file on %s", s.Name, s.SSH))
	}
	return nil
}

func (s Source) remoteFile() string { return filepath.Join(s.Dir, "fetched.yaml") }

// Remote is what ssh reads from the other computer.
type Remote struct {
	source Source
	data   bytes.Buffer
}

// Write takes the output of ssh.
func (r *Remote) Write(p []byte) (int, error) {
	if r.data.Len()+len(p) > maxFile {
		return 0, errors.New(i18n.T("The file is too large."))
	}
	return r.data.Write(p)
}

// Save keeps the file for Read.
func (r *Remote) Save() error { return xdg.WriteFile(r.source.remoteFile(), r.data.Bytes()) }

// sshOptions leave nothing of the user's settings that would disturb a command.
var sshOptions = []string{
	"-T",
	"-o", "ControlMaster=no", // use a shared connection, but do not become one
	"-o", "ClearAllForwardings=yes",
	"-o", "PermitLocalCommand=no",
	"-o", "RemoteCommand=none",
}

// RemoteCommand returns the command that reads the file, and the place for its
// output. It may ask for a login on the terminal.
func (s Source) RemoteCommand(ctx context.Context, options ...string) (*exec.Cmd, *Remote, error) {
	if err := s.Check(); err != nil {
		return nil, nil, err
	}
	options = append(options, sshOptions...)
	path := quote(s.remotePath())
	args := append(s.Resolver.Args(s.SSH, options...), fmt.Sprintf("test -e %s || exit %d; cat -- %s", path, ExitMissing, path))
	cmd := exec.CommandContext(ctx, s.Resolver.Program(), args...) //nolint:gosec // no shell here, the host follows "--"
	out := &Remote{source: s}
	cmd.Stdout = out
	return cmd, out, nil
}

// remotePath is the path as the shell over there needs it. Without ~/ it starts
// at home too.
func (s Source) remotePath() string {
	path := strings.TrimPrefix(s.Path, "~/")
	if strings.HasPrefix(path, "-") {
		path = "./" + path
	}
	return path
}

// quote protects a text from the shell on the other computer.
func quote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

// Failed explains an error of the command from RemoteCommand.
func (s Source) Failed(err error) error {
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if exit.ExitCode() == ExitMissing {
			_ = os.Remove(s.remoteFile())
			return &MissingError{Path: s.SSH + ":" + s.Path}
		}
		return errors.New(i18n.Tf("ssh could not read the list on %s.", s.SSH))
	}
	return err
}

func (s Source) fetchRemote(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	// Without LogLevel, a greeting of the server would look like an error.
	cmd, out, err := s.RemoteCommand(ctx, "-o", "BatchMode=yes", "-o", "LogLevel=ERROR")
	if err != nil {
		return err
	}
	detach.FromTerminal(cmd)
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New(i18n.Tf("%s does not answer.", s.SSH))
		}
		if gone, ok := errors.AsType[*MissingError](s.Failed(err)); ok {
			return gone
		}
		return errors.New(message(stderr.Bytes(), err))
	}
	return out.Save()
}

// Exit codes of the script below, besides ExitMissing.
const (
	exitReadOnly = 47
	exitNoFolder = 48
)

// probeScript shows the file like RemoteCommand and tells by its exit code whether
// the user can write there. It must be one line, see saveScript.
const probeScript = `f=$1; d=$(dirname -- "$f"); w=0; [ -w "$d" ] || w=1; ` +
	`if [ -e "$f" ]; then cat -- "$f" || exit 1; [ -w "$f" ] || w=1; [ $w = 0 ] || exit 47; ` +
	`else [ $w = 0 ] && exit 44; exit 48; fi`

func (s Source) probeRemote(ctx context.Context, t *Terminal) (f Found) {
	options := sshOptions
	if t == nil {
		options = append([]string{"-o", "BatchMode=yes", "-o", "LogLevel=ERROR"}, options...)
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, fetchTimeout)
		defer cancel()
	}
	args := append(s.Resolver.Args(s.SSH, options...), "exec sh -c "+quote(probeScript)+" ssc "+quote(s.remotePath()))
	cmd := exec.CommandContext(ctx, s.Resolver.Program(), args...) //nolint:gosec // no shell here, the host follows "--"
	out := &Remote{source: s}
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = out, &stderr
	if t != nil {
		cmd.Stdin, cmd.Stderr = t.In, t.ErrOut
	} else {
		detach.FromTerminal(cmd)
		cmd.WaitDelay = time.Second
	}
	err := cmd.Run()
	code := 0
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exit.ExitCode()
	}
	denied := errors.New(i18n.Tf("You may not write %s on %s. ssc needs access to the file and its folder.", s.Path, s.SSH))
	switch {
	case t == nil && ctx.Err() != nil:
		f.Read = errors.New(i18n.Tf("%s does not answer.", s.SSH))
	case code == exitNoFolder:
		f.Write = denied
		fallthrough
	case code == ExitMissing:
		f.Read = &MissingError{Path: s.SSH + ":" + s.Path}
	case err != nil && code != exitReadOnly:
		f.Read = errors.New(message(stderr.Bytes(), s.Failed(err)))
	default:
		if code == exitReadOnly {
			f.Write = denied
		}
		f.List, f.Read = Parse(out.data.Bytes())
	}
	return f
}
