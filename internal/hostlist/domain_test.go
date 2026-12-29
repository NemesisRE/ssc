package hostlist

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func nobody(string) bool { return false }

func noMachine(string) (Host, bool) { return Host{}, false }

// config writes a config for ssh from files, in the order in which ssh reads them.
func config(t *testing.T, files ...string) string {
	t.Helper()
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("needs ssh")
	}
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte(strings.Join(files, "\nMatch all\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// resolve asks ssh for the settings of a name.
func resolve(t *testing.T, config, name string) map[string]string {
	t.Helper()
	out, err := exec.Command("ssh", "-G", "-F", config, "--", name).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", name, err, out)
	}
	set := map[string]string{}
	for line := range strings.Lines(strings.ReplaceAll(string(out), "\r", "")) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		set[key] = value
	}
	return set
}

func TestParseDomain(t *testing.T) {
	for text, want := range map[string]Domain{
		"example.com":             {Name: "example.com"},
		"*.example.com":           {Name: "example.com"},
		"root@example.com":        {Name: "example.com", User: "root"},
		"root@*.example.com:2222": {Name: "example.com", User: "root", Port: 2222},
		"example.com:22":          {Name: "example.com", Port: 22},
		`CORP\me@example.com`:     {Name: "example.com", User: `CORP\me`},
	} {
		got := ParseDomain(text)
		if got != want || !got.valid() {
			t.Errorf("%s: %+v", text, got)
		}
		if again := ParseDomain(got.String()); again != got {
			t.Errorf("%s: %q reads as %+v", text, got, again)
		}
	}
	for _, text := range []string{"", "@example.com", "example.com:", "example.com:0", "example.com:022", "example.com:65536", "example.com:x", "a b", "a\nProxyCommand", "ro ot@example.com", "%h@example.com", "example.com:22:23", "*", "*.*.com", "!example.com"} {
		if d := ParseDomain(text); d.valid() {
			t.Errorf("%q is valid: %+v", text, d)
		}
	}
}

// before is a config as people write it by hand, and shared the list that says the same.
const before = `Host ansible01 ansible01.mgmt.example.com
  Hostname ansible01.mgmt.example.com
  ForwardAgent yes
Host ops-ansible ops-ansible-prod-01 ops-ansible-prod-01.ops.example.com
  Hostname ops-ansible-prod-01.ops.example.com
Host *.customer.local
  ProxyJump ansible01.mgmt.example.com
Host mgmtotp01.mgmt.example.com mgmtotp02.mgmt.example.com
  User appadmin
  ProxyJump ops-ansible-prod-01.ops.example.com
Host *.local *.example.com *.customer1.example *.customer2.example !ops-ansible-prod-01.ops.example.com !ansible01.mgmt.example.com
  ProxyJump ops-ansible-prod-01.ops.example.com
Host *.example.net *.customer3.example
  User root
  ProxyJump ops-ansible-prod-01.ops.example.com
Host ops-vault-web
  HostName ops-vault-prod-01.ops.example.com
  ProxyJump ops-ansible-prod-01.ops.example.com
  LocalForward 8200 localhost:8200
`

const shared = `version: 1
jump_hosts:
  - name: ops-ansible-prod-01
    address: ops-ansible-prod-01.ops.example.com
    domains: [local, example.com, customer1.example, customer2.example, root@example.net, root@customer3.example]
  - name: ansible01
    address: ansible01.mgmt.example.com
    domains: [customer.local]
hosts:
  - {name: ops-ansible, address: ops-ansible-prod-01.ops.example.com, jump: none}
  - {name: mgmtotp01.mgmt.example.com, user: appadmin}
  - {name: mgmtotp02.mgmt.example.com, user: appadmin}
tunnels:
  - {name: ops-vault-web, host: ops-vault-prod-01.ops.example.com, local_port: 8200, target: "localhost:8200"}
`

