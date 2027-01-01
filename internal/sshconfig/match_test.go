package sshconfig

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatchPattern(t *testing.T) {
	for _, c := range []struct {
		pattern, name string
		want          bool
	}{
		{"*", "web01", true},
		{"*", "", true},
		{"", "", true},
		{"", "a", false},
		{"web??", "web01", true},
		{"web?", "web01", false},
		{"*.example.com", "web01.example.com", true},
		{"*.example.com", "example.com", false},
		{"*.example.com", "web01.example.com.org", false},
		{"web*01*", "web-a01-b", true},
		{"*a*b", "xaxbxb", true},
		{"*a*b", "xaxbx", false},
		{"Web01", "web01", false},
		{"web01**", "web01", true},
	} {
		if got := matchPattern(c.pattern, c.name); got != c.want {
			t.Errorf("%q %q: got %v", c.pattern, c.name, got)
		}
	}
}

func TestOrigins(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	path := filepath.Join(t.TempDir(), "config")
	text := `Host web01 web01.example.com
  HostName web01.example.com
  Port 2222
Host db01.example.net
Host *.example.com !old.example.com
  User deploy
  ProxyJump gate
Match user deploy
  Compression yes
Host *
  User nobody
  ForwardAgent yes
  Port 22
Match final all
`
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Take(context.Background(), path, Resolver{Config: path})
	if err != nil {
		t.Fatal(err)
	}
	origins := func(name string) string {
		for i, h := range s.Hosts {
			if h.Name == name {
				var out []string
				for _, o := range s.Config.Origins(h, s.Settings[i]) {
					out = append(out, o.Key+"="+o.Block.Title())
				}
				return strings.Join(out, ", ")
			}
		}
		return "missing"
	}
	// Host * gives the short name its user in the first reading, before the
	// pattern can match in the final one.
	if got, want := origins("web01"), "User=Host *, Port=Host web01 web01.example.com, ProxyJump=Host *.example.com !old.example.com, ForwardAgent=Host *"; got != want {
		t.Errorf("web01: %s", got)
	}
	if got, want := origins("db01.example.net"), "User=Host *, Port=Host *, ForwardAgent=Host *"; got != want {
		t.Errorf("db01: %s", got)
	}
	for _, b := range s.Patterns {
		var hosts []string
		for i, h := range s.Hosts {
			if s.Config.Applies(b, h, s.Settings[i]) {
				hosts = append(hosts, h.Name)
			}
		}
		want := map[string]string{"Host *": "db01.example.net web01", "Match final all": "db01.example.net web01", "Host *.example.com !old.example.com": "web01"}[b.Title()]
		if got := strings.Join(hosts, " "); got != want {
			t.Errorf("%s applies to %q, want %q", b.Title(), got, want)
		}
	}
}

// TestMatchConditions compares with ssh to which hosts the Match blocks apply that ssc
// writes for shared lists.
func TestMatchConditions(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	path := filepath.Join(t.TempDir(), "config")
	hosts := `Host web01 web01.example.com
  HostName web01.example.com
Host gate
  HostName gate.example.com
Host db01
  HostName 192.0.2.7
`
	for block, known := range map[string]bool{
		"final host *.example.com,!gate.example.com": true,
		"final originalhost web01,db01":              true,
		"final host *.example.com originalhost gate": true,
		"final host web01":                           true,
		"final all":                                  true,
		"final user nobody":                          false,
		"host web01.example.com":                     false,
		"exec true":                                  false,
	} {
		if err := os.WriteFile(path, []byte(hosts+"Match "+block+"\n  Port 2222\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := Take(context.Background(), path, Resolver{Config: path})
		if err != nil {
			t.Fatal(err)
		}
		b := s.Patterns[len(s.Patterns)-1]
		if b.Known() != known {
			t.Errorf("%s: known is %v", block, b.Known())
		}
		for i, h := range s.Hosts {
			if got := s.Config.Applies(b, h, s.Settings[i]); known && got != (s.Settings[i].Port == "2222") {
				t.Errorf("Match %s and %s: %v, but ssh has port %s", block, h.Name, got, s.Settings[i].Port)
			}
		}
	}
}
