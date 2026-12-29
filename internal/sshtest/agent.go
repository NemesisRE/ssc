package sshtest

import (
	"net"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Agent starts an agent on a socket that holds the keys, in the order of the names.
func Agent(t testing.TB, socket string, keys map[string][]byte, names ...string) {
	t.Helper()
	ring := agent.NewKeyring()
	for _, name := range names {
		key, err := ssh.ParseRawPrivateKey(keys[name])
		if err == nil {
			err = ring.Add(agent.AddedKey{PrivateKey: key, Comment: name})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	l, err := net.Listen("unix", socket)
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
				defer func() { _ = conn.Close() }()
				_ = agent.ServeAgent(ring, conn)
			}()
		}
	}()
}