// A list leads to the same connections as the config that it replaces.
func TestListInsteadOfConfig(t *testing.T) {
	l, wrong := Check([]byte(shared))
	if len(wrong) > 0 {
		t.Fatalf("the list has problems: %+v", wrong)
	}
	all := Combine([]Named{{Name: "infra", List: l}}, nobody)
	if len(all.Notes) > 0 {
		t.Fatalf("notes: %q", all.Notes)
	}
	early, late := all.RenderTunnels("infra", nobody, noMachine), all.Render("infra", nobody)
	old, now := config(t, before), config(t, early, late)

	same := func(oldName, newName string, differs ...string) {
		t.Helper()
		was, is := resolve(t, old, oldName), resolve(t, now, newName)
		for file, set := range map[string]map[string]string{old: was, now: is} {
			if hop := set["proxyjump"]; hop != "" { // only the machine counts, not its name
				set["proxyjump"] = resolve(t, file, hop)["hostname"]
			}
			delete(set, "host")
		}
		for key, value := range was {
			if is[key] != value && !slices.Contains(differs, key) {
				t.Errorf("%s: %s was %q and is %q\n%s\n%s", newName, key, value, is[key], early, late)
			}
		}
		for key, value := range is {
			if _, had := was[key]; !had && !slices.Contains(differs, key) {
				t.Errorf("%s: %s is new: %q", newName, key, value)
			}
		}
	}
	// ForwardAgent is for everybody to decide alone, so a list cannot set it.
	same("ansible01", "ansible01", "forwardagent")
	same("ansible01.mgmt.example.com", "ansible01.mgmt.example.com", "forwardagent")
	for _, name := range []string{
		"ops-ansible", "ops-ansible-prod-01", "ops-ansible-prod-01.ops.example.com",
		"db01.customer.local", "db01.local", "a.b.customer.local", "web01.example.com", "web01.ops.example.com",
		"x.customer1.example", "x.customer2.example", "x.customer3.example", "x.example.net",
		"mgmtotp01.mgmt.example.com", "mgmtotp02.mgmt.example.com", "elsewhere.example.org", "customer.local", "web01",
	} {
		same(name, name)
	}
	same("mgmtotp01.mgmt.example.com", "mgmtotp01") // a short name, which the old config did not have
	// The port is only open on this computer, on a connection of its own.
	same("ops-vault-web", "ops-vault-web", "localforward", "exitonforwardfailure")
	if got := resolve(t, now, "ops-vault-web"); got["localforward"] != "[localhost]:8200 [localhost]:8200" || got["exitonforwardfailure"] != "yes" {
		t.Errorf("tunnel: %q %q", got["localforward"], got["exitonforwardfailure"])
	}
}

// The most exact domain counts, however the lists and their entries are sorted.
func TestExactDomainWins(t *testing.T) {
	wide := Named{Name: "wide", List: parse(t, `version: 1
jump_hosts:
  - {name: gate, address: gate.example.com, domains: ["root@example.com:2222", a.b.example.com, other.example]}
hosts:
  - {name: early.example.com, user: deploy}
`)}
	exact := Named{Name: "exact", List: parse(t, `version: 1
jump_hosts:
  - {name: inner, address: inner.b.example.com, domains: [b.example.com]}
hosts:
  - {name: late.example.com, user: deploy}
  - {name: same.example.com, port: 2222}
  - {name: out.example.com, jump: none}
  - {name: ip.example.com, address: 192.0.2.9}
`)}
	for _, order := range [][]Named{{wide, exact}, {exact, wide}} {
		all := Combine(order, nobody)
		file := config(t, all.Render(order[0].Name, nobody), all.Render(order[1].Name, nobody))
		for name, want := range map[string][3]string{ // user, port, jump host
			"x.example.com":       {"root", "2222", "gate"},
			"x.b.example.com":     {"", "22", "inner"},
			"x.a.b.example.com":   {"", "22", "gate"},
			"x.other.example":     {"", "22", "gate"},
			"early.example.com":   {"deploy", "2222", "gate"},
			"late":                {"deploy", "2222", "gate"},
			"same.example.com":    {"root", "2222", "gate"},
			"out.example.com":     {"root", "2222", ""},
			"ip.example.com":      {"root", "2222", "gate"}, // its address is in no domain, but its name is
			"gate.example.com":    {"", "22", ""},
			"inner.b.example.com": {"", "22", ""},
		} {
			got := resolve(t, file, name)
			if want[0] == "" {
				want[0] = resolve(t, os.DevNull, name)["user"]
			}
			if (got["proxyjump"] != want[2]) || got["user"] != want[0] || got["port"] != want[1] {
				t.Errorf("%s first, %s: %s %s %s, want %v", order[0].Name, name, got["user"], got["port"], got["proxyjump"], want)
			}
		}
	}
}

