package diagnose

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"

	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/sshtest"
)

type server struct {
	config string
	known  string
	host   gossh.Signer
	port   int
}

// serve starts a server that wants the first key, and a config that offers the second.
func serve(t *testing.T, encrypted bool, code func(string) bool, right bool) server {
	t.Helper()
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	dir := t.TempDir()
	passphrase := ""
	if encrypted {
		passphrase = "secret"
	}
	user, file := sshtest.Key(t, passphrase)
	host, _ := sshtest.Key(t, "")
	wanted := user.PublicKey()
	if !right {
		other, _ := sshtest.Key(t, "")
		wanted = other.PublicKey()
	}
	s := server{config: filepath.Join(dir, "config"), known: filepath.Join(dir, "known_hosts"), host: host}
	s.port = sshtest.Serve(t, sshtest.Only(wanted, code), host, nil)
	id := filepath.Join(dir, "id")
	write(t, id, string(file))
	write(t, id+".pub", string(gossh.MarshalAuthorizedKey(user.PublicKey())))
	write(t, s.config, fmt.Sprintf("Host web\n  HostName 127.0.0.1\n  Port %d\n  User me\n  IdentityFile %q\n  IdentitiesOnly yes\n  UserKnownHostsFile %q\n  GlobalKnownHostsFile none\n  StrictHostKeyChecking accept-new\n",
		s.port, filepath.ToSlash(id), filepath.ToSlash(s.known)))
	return s
}

