package transfer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"

	"github.com/NemesisRE/ssc/internal/connect"
	"github.com/NemesisRE/ssc/internal/detach"
	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// patience is how long a host has for an answer after the login.
const patience = 30 * time.Second

// ErrNoSFTP says that a host lets nobody look into its folders.
var ErrNoSFTP = errors.New("no SFTP")

// Session keeps the connections to the hosts while somebody looks into their folders.
type Session struct {
	SSH  sshconfig.Resolver
	Self string // the program of ssc, for connections that it holds

	mu        sync.Mutex
	hosts     map[string]*link
	sudo      bool              // as root from now on
	passwords map[string]string // for sudo, by host, only in memory

	tools sync.Once
	scp   [2]int // the version of OpenSSH
	rsync rsyncKind
	// rsyncProgram is its path, or only its name if a shell finds the same one.
	rsyncProgram string
}

// link is the connection to a host.
type link struct {
	mu     sync.Mutex
	client *sftp.Client
	stop   func()
	none   bool // the host has no SFTP
}

// Close ends all connections.
func (s *Session) Close() {
	s.mu.Lock()
	hosts := s.hosts
	s.hosts, s.passwords, s.sudo = nil, nil, false
	s.mu.Unlock()
	for _, l := range hosts {
		l.mu.Lock()
		l.drop()
		l.mu.Unlock()
	}
}

func (l *link) drop() {
	if l.client != nil {
		l.stop()
		l.client = nil
	}
}

// link returns the connection to a host. The one as root is another one.
func (s *Session) link(host string, root bool) *link {
	if root {
		host += "\x00root"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hosts == nil {
		s.hosts = map[string]*link{}
	}
	if s.hosts[host] == nil {
		s.hosts[host] = &link{}
	}
	return s.hosts[host]
}

// On is a host as a place for files.
func (s *Session) On(t fleet.Target) Remote { return Remote{session: s, target: t, root: s.Sudo()} }

// Remote is a host.
type Remote struct {
	session *Session
	target  fleet.Target
	root    bool // with sudo
}

// Join adds a name to a folder.
func (Remote) Join(dir, name string) string { return path.Join(dir, name) }

// Up returns the folder above, or "" if there is none.
func (Remote) Up(dir string) string { return upRemote(dir) }

// Home is where a login starts.
func (r Remote) Home(ctx context.Context) (home string, err error) {
	err = r.do(ctx, func(c *sftp.Client) error {
		home, err = c.RealPath(".")
		return err
	})
	return home, err
}

// List returns what is in a folder, folders first.
func (r Remote) List(ctx context.Context, dir string) ([]Entry, error) {
	var out []Entry
	err := r.do(ctx, func(c *sftp.Client) (err error) {
		out, err = list(c, dir)
		return err
	})
	return out, err
}

func list(c *sftp.Client, dir string) (out []Entry, err error) {
	all, err := c.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, info := range all {
		name := info.Name()
		if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
			continue // no host may lead a path somewhere else
		}
		link := info.Mode()&os.ModeSymlink != 0
		if link {
			if to, err := c.Stat(path.Join(dir, name)); err == nil {
				info = to
			}
		}
		e := entry(name, info)
		e.Link = link
		out = append(out, e)
	}
	sortEntries(out)
	return out, nil
}

// Has returns an error if a folder is not there.
func (r Remote) Has(ctx context.Context, dir string) error {
	e, err := r.stat(ctx, dir)
	if err == nil && !e.Dir {
		return os.ErrNotExist
	}
	return err
}

// stat returns what is at a path. Without anything there, the error is os.ErrNotExist.
func (r Remote) stat(ctx context.Context, name string) (e Entry, err error) {
	err = r.do(ctx, func(c *sftp.Client) error {
		info, err := c.Stat(name)
		if err == nil {
			e = entry(path.Base(name), info)
		}
		return err
	})
	return e, err
}

func (r Remote) mkdir(ctx context.Context, dir string) error {
	return r.do(ctx, func(c *sftp.Client) error { return c.MkdirAll(dir) })
}

// settled is an error that ssc found itself, over a connection that works.
type settled struct{ error }

