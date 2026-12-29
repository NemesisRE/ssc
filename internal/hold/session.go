package hold

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// A session on the jump host itself needs a terminal, which is the job of ssh. So the
// process that holds the login is an SSH server for the ssh of the user, without a
// login, and hands every channel on to the jump host. This is what the master process
// of OpenSSH does, whose own protocol the ssh of Windows does not know.

// ServerName stands for that server in its known_hosts file.
const ServerName = "ssc-login"

const agentChannel = "auth-agent@openssh.com"

// Server hands sessions on to the jump host.
type Server struct {
	client *ssh.Client
	config *ssh.ServerConfig

	mu     sync.Mutex
	agents []*ssh.ServerConn // those that lend their agent to the jump host
}

// NewServer returns a server with a new key. It writes the key to file, which only the
// user can change: so ssh knows whom it talks to. target is what the login leads to.
func NewServer(client *ssh.Client, file, target string) (*Server, error) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	key, err := ssh.NewSignerFromKey(private)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return nil, err
	}
	line := knownhosts.Line([]string{ServerName}, key.PublicKey()) + " " + target + "\n"
	if err := os.WriteFile(file, []byte(line), 0o600); err != nil {
		return nil, err
	}
	config := &ssh.ServerConfig{NoClientAuth: true} // the pipe is for this user only
	config.AddHostKey(key)
	s := &Server{client: client, config: config}
	go s.lendAgents(client.HandleChannelOpen(agentChannel))
	return s, nil
}

// Target returns what the login of a file from NewServer leads to.
func Target(file string) string {
	text, err := os.ReadFile(file) //nolint:gosec // in ssc's own folder
	if err != nil {
		return ""
	}
	if parts := strings.SplitN(strings.TrimSpace(string(text)), " ", 4); len(parts) == 4 {
		return parts[3]
	}
	return ""
}

// room reports whether the jump host allows one more session.
func (s *Server) room() error {
	c, requests, err := s.client.OpenChannel("session", nil)
	if err != nil {
		return err
	}
	go ssh.DiscardRequests(requests)
	return c.Close()
}

// serve is the server for one ssh.
func (s *Server) serve(conn net.Conn) {
	dbg("serve")
	down, channels, requests, err := ssh.NewServerConn(conn, s.config)
	dbg("conn %v", err)
	defer dbg("served")
	if err != nil {
		return
	}
	ended := false
	lend := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.withdraw(down); !ended {
			s.agents = append(s.agents, down)
		}
	}
	defer func() {
		_ = down.Close()
		s.mu.Lock()
		defer s.mu.Unlock()
		ended = true
		s.withdraw(down)
	}()
	// Nothing global may reach the jump host: ssh asks to allow no more sessions, which
	// would count for all others as well.
	go ssh.DiscardRequests(requests)
	for c := range channels {
		go handOn(c, s.client, lend)
	}
}

func (s *Server) withdraw(down *ssh.ServerConn) {
	s.agents = slices.DeleteFunc(s.agents, func(c *ssh.ServerConn) bool { return c == down })
}

// lendAgents leads the jump host to the agent of the latest session that allows it. It
// does not tell for which session it asks, but all of them belong to one user.
func (s *Server) lendAgents(channels <-chan ssh.NewChannel) {
	for c := range channels {
		s.mu.Lock()
		var to *ssh.ServerConn
		if n := len(s.agents); n > 0 {
			to = s.agents[n-1]
		}
		s.mu.Unlock()
		if to == nil {
			_ = c.Reject(ssh.Prohibited, "no agent")
			continue
		}
		go handOn(c, to, func() {})
	}
}

func dbg(f string, a ...any) {
	if p := os.Getenv("SSC_DBG"); p != "" {
		w, _ := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		_, _ = fmt.Fprintf(w, time.Now().Format("05.000 ")+f+"\n", a...)
		_ = w.Close()
	}
}

type opener interface {
	OpenChannel(name string, data []byte) (ssh.Channel, <-chan *ssh.Request, error)
}

// handOn opens the same channel on the other side and connects both. lends is called
// when a session wants to lend its agent.
func handOn(c ssh.NewChannel, other opener, lends func()) {
	dbg("open %s", c.ChannelType())
	to, answers, err := other.OpenChannel(c.ChannelType(), c.ExtraData())
	if err != nil {
		reason, text := ssh.ConnectionFailed, err.Error()
		if refused, ok := errors.AsType[*ssh.OpenChannelError](err); ok {
			reason, text = refused.Reason, refused.Message
		}
		_ = c.Reject(reason, text)
		return
	}
	dbg("opened")
	from, requests, err := c.Accept()
	dbg("accepted %v", err)
	if err != nil {
		_ = to.Close()
		return
	}
	// A server drops what arrives before the command has started, but ssh does not wait.
	var started chan struct{}
	if c.ChannelType() == "session" {
		started = make(chan struct{})
	}
	go pass(from, to, answers, nil, func() {})
	pass(to, from, requests, started, lends)
}

// pass hands on everything that comes from one side until that side is closed. The data
// waits for started, if there is one.
func pass(to, from ssh.Channel, requests <-chan *ssh.Request, started chan struct{}, lends func()) {
	var data sync.WaitGroup
	data.Go(func() {
		if started != nil {
			<-started
		}
		var both sync.WaitGroup
		both.Go(func() { _, _ = io.Copy(to, from) })
		both.Go(func() { _, _ = io.Copy(to.Stderr(), from.Stderr()) })
		both.Wait()
		_ = to.CloseWrite()
	})
	start := sync.OnceFunc(func() {
		if started != nil {
			close(started)
		}
	})
	for r := range requests {
		if r.Type == "auth-agent-req@openssh.com" {
			lends()
		}
		dbg("request %s", r.Type)
		ok, err := to.SendRequest(r.Type, r.WantReply, r.Payload)
		dbg("reply %v %v", ok, err)
		if r.WantReply {
			_ = r.Reply(ok && err == nil, nil)
		}
		if r.Type == "shell" || r.Type == "exec" || r.Type == "subsystem" {
			start()
		}
	}
	start()
	data.Wait()
	_ = to.Close()
}

// Room reports whether the login under this name can take one more session.
func Room(ctx context.Context, name string) bool { return brief(ctx, name, requestRoom) == nil }

// ProxySession is what ssh runs as its ProxyCommand for a session on the jump host.
func ProxySession(ctx context.Context, name string, in io.Reader, out io.Writer) error {
	return proxy(ctx, name, requestSession, in, out)
}
