//go:build unix

package identity

import (
	"context"
	"net"
	"os"
	"syscall"
)

func agentSocket() string { return os.Getenv("SSH_AUTH_SOCK") }

func dial(ctx context.Context, name string) (net.Conn, error) {
	return new(net.Dialer).DialContext(ctx, "unix", name)
}

// tooOpen reports whether ssh refuses the key because others may read its file. ssh
// only looks at files of the user itself.
func tooOpen(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Getuid() && info.Mode().Perm()&0o077 != 0
}