func TestTunnels(t *testing.T) {
	one := Named{Name: "one", Ports: map[string]int{"db": 15432}, List: parse(t, `version: 1
jump_hosts:
  - {name: gate, address: gate.example.com, port: 2222, domains: [deploy@example.com]}
hosts:
  - {name: mon01.example.com, aliases: [mon], user: root}
  - {name: mine.example.org}
  - {name: dash.example.org}
tunnels:
  - {name: grafana, host: mon, local_port: 3000, target: "localhost:3000"}
  - {name: db, host: db01.example.com, local_port: 5432, target: "[2001:db8::1]:5432"}
  - {name: via-gate, host: gate, local_port: 8080, target: "web.internal:80"}
  - {name: own-host, host: mine.example.org, local_port: 8081, target: "localhost:80"}
  - {name: taken, host: mon, local_port: 8082, target: "localhost:80"}
  - {name: lost, host: nowhere.example.org, local_port: 8083, target: "localhost:80"}
  - {name: dash, host: mon, local_port: 8084, target: "localhost:80"}
`)}
	two := Named{Name: "two", List: parse(t, `version: 1
tunnels:
  - {name: grafana, host: mon, local_port: 3001, target: "localhost:3001"}
  - {name: mon, host: gate, local_port: 3002, target: "localhost:3002"}
  - {name: other, host: mon01.example.com, local_port: 3003, target: "localhost:3003"}
`)}
	own := func(n string) bool { return n == "mine.example.org" || n == "taken" }
	mine := func(string) (Host, bool) {
		return Host{Name: "mine.example.org", Address: "192.0.2.1", User: "me", Port: 2200, Jump: "a,b"}, true
	}
	all := Combine([]Named{one, two}, own)
	want := []string{
		"The tunnel lost is missing: no list has its host nowhere.example.org.",
		"The tunnel grafana is another one in two than in one, which wins.",
		"The tunnel mon is missing: a host has the same name.",
	}
	if !slices.Equal(all.Notes, want) {
		t.Errorf("notes: %q", all.Notes)
	}
	// The user shares connections and has patterns, which must not matter for the tunnel.
	patterns := "Host *\n  ControlMaster auto\n  ControlPath ~/.ssh/%C\n  GatewayPorts yes\nHost db01.example.com\n  User patterns-win\n"
	file := config(t, all.RenderTunnels("one", own, mine), all.RenderTunnels("two", own, mine), patterns, all.Render("one", own), all.Render("two", own))
	for name, want := range map[string][5]string{ // address, user, port, jump host, forward
		"grafana":  {"mon01.example.com", "root", "22", "gate", "[localhost]:3000 [localhost]:3000"},
		"db":       {"db01.example.com", "patterns-win", "22", "gate", "[localhost]:15432 [2001:db8::1]:5432"},
		"via-gate": {"gate.example.com", "", "2222", "", "[localhost]:8080 [web.internal]:80"},
		"own-host": {"192.0.2.1", "me", "2200", "a,b", "[localhost]:8081 [localhost]:80"},
		"other":    {"mon01.example.com", "root", "22", "gate", "[localhost]:3003 [localhost]:3003"},
	} {
		got := resolve(t, file, name)
		if want[1] == "" {
			want[1] = got["user"]
		}
		if now := [5]string{got["hostname"], got["user"], got["port"], got["proxyjump"], got["localforward"]}; now != want {
			t.Errorf("%s: %q, want %q", name, now, want)
		}
		if got["controlmaster"] != "false" || got["controlpath"] != "" && got["controlpath"] != "none" || got["exitonforwardfailure"] != "yes" {
			t.Errorf("%s shares a connection: %q %q", name, got["controlmaster"], got["controlpath"])
		}
	}
	for _, name := range []string{"taken", "lost"} {
		if got := resolve(t, file, name); got["localforward"] != "" {
			t.Errorf("%s has a forward: %s", name, got["localforward"])
		}
	}
	if got := resolve(t, file, "dash.example.org"); got["localforward"] != "" {
		t.Error("a host has the forward of a tunnel")
	}
}

