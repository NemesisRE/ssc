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
	"time"

	"github.com/NemesisRE/ssc/internal/detach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Timeout is how long a host has to answer.
const Timeout = 8 * time.Second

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
	ErrNoAnswer = errors.New("no answer")
	// ErrNotFromJump means that the jump host cannot connect to a host. A shared
	// connection does not tell why.
	ErrNotFromJump = errors.New("the jump host cannot connect to it")
	// ErrProxyCommand means that ssc does not know the way to a host.
	ErrProxyCommand = errors.New("the host uses a ProxyCommand")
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
func (c Checker) Check(ctx context.Context, s sshconfig.Settings) Result {
	switch {
	case s.Err != nil:
		return Result{Err: s.Err}
	case len(sshconfig.JumpHosts(s.ProxyJump)) == 0 && s.ProxyCommand != "" && s.ProxyCommand != "none":
		return Result{Err: ErrProxyCommand}
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	address := net.JoinHostPort(s.HostName, s.Port)
	if len(sshconfig.JumpHosts(s.ProxyJump)) == 0 {
		return direct(ctx, address)
	}
	if c.Dial != nil {
		start := time.Now()
		if conn, ok, err := c.Dial(ctx, s); ok {
			if err == nil {
				return greeting(ctx, conn, start)
			}
			if ctx.Err() != nil {
				err = ErrNoAnswer
			}
			return Result{State: Down, Err: err}
		}
	}
	return c.through(ctx, s.ProxyJump, address)
}

func direct(ctx context.Context, address string) Result {
	start := time.Now()
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", address)
	if err != nil {
		if ctx.Err() != nil {
			err = ErrNoAnswer
		}
		return Result{State: Down, Err: err}
	}
	return greeting(ctx, conn, start)
}

func greeting(ctx context.Context, conn net.Conn, start time.Time) Result {
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	server, err := banner(conn)
	if err != nil {
		return Result{State: Down, Err: err}
	}
	return Result{State: Up, Server: server, Took: time.Since(start)}
}

func (c Checker) through(ctx context.Context, proxyJump, address string) Result {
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

	cmd := exec.CommandContext(ctx, c.SSH.Program(), c.SSH.Args(last, options...)...) //nolint:gosec // no shell, the host follows "--"
	detach.FromTerminal(cmd)
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe() // stays open, or the server would see the end
	if err != nil {
		return Result{Err: err}
	}
	defer func() { _ = stdin.Close() }()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{Err: err}
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return Result{Err: err}
	}
	server, err := banner(stdout)
	took, late := time.Since(start), ctx.Err() != nil
	if err == nil {
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait() // also makes stderr complete
	switch {
	case err == nil:
		return Result{State: Up, Server: server, Took: took}
	case late:
		return Result{State: Down, Err: ErrNoAnswer}
	}
	return failure(stderr.String())
}

// failure tells apart whether the host or the jump host is the problem.
func failure(stderr string) Result {
	reason := ""
	for line := range strings.Lines(stderr) {
		line = strings.TrimSpace(line)
		// channel 0: open failed: connect failed: Connection refused
		if _, text, ok := strings.Cut(line, "open failed: "); ok {
			if strings.HasPrefix(text, "administratively prohibited") {
				return Result{Err: errors.New("the jump host does not allow it")}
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
