// Package control keeps connections open in the background: shared connections
// to jump hosts, and tunnels.
//
// On Linux and macOS ssh does the work itself, through its control sockets. An
// open connection therefore outlives ssc and is found again after a restart.
// OpenSSH for Windows has no control sockets. There a process of ssc keeps the
// login to a jump host (see package hold), and a tunnel is a child process that
// ends with ssc.
package control

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/NemesisRE/ssc/internal/hold"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/xdg"
)

const commandTimeout = 5 * time.Second

// answerTimeout is how long the other side of an open connection has to answer. The user
// waits for it.
const answerTimeout = 3 * time.Second

// Manager opens, checks and closes connections.
type Manager struct {
	SSH sshconfig.Resolver
	Dir string // folder for the control sockets of tunnels
	// Children uses processes of ssc instead of control sockets.
	Children bool
	// Self is the program that holds logins, ssc itself.
	Self string
	// DNS is for tests. nil asks the system.
	DNS Resolver

	mu       sync.Mutex
	children map[string]*child
	// processes and dns keep answers, because ssc looks again every few seconds.
	processes map[started]about
	dns       map[string]*answer
	// noDetails is set if this ssh is older than 10.3.
	noDetails bool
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
	self, err := os.Executable()
	if err != nil {
		self = os.Args[0]
	}
	return &Manager{SSH: r, Dir: dir, Children: runtime.GOOS == "windows", Self: self}
}

// CanShare reports whether a connection to a jump host can be kept open.
func (m *Manager) CanShare(s sshconfig.Settings) bool {
	if m.Children {
		return hold.Supported(s)
	}
	return s.ControlPath != ""
}

// The commands with which ssc starts itself. They are not for users.
const (
	HoldCommand  = "internal-hold"
	ProxyCommand = "internal-proxy"
)

// held returns the name under which a login to a jump host is held.
func (m *Manager) held(dest string) (string, error) {
	return hold.Name(m.Dir, m.loginID(dest))
}

func (m *Manager) loginID(dest string) []byte {
	return fingerprint(m.SSH.Config, "bastion", strings.ToLower(dest))
}

const loginFile = "login-"

// loginFile returns where the process with a login tells what it leads to.
func (m *Manager) loginFile(id []byte) string {
	return filepath.Join(m.Dir, loginFile+hex.EncodeToString(id))
}

// Target describes where ssh logs in with these options, and as whom.
func Target(o sshconfig.Options) string {
	return o.First("user") + "@" + net.JoinHostPort(strings.ToLower(o.First("hostname")), o.First("port"))
}

// Share returns the options with which ssh opens a session on a jump host through the
// login that ssc holds. It does not matter by which name the jump host is called. There
// are none if ssh has to log in itself.
func (m *Manager) Share(ctx context.Context, o sshconfig.Options) []string {
	if !m.Children || len(o["remoteforward"]) > 0 || o.First("forwardx11") == "yes" || // the login is not for these
		!hold.Supported(sshconfig.Settings{ProxyJump: o.First("proxyjump"), ProxyCommand: o.First("proxycommand")}) {
		return nil
	}
	name, file, ok := m.heldLogin(Target(o), func(name string) bool { return hold.Room(ctx, name) })
	if !ok {
		return nil
	}
	options := []string{"-o", "ProxyCommand=" + escape(strings.Join([]string{quote(m.Self), ProxyCommand, quote(name)}, " "))}
	// ssc has checked the key of the jump host at the login. Here ssh checks that it
	// talks to ssc.
	for _, option := range []string{
		"HostKeyAlias=" + hold.ServerName, `UserKnownHostsFile="` + escape(filepath.ToSlash(file)) + `"`, "GlobalKnownHostsFile=none",
		"StrictHostKeyChecking=yes", "HostKeyAlgorithms=ssh-ed25519", "UpdateHostKeys=no",
	} {
		options = append(options, "-o", option)
	}
	return options
}

// Via returns the options that lead ssh through a login that ssc holds. There
// are none if ssh finds the shared connection itself, or if there is no login.
func (m *Manager) Via(ctx context.Context, s sshconfig.Settings) []string {
	name, ok := m.heldFor(ctx, s)
	if !ok || !hold.Alive(ctx, name) {
		return nil
	}
	command := strings.Join([]string{quote(m.Self), ProxyCommand, quote(name)}, " ")
	return []string{"-o", "ProxyCommand=" + escape(command) + " %h %p"}
}

func (m *Manager) heldFor(ctx context.Context, s sshconfig.Settings) (string, bool) {
	if !m.Children || len(sshconfig.JumpHosts(s.ProxyJump)) != 1 {
		return "", false
	}
	hop := sshconfig.FirstHop(s.ProxyJump)
	name, err := m.held(hop)
	if err != nil || hold.Alive(ctx, name) {
		return name, err == nil
	}
	// The login may have been made under another name of the same jump host.
	jump := m.SSH.Resolve(ctx, hop)
	if hold.Supported(jump) {
		target := Target(sshconfig.Options{"user": {jump.User}, "hostname": {jump.HostName}, "port": {jump.Port}})
		if other, _, ok := m.heldLogin(target, func(name string) bool { return hold.Alive(ctx, name) }); ok {
			return other, true
		}
	}
	return name, true
}