func write(t *testing.T, file, text string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (s server) trust(t *testing.T, key gossh.PublicKey) {
	t.Helper()
	write(t, s.known, fmt.Sprintf("[127.0.0.1]:%d %s", s.port, gossh.MarshalAuthorizedKey(key)))
}

func (s server) run(t *testing.T) *Run {
	t.Helper()
	ssh := sshconfig.Resolver{Config: s.config}
	r := New(Way{Host: "web", Settings: ssh.Resolve(t.Context(), "web"), Checker: reach.Checker{SSH: ssh, Timeout: reach.Timeout}})
	follow(t, r)
	return r
}

func follow(t *testing.T, r *Run) {
	t.Helper()
	for step := -1; ; step = r.Current() {
		if step >= 0 && r.Steps[step].State != Open {
			t.Errorf("step %d is done already", step)
		}
		if !r.Next(t.Context()) {
			return
		}
	}
}

func states(r *Run) string {
	out := ""
	for _, s := range r.Steps {
		out += string("ogn?b"[s.State])
	}
	return out
}

func TestHostKeyDecides(t *testing.T) {
	s := serve(t, false, nil, true)
	r := s.run(t)
	if got := states(r); got != "ggggno" || r.Offer != CompareKey {
		t.Fatalf("a new key: %s %+v", got, r.Steps)
	}
	r.Login(t.Context())
	if _, err := os.Stat(s.known); err == nil {
		t.Error("the check must not save a key, even if the config allows it")
	}
	if got := r.Steps[login]; got.State != Bad || !strings.Contains(got.Text, "host key") {
		t.Errorf("without a known key: %+v", got)
	}
	other, _ := sshtest.Key(t, "")
	s.trust(t, other.PublicKey())
	if r = s.run(t); states(r) != "ggggbo" || r.Offer != CompareKey {
		t.Errorf("another key: %s", states(r))
	}
	s.trust(t, s.host.PublicKey())
	if r = s.run(t); states(r) != "gggggo" || r.Offer != Login {
		t.Errorf("the saved key: %s", states(r))
	}
}

func TestLogin(t *testing.T) {
	for name, c := range map[string]struct {
		encrypted, right bool
		code             func(string) bool
		state            State
		text, advice     string
	}{
		"works":      {right: true, state: Good, text: "works with the key", advice: "shell"},
		"refused":    {state: Bad, text: "refuses the user me", advice: "ED25519. The server gives the same answer"},
		"passphrase": {right: true, encrypted: true, state: Notice, text: "accepts the key", advice: "ssh-add"},
		"code": {right: true, state: Good, text: "asks for more", advice: "one-time code", code: func(string) bool {
			t.Error("a check must not answer")
			return false
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := serve(t, c.encrypted, c.code, c.right)
			s.trust(t, s.host.PublicKey())
			r := s.run(t)
			r.Login(t.Context())
			if got := r.Steps[login]; got.State != c.state || !strings.Contains(got.Text, c.text) || !strings.Contains(got.Advice, c.advice) {
				t.Errorf("%+v", got)
			}
		})
	}
}

func TestJudgeLogin(t *testing.T) {
	for log, want := range map[string]string{
		"debug1: Offering public key: /k RSA SHA256:x agent\nReceived disconnect from 192.0.2.1 port 22:2: Too many authentication failures\n": "too many keys",
		"Unable to negotiate with 192.0.2.1 port 22: no matching key exchange method found. Their offer: diffie-hellman-group1-sha1\n":         "no common encryption",
		"Permissions 0644 for '/k' are too open.\nme@web: Permission denied (publickey).\n":                                                    "chmod 600",
		"debug1: x\nme@web: Permission denied (publickey,password).\n":                                                                         "asks questions",
		"me@web: Permission denied (publickey).\r\n":                                                                                           "no key to offer",
		"debug1: x\r\nConnection closed by 192.0.2.1 port 22\r\ndebug1: y\n":                                                                   "Connection closed by",
		"": "no answer",
	} {
		_, text, advice := judgeLogin(log, "me")
		if !strings.Contains(text+" "+advice, want) {
			t.Errorf("%q: %q, %q", log, text, advice)
		}
	}
}

func TestDirectProblems(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, free, _ := net.SplitHostPort(l.Addr().String())
	_ = l.Close()
	hangsUp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hangsUp.Close() }()
	go func() {
		for {
			c, err := hangsUp.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	_, busy, _ := net.SplitHostPort(hangsUp.Addr().String())
	for want, s := range map[string]sshconfig.Settings{
		"refuses the connection":     {HostName: "127.0.0.1", Port: free},
		"hangs up":                   {HostName: "127.0.0.1", Port: busy},
		"does not know the name nob": {HostName: "nobody.invalid", Port: "22"},
	} {
		r := New(Way{Host: "x", Settings: s, Checker: reach.Checker{Timeout: reach.Timeout}})
		follow(t, r)
		last := r.Steps[name]
		if last.State != Bad {
			last = r.Steps[port]
		}
		if last.State != Bad || !strings.Contains(last.Text, want) || last.Advice == "" || r.Steps[key].State != Open {
			t.Errorf("%s: %+v", want, r.Steps)
		}
	}
	r := New(Way{Host: "x", Settings: sshconfig.Settings{HostName: "x", Port: "22", ProxyCommand: "nc %h %p"}})
	if follow(t, r); r.Offer != Login || r.Steps[port].State != Unclear {
		t.Errorf("a ProxyCommand: %+v", r.Steps)
	}
}

func TestJudgeAnswer(t *testing.T) {
	for out, want := range map[string]problem{
		"name 2\nport 1\n": noName,
		"name 0\nbash: connect: Connection refused\nbash: /dev/tcp/db/22: Connection refused\nport 1\n": refused,
		"name 0\nport 124\n": silent,
		"name 0\nbash: connect: No route to host\nport 1\n":               unreachable,
		"name 127\nbash: db.invalid: Name or service not known\nport 1\n": noName,
		"name 0\nsh: timeout: not found\nport 127\n":                      unknown,
		"This account is only for forwarding.\n":                          unknown,
	} {
		if got := judgeAnswer(out); got != want {
			t.Errorf("%q: %d", out, got)
		}
	}
	r := New(Way{Settings: sshconfig.Settings{HostName: "db$(id)", Port: "22"}, Jump: &Jump{}})
	if r.askJump(context.Background()) != unknown {
		t.Error("such a name must not reach a shell")
	}
}

// behind returns the way to a host behind a jump host that wants the key of the user.
func (s server) behind(t *testing.T, target string, right bool) Way {
	t.Helper()
	host, number, err := net.SplitHostPort(target)
	if err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(s.config)
	if err != nil {
		t.Fatal(err)
	}
	user := "me"
	if !right {
		user = "me\n  PubkeyAuthentication no"
	}
	write(t, s.config, fmt.Sprintf("Host app\n  HostName %s\n  Port %s\n  ProxyJump web\n%s", host, number, strings.Replace(string(config), "User me", "User "+user, 1)))
	ssh := sshconfig.Resolver{Config: s.config}
	return Way{
		Host: "app", Settings: ssh.Resolve(t.Context(), "app"), Checker: reach.Checker{SSH: ssh, Timeout: reach.Timeout},
		Jump: &Jump{Name: "web", Dest: "web", Settings: ssh.Resolve(t.Context(), "web")},
	}
}

// Behind a jump host, it has to be clear which of the two is the problem.
func TestBehindJumpHost(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	_ = l.Close()
	target := serve(t, false, nil, true)
	open := fmt.Sprintf("127.0.0.1:%d", target.port)

	for name, c := range map[string]struct {
		target string
		right  bool
		states string
		step   int
		text   string
	}{
		"works":               {target: open, right: true, states: "ggggno"},
		"port closed":         {target: closed, right: true, states: "gggboo", step: port, text: closed + " refuses the connection"},
		"no login on the way": {target: open, right: false, states: "gboooo", step: jump, text: "web: "},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			gate := serve(t, false, nil, true)
			gate.trust(t, gate.host.PublicKey())
			r := New(gate.behind(t, c.target, c.right))
			follow(t, r)
			if got := states(r); got != c.states || !strings.Contains(r.Steps[c.step].Text, c.text) {
				t.Errorf("%s: %+v", got, r.Steps)
			}
			if r.Steps[c.step].State == Bad && r.Steps[c.step].Advice == "" {
				t.Error("no advice")
			}
		})
	}
}

