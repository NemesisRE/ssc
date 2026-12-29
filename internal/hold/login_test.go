package hold

import (
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/sshtest"
)

func TestMain(m *testing.M) {
	i18n.SetLanguage("en")
	os.Exit(m.Run())
}

func TestSupported(t *testing.T) {
	for _, c := range []struct {
		settings sshconfig.Settings
		want     bool
	}{
		{sshconfig.Settings{}, true},
		{sshconfig.Settings{ProxyJump: "none", ProxyCommand: "none"}, true},
		{sshconfig.Settings{ProxyJump: "other"}, false},
		{sshconfig.Settings{ProxyCommand: "nc %h %p"}, false},
		{sshconfig.Settings{Err: errors.New("broken")}, false},
	} {
		if got := Supported(c.settings); got != c.want {
			t.Errorf("%+v: got %v", c.settings, got)
		}
	}
}

// script answers questions in turn and notes them.
type script struct {
	answers []string
	asked   []string
	visible []bool
}

func (s *script) ask(question string, visible bool) (string, error) {
	s.asked, s.visible = append(s.asked, question), append(s.visible, visible)
	if len(s.answers) == 0 {
		return "", nil
	}
	a := s.answers[0]
	s.answers = s.answers[1:]
	return a, nil
}

// options are those of a server on this computer that uses no agent.
func options(t *testing.T, port int) (o sshconfig.Options, known string) {
	t.Helper()
	known = filepath.Join(t.TempDir(), "known")
	return sshconfig.Options{
		"hostname": {"127.0.0.1"}, "port": {strconv.Itoa(port)}, "user": {"me"}, "identityagent": {"none"},
		"userknownhostsfile": {known}, "globalknownhostsfile": {"none"},
	}, known
}

func file(t *testing.T, text []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "id")
	if err := os.WriteFile(path, text, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func trust(t *testing.T, known, at string, key ssh.PublicKey) {
	t.Helper()
	if err := os.WriteFile(known, []byte(knownhosts.Line([]string{at}, key)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func tryLogin(t *testing.T, o sshconfig.Options, s *script) error {
	t.Helper()
	client, err := Login(t.Context(), "gate", o, s.ask)
	if err == nil {
		_ = client.Close()
	}
	return err
}

func at(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }

func TestPassword(t *testing.T) {
	host, _ := sshtest.Key(t, "")
	port := sshtest.Serve(t, &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if c.User() != "me" || string(password) != "secret" {
			return nil, errors.New("wrong")
		}
		return &ssh.Permissions{}, nil
	}}, host, nil)
	o, known := options(t, port)
	trust(t, known, at(port), host.PublicKey())

	s := &script{answers: []string{"wrong", "secret"}}
	if err := tryLogin(t, o, s); err != nil {
		t.Fatal(err)
	}
	if want := "Password for me@127.0.0.1: "; !slices.Equal(s.asked, []string{want, want}) || slices.Contains(s.visible, true) {
		t.Errorf("asked %q, visible %v", s.asked, s.visible)
	}
	s = &script{answers: []string{"a", "b", "c", "secret"}}
	if err := tryLogin(t, o, s); err == nil || len(s.asked) != attempts {
		t.Errorf("asked %d times, %v", len(s.asked), err)
	}
	if err := tryLogin(t, o, &script{}); err == nil || err.Error() != "The login was canceled." {
		t.Errorf("no answer must cancel: %v", err)
	}
}

func TestUnknownHostKey(t *testing.T) {
	user, private := sshtest.Key(t, "")
	host, _ := sshtest.Key(t, "")
	port := sshtest.Serve(t, sshtest.Only(user.PublicKey(), nil), host, nil)
	o, known := options(t, port)
	o["identityfile"] = []string{file(t, private)}

	strict := maps.Clone(o)
	strict["stricthostkeychecking"] = []string{"true"}
	s := &script{answers: []string{"yes"}}
	if err := tryLogin(t, strict, s); err == nil || !strings.Contains(err.Error(), "forbids to ask") || len(s.asked) > 0 {
		t.Errorf("asked %q, %v", s.asked, err)
	}
	for _, answers := range [][]string{nil, {"no", "y", "maybe"}} {
		if err := tryLogin(t, o, &script{answers: answers}); err == nil || err.Error() != "The login was canceled." {
			t.Errorf("%q: %v", answers, err)
		}
	}
	if _, err := os.Stat(known); err == nil {
		t.Fatal("a key was saved without a yes")
	}
	if err := tryLogin(t, o, &script{answers: []string{"what?", " YES "}}); err != nil {
		t.Fatal(err)
	}
	s = &script{}
	if err := tryLogin(t, o, s); err != nil || len(s.asked) > 0 {
		t.Errorf("the key is known now, but asked %q, %v", s.asked, err)
	}
}

// With another host key, nothing secret may leave this computer.
func TestChangedHostKey(t *testing.T) {
	host, _ := sshtest.Key(t, "")
	other, _ := sshtest.Key(t, "")
	port := sshtest.Serve(t, &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
		t.Error("the server got a password")
		return nil, errors.New("no")
	}}, host, nil)
	o, known := options(t, port)
	trust(t, known, at(port), other.PublicKey())
	s := &script{answers: []string{"yes", "secret"}}
	if err := tryLogin(t, o, s); err == nil || !strings.Contains(err.Error(), "The host key of gate has changed.") || len(s.asked) > 0 {
		t.Errorf("asked %q, %v", s.asked, err)
	}
}

