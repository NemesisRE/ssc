package control

import (
	"net"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestBusyPort(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	local := []sshconfig.Forward{{Kind: sshconfig.RemoteForward, Listen: port}, {Listen: port}}
	if got := BusyPort(local); got != port {
		t.Errorf("BusyPort = %q, want %q", got, port)
	}
	if got := BusyPort(local[:1]); got != "" {
		t.Errorf("a remote port says nothing about this computer, got %q", got)
	}
	if got := BusyPort([]sshconfig.Forward{{Kind: sshconfig.DynamicForward, Listen: "127.0.0.1:" + port}}); got == "" {
		t.Error("an explicit address was not checked")
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if got := BusyPort(local); got != "" {
		t.Errorf("a free port was reported: %q", got)
	}
	if got := BusyPort([]sshconfig.Forward{{Listen: "1"}}); got != "" {
		t.Errorf("a port that only root may open is not in use: %q", got)
	}
}