// If the login to the jump host can be kept, only that login is missing. Before it, ssc
// looks at what needs no login.
func TestJumpHostWithoutLogin(t *testing.T) {
	s := serve(t, false, nil, true)
	w := s.behind(t, "192.0.2.1:22", true)
	w.Jump.Shared = true
	check := func(want string, offer Offer, ofJump bool, text string) {
		t.Helper()
		r := New(w)
		follow(t, r)
		if got := states(r); got != want || r.Offer != offer || r.OfJump != ofJump || !strings.Contains(r.Steps[jump].Text, text) {
			t.Errorf("%s, offer %d: %+v", got, r.Offer, r.Steps)
		}
	}
	check("gnoooo", CompareKey, true, "not known yet")
	other, _ := sshtest.Key(t, "")
	s.trust(t, other.PublicKey())
	check("gboooo", CompareKey, true, "has changed")
	write(t, s.known, fmt.Sprintf("@revoked * %s", gossh.MarshalAuthorizedKey(s.host.PublicKey())))
	check("gboooo", CompareKey, true, "is revoked")
	s.trust(t, s.host.PublicKey())
	check("gnoooo", Connect, false, "is not connected")
	w.Jump.Settings.Port = "1"
	check("gboooo", Nothing, false, "refuses the connection")
}

func TestBrokenConfig(t *testing.T) {
	r := New(Way{Host: "x", Settings: sshconfig.Settings{Err: errors.New("config line 1: Bad option\nterminating, 1 bad options")}})
	if follow(t, r); states(r) != "booooo" || r.Steps[config].Text != "terminating, 1 bad options" {
		t.Errorf("%+v", r.Steps)
	}
}

// Each reason leads to other advice, so none may be taken for another one.
func TestReasons(t *testing.T) {
	s := sshconfig.Settings{HostName: "db", Port: "22"}
	for _, c := range []struct {
		err          error
		text, advice string
	}{
		{reach.ErrForbidden, "gate does not allow connections to db:22", "AllowTcpForwarding"},
		{errors.New("open failed: administratively prohibited"), "gate does not allow", "administrator"},
		{reach.ErrNoAnswer, "no answer from db:22", "firewall drops"},
		{errors.New("dial tcp 192.0.2.1:22: i/o timeout"), "no answer from db:22", "firewall drops"},
		{errors.New("connect: No route to host"), "no way through the network", "route"},
		{errors.New("dial tcp: lookup db: no such host"), "gate does not know the name db", "DNS server of gate"},
	} {
		text, advice := explain(classify(c.err), s, "gate")
		if !strings.Contains(text, c.text) || !strings.Contains(advice, c.advice) || strings.Contains(advice, "VPN") {
			t.Errorf("%v: %q, %q", c.err, text, advice)
		}
	}
	// From this computer, the VPN can be the reason as well.
	if _, advice := explain(silent, s, ""); !strings.Contains(advice, "VPN") {
		t.Errorf("%q", advice)
	}
}
