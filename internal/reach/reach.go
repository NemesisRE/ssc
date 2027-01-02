// Package reach finds out whether the SSH server of a host answers, without a
// ping and without logging in to the host.
package reach

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/NemesisRE/ssc/internal/detach"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Timeout is how long a host has to answer.
const Timeout = 8 * time.Second

// stuckTimeout is how long a jump host has at most to answer over a connection that is open.
const stuckTimeout = 5 * time.Second

// State is what is known about a host.
type State int

// Without a login to the jump host, nothing is known about the host behind it.
const (
	Unknown State = iota
	Up
	Down
)

// Result is the outcome of a check.
type Result struct {
	State  State
	Server string        // software of the SSH server, if it answered
	Took   time.Duration // until the server answered
	Err    error         // why the host is down, or why nothing is known
}

var (
	// ErrNoAnswer means that a host kept silent.
	ErrNoAnswer = i18n.Error("no answer")
	// ErrNotFromJump means that the jump host cannot connect to a host. A shared
	// connection does not tell why.
	ErrNotFromJump = i18n.Error("the jump host cannot connect to it")
	// ErrJumpSilent means that the connection to the jump host is open, but leads nowhere, for
	// example after the computer slept. ssh may not notice that for a long time.
	ErrJumpSilent = i18n.Error("the jump host no longer answers")
	// ErrHungUp means that something has answered and closed the connection, but not as
	// an SSH server does.
	ErrHungUp = i18n.Error("the connection was closed at once")
	// ErrForbidden means that the jump host refuses to connect to a host.
	ErrForbidden = i18n.Error("the jump host does not allow it")
	// ErrProxyCommand means that ssc does not know the way to a host.
	ErrProxyCommand = i18n.Error("the host uses a ProxyCommand")
)

// Checker checks hosts.
type Checker struct {
	SSH     sshconfig.Resolver
	Timeout time.Duration
	// Dial connects through a login that ssc holds. ok is false if there is none.
	Dial func(context.Context, sshconfig.Settings) (conn net.Conn, ok bool, err error)
	// NoLogin only uses a jump host that is connected already.
	NoLogin bool
}

// Check waits for the first line of the SSH server of a host. Behind a jump
// host, ssh connects to it as it would for a session. It asks for nothing, so a
// jump host that needs a code has to be connected already.
func (c Checker) Check(all context.Context, s sshconfig.Settings) Result {
	ctx, cancel := context.WithTimeout(all, c.Timeout)
	defer cancel()
	start := time.Now()
	conn, failed := c.Connect(ctx, s)
	if conn == nil {
		return failed
	}
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	server, err := banner(conn)
	took, late := time.Since(start), !time.Now().Before(deadline)
	if err != nil && !late {
		err = ErrHungUp
	}
	_ = conn.Close()
	switch through, ok := conn.(*process); {
	case err == nil:
		return Result{State: Up, Server: server, Took: took}
	case ok && late && c.Stuck(all, s.ProxyJump):
		return Result{Err: ErrJumpSilent}
	case ok:
		return through.failure(late)
	}
	return Result{State: Down, Err: err}
}

// Connect opens a connection to the SSH server of a host. Without one, the result
// tells why. Behind a jump host, a failure can also show up only while reading, see
// Why.
func (c Checker) Connect(ctx context.Context, s sshconfig.Settings) (net.Conn, Result) {
	switch {
	case s.Err != nil:
		return nil, Result{Err: s.Err}
	case len(sshconfig.JumpHosts(s.ProxyJump)) == 0 && s.ProxyCommand != "" && s.ProxyCommand != "none":
		return nil, Result{Err: ErrProxyCommand}
	}
	address := net.JoinHostPort(s.HostName, s.Port)
	var conn net.Conn
	var err error
	if len(sshconfig.JumpHosts(s.ProxyJump)) == 0 {
		conn, err = new(net.Dialer).DialContext(ctx, "tcp", address)
	} else {
		held := false
		if c.Dial != nil {
			conn, held, err = c.Dial(ctx, s)
		}
		if !held {
			return c.through(ctx, s.ProxyJump, address)
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			err = ErrNoAnswer
		}
		return nil, Result{State: Down, Err: err}
	}
	return conn, Result{}
}

// Why returns the reason for which reading from a connection of Connect failed with
// err. The connection has to be closed.
func Why(ctx context.Context, conn net.Conn, err error) error {
	if p, ok := conn.(*process); ok && p.ended.Load() {
		if r := p.failure(ctx.Err() != nil); r.Err != nil {
			return r.Err
		}
	}
	return err
}