// Nothing in a tunnel can bring options into the file for ssh, or open the port to
// other computers.
func TestTunnelValues(t *testing.T) {
	good := Tunnel{Name: "web", Host: "web01.example.com", LocalPort: 8080, Target: "localhost:80"}
	if wrong := good.Check(); len(wrong) > 0 {
		t.Fatal(wrong)
	}
	for _, target := range []string{
		"", "80", "localhost", "localhost:", "localhost:0", "localhost:080", "localhost:65536", ":80", "a b:80", "localhost:80 ",
		"localhost:80\n  ProxyCommand touch /tmp/x", "localhost:80\r", "localhost:80\n", "x\nProxyCommand y:80", "%h:80", "${HOME}:80", "$(id):80",
		`"localhost:80"`, "localhost:80#", "-x:80", "/run/app.sock", "/run/app.sock:80", "[fe80::1%eth0]:80", "::1:80", "[::1]80", "localhost:+80", "\u202elocalhost:80",
	} {
		v := good
		if v.Target = target; len(v.Check()) == 0 {
			t.Errorf("target %q is valid", target)
		}
	}
	for _, port := range []int{0, -1, 65536} {
		v := good
		if v.LocalPort = port; len(v.Check()) == 0 {
			t.Errorf("port %d is valid", port)
		}
	}
	for _, name := range []string{"", "-x", "a b", "*", "a\nHost *", "!x", "a,b"} {
		v := good
		if v.Name = name; len(v.Check()) == 0 {
			t.Errorf("name %q is valid", name)
		}
		v = good
		if v.Host = name; len(v.Check()) == 0 {
			t.Errorf("host %q is valid", name)
		}
	}
	all := Combine([]Named{{Name: "a", List: List{Hosts: []Host{{Name: good.Host}}, Tunnels: []Tunnel{good}}}}, nobody)
	if text := all.RenderTunnels("a", nobody, noMachine); !regexp.MustCompile(`(?m)^  LocalForward localhost:8080 localhost:80$`).MatchString(text) {
		t.Errorf("not only for this computer:\n%s", text)
	}

	proxy := good
	if proxy.Target = "SOCKS"; len(proxy.Check()) > 0 {
		t.Fatal(proxy.Check())
	}
	all.Tunnels[0] = proxy
	got := resolve(t, config(t, "Host *\n  GatewayPorts yes\n", all.RenderTunnels("a", nobody, noMachine)), "web")
	if got["dynamicforward"] != "[localhost]:8080" || got["localforward"] != "" || got["controlmaster"] != "false" {
		t.Errorf("SOCKS proxy: %q, %q, %q", got["dynamicforward"], got["localforward"], got["controlmaster"])
	}
}

