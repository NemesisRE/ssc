// Package sshtest is a small SSH server for tests. Unlike sshd it also runs on
// Windows, and it can ask for a one-time code without PAM.
package sshtest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"strconv"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Subsystem stands in front of the name of a subsystem, such as sftp.
const Subsystem = "subsystem:"

// Prompt is the question for the one-time code.
const Prompt = "Verification code: "

// Session answers a shell, where command is empty, or a command. It returns the
// exit code. The command for a subsystem is its name after Subsystem.
type Session func(command string, in io.Reader, out io.Writer) uint32

// Key makes a new key. It is encrypted if there is a passphrase.
func Key(t testing.TB, passphrase string) (ssh.Signer, []byte) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if passphrase != "" {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(private, "", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	return signer, pem.EncodeToMemory(block)
}

// Only lets a single key in. With a check for codes, the server also asks for one
// after the key, as jump hosts with two factors do.
func Only(key ssh.PublicKey, code func(string) bool) *ssh.ServerConfig {
	return &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, offered ssh.PublicKey) (*ssh.Permissions, error) {
		if !bytes.Equal(offered.Marshal(), key.Marshal()) {
			return nil, errors.New("unknown key")
		}
		if code == nil {
			return &ssh.Permissions{}, nil
		}
		return nil, &ssh.PartialSuccessError{Next: ssh.ServerAuthCallbacks{
			KeyboardInteractiveCallback: func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
				answers, err := ask("", "", []string{Prompt}, []bool{false})
				if err != nil || len(answers) != 1 || !code(answers[0]) {
					return nil, errors.New("wrong code")
				}
				return &ssh.Permissions{}, nil
			},
		}}
	}}
}

// Serve starts a server on localhost that also forwards connections.
func Serve(t testing.TB, config *ssh.ServerConfig, hostKey ssh.Signer, session Session) (port int) {
	t.Helper()
	config.AddHostKey(hostKey)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_, channels, requests, err := ssh.NewServerConn(conn, config)
				if err != nil {
					_ = conn.Close()
					return
				}
				go ssh.DiscardRequests(requests)
				for c := range channels {
					switch c.ChannelType() {
					case "direct-tcpip":
						go forward(c)
					case "session":
						go run(c, session)
					default:
						_ = c.Reject(ssh.UnknownChannelType, "not supported")
					}
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

func forward(c ssh.NewChannel) {
	var to struct {
		Host     string
		Port     uint32
		From     string
		FromPort uint32
	}
	if err := ssh.Unmarshal(c.ExtraData(), &to); err != nil {
		_ = c.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	conn, err := net.Dial("tcp", net.JoinHostPort(to.Host, strconv.FormatUint(uint64(to.Port), 10)))
	if err != nil {
		_ = c.Reject(ssh.ConnectionFailed, "Connection refused")
		return
	}
	defer func() { _ = conn.Close() }()
	ch, requests, err := c.Accept()
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	go func() {
		_, _ = io.Copy(conn, ch)
		_ = conn.Close()
	}()
	_, _ = io.Copy(ch, conn)
	_ = ch.Close()
}

func run(c ssh.NewChannel, session Session) {
	ch, requests, err := c.Accept()
	if err != nil {
		return
	}
	started := false
	for r := range requests {
		var command struct{ Line string }
		starts := !started && (r.Type == "shell" || r.Type == "exec" && ssh.Unmarshal(r.Payload, &command) == nil)
		if !started && r.Type == "subsystem" && ssh.Unmarshal(r.Payload, &command) == nil {
			starts, command.Line = true, Subsystem+command.Line
		}
		_ = r.Reply(starts || r.Type == "pty-req", nil)
		if !starts {
			continue
		}
		started = true
		go func() {
			code := session(command.Line, ch, ch)
			_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{code}))
			_ = ch.Close()
		}()
	}
}
