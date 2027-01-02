package sshconfig

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func load(t *testing.T, path string) *Config {
	t.Helper()
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestSplitLine(t *testing.T) {
	tests := []struct {
		in   string
		key  string
		args []string
	}{
		{"", "", nil},
		{"  # comment", "", nil},
		{"Host web01 web02", "Host", []string{"web01", "web02"}},
		{"\tPort=2222", "Port", []string{"2222"}},
		{"Port = 2222", "Port", []string{"2222"}},
		{`Host "my host" b # note`, "Host", []string{"my host", "b"}},
		{"User me#1", "User", []string{"me#1"}},
		{`IdentityFile C:\Users\me\key`, "IdentityFile", []string{`C:\Users\me\key`}},
		{`User a\ b`, "User", []string{"a b"}},
		{"Compression", "Compression", nil},
	}
	for _, tt := range tests {
		key, args := SplitLine(tt.in)
		if key != tt.key || !reflect.DeepEqual(args, tt.args) {
			t.Errorf("SplitLine(%q) = %q, %q; want %q, %q", tt.in, key, args, tt.key, tt.args)
		}
	}
}

func TestHosts(t *testing.T) {
	path := write(t, t.TempDir(), "config", `
Host web01.example.com web01
Host *.example.com !gate.example.com
  ProxyJump gate
Host gate gate.example.com mgmt
  HostName 192.0.2.1
Host db01 db02 *.db
Host WEB01
  Port 22
Match host foo
`)
	cfg := load(t, path)
	var got []string
	for _, h := range cfg.Hosts() {
		got = append(got, strings.Join(h.Names(), ","))
	}
	want := []string{"db01", "db02", "gate,mgmt,gate.example.com", "web01,web01.example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hosts = %q, want %q", got, want)
	}
	var patterns []string
	for _, b := range cfg.Patterns() {
		patterns = append(patterns, b.Title())
	}
	if want := []string{"Host *.example.com !gate.example.com", "Match host foo"}; !reflect.DeepEqual(patterns, want) {
		t.Errorf("patterns = %q, want %q", patterns, want)
	}
}

func TestIncludes(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "config.d/20-b", "Host b\n")
	write(t, dir, "config.d/10-a", "Host a\n")
	write(t, dir, "config.d/.hidden", "Host hidden\n")
	write(t, dir, "config.d/30-c.bak", "Host c\n")
	write(t, dir, "config.d/sub/x", "Host x\n")
	path := write(t, dir, "config", "Include \""+filepath.ToSlash(dir)+"/config.d/*\" "+filepath.ToSlash(dir)+"/missing\nHost z\n")
	cfg := load(t, path)
	var got []string
	for _, b := range cfg.Blocks {
		got = append(got, b.Title())
	}
	if want := []string{"Host a", "Host b", "Host c", "Host z"}; !reflect.DeepEqual(got, want) {
		t.Errorf("blocks = %q, want %q", got, want)
	}
	if len(cfg.Problems) != 1 || cfg.Problems[0].Kind != BackupLoaded {
		t.Errorf("problems = %+v, want one %s", cfg.Problems, BackupLoaded)
	}
}

func TestIncludeInBlock(t *testing.T) {
	dir := t.TempDir()
	inc := filepath.ToSlash(write(t, dir, "inc", "Host a\n"))
	for text, want := range map[string]int{
		"Include " + inc:                   0,
		"Host *\nInclude " + inc:           0,
		"Match all\nInclude " + inc:        0,
		"Host foo\n  Include " + inc:       1,
		"Match user root\n Include " + inc: 1,
	} {
		cfg := load(t, write(t, dir, "config", text+"\n"))
		if len(cfg.Problems) != want {
			t.Errorf("%q: problems = %+v, want %d", text, cfg.Problems, want)
		}
	}
}

func TestIncludeLoopEnds(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "config")
	cfg := load(t, write(t, dir, "config", "Include "+filepath.ToSlash(self)+"\nHost a\n"))
	if len(cfg.Files) != maxIncludeDepth {
		t.Errorf("read %d files, want %d", len(cfg.Files), maxIncludeDepth)
	}
	if len(cfg.Problems) == 0 || cfg.Problems[0].Kind != IncludeTooDeep {
		t.Errorf("problems = %+v, want %s", cfg.Problems, IncludeTooDeep)
	}
}

func TestBracketPattern(t *testing.T) {
	tests := map[string][]string{
		"mgmt0[1-2]":  {"mgmt01 mgmt02", "mgmt0?"},
		"[ab]x*":      {"ax* bx*", "?x*"},
		"web[!1]":     {"web?"},
		"n[1-2][3-4]": {"n??"},
		"x[a-z]":      {"x?"},
	}
	for p, want := range tests {
		cfg := load(t, write(t, t.TempDir(), "config", "Host "+p+"\n"))
		if len(cfg.Problems) != 1 || !reflect.DeepEqual(cfg.Problems[0].Suggestions, want) {
			t.Errorf("%s: problems = %+v, want suggestions %q", p, cfg.Problems, want)
		}
		if len(cfg.Hosts()) != 0 {
			t.Errorf("%s must not count as a host", p)
		}
	}
	if cfg := load(t, write(t, t.TempDir(), "config", "Host [2001:db8::1]\n")); len(cfg.Problems) != 0 {
		t.Errorf("IPv6 literal reported: %+v", cfg.Problems)
	}
}