// Stuck reports whether a shared connection to the last jump host is open, but gets no answer.
// Each server answers at once if it is asked for a port, whatever it thinks of it. Without a
// shared connection, ssh ends at once as well.
func (c Checker) Stuck(ctx context.Context, proxyJump string) bool {
	limit, cancel := context.WithTimeout(ctx, min(c.Timeout, stuckTimeout))
	defer cancel()
	c.NoLogin = true
	conn, _ := c.through(limit, proxyJump, "127.0.0.1:1")
	if conn == nil {
		return false
	}
	_, _ = conn.Read(make([]byte, 1))
	_ = conn.Close()
	return limit.Err() != nil && ctx.Err() == nil
}

func (c Checker) through(ctx context.Context, proxyJump, address string) (net.Conn, Result) {
	// ssh -W asks the last jump host for a connection, the ones before lead to it.
	hops := strings.Split(proxyJump, ",")
	last := sshconfig.FirstHop(hops[len(hops)-1])
	options := []string{
		"-o", "BatchMode=yes",
		"-o", "ControlMaster=no", // use a shared connection, but do not become one
		"-o", "PermitLocalCommand=no",
	}
	if c.NoLogin {
		// Only a new connection runs the command, so it fails at once.
		options = append(options, "-o", "ProxyCommand=false")
	}
	if before := hops[:len(hops)-1]; len(before) > 0 {
		options = append(options, "-J", strings.Join(before, ","))
	}
	options = append(options, "-W", address)

	p := &process{cmd: exec.CommandContext(ctx, c.SSH.Program(), c.SSH.Args(last, options...)...)} //nolint:gosec // no shell, the host follows "--"
	detach.FromTerminal(p.cmd)
	p.cmd.WaitDelay = time.Second
	p.cmd.Stderr = &p.stderr
	var err error
	if p.in, err = p.cmd.StdinPipe(); err != nil {
		return nil, Result{Err: err}
	}
	if p.out, err = p.cmd.StdoutPipe(); err != nil {
		return nil, Result{Err: err}
	}
	// Over a shared connection, its process has the other end of the pipe as well, so the end of
	// this ssh alone would not end a Read.
	p.cmd.Cancel = func() error {
		err := p.cmd.Process.Kill()
		_ = p.out.Close()
		return err
	}
	if err := p.cmd.Start(); err != nil {
		return nil, Result{Err: err}
	}
	return p, Result{}
}

// process is a connection through a running ssh -W. The context of its start ends
// it, so it needs no deadlines.
type process struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    io.ReadCloser
	stderr bytes.Buffer // complete after Close
	once   sync.Once
	ended  atomic.Bool // the other side has ended the connection
}

func (p *process) Read(b []byte) (int, error) {
	n, err := p.out.Read(b)
	if err != nil {
		p.ended.Store(true)
	}
	return n, err
}
func (p *process) Write(b []byte) (int, error) { return p.in.Write(b) }

func (p *process) Close() error {
	p.once.Do(func() {
		if !p.ended.Load() { // otherwise, ssh still has to say why
			_ = p.cmd.Process.Kill()
		}
		_ = p.in.Close()
		_ = p.cmd.Wait()
	})
	return nil
}

func (p *process) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (p *process) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (p *process) SetDeadline(time.Time) error      { return nil }
func (p *process) SetReadDeadline(time.Time) error  { return nil }
func (p *process) SetWriteDeadline(time.Time) error { return nil }

func (p *process) failure(late bool) Result {
	if late {
		return Result{State: Down, Err: ErrNoAnswer}
	}
	return Failure(p.stderr.String())
}

// Failure tells apart whether the host or the jump host is the problem, by what the ssh
// for the jump host has written. Only the host is to blame for Down.
func Failure(stderr string) Result {
	reason := ""
	for line := range strings.Lines(stderr) {
		line = strings.TrimSpace(line)
		// channel 0: open failed: connect failed: Connection refused
		if _, text, ok := strings.Cut(line, "open failed: "); ok {
			if strings.HasPrefix(text, "administratively prohibited") {
				return Result{Err: ErrForbidden}
			}
			return Result{State: Down, Err: errors.New(strings.TrimPrefix(text, "connect failed: "))}
		}
		if strings.HasPrefix(line, "Stdio forwarding request failed") {
			return Result{State: Down, Err: ErrNotFromJump}
		}
		if line != "" {
			reason = line
		}
	}
	if reason == "" { // the connection was made, and closed without a word
		return Result{State: Down, Err: ErrNoAnswer}
	}
	return Result{Err: errors.New(reason)}
}

// banner reads the line that names the SSH version. A server may send other
// lines first.
func banner(r io.Reader) (string, error) {
	in := bufio.NewScanner(io.LimitReader(r, 16<<10))
	for in.Scan() {
		if version, ok := strings.CutPrefix(in.Text(), "SSH-"); ok {
			_, software, _ := strings.Cut(version, "-") // after the protocol
			software, _, _ = strings.Cut(strings.TrimSpace(software), " ")
			return software, nil
		}
	}
	return "", ErrNoAnswer
}
