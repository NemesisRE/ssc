package xdg

import (
	"errors"

	"golang.org/x/sys/windows"
)

// inUse reports whether the error can come from another program that has the file open.
// Windows also says "access denied" then.
func inUse(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) ||
		errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