// A server with several keys has to show the one that is known.
func TestKnownKindOfKey(t *testing.T) {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	old, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	host, _ := sshtest.Key(t, "")
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(old)
	port := sshtest.Serve(t, config, host, nil)
	o, known := options(t, port)
	for _, key := range []ssh.PublicKey{old.PublicKey(), host.PublicKey()} {
		trust(t, known, at(port), key)
		s := &script{}
		if err := tryLogin(t, o, s); err != nil || len(s.asked) > 0 {
			t.Errorf("%s: asked %q, %v", key.Type(), s.asked, err)
		}
	}
	// As with ssh, a key without the port counts too.
	trust(t, known, "127.0.0.1", old.PublicKey())
	if err := tryLogin(t, o, &script{}); err != nil {
		t.Errorf("without the port: %v", err)
	}
}

func TestPassphrase(t *testing.T) {
	user, private := sshtest.Key(t, "secret")
	host, _ := sshtest.Key(t, "")
	port := sshtest.Serve(t, sshtest.Only(user.PublicKey(), nil), host, nil)
	o, known := options(t, port)
	trust(t, known, at(port), host.PublicKey())

	// The server does not know this one, so nobody may ask for its passphrase.
	_, foreign := sshtest.Key(t, "other")
	key := file(t, private)
	o["identityfile"] = []string{filepath.Join(t.TempDir(), "missing"), file(t, foreign), key}
	s := &script{answers: []string{"wrong", "secret"}}
	if err := tryLogin(t, o, s); err != nil {
		t.Fatal(err)
	}
	if want := "Passphrase for " + key + ": "; !slices.Equal(s.asked, []string{want, want}) {
		t.Errorf("asked %q", s.asked)
	}
	if err := tryLogin(t, o, &script{answers: []string{"a", "b", "c", "secret"}}); err == nil {
		t.Error("too many wrong answers")
	}
}

// Without the agent, the error names the files that are no keys.
func TestUnusableKey(t *testing.T) {
	user, _ := sshtest.Key(t, "")
	host, _ := sshtest.Key(t, "")
	port := sshtest.Serve(t, sshtest.Only(user.PublicKey(), nil), host, nil)
	o, known := options(t, port)
	trust(t, known, at(port), host.PublicKey())
	broken := file(t, []byte("no key"))
	o["identityfile"] = []string{broken}
	if err := tryLogin(t, o, &script{}); err == nil || !strings.Contains(err.Error(), broken) {
		t.Errorf("got %v", err)
	}
}

func TestAgentKeys(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test agent needs a socket")
	}
	dir, err := os.MkdirTemp("", "ssc") // a socket needs a short path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	keys, names := map[string][]byte{}, map[string]string{}
	for _, name := range []string{"first", "second", "file"} {
		signer, private := sshtest.Key(t, "")
		keys[name], names[string(signer.PublicKey().Marshal())] = private, name
		// The agent has the private keys, only the public ones are files.
		if err := os.WriteFile(filepath.Join(dir, name+".pub"), ssh.MarshalAuthorizedKey(signer.PublicKey()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	socket := filepath.Join(dir, "agent")
	sshtest.Agent(t, socket, keys, "first", "second")
	if err := os.WriteFile(filepath.Join(dir, "file"), keys["file"], 0o600); err != nil {
		t.Fatal(err)
	}
	for only, want := range map[string]string{"no": "second file first", "yes": "second file"} {
		l := &login{home: dir, ask: (&script{}).ask, options: sshconfig.Options{
			"identityagent": {socket}, "identitiesonly": {only},
			"identityfile": {"~/second", filepath.Join(dir, "file"), "~/second.pub"},
		}}
		signers, err := l.signers()
		l.close()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range signers {
			got = append(got, names[string(s.PublicKey().Marshal())])
		}
		if strings.Join(got, " ") != want {
			t.Errorf("IdentitiesOnly %s: got %q, want %q", only, got, want)
		}
	}
}

// A server can send anything, also what would change the terminal.
func TestCleanLines(t *testing.T) {
	if got := cleanLines("one\r\n\x1b]0;title\atwo\r\n\r\n"); strings.ContainsAny(got, "\x1b\a\r") || !strings.HasPrefix(got, "one\n") {
		t.Errorf("got %q", got)
	}
	l := &login{ask: func(q string, _ bool) (string, error) {
		if strings.Contains(q, "\x1b") {
			t.Errorf("asked %q", q)
		}
		return "1", nil
	}}
	if got, err := l.questions("", "", []string{"\x1b[2JCode: ", "PIN: "}, []bool{true, false}); err != nil || !slices.Equal(got, []string{"1", "1"}) {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestNobodyThere(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	o, _ := options(t, l.Addr().(*net.TCPAddr).Port)
	_ = l.Close()
	s := &script{}
	if _, err := Login(t.Context(), "gate", o, s.ask); err == nil || len(s.asked) > 0 {
		t.Errorf("asked %q, %v", s.asked, err)
	}
}
