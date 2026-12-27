package cli

import (
	"context"
	"io"
	"os"

	"github.com/NemesisRE/ssc/internal/connect"
)

// sshFailed is what ssh returns for its own errors.
const sshFailed = 255

// ssh takes the place of the ssh program, for example by an alias.
func ssh(ctx context.Context, args []string, stderr io.Writer) int {
	self, err := os.Executable()
	if err != nil {
		self = os.Args[0]
	}
	program, args, env, err := connect.Command(ctx, self, args)
	if err == nil {
		var code int
		if code, err = connect.Run(program, args, env); err == nil {
			return code
		}
	}
	fail(stderr, err)
	return sshFailed
}
