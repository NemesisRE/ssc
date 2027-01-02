package sshconfig

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Choice is an option of ssh with few fixed values.
type Choice struct {
	Name   string
	Values []string
	Other  bool // ssh also takes values that nobody can list, such as a time or a path
}

func onOff(names ...string) (out []Choice) {
	for _, n := range names {
		out = append(out, Choice{Name: n, Values: []string{"yes", "no"}})
	}
	return out
}

// Choices are the options that somebody can choose a value for. Left out are those that are
// of no use for a session with a host, such as EnableSSHKeysign, ForkAfterAuthentication or
// StdinNull, and those that hardly anybody needs, such as SyslogFacility.
var Choices = slices.Concat(
	onOff("IdentitiesOnly", "Compression", "TCPKeepAlive", "EnableEscapeCommandline",
		"PubkeyAuthentication", "PasswordAuthentication", "KbdInteractiveAuthentication",
		"GSSAPIAuthentication", "GSSAPIDelegateCredentials", "HostbasedAuthentication", "BatchMode",
		"ForwardX11", "ForwardX11Trusted", "ExitOnForwardFailure", "GatewayPorts", "StreamLocalBindUnlink",
		"CheckHostIP", "HashKnownHosts", "NoHostAuthenticationForLocalhost", "VisualHostKey", "PermitLocalCommand",
		UseKeychain),
	[]Choice{
		{"ForwardAgent", []string{"yes", "no"}, true}, // or a socket
		{"AddKeysToAgent", []string{"yes", "no", "ask", "confirm"}, true},
		{"AddressFamily", []string{"any", "inet", "inet6"}, false},
		{"ControlMaster", []string{"auto", "autoask", "yes", "ask", "no"}, false},
		{"StrictHostKeyChecking", []string{"ask", "accept-new", "yes", "no"}, false},
		{"UpdateHostKeys", []string{"yes", "no", "ask"}, false},
		{"VerifyHostKeyDNS", []string{"yes", "no", "ask"}, false},
		{"LogLevel", []string{"QUIET", "FATAL", "ERROR", "INFO", "VERBOSE", "DEBUG", "DEBUG2", "DEBUG3"}, false},
		{"ObscureKeystrokeTiming", []string{"yes", "no"}, true},
		{"RequestTTY", []string{"auto", "yes", "no", "force"}, false},
	},
)

// UseKeychain only exists in the ssh of Apple, and its `ssh -G` does not name it.
const UseKeychain = "UseKeychain"

// ChoiceNames returns the names of Choices.
func ChoiceNames() []string {
	out := make([]string, len(Choices))
	for i, c := range Choices {
		out[i] = c.Name
	}
	return out
}

// Knows asks ssh whether it has an option. It reads no config and opens no connection.
func (r Resolver) Knows(ctx context.Context, option, value string) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, r.Program(), "-F", "none", "-G", "-o", option+"="+value, "--", "localhost").Run() == nil //nolint:gosec // no shell, only fixed options
}

// isChoice reports whether the keyword, in lower case, is one of Choices.
func isChoice(key string) bool {
	return slices.ContainsFunc(Choices, func(c Choice) bool { return strings.EqualFold(c.Name, key) })
}
