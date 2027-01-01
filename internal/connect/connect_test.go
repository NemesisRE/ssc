package connect

import (
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/network"
)

func TestParse(t *testing.T) {
	for args, want := range map[string]call{
		"web01":                         {host: "web01"},
		"-p 2222 me@web01 uptime -F x":  {host: "me@web01", noShell: true},
		"-4vAp2222 web01":               {host: "web01"},
		"web01 -F other ls":             {host: "web01", config: "other", noShell: true},
		"-Fother -- web01":              {host: "web01", config: "other", ended: true},
		"-vF other web01":               {host: "web01", config: "other"},
		"-J gate web01":                 {host: "web01", proxy: true},
		"-o ProxyCommand=none web01":    {host: "web01", proxy: true},
		"-O exit gate":                  {host: "gate", special: true},
		"-V":                            {special: true},
		"-L 80:localhost:80 -N web01":   {host: "web01", noShell: true},
		"-l root -i key web01 -- -O ls": {host: "web01", noShell: true, ended: true},
		"-o User=x -tt web01 sudo -i":   {host: "web01", noShell: true},
		"-W web01:22 gate":              {host: "gate", special: true},
	} {
		if got := parse(strings.Fields(args)); got != want {
			t.Errorf("%q: got %+v, want %+v", args, got, want)
		}
	}
}

func TestHostOf(t *testing.T) {
	for dest, want := range map[string]string{
		"web01": "web01", "me@web01": "web01", "me@corp@web01": "web01",
		"ssh://me@web01:22": "web01", "ssh://web01/": "web01", "ssh://[2001:db8::1]:22": "2001:db8::1", "2001:db8::1": "2001:db8::1",
	} {
		if got := hostOf(dest); got != want {
			t.Errorf("%q: got %q, want %q", dest, got, want)
		}
	}
}

func TestCheckNetwork(t *testing.T) {
	sshBin, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("needs ssh")
	}
	cfg := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(cfg, []byte(`
Host gate
  HostName gate.example.com
Host web01
  HostName 192.0.2.10
  ProxyJump gate
Host direct
  HostName 192.0.2.20
Host named named.example.com
  HostName 192.0.2.30
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cat := network.Catalog{
		Networks: map[string]hostlist.Network{
			"corp": {Name: "corp", Subnets: []string{"192.0.2.0/24"}},
		},
		HostNetworks: map[string]string{
			"gate":   "corp",
			"direct": "corp",
		},
	}
	down := network.Checker{Addrs: func() ([]netip.Addr, error) { return nil, nil }}
	up := network.Checker{Addrs: func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("192.0.2.5")}, nil }}

	if got := CheckNetwork(t.Context(), sshBin, []string{"-F", cfg, "direct"}, cat, down); !strings.Contains(got, "corp") || strings.Contains(got, "via") {
		t.Fatalf("expected direct network warning, got %q", got)
	}
	if got := CheckNetwork(t.Context(), sshBin, []string{"-F", cfg, "web01"}, cat, down); !strings.Contains(got, "corp") || !strings.Contains(got, "gate") {
		t.Fatalf("expected inherited network warning via gate, got %q", got)
	}
	if got := CheckNetwork(t.Context(), sshBin, []string{"-F", cfg, "web01"}, cat, up); got != "" {
		t.Fatalf("expected no warning when network is up, got %q", got)
	}
	if got := CheckNetwork(t.Context(), sshBin, []string{"-F", cfg, "-G", "web01"}, cat, down); got != "" {
		t.Fatalf("expected no warning for special flag -G, got %q", got)
	}
	// ssc saves the last name of a host, but it may be called by another one.
	long := network.Catalog{Networks: cat.Networks, HostNetworks: map[string]string{"named.example.com": "corp"}}
	if got := CheckNetwork(t.Context(), sshBin, []string{"-F", cfg, "named"}, long, down); !strings.Contains(got, "corp") {
		t.Fatalf("expected a warning for the short name, got %q", got)
	}
	if got := CheckNetwork(t.Context(), sshBin, []string{"-F", cfg, "direct"}, network.Catalog{}, down); got != "" {
		t.Fatalf("expected no warning for empty catalog, got %q", got)
	}
	if got := CheckNetwork(t.Context(), filepath.Join(t.TempDir(), "missing-ssh"), []string{"-F", cfg, "direct"}, cat, down); got != "" {
		t.Fatalf("expected no warning when ssh cannot run, got %q", got)
	}
	undef := network.Catalog{HostNetworks: map[string]string{"direct": "missing"}}
	if got := CheckNetwork(t.Context(), sshBin, []string{"-F", cfg, "direct"}, undef, down); got != "" {
		t.Fatalf("expected no warning for undefined network, got %q", got)
	}
}
