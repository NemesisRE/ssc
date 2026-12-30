//go:build windows

package cli

import (
	"os"

	"charm.land/lipgloss/v2"
	"golang.org/x/sys/windows"
)

func enableANSI(f *os.File) bool {
	lipgloss.EnableLegacyWindowsANSI(f)
	var mode uint32
	if err := windows.GetConsoleMode(windows.Handle(f.Fd()), &mode); err != nil {
		return false
	}
	return mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0
}
