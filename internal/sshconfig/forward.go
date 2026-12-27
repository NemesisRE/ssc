package sshconfig

import (
	"slices"
	"strings"
)

// ForwardKind is the direction of a port forward.
type ForwardKind int

// The kinds match ssh's options -L, -R and -D.
const (
	LocalForward ForwardKind = iota
	RemoteForward
	DynamicForward
)

// Forward is one port forward of a host.
type Forward struct {
	Kind   ForwardKind
	Listen string // port or address:port
	Target string // empty for a SOCKS proxy
}

// parseForward reads a forward as `ssh -G` prints it.
func parseForward(key, value string) (Forward, bool) {
	listen, target, _ := strings.Cut(value, " ")
	f := Forward{Listen: tidyAddress(listen), Target: tidyAddress(target)}
	switch key {
	case "localforward":
		f.Kind = LocalForward
	case "remoteforward":
		f.Kind = RemoteForward
		if target == "[socks]:0" {
			f.Target = ""
		}
	case "dynamicforward":
		f.Kind = DynamicForward
	default:
		return Forward{}, false
	}
	return f, true
}

// tidyAddress drops the brackets that ssh adds around names and IPv4 addresses.
func tidyAddress(s string) string {
	host, port, ok := strings.Cut(strings.TrimPrefix(s, "["), "]")
	if !ok || strings.Contains(host, ":") {
		return s
	}
	return host + port
}

// addForward skips the DynamicForward that `ssh -G` prints a second time for a
// LocalForward that listens on a Unix socket.
func addForward(list []Forward, f Forward) []Forward {
	same := func(o Forward) bool {
		return o.Listen == f.Listen && (f.Kind == DynamicForward) != (o.Kind == DynamicForward) && o.Kind != RemoteForward
	}
	if strings.HasPrefix(f.Listen, "/") && f.Kind != RemoteForward {
		if f.Kind == DynamicForward && slices.ContainsFunc(list, same) {
			return list
		}
		list = slices.DeleteFunc(list, same)
	}
	return append(list, f)
}

// Keyword returns the option in the config.
func (k ForwardKind) Keyword() string {
	return [...]string{LocalForward: "LocalForward", RemoteForward: "RemoteForward", DynamicForward: "DynamicForward"}[k]
}
