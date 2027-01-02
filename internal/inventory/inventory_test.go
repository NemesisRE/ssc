package inventory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func show(hosts []Host) string {
	var out []string
	for _, h := range hosts {
		out = append(out, strings.Join([]string{h.Name, h.Address, h.Port}, "|"))
	}
	return strings.Join(out, " ")
}

func TestKnownHosts(t *testing.T) {
	got := KnownHosts([]byte(`# comment
web01.example.com,192.0.2.1 ssh-ed25519 AAAA
web01.example.com ecdsa-sha2-nistp256 BBBB
[git.example.com]:2222,[192.0.2.2]:2222 ssh-ed25519 AAAA
|1|abc=|def= ssh-ed25519 AAAA
@cert-authority *.example.com ssh-ed25519 AAAA
*.example.net,!a.example.net ssh-ed25519 AAAA
db01,db01.example.com ssh-ed25519 AAAA
192.0.2.9 ssh-ed25519 AAAA
[2001:db8::1]:22 ssh-ed25519 AAAA
-oProxyCommand=x ssh-ed25519 AAAA
a;b ssh-ed25519 AAAA
`), "known_hosts")
	want := "|web01.example.com| |git.example.com|2222 db01|db01.example.com| |192.0.2.9| |2001:db8::1|"
	if show(got.Hosts) != want || got.Skipped != 1 {
		t.Errorf("got %s, %d skipped", show(got.Hosts), got.Skipped)
	}
}

func TestHostsFile(t *testing.T) {
	got := HostsFile([]byte("127.0.0.1 localhost\r\n::1 localhost ip6-localhost\r\n127.0.1.1 me.example.com me\r\n"+
		"255.255.255.255 broadcasthost\nff02::1 ip6-allnodes\n0.0.0.0 ads.example.com\n"+
		"192.0.2.1 web01 web01.example.com # the web server\n192.0.2.2 nas\n"), "hosts")
	if want := "web01|web01.example.com| nas|192.0.2.2|"; show(got.Hosts) != want {
		t.Errorf("got %s", show(got.Hosts))
	}
}

func ansible(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAnsible(t *testing.T) {
	const want = "|web01.example.com| |web02.example.com| db01|db01.example.com|2222 old|192.0.2.7|"
	for name, text := range map[string]string{
		"hosts": `# INI
[web]
web[01:02].example.com ansible_user=deploy  # comment
[db]
db01 ansible_host="db01.example.com" ansible_port=2222
old:22 ansible_host=192.0.2.7
localhost ansible_connection=local
here ansible_connection=local
[all:vars]
ansible_user=ansible
[site:children]
web
`,
		"hosts.yml": `all:
  vars: {ansible_user: ansible}
  children:
    web:
      hosts:
        web[01:02].example.com:
    db:
      hosts:
        db01:
          ansible_host: db01.example.com
          ansible_port: 2222
          ansible_password: !vault |
            $ANSIBLE_VAULT;1.1;AES256
            6162
        old: {ansible_host: 192.0.2.7}
    again:
      hosts:
        web01.example.com:
`,
		"list.json": `{"_meta": {"hostvars": {"db01": {"ansible_host": "db01.example.com", "ansible_port": 2222}, "old": {"ansible_host": "192.0.2.7"}}},
 "all": {"children": ["ungrouped", "web"]},
 "web": {"hosts": ["web01.example.com", "web02.example.com"]}}`,
	} {
		got, err := Ansible(ansible(t, name, text))
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		g, w := strings.Split(show(got.Hosts), " "), strings.Split(want, " ")
		for _, h := range w {
			if !strings.Contains(" "+strings.Join(g, " ")+" ", " "+h+" ") {
				t.Errorf("%s: %s is missing in %q", name, h, g)
			}
		}
		if len(g) != len(w) {
			t.Errorf("%s: got %q", name, g)
		}
	}
}

func TestAnsibleFolder(t *testing.T) {
	path := ansible(t, "10-web", "web01.example.com\n")
	dir := filepath.Dir(path)
	for name, text := range map[string]string{"20-db.yml": "db:\n  hosts:\n    db01.example.com:\n", "README.md": "not a host\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "group_vars"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := Ansible(dir); err != nil || show(got.Hosts) != "|web01.example.com| |db01.example.com|" {
		t.Errorf("got %s, %v", show(got.Hosts), err)
	}
}

func TestAnsibleRefuses(t *testing.T) {
	for _, text := range []string{"", "#!/bin/sh\necho", "$ANSIBLE_VAULT;1.1;AES256\n61", "{\"a\": ", "- a\n- b\n"} {
		name := "inventory"
		if strings.HasPrefix(text, "-") {
			name = "inventory.yml"
		}
		if got, err := Ansible(ansible(t, name, text)); err == nil {
			t.Errorf("%q gave %s", text, show(got.Hosts))
		}
	}
	if _, err := Ansible(filepath.Join(t.TempDir(), "none")); err == nil {
		t.Error("a missing file must be an error")
	}
}

func TestRange(t *testing.T) {
	for in, want := range map[string]string{
		"a": "a", "w[1:3]x": "w1x w2x w3x", "w[08:10]": "w08 w09 w10", "d-[a:c]": "d-a d-b d-c",
		"w[1:5:2]": "w1 w3 w5", "[a:b][1:2]": "a1 a2 b1 b2", "w[1:99999999]": "w[1:99999999]",
		"w[1:3:9223372036854775807]": "w1", "w[1:3:99999999999999999999]": "w1", "[a:c:99999999999]": "a", "w[1:3:0]": "w1 w2 w3",
		"w[9223372036854775806:9223372036854775807]": "w9223372036854775806 w9223372036854775807",
	} {
		if got := strings.Join(expandRange(in), " "); got != want {
			t.Errorf("%s = %s, want %s", in, got, want)
		}
	}
}

func FuzzAnsible(f *testing.F) {
	f.Add("a: &x\n  children:\n    b: *x\n", true)
	f.Add("[web]\nw[1:2] a='b c\n", false)
	f.Fuzz(func(_ *testing.T, text string, yaml bool) {
		c := newCollector()
		if yaml {
			_ = c.yaml([]byte(text))
		} else {
			_ = c.ini([]byte(text))
		}
		for _, h := range c.list("x").Hosts {
			if !usable(h.Address) {
				panic("not usable: " + h.Address)
			}
		}
	})
}
