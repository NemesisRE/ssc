package connect

import (
	"os/exec"
	"strings"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Kitten returns the program of kitty whose ssh brings terminfo and shell integration to the
// host. It is empty outside of kitty: kitten talks to the terminal, and a multiplexer or an
// ssh in between would be in the way.
func Kitten(env func(string) string) string {
	if env("KITTY_WINDOW_ID") == "" || env("TERM") != "xterm-kitty" {
		return ""
	}
	for _, between := range []string{"TMUX", "ZELLIJ", "STY", "SSH_CONNECTION"} {
		if env(between) != "" {
			return ""
		}
	}
	path, _ := exec.LookPath("kitten")
	return path
}

// opensShell reports whether the config lets a call open a shell. kitten starts its own
// command on the host, which ssh refuses together with a RemoteCommand.
func opensShell(o sshconfig.Options) bool {
	command, kind, tty := o.First("remotecommand"), o.First("sessiontype"), o.First("requesttty")
	return (command == "" || command == "none") && (kind == "" || kind == "default") && tty != "no" && tty != "false"
}

// asConfigured repeats the settings that kitten would replace by its own. It would not use a
// connection that is open already and log in once more, and ssc would not see its own.
func asConfigured(o sshconfig.Options) []string {
	var out []string
	for _, key := range []string{"ControlMaster", "ControlPath", "ControlPersist", "ServerAliveInterval", "ServerAliveCountMax", "TCPKeepAlive"} {
		value := o.First(strings.ToLower(key))
		if key == "ControlPath" {
			if value == "" {
				value = "none"
			}
			value = strings.ReplaceAll(value, "%", "%%")
		}
		if value != "" {
			out = append(out, "-o", key+"="+value)
		}
	}
	return out
}
