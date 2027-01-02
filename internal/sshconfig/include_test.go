package sshconfig

import (
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// withVariables says for a test whether ssh replaces variables in an Include.
func withVariables(t *testing.T, yes bool) {
	before := expandsIncludes
	expandsIncludes = func() bool { return yes }
	t.Cleanup(func() { expandsIncludes = before })
}

func TestIncludeWithVariables(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	t.Setenv("SSC_TEST_DIR", dir)
	t.Setenv("SSC_TEST_NESTED", "${SSC_TEST_DIR}") // what a variable stands for stays as it is
	home, err := HomeDir()
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, "config.d/work", "Host work\n")
	write(t, dir, "config.d/100%", "Host percent\n")
	config := write(t, dir, "config", "Include ${SSC_TEST_DIR}/config.d/w*\nInclude \""+dir+"/config.d/100%%\"\n"+
		"Include ${SSC_TEST_NONE}/a "+dir+"/%n "+dir+"/${SSC_TEST_NESTED}/* ${SSC_TEST_DIR "+dir+"/%\nHost last\n")

	withVariables(t, true)
	c := load(t, config)
	var hosts, why []string
	for _, h := range c.Hosts() {
		hosts = append(hosts, h.Name)
	}
	for _, p := range c.Problems {
		if p.Kind != IncludeUnknown || p.Line != 3 {
			t.Errorf("unexpected: %+v", p)
		}
		why = append(why, p.Detail)
	}
	if want := []string{"last", "percent", "work"}; !reflect.DeepEqual(hosts, want) {
		t.Errorf("hosts = %q, want %q", hosts, want)
	}
	want := []string{
		"the variable ${SSC_TEST_NONE} is not set", "ssc cannot know what %n stands for",
		"the variable ${SSC_TEST_DIR} is not set", "ssc cannot know what % stands for",
	}
	if !reflect.DeepEqual(why, want) {
		t.Errorf("why = %q, want %q", why, want)
	}

	l := &loader{home: home}
	for in, want := range map[string]string{
		"%d/x": filepath.Join(home, "x"), "~/x": filepath.Join(home, "x"), "~": home, "x": filepath.Join(home, ".ssh", "x"),
	} {
		if got, why := l.expand(in); got != want || why != "" {
			t.Errorf("expand(%q) = %q, %q, want %q", in, got, why, want)
		}
	}

	withVariables(t, false) // such an ssh looks for a file with this name
	c = load(t, config)
	if len(c.Hosts()) != 1 || len(c.Problems) != 7 || !strings.Contains(c.Problems[0].Message(), "9.9") {
		t.Errorf("hosts = %+v, problems = %+v", c.Hosts(), c.Problems)
	}
}

// A new file has to go where ssh looks for it, not to a folder that is called "${…}".
func TestNewFileBehindVariable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSC_TEST_DIR", filepath.ToSlash(dir))
	config := write(t, dir, "config", "Include ${SSC_TEST_DIR}/config.d/*\n")
	for yes, want := range map[bool]string{true: filepath.Join(dir, "config.d", "new"), false: ""} {
		withVariables(t, yes)
		if got := load(t, config).IncludedFile("new"); got != want {
			t.Errorf("with variables %v: %q, want %q", yes, got, want)
		}
	}
}

func TestIncludeOfUser(t *testing.T) {
	u, err := user.Current()
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs a user database")
	}
	l := &loader{home: "/elsewhere"}
	if got, why := l.expand("~" + u.Username + "/x"); got != filepath.Join(u.HomeDir, "x") || why != "" {
		t.Errorf("got %q, %q", got, why)
	}
	if _, why := l.expand("~no-such-user-here/x"); !strings.Contains(why, "no-such-user-here") {
		t.Errorf("why = %q", why)
	}
	host, _ := os.Hostname()
	short, _, _ := strings.Cut(host, ".")
	withVariables(t, true)
	if got, why := l.expand("/%u/%i/%l/%L"); got != filepath.Join("/", u.Username, u.Uid, host, short) || why != "" {
		t.Errorf("got %q, %q", got, why)
	}
}

func TestVersionWithVariables(t *testing.T) {
	for said, want := range map[string]bool{
		"OpenSSH_9.6p1 Ubuntu-3ubuntu13": false, "OpenSSH_9.9p2, OpenSSL 3": true, "OpenSSH_10.2p1, LibreSSL 3": true,
		"OpenSSH_for_Windows_9.5p2": false, "OpenSSH_8.9p1": false, "something else": false,
	} {
		if knowsVariables(said) != want {
			t.Errorf("%q: not %v", said, want)
		}
	}
	_ = expandsIncludes() // the real one must not fail
}

// In a copy of the config, an Include whose path depends on the host is left to ssh.
func TestTrialKeepsUnknownInclude(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SSC_TEST_DIR", filepath.ToSlash(dir))
	write(t, dir, "config.d/web", "Host web\n  User old\n")
	config := write(t, dir, "config", "Include ${SSC_TEST_DIR}/config.d/* /nowhere/%n\n")
	withVariables(t, true)
	c := &trial{dir: t.TempDir(), copies: map[string]string{}}
	name, err := c.copy(config)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(name)
	if lines := strings.Split(string(got), "\n"); err != nil || len(lines) != 3 || !strings.HasSuffix(lines[0], `1.conf"`) || lines[1] != `Include "/nowhere/%n"` {
		t.Errorf("%v\n%s", err, got)
	}
}
