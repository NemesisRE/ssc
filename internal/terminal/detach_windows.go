package terminal

import "os/exec"

func runDetached(cmd *exec.Cmd) error { return cmd.Run() }
