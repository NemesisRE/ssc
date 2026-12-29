package identity

import (
	"context"
	"net"
	"os"

	winio "github.com/Microsoft/go-winio"
)

func agentSocket() string {
	if s := os.Getenv("SSH_AUTH_SOCK"); s != "" {
		return s
	}
	return `\\.\pipe\openssh-ssh-agent`
}

func dial(ctx context.Context, name string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, name)
}

// tooOpen is not known here: Windows has access lists instead of a mode.
func tooOpen(os.FileInfo) bool { return false }
