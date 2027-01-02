package sshtest

import (
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
)

// Freezable leads to a local port. After freeze, nothing comes through the connections that are
// open by then, and nobody closes them, as if the computer had changed its network. New ones work.
func Freezable(t *testing.T, to int) (port int, freeze func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	var mu sync.Mutex
	var open []*atomic.Bool
	pass := func(to, from net.Conn, frozen *atomic.Bool) {
		defer func() { _ = to.Close() }()
		buf := make([]byte, 32<<10)
		for {
			n, err := from.Read(buf)
			if err != nil {
				return
			}
			if !frozen.Load() {
				_, _ = to.Write(buf[:n])
			}
		}
	}
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", to)) //nolint:noctx // ends with the test
			if err != nil {
				_ = client.Close()
				continue
			}
			frozen := new(atomic.Bool)
			mu.Lock()
			open = append(open, frozen)
			mu.Unlock()
			go pass(server, client, frozen)
			go pass(client, server, frozen)
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, func() { //nolint:forcetypeassert // tcp
		mu.Lock()
		defer mu.Unlock()
		for _, frozen := range open {
			frozen.Store(true)
		}
	}
}
