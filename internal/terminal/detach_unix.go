//go:build unix

package terminal

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

// runDetached runs a command that asks its questions on the terminal and then
// stays in the background, such as `ssh -f`.
//
// ssh detaches itself, but not the second ssh it starts for a ProxyJump. In
// ssc's process group, that one would die from the next Ctrl+C or when the
// terminal closes, and take the tunnel with it. So the command gets a group of
// its own, which owns the terminal until it moves to the background.
func runDetached(cmd *exec.Cmd) error {
	tty, ok := cmd.Stdin.(*os.File)
	if !ok {
		return cmd.Run()
	}
	fd := int(tty.Fd())
	if _, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP); err != nil {
		return cmd.Run() // not a terminal
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Foreground: true, Ctty: fd}
	// Taking the terminal back from the background would stop ssc otherwise.
	signal.Ignore(syscall.SIGTTOU)
	defer signal.Reset(syscall.SIGTTOU)
	defer func() { _ = unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, unix.Getpgrp()) }()
	return cmd.Run()
}