func TestCheckTunnels(t *testing.T) {
	_, found := Check([]byte(`version: 1
jump_hosts:
  - {name: gate, address: gate.example.com, domains: [root@example.com]}
  - {name: other, address: other.example.com, domains: [example.com]}
hosts:
  - {name: web01.example.com, jump: none}
tunnels:
  - {name: one, host: web01.example.com, local_port: 3000, target: "localhost:3000"}
  - {name: one, host: gate, local_port: 3001, target: "localhost:3000"}
  - {name: two, host: far.example.org, local_port: 3000, target: "localhost:3000"}
  - name: three
    host: x.example.com
    local_port: 70000
    target: "localhost:80 -x"
`))
	var got []string
	for _, f := range found {
		got = append(got, f.Text)
	}
	want := []string{
		"other: the domain example.com already belongs to gate",
		"one is listed twice",
		"two: the list has no host far.example.org, so the tunnel is missing for everybody without one of that name",
		"two has the same local port as one, so only one of them can run at a time",
		"three: local_port \"70000\" is not valid",
		"three: target \"localhost:80 -x\" is not valid",
	}
	if !slices.Equal(got, want) {
		t.Errorf("found %q", got)
	}
	if at := found[len(found)-1].Line; at != 14 {
		t.Errorf("line %d", at)
	}
	if _, found := Check([]byte("version: 1\ntunnels: [{name: a, host: far.example.org, local_port: 1, target: 'x:1'}]\n"), List{Hosts: []Host{{Name: "far.example.org"}}}); len(found) > 0 {
		t.Errorf("another list has the host: %+v", found)
	}
}

// Changes keep the rest of the file, and tunnels follow their host.
func TestChangeTunnels(t *testing.T) {
	const text = `version: 1
jump_hosts:
  - {name: gate, address: gate.example.com}
hosts:
  - name: mon01.example.com # the big one
    aliases: [mon]
    jump: gate
tunnels:
  # dashboards
  - name: grafana
    host: mon01.example.com
    local_port: 3000 # the usual one
    target: localhost:3000
`
	l := parse(t, text)
	apply := func(e Edit) string {
		t.Helper()
		out, err := e.Apply([]byte(text))
		if err != nil {
			t.Fatalf("%s: %v", e.Title(), err)
		}
		return string(out)
	}
	old := l.Tunnels[0]
	now := old
	now.LocalPort = 3001
	if got := apply(TunnelChange{Old: &old, New: &now}); got != strings.Replace(text, "local_port: 3000", "local_port: 3001", 1) {
		t.Errorf("changed:\n%s", got)
	}
	if got := apply(TunnelChange{Old: &old}); strings.Contains(got, "grafana") || strings.Contains(got, "tunnels:") {
		t.Errorf("deleted:\n%s", got)
	}
	added := Tunnel{Name: "db", Host: "gate", LocalPort: 5432, Target: "db:5432"}
	if got := parse(t, apply(TunnelChange{New: &added})); len(got.Tunnels) != 2 || got.Tunnels[1] != added {
		t.Errorf("added: %+v", got.Tunnels)
	}
	host := l.Hosts[0]
	host.Name = "mon02.example.com"
	if got := parse(t, apply(Change{Old: &l.Hosts[0], New: &host})); got.Tunnels[0].Host != "mon02.example.com" {
		t.Errorf("the tunnel stays with the old name: %+v", got.Tunnels)
	}
	if _, err := (Change{Old: &l.Hosts[0]}).Apply([]byte(text)); err == nil || err.Error() != "The tunnel grafana still needs mon01.example.com." {
		t.Errorf("deleted under a tunnel: %v", err)
	}
	if _, err := (TunnelChange{Old: &now}).Apply([]byte(text)); err == nil {
		t.Error("somebody else's change is lost")
	}
	add := Additions{Hosts: []Host{{Name: "db01.example.com"}}, Tunnels: []Tunnel{{Name: "db", Host: "db01.example.com", LocalPort: 5432, Target: "localhost:5432"}}}
	if got := parse(t, apply(add)); len(got.Hosts) != 2 || len(got.Tunnels) != 2 || add.Title() != "Add tunnel db" {
		t.Errorf("added: %+v", got)
	}
	change := parse(t, apply(add)).Diff(l)
	if !slices.Equal(change.Tunnels, []string{"+ db: local port 5432 to localhost:5432 through db01.example.com"}) || len(change.Hosts) != 1 {
		t.Errorf("preview: %q", change)
	}
}
