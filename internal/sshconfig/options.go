package sshconfig

// YesNo are the options of ssh that are only on or off, the most useful ones first. Left out
// are those that take more values, and those that are of no use for a session with a host,
// such as EnableSSHKeysign, ForkAfterAuthentication or StdinNull.
var YesNo = []string{
	"ForwardAgent", "IdentitiesOnly", "Compression", "TCPKeepAlive", "EnableEscapeCommandline",
	"PubkeyAuthentication", "PasswordAuthentication", "KbdInteractiveAuthentication",
	"GSSAPIAuthentication", "GSSAPIDelegateCredentials", "HostbasedAuthentication", "BatchMode",
	"ForwardX11", "ForwardX11Trusted", "ExitOnForwardFailure", "GatewayPorts", "StreamLocalBindUnlink",
	"CheckHostIP", "HashKnownHosts", "NoHostAuthenticationForLocalhost", "VisualHostKey", "PermitLocalCommand",
}
