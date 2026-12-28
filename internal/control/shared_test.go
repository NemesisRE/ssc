package control

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestDestination(t *testing.T) {
	for command, want := range map[string]string{
		"ssh web01":                             "web01",
		"ssh -F /x/config -fN -M web01":         "web01",
		"ssh -p 22 -oUser=me me@web01 uptime":   "me@web01",
		"ssh -p22 -L 80:localhost:80 -- web01":  "web01",
		"/usr/bin/ssh -vvvo BatchMode=yes db01": "db01",
		"ssh -N --":                             "",
		"":                                      "",
	} {
		if got := (Connection{Command: command}).Destination(); got != want {
			t.Errorf("%q: %q, want %q", command, got, want)
		}
	}
}

func TestParseDetails(t *testing.T) {
	d := parseDetails("Connection information for pc pid 1\r\n  tcp 192.0.2.9:4000 -> 192.0.2.1:22\r\n  traffic 9 pkts 118 blks 1KB in, 5 pkts 65 blks 2KB out\r\n",
		"The following connections are open:\r\n  #1 mux-control (t16 nr0)\r\n  #2 client-session (t4 r0 (x))\r\n")
	if !d.Known || d.Peer != "192.0.2.1:22" || d.Traffic != "1KB in, 2KB out" || !slices.Equal(d.Sessions, []string{"client-session"}) {
		t.Errorf("%+v", d)
	}
}

func TestSimilar(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no control sockets")
	}
	dir, err := os.MkdirTemp("/tmp", "ssc") // short, for the sockets
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, name := range []string{"cm-" + b, "me@web02:22", "agent.123", "cm-short", "other-" + b} {
		l, err := net.Listen("unix", filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
	}
	if err := os.WriteFile(filepath.Join(dir, "you@file:22"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := sshconfig.Settings{HostName: "web01", User: "me", Port: "22"}
	got := (&Manager{}).similar([]Known{{Socket: filepath.Join(dir, "cm-"+a), Settings: s}, {Socket: filepath.Join(dir, "me@web01:22"), Settings: s}})
	if len(got) != 2 || !got[filepath.Join(dir, "cm-"+b)] {
		t.Errorf("found %v", got)
	}
	if byHash, ok := got[filepath.Join(dir, "me@web02:22")]; !ok || byHash {
		t.Errorf("found %v", got)
	}
}
