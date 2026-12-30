//go:build !windows

package cli

import (
	"os"

	"charm.land/lipgloss/v2"
)

func enableANSI(f *os.File) bool {
	lipgloss.EnableLegacyWindowsANSI(f)
	return true
}
