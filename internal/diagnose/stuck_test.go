package diagnose

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/reach"
)

// gone lets a connection through until it is frozen, as if the computer had changed its network.
func gone(t *testing.T, to int) (port int, frozen *atomic.Bool) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	frozen = new(atomic.Bool)
	pass := func(to, from net.Conn) {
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
				return
			}
			go pass(server, client)
			go pass(client, server)
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, frozen //nolint:forcetypeassert // tcp
}

// ssh does not notice that a shared connection is dead, and everything through it would hang.
func TestDeadJumpHost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ssh cannot share connections there")
	}
	gate, target := serve(t, false, nil, true), serve(t, false, nil, true)
	dir, err := os.MkdirTemp("/tmp", "ssc") // short, for the socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	w := gate.behind(t, fmt.Sprintf("127.0.0.1:%d", target.port), true)
	port, frozen := gone(t, gate.port)
	config, err := os.ReadFile(gate.config)
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "s")
	write(t, gate.config, strings.Replace(string(config), fmt.Sprintf("Port %d\n  User me", gate.port), fmt.Sprintf("Port %d\n  ControlPath %s\n  User me", port, socket), 1))
	gate.port = port
	gate.trust(t, gate.host.PublicKey())

	ssh := w.Checker.SSH
	master := exec.CommandContext(t.Context(), ssh.Program(), ssh.Args("web", "-M", "-N")...)
	master.Stderr = io.Discard
	if err := master.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Process.Kill(); _ = master.Wait() })
	for range 100 {
		if _, err = os.Stat(socket); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal("ssh has not connected")
	}

	w.Jump.Shared, w.Jump.Open, w.Jump.Ask = true, true, true
	r := New(w)
	follow(t, r)
	if got := states(r); got != "ggggno" {
		t.Fatalf("%s: %+v", got, r.Steps)
	}

	frozen.Store(true)
	w.Checker.Timeout = time.Second
	start := time.Now()
	if got := w.Checker.Check(t.Context(), w.Settings); got.State != reach.Unknown || !errors.Is(got.Err, reach.ErrJumpSilent) {
		t.Errorf("%+v", got)
	}
	r = New(w)
	follow(t, r)
	if got := states(r); got != "gboooo" || !strings.Contains(r.Steps[jump].Text, "no longer answers") {
		t.Errorf("%s: %+v", got, r.Steps)
	}
	w.Jump.Ask = false // found out only by the next step
	r = New(w)
	follow(t, r)
	if got := states(r); got != "gboooo" || !strings.Contains(r.Steps[jump].Text, "no longer answers") {
		t.Errorf("%s: %+v", got, r.Steps)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("that took %v", took)
	}
}
