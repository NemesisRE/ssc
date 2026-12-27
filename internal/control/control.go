// Package control keeps connections open in the background: shared connections
// to jump hosts, and tunnels.
//
// On Linux and macOS ssh does the work itself, through its control sockets. An
// open connection therefore outlives ssc and is found again after a restart.
// OpenSSH for Windows has no control sockets, so there a tunnel is a child
// process of ssc that ends with it.
package control

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/xdg"
)

const commandTimeout = 5 * time.Second

// Manager opens, checks and closes connections.
type Manager struct {
	SSH sshconfig.Resolver
	Dir string // folder for the control sockets of tunnels
	// Children starts tunnels as child processes instead of using sockets.
	Children bool

	mu       sync.Mutex
	children map[string]*child
}

type child struct {
	cmd    *exec.Cmd
	done   chan struct{}
	stderr bytes.Buffer
}

// New returns a manager for this system.
func New(r sshconfig.Resolver) *Manager {
	dir, err := xdg.Runtime()
	if err != nil {
		dir = "" // OpenTunnel reports it
	}
	return &Manager{SSH: r, Dir: dir, Children: runtime.GOOS == "windows"}
}

// CanShare reports whether ssh can keep a connection to a jump host open.
func (m *Manager) CanShare(s sshconfig.Settings) bool {
	return !m.Children && s.ControlPath != ""
}

// OpenBastion returns the command that logs in to a jump host and then moves to
// the background. It may ask for a passphrase or a code, so it needs the
// terminal. Every later ssh through this jump host uses the same connection.
func (m *Manager) OpenBastion(ctx context.Context, b sshconfig.Bastion) *exec.Cmd {
	return m.command(ctx, b.Dest, "-f", "-N", "-T",
		"-o", "ControlMaster=auto",
		"-o", "ControlPersist=no", // stay open until closed, not only while in use
		"-o", "ClearAllForwardings=yes")
}

// BastionOpen reports whether a shared connection is up.
func (m *Manager) BastionOpen(ctx context.Context, b sshconfig.Bastion) bool {
	return m.CanShare(b.Settings) && m.alive(ctx, b.Dest, b.Settings.ControlPath)
}

// CloseBastion ends the shared connection and everything that runs through it.
func (m *Manager) CloseBastion(ctx context.Context, b sshconfig.Bastion) error {
	return m.exit(ctx, b.Dest, b.Settings.ControlPath)
}

// BusyPort returns the first local address of the forwards that another program
// already uses, or "". ssh is not enough here: if only IPv6 is free, it reports
// success, and 127.0.0.1 leads to the other program.
func BusyPort(forwards []sshconfig.Forward) string {
	for _, f := range forwards {
		if f.Kind == sshconfig.RemoteForward || strings.HasPrefix(f.Listen, "/") {
			continue
		}
		address := f.Listen
		if !strings.Contains(address, ":") {
			address = "127.0.0.1:" + address
		}
		l, err := net.Listen("tcp", strings.TrimPrefix(address, "*"))
		if err != nil {
			return f.Listen
		}
		_ = l.Close()
	}
	return ""
}

// OpenTunnel returns the command that starts all forwards of a host and then
// moves to the background. The tunnel has a connection of its own: over a
// shared one, its port would stay open after the tunnel is stopped.
func (m *Manager) OpenTunnel(ctx context.Context, host string) (*exec.Cmd, error) {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return nil, err
	}
	return m.command(ctx, host, "-f", "-N", "-T",
		"-S", escape(m.socket(host)),
		"-o", "ControlMaster=yes",
		"-o", "ControlPersist=no",
		"-o", "ExitOnForwardFailure=yes"), nil
}

// SpawnTunnel starts a tunnel as a child process. It cannot ask anything.
func (m *Manager) SpawnTunnel(host string) error {
	c := &child{done: make(chan struct{})}
	c.cmd = m.command(context.Background(), host, "-N", "-T",
		"-o", "BatchMode=yes",
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none",
		"-o", "ExitOnForwardFailure=yes")
	c.cmd.Stderr = &c.stderr
	if err := c.cmd.Start(); err != nil {
		return err
	}
	var result error
	go func() {
		result = c.cmd.Wait()
		close(c.done)
	}()
	select {
	case <-c.done:
		if msg := strings.TrimSpace(c.stderr.String()); msg != "" {
			return errors.New(msg)
		}
		return errors.Join(errors.New("ssh ended"), result)
	case <-time.After(3 * time.Second): // ssh reports a login or port error within this time
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.children == nil {
		m.children = map[string]*child{}
	}
	m.children[host] = c
	return nil
}

// TunnelOpen reports whether a tunnel is up.
func (m *Manager) TunnelOpen(ctx context.Context, host string) bool {
	if !m.Children {
		return m.alive(ctx, host, m.socket(host))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.children[host]
	if !ok {
		return false
	}
	select {
	case <-c.done:
		delete(m.children, host)
		return false
	default:
		return true
	}
}

// CloseTunnel stops a tunnel.
func (m *Manager) CloseTunnel(ctx context.Context, host string) error {
	if !m.Children {
		return m.exit(ctx, host, m.socket(host))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.children[host]; ok {
		delete(m.children, host)
		_ = c.cmd.Process.Kill()
		<-c.done
	}
	return nil
}

// Close stops the tunnels that cannot outlive ssc.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for host, c := range m.children {
		_ = c.cmd.Process.Kill()
		<-c.done
		delete(m.children, host)
	}
}

func (m *Manager) command(ctx context.Context, dest string, options ...string) *exec.Cmd {
	return exec.CommandContext(ctx, m.SSH.Program(), m.SSH.Args(dest, options...)...) //nolint:gosec // no shell, the host follows "--"
}

func (m *Manager) socket(host string) string {
	sum := sha256.Sum256([]byte(m.SSH.Config + "\x00" + host))
	return filepath.Join(m.Dir, hex.EncodeToString(sum[:8]))
}

func (m *Manager) alive(ctx context.Context, dest, socket string) bool {
	if _, err := os.Stat(socket); err != nil {
		return false // no need to start ssh
	}
	return m.request(ctx, "check", dest, socket) == nil
}

func (m *Manager) exit(ctx context.Context, dest, socket string) error {
	return m.request(ctx, "exit", dest, socket)
}

func (m *Manager) request(ctx context.Context, what, dest, socket string) error {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	out, err := m.command(ctx, dest, "-S", escape(socket), "-O", what).CombinedOutput()
	if msg := strings.TrimSpace(string(out)); err != nil && msg != "" {
		return errors.New(msg)
	}
	return err
}

// escape protects a path from ssh's own %-expansion.
func escape(path string) string { return strings.ReplaceAll(path, "%", "%%") }
