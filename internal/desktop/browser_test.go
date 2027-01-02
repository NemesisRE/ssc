package desktop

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
)

func TestWebScheme(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	plain, secure := httptest.NewServer(ok), httptest.NewTLSServer(ok)
	defer plain.Close()
	defer secure.Close()
	for want, s := range map[string]*httptest.Server{"http": plain, "https": secure} {
		for _, target := range []string{"web01.example.com:443", "192.0.2.1:443", ""} {
			if got, err := WebScheme(context.Background(), s.Listener.Addr().String(), target); got != want || err != nil {
				t.Errorf("%q: %q instead of %q, %v", target, got, want, err)
			}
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
	if got, err := WebScheme(context.Background(), l.Addr().String(), "db01:3306"); err == nil || !strings.Contains(err.Error(), "db01:3306") {
		t.Errorf("%q, %v", got, err)
	}
	_ = l.Close()
	if _, err := WebScheme(context.Background(), l.Addr().String(), "db01:3306"); err == nil {
		t.Error("nobody is there")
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
	if err := Open(context.Background(), "http://localhost:1/"); !errors.Is(err, ErrNoBrowser) {
		t.Error(err)
	}
	script := "#!/bin/sh\necho \"$*\" > '" + dir + "/said'\nexit 3\n"
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Open(context.Background(), "http://localhost:1/"); err == nil {
		t.Error("the browser did not start")
	}
	if said, _ := os.ReadFile(filepath.Join(dir, "said")); string(said) != "http://localhost:1/\n" {
		t.Errorf("got %q", said)
	}
}
