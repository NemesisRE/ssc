//go:build !windows

package xdg

// inUse is always false, because others may read a file while it is replaced.
func inUse(error) bool { return false }