func TestLoadMissing(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want ErrNotExist", err)
	}
}

func TestParseSettings(t *testing.T) {
	got := parseSettings("host web\nhostname web01.example.com\r\nuser me\nport 22\nproxyjump gate\nforwardagent yes\n")
	want := Settings{HostName: "web01.example.com", User: "me", Port: "22", ProxyJump: "gate", ForwardAgent: true, Options: map[string]string{"forwardagent": "yes"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func FuzzSplitLine(f *testing.F) {
	f.Add(`Host "a b" c\ d # x`)
	f.Fuzz(func(_ *testing.T, line string) {
		_, args := SplitLine(line)
		for _, a := range args {
			if hasBracketSet(a) {
				bracketSuggestions(a)
			}
		}
	})
}

func TestJumpHosts(t *testing.T) {
	for in, want := range map[string][]string{
		"":                          nil,
		"none":                      nil,
		"gate":                      {"gate"},
		"me@gate:2222,ssh://b":      {"gate", "b"},
		"me@[2001:db8::1]:22":       {"2001:db8::1"},
		"2001:db8::1, second:22022": {"2001:db8::1", "second"},
	} {
		if got := JumpHosts(in); !reflect.DeepEqual(got, want) {
			t.Errorf("JumpHosts(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClean(t *testing.T) {
	if got := Clean("a\x1b[2Jb\u009bä"); got != "a\ufffd[2Jb\ufffdä" {
		t.Errorf("got %q", got)
	}
}

func TestEveryKindHasText(t *testing.T) {
	for _, k := range []Kind{BracketPattern, IncludeInBlock, IncludeTooDeep, Unreadable, BackupLoaded, ResolveFailed, AliasDiffers, NameTwice, ShortNamesDiffer, JumpLoop, IncludeLate, IncludeUnknown, SlowExec} {
		if (Problem{Kind: k}).Message() == string(k) {
			t.Errorf("no text for %s", k)
		}
	}
}

func TestParseForwards(t *testing.T) {
	got := parseSettings(`dynamicforward /tmp/s.sock
dynamicforward 1080
localforward 8200 [localhost]:8201
localforward [127.0.0.1]:99 [::1]:80
localforward /tmp/s.sock /run/x.sock
remoteforward 9100 [socks]:0
controlpath none
`)
	want := Settings{Forwards: []Forward{
		{DynamicForward, "1080", ""},
		{LocalForward, "8200", "localhost:8201"},
		{LocalForward, "127.0.0.1:99", "[::1]:80"},
		{LocalForward, "/tmp/s.sock", "/run/x.sock"},
		{RemoteForward, "9100", ""},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestFirstHop(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "none": "", "gate": "gate", "gate,second": "gate",
		"me@gate:2222,b": "ssh://me@gate:2222", "ssh://gate:22": "ssh://gate:22",
	} {
		if got := FirstHop(in); got != want {
			t.Errorf("FirstHop(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsLocalUser(t *testing.T) {
	// ssh itself knows best which user it takes without a config.
	empty := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := Resolver{Config: empty}.Resolve(t.Context(), "web01.example.com")
	if s.Err != nil {
		t.Skip("needs ssh: ", s.Err)
	}
	if !IsLocalUser(s.User) || IsLocalUser(s.User+"x") || IsLocalUser("") {
		t.Errorf("wrong answer for %q", s.User)
	}
}

func TestAliases(t *testing.T) {
	cfg := load(t, write(t, t.TempDir(), "config", `
Host 192.0.2.7 test.example.com test t test_example
  HostName test.example.com
Host web shared
  HostName 192.0.2.1
Host db shared
  HostName 192.0.2.2
Host shared
  HostName 192.0.2.3
Host web
  User options-only
Host WEB
  HostName 192.0.2.1
`))
	hosts, twice := cfg.findHosts()
	var got []string
	for _, h := range hosts {
		got = append(got, strings.Join(h.Names(), ","))
	}
	want := []string{"db", "test,t,test_example,test.example.com,192.0.2.7", "web,shared"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hosts = %q, want %q", got, want)
	}
	if len(twice) != 2 || twice[0].Subject != "shared" || twice[0].Line != 6 || !strings.HasSuffix(twice[0].Detail, "config:4") || twice[1].Line != 8 {
		t.Errorf("problems %+v", twice)
	}
}

func TestComment(t *testing.T) {
	for line, want := range map[string]string{
		"User root":                  "",
		"  User root \t# why ":       " \t# why",
		"User=root #":                " #",
		`User "a # b" # c`:           " # c",
		"User a#b":                   "",
		"# User root # x":            "",
		"RemoteCommand top # no":     "",
		"Host web01 web02  # both\r": "  # both",
	} {
		if got := Comment(line); got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}
