package hostkeys

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/sshtest"
)

func TestMatches(t *testing.T) {
	for _, c := range []struct {
		names, host string
		want        bool
	}{
		{"web01,192.0.2.1", "web01", true},
		{"web01,192.0.2.1", "192.0.2.1", true},
		{"web01", "web011", false},
		{"Web01", "WEB01", true},
		{"[web01]:2222", "[web01]:2222", true},
		{"[web01]:2222", "web01", false},
		{"*.example.com,!db*", "web.example.com", true},
		{"*.example.com,!db*", "db1.example.com", false},
		{"web0?", "web01", true},
		{"web0?", "web0", false},
		{knownhosts.HashHostname("web01"), "web01", true},
		{knownhosts.HashHostname("[web01]:2222"), "[web01]:2222", true},
		{knownhosts.HashHostname("web01"), "web02", false},
		{"|1|broken", "web01", false},
	} {
		if got := (Line{Names: c.names}).Matches(c.host); got != c.want {
			t.Errorf("%q for %q: %v", c.names, c.host, got)
		}
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	spaced := filepath.Join(dir, "my file")
	if err := os.WriteFile(spaced, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	same := func(s string) string { return s }
	for list, want := range map[string][]string{
		"/a /b": {"/a", "/b"}, "none": nil, "": nil,
		spaced + " /b":                          {spaced, "/b"},
		"/none " + spaced:                       {"/none", spaced},
		`C:\Users\My Name/k C:\Users\My Name/2`: {`C:\Users\My Name/k`, `C:\Users\My Name/2`},
	} {
		if got := Files(list, same); !slices.Equal(got, want) {
			t.Errorf("%q: %q", list, got)
		}
	}
}

func line(name string, key ssh.PublicKey) string {
	return name + " " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + "\n"
}

func TestJudge(t *testing.T) {
	a, _ := sshtest.Key(t, "")
	b, _ := sshtest.Key(t, "")
	for _, c := range []struct {
		text string
		want State
	}{
		{"", New},
		{line("web01", a.PublicKey()), Known},
		{line("web01", b.PublicKey()), Changed},
		{line("web01", b.PublicKey()) + line("web01", a.PublicKey()), Known},
		{line("web01", a.PublicKey()) + "@revoked " + line("*", a.PublicKey()), Bad},
		{"@revoked " + line("*", b.PublicKey()), New},
		{"@cert-authority " + line("*", b.PublicKey()), New},
	} {
		if got := Judge(parse("f", []byte(c.text)), "web01", a.PublicKey()); got != c.want {
			t.Errorf("%q: %v instead of %v", c.text, got, c.want)
		}
	}

	cert := &ssh.Certificate{Key: a.PublicKey(), CertType: ssh.HostCert, ValidPrincipals: []string{"web01"}, ValidBefore: ssh.CertTimeInfinity}
	if err := cert.SignCert(strings.NewReader(strings.Repeat("x", 64)), b); err != nil {
		t.Fatal(err)
	}
	ca := parse("f", []byte("@cert-authority "+line("*", b.PublicKey())))
	for name, want := range map[string]State{"web01": Known, "[web01]:2222": Known, "web02": New} {
		if got := Judge(ca, name, cert); got != want {
			t.Errorf("certificate for %s: %v", name, got)
		}
	}
}

// TestAsk asks a real server, saves its key and finds it again, then replaces it.
func TestAsk(t *testing.T) {
	key, _ := sshtest.Key(t, "")
	other, _ := sshtest.Key(t, "")
	port := strconv.Itoa(sshtest.Serve(t, &ssh.ServerConfig{NoClientAuth: true}, key, nil))
	file := filepath.Join(t.TempDir(), "ssh", "known_hosts")
	for _, hash := range []bool{false, true} {
		_ = os.Remove(file)
		s := sshconfig.Settings{HostName: "127.0.0.1", Port: port, Known: sshconfig.Known{User: filepath.ToSlash(file), Hash: hash}}
		p, err := PlaceOf(s)
		if err != nil {
			t.Fatal(err)
		}
		ask := func() (State, []Line) {
			t.Helper()
			lines, err := p.Lines(Read)
			if err != nil {
				t.Fatal(err)
			}
			conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", port))
			if err != nil {
				t.Fatal(err)
			}
			got, err := Ask(context.Background(), conn, lines)
			if err != nil || Fingerprint(got) != Fingerprint(key.PublicKey()) {
				t.Fatalf("%v, %v", got, err)
			}
			return Judge(lines, p.Name, got), lines
		}
		if got, _ := ask(); got != New {
			t.Errorf("state %v", got)
		}
		if err := p.Add(other.PublicKey()); err != nil {
			t.Fatal(err)
		}
		got, lines := ask()
		if got != Changed || lines[0].Hashed() != hash {
			t.Errorf("state %v, %+v", got, lines)
		}
		own, _ := p.Removable(lines)
		data, _ := os.ReadFile(file)
		rest, ok := Without(data, own)
		if !ok || len(rest) != 0 {
			t.Errorf("%q, %v", rest, ok)
		}
		if _, ok := Without([]byte("other\n"), own); ok {
			t.Error("the file has changed")
		}
		if err := p.Add(key.PublicKey()); err != nil {
			t.Fatal(err)
		}
		if got, _ := ask(); got != Known {
			t.Errorf("state %v", got)
		}
	}
}

func TestPlace(t *testing.T) {
	for _, c := range []struct {
		alias, port, name, fallback string
	}{
		{"", "22", "web01", ""}, {"", "2222", "[web01]:2222", "web01"}, {"Alias", "2222", "alias", ""}, {"none", "22", "web01", ""},
	} {
		p, err := PlaceOf(sshconfig.Settings{HostName: "Web01", Port: c.port, Known: sshconfig.Known{Alias: c.alias}})
		if err != nil || p.Name != c.name || p.Fallback != c.fallback {
			t.Errorf("%+v: %+v, %v", c, p, err)
		}
		if _, err := p.Target(); err == nil {
			t.Error("there is no file")
		}
	}
	if _, err := PlaceOf(sshconfig.Settings{Known: sshconfig.Known{Command: "/bin/x"}}); err == nil {
		t.Error("a program knows the keys")
	}
}
