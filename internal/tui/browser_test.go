package tui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/desktop"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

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
	fails = desktop.ErrNoBrowser
	if settle(m, press(m, "enter")); len(opened) != 2 || !strings.Contains(m.status, "http://"+address) {
		t.Errorf("opened %q, status %q", opened, m.status)
	}
}
