package cli

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/connect"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/vpn"
)

// sshFailed is what ssh returns for its own errors.
const sshFailed = 255

// ssh takes the place of the ssh program, for example by an alias.
func ssh(ctx context.Context, args []string, cfg config.Config, stderr io.Writer) int {
	self, err := os.Executable()
	if err != nil {
		self = os.Args[0]
	}
	raw := args
	program, args, env, err := connect.Command(ctx, self, args)
	if err == nil {
		listDir, _ := hostlist.DefaultDir()
		vpnPath, _ := vpn.DefaultPath()
		if cat := vpn.LoadCatalog(cfg, listDir, vpnPath); len(cat.HostVPNs) > 0 {
			if warn := connect.CheckVPN(ctx, program, raw, cat, vpn.Checker{}); warn != "" {
				_, _ = fmt.Fprintln(stderr, "ssc:", clean(warn))
			}
		}
		var code int
		if code, err = connect.Run(program, args, env); err == nil {
			return code
		}
	}
	fail(stderr, err)
	return sshFailed
}
