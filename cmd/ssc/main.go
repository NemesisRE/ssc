// Command ssc is an SSH Session Console on top of the user's own SSH config.
package main

import (
	"context"
	"os"
	"runtime/debug"

	"github.com/NemesisRE/ssc/internal/cli"
)

// version is set by the release build.
var version = ""

func main() {
	os.Exit(cli.Run(context.Background(), currentVersion(), os.Args[1:], os.Stdout, os.Stderr))
}

func currentVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return "unknown"
}
