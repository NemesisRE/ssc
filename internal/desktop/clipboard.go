package desktop

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Copy gives a text to the program for the clipboard and reports whether that
// has worked.
func Copy(ctx context.Context, text string) bool {
	command := clipboardCommand(runtime.GOOS, os.Getenv, exec.LookPath)
	if command == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, command[0], command[1:]...) //nolint:gosec // one of a few fixed programs
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run() == nil
}

// clipboardCommand returns a program that fills the clipboard from its input. Over
// ssh there is none: it would fill the clipboard of the wrong computer.
func clipboardCommand(system string, env func(string) string, find func(string) (string, error)) []string {
	if env("SSH_CONNECTION") != "" || env("SSH_TTY") != "" {
		return nil
	}
	var list [][]string
	switch system {
	case "windows":
		list = [][]string{{"clip"}}
	case "darwin":
		list = [][]string{{"pbcopy"}}
	default:
		if env("WAYLAND_DISPLAY") != "" {
			list = append(list, []string{"wl-copy"})
		}
		if env("DISPLAY") != "" {
			list = append(list, []string{"xclip", "-selection", "clipboard"}, []string{"xsel", "--clipboard", "--input"})
		}
	}
	for _, command := range list {
		if path, err := find(command[0]); err == nil {
			return append([]string{path}, command[1:]...)
		}
	}
	return nil
}
