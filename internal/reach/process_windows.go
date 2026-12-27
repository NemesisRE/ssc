package reach

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// withoutTerminal keeps ssh from asking on the terminal, which shows the
// interface.
func withoutTerminal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.Env = append(cmd.Environ(), "SSH_ASKPASS_REQUIRE=never")
}
