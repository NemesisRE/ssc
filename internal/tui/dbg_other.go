//go:build !windows

package tui

import "io"

func dbg(io.Writer, string) {}
