package edit

import (
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestCommentsBehindOptionsStay(t *testing.T) {
	const before = `Host web01 # the old one
  HostName 192.0.2.7	# rack 3
  User root # until 2030; ask ops
  Compression yes # slow line
  LogLevel ERROR # too much noise
  SendEnv LANG # goes
  LocalForward 8080 localhost:80 # the shop
  ProxyCommand nc %h %p # no comment
`
	e, file := setup(t)
	put(t, file, before)
	e = editor(t, e.Path)
	h, _ := e.host(t, "web01")
	b := e.Blocks(h)[0]
	v, err := e.Read(ctx, b)
	if want := "Compression yes; LogLevel ERROR; SendEnv LANG; LocalForward 8080 localhost:80; ProxyCommand nc %h %p # no comment"; err != nil || v.More != want {
		t.Fatalf("read %q, %v", v.More, err)
	}
	v.Name, v.User, v.Address = "web02", "admin", "192.0.2.8"
	v.More = "Compression no; LogLevel INFO; LocalForward 8080 localhost:80; ProxyCommand nc -4 %h %p"
	p, err := e.EditHost(ctx, h, b, v)
	e, _ = e.must(t, p, err)
	want := strings.NewReplacer("web01", "web02", "192.0.2.7", "192.0.2.8", "root", "admin", "yes", "no", "ERROR", "INFO",
		"  SendEnv LANG # goes\n", "", "nc %h %p # no comment", "nc -4 %h %p").Replace(before)
	if got := get(t, file); got != want {
		t.Errorf("got\n%s", got)
	}

	// The same for several hosts and for a tunnel.
	p, _, err = e.EditHosts(ctx, e.hosts(t, "web02"), []Setting{{"User", "me"}, {MoreKey, "LogLevel QUIET # new; LocalForward 8080 localhost:80; ProxyCommand nc -4 %h %p"}})
	e, _ = e.must(t, p, err)
	h, _ = e.host(t, "web02")
	b = e.Blocks(h)[0]
	old := Tunnel{Kind: sshconfig.LocalForward, Listen: "8080", Target: "localhost:80"}
	next := old
	next.Listen = "8081"
	p, err = e.EditTunnel(ctx, h, b, old, &next)
	e.must(t, p, err)
	want = strings.NewReplacer("admin", "me", "INFO # too much noise", "QUIET # new", "8080", "8081").Replace(want)
	if got := get(t, file); got != want {
		t.Errorf("got\n%s", got)
	}
}
