package control

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// TestOtherLogins compares the names of sockets with those of the real ssh.
func TestOtherLogins(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no control sockets")
	}
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	config := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(config, []byte("Host inner.example.com\n  ProxyJump gate\nHost *\n  User me\n  ControlPath /tmp/cm-%C\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := sshconfig.Resolver{Config: config}
	at := func(host string) Known {
		s := r.Resolve(t.Context(), host)
		if s.Err != nil {
			t.Fatal(s.Err)
		}
		return Known{Name: host, Socket: s.ControlPath, Settings: s}
	}
	known := []Known{at("git.example.com"), at("inner.example.com"), {Name: "plain", Socket: "/tmp/plain"}}
	for host, want := range map[string]string{
		"git@git.example.com":               "git@git.example.com",
		"ssh://root@git.example.com:2222":   "root@git.example.com",
		"root@inner.example.com":            "root@inner.example.com",
		"someone-else@git.example.com":      "",
		"git@not-in-the-config.example.com": "",
	} {
		k := at(host)
		c := &Connection{Socket: k.Socket, Details: Details{Peer: "192.0.2.1:" + k.Settings.Port}}
		got := otherLogins(known, []*Connection{c})
		if want == "" {
			if len(got) != 0 {
				t.Errorf("%s: %+v", host, got)
			}
			continue
		}
		if len(got) == 0 || got[0].Name != want || got[0].Socket != k.Socket || got[0].Settings.User != k.Settings.User || got[0].Settings.Port != k.Settings.Port {
			t.Errorf("%s: %+v", host, got)
		}
	}
}

type fakeDNS struct {
	names, hosts map[string][]string
	block        chan struct{}
}

func (f fakeDNS) LookupAddr(_ context.Context, addr string) ([]string, error) {
	if f.block != nil {
		<-f.block
	}
	if len(f.names[addr]) == 0 {
		return nil, &net.DNSError{IsNotFound: addr != "192.0.2.5"}
	}
	return f.names[addr], errors.New("a server may answer in part")
}

func (f fakeDNS) LookupHost(_ context.Context, host string) ([]string, error) {
	return f.hosts[host], nil
}

func TestOrigins(t *testing.T) {
	m := &Manager{DNS: fakeDNS{
		names: map[string][]string{
			"192.0.2.1": {"lb-1.github.com."},
			"192.0.2.2": {"", "false.github.com.", "true.example.com."},
			"192.0.2.3": {"fake.github.com."},
		},
		hosts: map[string][]string{
			"lb-1.github.com":  {"192.0.2.1"},
			"true.example.com": {"2001:db8::1", "192.0.2.2"},
			"gitlab.com":       {"192.0.2.4"},
		},
	}}
	to := func(peer string) Connection { return Connection{Details: Details{Peer: peer}} }
	named := to("192.0.2.4:22")
	named.Names, named.Known = []string{"hub"}, Known{Name: "hub", Settings: sshconfig.Settings{HostName: "GitHub.com"}}
	list := []Connection{to("192.0.2.1:22"), to("192.0.2.2:22"), to("192.0.2.3:22"), to("[::ffff:192.0.2.4]:22"), named, to("192.0.2.5:22"), to("")}
	m.origins(t.Context(), list)
	for i, want := range []Origin{
		{Service: "GitHub", Names: []string{"lb-1.github.com"}, Confirmed: true},
		{Names: []string{"true.example.com", "false.github.com"}, Confirmed: true},
		{Names: []string{"fake.github.com"}}, // anybody can claim that
		{Service: "GitLab", Host: "gitlab.com", Nameless: true},
		{Service: "GitHub", Nameless: true},
		{}, // the server did not answer
		{},
	} {
		got := list[i].Origin
		if got.Service != want.Service || got.Host != want.Host || got.Confirmed != want.Confirmed || got.Nameless != want.Nameless || !slices.Equal(got.Names, want.Names) {
			t.Errorf("%d: %+v, want %+v", i, got, want)
		}
	}
}

// TestSlowDNS makes sure that the list does not wait for a server that does not answer.
func TestSlowDNS(t *testing.T) {
	block := make(chan struct{})
	m := &Manager{DNS: fakeDNS{names: map[string][]string{"192.0.2.1": {"late.example.com"}}, block: block}}
	list := []Connection{{Names: []string{"web01"}, Details: Details{Peer: "192.0.2.1:22"}}}
	began := time.Now()
	m.origins(t.Context(), list)
	if took := time.Since(began); took > 3*dnsWait || len(list[0].Origin.Names) != 0 {
		t.Fatalf("waited %s, %+v", took, list[0].Origin)
	}
	close(block)
	<-m.dns["192.0.2.1"].done
	m.origins(t.Context(), list)
	if !slices.Equal(list[0].Origin.Names, []string{"late.example.com"}) {
		t.Errorf("the next look: %+v", list[0].Origin)
	}
}

func TestPersist(t *testing.T) {
	for value, want := range map[string]struct {
		after       time.Duration
		forever, ok bool
	}{
		"600": {after: 10 * time.Minute, ok: true}, "yes": {forever: true, ok: true}, "0": {forever: true, ok: true}, "no": {}, "": {},
	} {
		c := Connection{PID: 1, Known: Known{Settings: sshconfig.Settings{ControlPersist: value}}}
		if after, forever, ok := c.Persist(); after != want.after || forever != want.forever || ok != want.ok {
			t.Errorf("%q: %v %v %v", value, after, forever, ok)
		}
		if c.Command = "ssh -M web01"; value == "600" {
			if _, _, ok := c.Persist(); ok {
				t.Error("its own options may say something else")
			}
		}
	}
}
