package tui

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestWebScheme(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	plain, secure := httptest.NewServer(ok), httptest.NewTLSServer(ok)
	defer plain.Close()
	defer secure.Close()
	for want, s := range map[string]*httptest.Server{"http": plain, "https": secure} {
		if got, err := webScheme(context.Background(), s.Listener.Addr().String(), "web01.example.com:443"); got != want || err != nil {
			t.Errorf("%q instead of %q, %v", got, want, err)
		}
	}
	// A database says something of its own, or nothing at all.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("J\x00\x00\x00\x0a8.0.36"))
			_ = conn.Close()
		}
	}()
	if got, err := webScheme(context.Background(), l.Addr().String(), "db01:3306"); err == nil || !strings.Contains(err.Error(), "db01:3306") {
		t.Errorf("%q, %v", got, err)
	}
	_ = l.Close()
	if _, err := webScheme(context.Background(), l.Addr().String(), "db01:3306"); err == nil {
		t.Error("nobody is there")
	}
}

func TestLocalAddress(t *testing.T) {
	for listen, want := range map[string]string{
		"8080": "localhost:8080", "*:8080": "localhost:8080", "0.0.0.0:80": "localhost:80", "[::]:80": "localhost:80",
		"127.0.0.2:80": "127.0.0.2:80", "[::1]:80": "[::1]:80", "/run/x.sock": "", "/run/a:b": "", "0": "", "x": "",
	} {
		if got := localAddress(listen); got != want {
			t.Errorf("%q: %q instead of %q", listen, got, want)
		}
	}
}

func TestBrowserCommand(t *testing.T) {
	for _, c := range []struct{ system, env, programs, want string }{
		{"linux", "", "xdg-open", ""},
		{"linux", "DISPLAY", "xdg-open", "xdg-open"},
		{"linux", "WAYLAND_DISPLAY", "xdg-open", "xdg-open"},
		{"linux", "DISPLAY SSH_CONNECTION", "xdg-open", ""},
		{"linux", "DISPLAY WSL_DISTRO_NAME", "xdg-open wslview", "wslview"},
		{"linux", "DISPLAY WSL_DISTRO_NAME", "xdg-open", "xdg-open"},
		{"darwin", "", "open", "open"},
		{"darwin", "SSH_TTY", "open", ""},
		{"windows", "", "rundll32", "rundll32 url.dll,FileProtocolHandler"},
	} {
		has := func(list, what string) bool { return slices.Contains(strings.Fields(list), what) }
		env := func(name string) string { return map[bool]string{true: "set"}[has(c.env, name)] }
		find := func(program string) (string, error) {
			if has(c.programs, program) {
				return program, nil
			}
			return "", errors.New("missing")
		}
		if got := strings.Join(browserCommand(c.system, env, find), " "); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}

func TestOpenBrowser(t *testing.T) {
	web := httptest.NewServer(http.NotFoundHandler())
	defer web.Close()
	address := web.Listener.Addr().String()
	m := start(t, 130, 30)
	var opened []string
	var fails error
	m.showURL = func(_ context.Context, u string) error { opened = append(opened, u); return fails }
	press(m, "3")
	i, ok := m.selected()
	if !ok {
		t.Fatal("no tunnel")
	}
	at := m.tunnels()[i]
	name := m.survey.Hosts[at].Name
	set := func(list ...sshconfig.Forward) { m.survey.Settings[at].Forwards = list }
	offered := func() bool {
		return slices.ContainsFunc(m.actions(), func(a action) bool { return a.name == "O" })
	}

	set(sshconfig.Forward{Kind: sshconfig.DynamicForward, Listen: "1080"}, sshconfig.Forward{Kind: sshconfig.RemoteForward, Listen: "80", Target: "a:1"})
	if settle(m, press(m, "O")); offered() || len(opened) > 0 || !strings.Contains(m.status, "-L") {
		t.Errorf("a proxy is no web page, status %q", m.status)
	}
	forward := sshconfig.Forward{Kind: sshconfig.LocalForward, Listen: address, Target: "localhost:80"}
	set(forward)
	if settle(m, press(m, "O")); !offered() || len(opened) > 0 || !strings.Contains(m.status, "not running") {
		t.Errorf("not running, status %q", m.status)
	}
	m.open.tunnels = map[string]bool{name: true}
	settle(m, press(m, "O"))
	if !slices.Equal(opened, []string{"http://" + address + "/"}) {
		t.Errorf("opened %q, status %q", opened, m.status)
	}
	m.open.tunnels = map[string]bool{name: true}
	set(forward, sshconfig.Forward{Kind: sshconfig.LocalForward, Listen: "1", Target: "db01:3306"})
	settle(m, press(m, "O"))
	if m.menu == nil {
		t.Fatal("which one?")
	}
	fails = errNoBrowser
	if settle(m, press(m, "enter")); len(opened) != 2 || !strings.Contains(m.status, "http://"+address) {
		t.Errorf("opened %q, status %q", opened, m.status)
	}
}

func TestShowURL(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only there it is a program from the PATH")
	}
	dir := t.TempDir()
	for _, name := range []string{"SSH_CONNECTION", "SSH_TTY", "WSL_DISTRO_NAME"} {
		t.Setenv(name, "")
	}
	t.Setenv("DISPLAY", ":0")
	t.Setenv("PATH", dir)
	if err := showURL(context.Background(), "http://localhost:1/"); !errors.Is(err, errNoBrowser) {
		t.Error(err)
	}
	script := "#!/bin/sh\necho \"$*\" > '" + dir + "/said'\nexit 3\n"
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte(script), 0o700); err != nil { //nolint:gosec // has to run
		t.Fatal(err)
	}
	if err := showURL(context.Background(), "http://localhost:1/"); err == nil {
		t.Error("the browser did not start")
	}
	if said, _ := os.ReadFile(filepath.Join(dir, "said")); string(said) != "http://localhost:1/\n" {
		t.Errorf("got %q", said)
	}
}