// heldLogin finds the name and the file of a login by what it leads to.
func (m *Manager) heldLogin(target string, fits func(name string) bool) (name, file string, ok bool) {
	files, _ := filepath.Glob(filepath.Join(m.Dir, loginFile+"*"))
	for _, file := range files {
		id, err := hex.DecodeString(strings.TrimPrefix(filepath.Base(file), loginFile))
		if err != nil || hold.Target(file) != target {
			continue
		}
		if name, err := hold.Name(m.Dir, id); err == nil && fits(name) {
			return name, file, true
		}
	}
	return "", "", false
}

// Dial connects to a host through a login that ssc holds. ok is false if ssh
// has to do it.
func (m *Manager) Dial(ctx context.Context, s sshconfig.Settings) (conn net.Conn, ok bool, err error) {
	name, ok := m.heldFor(ctx, s)
	if !ok || !hold.Alive(ctx, name) {
		return nil, false, nil
	}
	conn, err = hold.Dial(ctx, name, net.JoinHostPort(s.HostName, s.Port))
	return conn, true, err
}

// quote protects a path from the shell that runs a ProxyCommand.
func quote(path string) string {
	if runtime.GOOS == "windows" {
		return `"` + path + `"`
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// OpenBastion returns the command that logs in to a jump host and then moves to
// the background. It may ask for a passphrase or a code, so it needs the
// terminal. Every later ssh through this jump host uses the same connection.
func (m *Manager) OpenBastion(ctx context.Context, b sshconfig.Bastion) *exec.Cmd {
	if m.Children {
		id := m.loginID(b.Dest)
		name, _ := hold.Name(m.Dir, id) // without a name, the process reports it
		// Not tied to ctx: like ssh -f, it outlives ssc.
		return exec.Command(m.Self, "-F", m.SSH.Config, HoldCommand, b.Dest, name, m.loginFile(id)) //nolint:gosec,noctx // ssc itself, no shell
	}
	return m.command(ctx, b.Dest, "-f", "-N", "-T",
		"-o", "ControlMaster=auto",
		"-o", "ControlPersist=no", // stay open until closed, not only while in use
		"-o", "ClearAllForwardings=yes")
}

// BastionOpen reports whether a shared connection is up.
func (m *Manager) BastionOpen(ctx context.Context, b sshconfig.Bastion) bool {
	if m.Children {
		name, err := m.held(b.Dest)
		return err == nil && hold.Alive(ctx, name)
	}
	return m.CanShare(b.Settings) && m.alive(ctx, b.Dest, b.Settings.ControlPath)
}

// CloseBastion ends the shared connection and everything that runs through it.
func (m *Manager) CloseBastion(ctx context.Context, b sshconfig.Bastion) error {
	if m.Children {
		name, err := m.held(b.Dest)
		if err != nil {
			return err
		}
		return hold.Exit(ctx, name)
	}
	return m.exit(ctx, b.Dest, b.Settings.ControlPath)
}

// Kept reports whether there may be an open connection to a jump host or a host. It only looks
// for its file, so it costs nothing.
func (m *Manager) Kept(b sshconfig.Bastion) bool {
	file := b.Settings.ControlPath
	if m.Children {
		file = m.loginFile(m.loginID(b.Dest))
	}
	if file == "" {
		return false
	}
	_, err := os.Stat(file)
	return err == nil
}

// Silent reports whether a connection is open, but its other side no longer answers, for
// example after the computer slept.
func (m *Manager) Silent(ctx context.Context, b sshconfig.Bastion) bool {
	if m.Children {
		name, err := m.held(b.Dest)
		return err == nil && hold.Silent(ctx, name, answerTimeout)
	}
	return reach.Checker{SSH: m.SSH, Timeout: answerTimeout}.Stuck(ctx, b.Dest)
}

// Drop closes such a connection, and waits until a new one can take its place.
func (m *Manager) Drop(ctx context.Context, b sshconfig.Bastion) error {
	err := m.CloseBastion(ctx, b)
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	for m.Kept(b) {
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return nil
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
		if errors.Is(err, fs.ErrPermission) {
			continue // such as a port below 1024, which ssh explains better
		}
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
func (m *Manager) SpawnTunnel(host string, s sshconfig.Settings) error {
	c := &child{done: make(chan struct{})}
	options := append(m.Via(context.Background(), s), "-N", "-T",
		"-o", "BatchMode=yes",
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none",
		"-o", "ExitOnForwardFailure=yes")
	c.cmd = m.command(context.Background(), host, options...)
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
		return errors.Join(i18n.Error("ssh ended"), result)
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
	return filepath.Join(m.Dir, hex.EncodeToString(fingerprint(m.SSH.Config, host)))
}

func fingerprint(parts ...string) []byte {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return sum[:8]
}

// Alive reports whether ssh has a shared connection at this ControlPath.
func (m *Manager) Alive(ctx context.Context, dest, controlPath string) bool {
	return !m.Children && m.alive(ctx, dest, controlPath)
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