// do asks a host. A connection that was lost in the meantime is opened again.
func (r Remote) do(ctx context.Context, ask func(*sftp.Client) error) error {
	l := r.session.link(r.target.Host, r.root)
	l.mu.Lock()
	defer l.mu.Unlock()
	for {
		used := l.client != nil
		if err := r.open(ctx, l); err != nil {
			return err
		}
		client := l.client
		done := make(chan error, 1)
		go func() { done <- ask(client) }()
		var err error
		timer := time.NewTimer(patience)
		select {
		case err = <-done:
		case <-ctx.Done():
			err = ctx.Err()
		case <-timer.C:
			err = i18n.Error("the host does not answer")
		}
		timer.Stop()
		var answer *sftp.StatusError
		var finding settled
		switch {
		case errors.As(err, &finding):
			return finding.error
		case err == nil, errors.Is(err, os.ErrNotExist), errors.Is(err, os.ErrPermission):
			return err
		case errors.As(err, &answer) && !errors.Is(err, sftp.ErrSSHFxConnectionLost):
			return err
		}
		l.drop()
		if !used || ctx.Err() != nil || !errors.Is(err, sftp.ErrSSHFxConnectionLost) && !errors.Is(err, io.EOF) {
			return err
		}
	}
}

// open starts ssh with the SFTP of the host, unless it is running already.
func (r Remote) open(ctx context.Context, l *link) error {
	switch {
	case l.client != nil:
		return nil
	case l.none:
		return ErrNoSFTP
	case r.root:
		return r.openRoot(ctx, l, r.session.password(r.target.Host))
	}
	dir, err := os.MkdirTemp("", "ssc-sftp-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	log := filepath.Join(dir, "log")
	life, stop := context.WithCancel(context.Background())
	cmd, err := r.command(life, append([]string{"-s", "-T", "-E", log, "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=4"}, fleet.Unattended()...), "sftp")
	if err != nil {
		stop()
		return err
	}
	var said bytes.Buffer
	cmd.Stderr = &said // of the ssh that goes to the jump host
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
	heard := &opening{}
	type opened struct {
		client *sftp.Client
		err    error
	}
	done := make(chan opened, 1)
	go func() {
		c, err := sftp.NewClientPipe(io.TeeReader(out, heard), in)
		done <- opened{c, err}
	}()
	// ssh limits the time for the connection by itself, and this one is for all of it.
	limit, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	var got opened
	select {
	case got = <-done:
	case <-limit.Done():
		stop()
		_ = cmd.Wait()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return i18n.Error("the host does not answer")
	}
	if got.err == nil {
		heard.end()
		l.client = got.client
		l.stop = func() { stop(); _ = cmd.Wait() }
		return nil
	}
	_ = in.Close()
	ended := time.AfterFunc(time.Second, stop) // something else than SFTP may have answered
	if heard.isText() {
		_, _ = io.Copy(heard, io.LimitReader(out, maxOpening))
		stop()
		_ = cmd.Wait()
		ended.Stop()
		// Not remembered, because somebody can put it right while ssc is running.
		first, _, _ := strings.Cut(strings.TrimSpace(fleet.Said(heard.said).Text), "\n")
		return errors.New(i18n.Tf("the host answers with text instead of SFTP, which breaks every copy, often an echo in its ~/.bashrc: %s", first))
	}
	err = cmd.Wait()
	ended.Stop()
	stop()
	text, _ := os.ReadFile(log) //nolint:gosec // our own file
	exit, _ := errors.AsType[*exec.ExitError](err)
	silent := len(bytes.TrimSpace(text))+len(bytes.TrimSpace(said.Bytes())) == 0 // so it is over a shared connection
	if exit == nil || exit.ExitCode() != 255 || silent || refused.Match(text) || refused.Match(said.Bytes()) {
		l.none = true
		return ErrNoSFTP
	}
	return r.noConnection(text, said.Bytes())
}

// maxOpening is how much of a text at the login is worth reading.
const maxOpening = 1024

// opening keeps the first bytes that a host sends, until SFTP has begun.
type opening struct {
	said []byte
	over atomic.Bool
}

func (o *opening) Write(p []byte) (int, error) {
	if !o.over.Load() {
		o.said = append(o.said, p[:min(len(p), maxOpening-len(o.said))]...)
	}
	return len(p), nil
}

func (o *opening) end() { o.over.Store(true) }

// isText reports whether the host has said something else than SFTP. That begins with the length
// of a message, of which the first byte is always 0.
func (o *opening) isText() bool { return len(o.said) > 0 && o.said[0] != 0 }

// noConnection says why ssh has not connected.
func (r Remote) noConnection(log, said []byte) error {
	if why := fleet.Why(r.target, string(log), fleet.Said(said).Text); why != "" {
		return errors.New(why)
	}
	return i18n.Error("no connection")
}

// refused is how ssh says that a host has no such subsystem.
var refused = regexp.MustCompile(`request failed on channel`)

// command is the real ssh to a host with a command, over a shared connection if there is one.
func (r Remote) command(ctx context.Context, options []string, command string) (*exec.Cmd, error) {
	program, args, env, err := connect.Quiet(ctx, r.session.Self, append(r.session.SSH.Args(r.target.Host, options...), command))
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // no shell here, the host follows "--"
	cmd.Env = env
	detach.FromTerminal(cmd)
	cmd.WaitDelay = time.Second
	return cmd, nil
}

// abilities is what only a shell on the host can tell. Without an answer, nothing is known.
type abilities struct {
	known, writable bool
	rsync           rsyncKind
}

func (r Remote) abilities(ctx context.Context, dir string) (a abilities) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	// Other shells than those of Unix do not get to the first echo.
	cmd, err := r.command(ctx, append([]string{"-T"}, fleet.Unattended()...),
		"test -d / && echo ssc-unix; test -w "+quote(dir)+" && echo ssc-writable; rsync --version 2>/dev/null")
	if err != nil {
		return a
	}
	out, _ := cmd.Output()
	for l := range strings.Lines(string(out)) {
		switch strings.TrimSpace(l) {
		case "ssc-unix":
			a.known = true
		case "ssc-writable":
			a.writable = true
		}
	}
	a.rsync = kindOf(string(out))
	return a
}

