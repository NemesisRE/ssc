package archive

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "archive.yaml")
	at := time.Unix(1_800_000_000, 0).UTC()
	config := Key("/c") // on Windows, it gets a drive
	var hosts []Host
	for i, text := range []string{
		"# our web server\nHost web01 web01.example.com\n\tUser root # not me",
		"Host db01\r\n  User \"a b\"  \r\n\r\n  Port 22",
		"  Host x\n\n  # ä: {yes} | - 'no' #\n   ",
		"Host y",
		"Host z\n  IdentityFile ~/\"\\t\"",
		"Host broken\n  # \xff\xfe",
		"Host control\n  # \x01 \u2028 \u0085",
	} {
		hosts = append(hosts, Host{
			Name: "h" + strings.Repeat("x", i), Aliases: []string{"yes", "010"}, Archived: at, Config: config, Address: "192.0.2.1", Port: "22",
			Tags: []string{"ENV::prod"}, Entries: []Entry{{File: "/c.d/a", Text: text, Before: "Host *", After: "Match all"}},
		})
	}
	var kept []Host
	for _, h := range hosts {
		s := open(t, path)
		data, err := s.With([]Host{h})
		if err != nil { // it must not be archived then
			t.Logf("%q: %v", h.Entries[0].Text, err)
			continue
		}
		kept = append(kept, h)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := open(t, path)
	if len(kept) < 5 {
		t.Errorf("only %d hosts can be archived", len(kept))
	}
	if got := s.Hosts("/c"); !reflect.DeepEqual(got, kept) {
		t.Errorf("got  %q\nwant %q", got, kept)
	}
	if got := s.Hosts("/other"); len(got) != 0 {
		t.Errorf("hosts of another config: %v", got)
	}
	if err := s.Remove(kept[:1]); err != nil || len(s.Hosts("/c")) != len(kept)-1 {
		t.Errorf("%d left, %v", len(s.Hosts("/c")), err)
	}
}

func TestKeep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.yaml")
	s, other := open(t, path), open(t, path)
	web, www := []string{"web01", "web01.example.com"}, []string{"www"}
	if err := s.SetKept([]Pair{{A: web, B: www}, {A: []string{"old"}}}, true); err != nil {
		t.Fatal(err)
	}
	if err := other.SetKept([]Pair{{A: []string{"more"}}}, true); err != nil { // another window
		t.Fatal(err)
	}
	s = open(t, path)
	if !s.KeptPair(www, []string{"WEB01"}) || s.KeptPair(web, []string{"old"}) || !s.Kept([]string{"x", "OLD"}) || !s.Kept([]string{"more"}) || s.Kept(web) {
		t.Errorf("%+v", s.file.Keep)
	}
	if err := s.SetKept([]Pair{{A: www, B: web}, {A: []string{"old"}}}, false); err != nil {
		t.Fatal(err)
	}
	if s.KeptPair(web, www) || s.Kept([]string{"old"}) || !s.Kept([]string{"more"}) {
		t.Errorf("%+v", s.file.Keep)
	}
}

func TestBroken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.yaml")
	for _, text := range []string{"version: 2\n", "hosts: 7\n", "version: 1\nhost: []\n"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(path); err == nil {
			t.Errorf("%q must not be overwritten", text)
		}
	}
}
