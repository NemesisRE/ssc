//go:build unix

package hold

import (
	"context"
	"encoding/hex"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

// Name returns where the login with this fingerprint is held. Only tests use
// this on Unix, where OpenSSH shares its connections itself.
func Name(dir string, id []byte) (string, error) {
	return filepath.Join(dir, "hold-"+hex.EncodeToString(id)), nil
}

// Listen opens the place that Name returned, for this user only.
func Listen(name string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return nil, err
	}
	_ = os.Remove(name) // of a process that crashed
	return net.Listen("unix", name)
}

func dial(ctx context.Context, name string) (net.Conn, error) {
	return new(net.Dialer).DialContext(ctx, "unix", name)
}

// Detach lets the process live on without its terminal.
func Detach() { signal.Ignore(syscall.SIGHUP, syscall.SIGINT) }

func agentSocket() string { return os.Getenv("SSH_AUTH_SOCK") }