var (
	sshVersion   = regexp.MustCompile(`^OpenSSH_(?:for_Windows_)?(\d+)\.(\d+)`)
	rsyncVersion = regexp.MustCompile(`(?m)^rsync\s+version v?(\d+)\.(\d+)`)
)

// rsyncKind is what an rsync can do.
type rsyncKind int

const (
	noRsync rsyncKind = iota
	// oldRsync is the one that macOS brings along: openrsync, which calls itself compatible with
	// 2.6.9, and before macOS 15 that version itself. A shell on the host reads its paths.
	oldRsync
	// middleRsync, from 3.0 on, hands paths on without a shell, if the other side can do it too.
	middleRsync
	// newRsync, from 3.1 on, also says how far the whole copy is.
	newRsync
)

func kindOf(text string) rsyncKind {
	switch v := version(rsyncVersion, text); {
	case v[0] > 3 || v[0] == 3 && v[1] >= 1:
		return newRsync
	case v[0] == 3:
		return middleRsync
	case v[0] == 2 && v[1] >= 6:
		return oldRsync
	}
	return noRsync
}

func version(of *regexp.Regexp, text string) (v [2]int) {
	if m := of.FindStringSubmatch(text); m != nil {
		v[0], _ = strconv.Atoi(m[1])
		v[1], _ = strconv.Atoi(m[2])
	}
	return v
}

// look finds out what the programs on this computer can do.
func (s *Session) look() {
	s.tools.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), patience)
		defer cancel()
		said, _ := exec.CommandContext(ctx, s.SSH.Program(), "-V").CombinedOutput() //nolint:gosec // the ssh of the user
		s.scp = version(sshVersion, string(said))
		if runtime.GOOS != "windows" { // there it would need an ssh and paths of its own
			s.rsyncProgram, s.rsync = findRsync(ctx, homebrew())
		}
	})
}

// homebrew are the places where an rsync from Homebrew is, on a Mac with Apple silicon or Intel.
// Somebody who starts ssc from another program often does not have them in PATH.
func homebrew() []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return []string{"/opt/homebrew/bin/rsync", "/usr/local/bin/rsync"}
}

// findRsync takes the first one that works, and otherwise the one in PATH.
func findRsync(ctx context.Context, before []string) (program string, kind rsyncKind) {
	usual, _ := exec.LookPath("rsync")
	for _, program := range append(before, usual) {
		if program == "" {
			continue
		}
		said, _ := exec.CommandContext(ctx, program, "--version").Output() //nolint:gosec // the rsync of the user
		if kind := kindOf(string(said)); kind != noRsync {
			if program == usual {
				program = "rsync"
			}
			return program, kind
		}
	}
	return "rsync", noRsync
}

// HasRsync reports whether this computer has an rsync that ssc can use.
func (s *Session) HasRsync() bool {
	s.look()
	return s.rsync != noRsync
}

var plain = regexp.MustCompile(`^[A-Za-z0-9_./+@:,%=-]+$`)

// quote protects a text from a shell of Unix.
func quote(text string) string {
	if plain.MatchString(text) {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}
