package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/xdg"
)

// offline is a setting for tests with hosts that do not exist.
const offline = "check_reachability: false\n"

// ask returns what the plain ssh says about a host, without ssc.
func ask(t *testing.T, config, host string) string {
	t.Helper()
	out, err := exec.Command("ssh", "-F", config, "-G", "--", host).CombinedOutput()
	if err != nil {
		t.Fatalf("ssh -G %s: %v\n%s", host, err, out)
	}
	return "\n" + strings.ReplaceAll(string(out), "\r\n", "\n")
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := xdg.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestFromNothing starts without an SSH config and does everything that a new user
// does. After each step, the plain ssh has to know about it.
func TestFromNothing(t *testing.T) {
	dir := shortDir(t)
	config := filepath.Join(dir, "config")
	hosts := filepath.Join(dir, "config.d", "00-ssc-hosts.conf")
	says := func(host string, wants ...string) {
		t.Helper()
		got := ask(t, config, host)
		for _, want := range wants {
			if !strings.Contains(got, "\n"+want+"\n") {
				key, _, _ := strings.Cut(want, " ")
				_, found, _ := strings.Cut(got, "\n"+key+" ")
				found, _, _ = strings.Cut(found, "\n")
				t.Errorf("ssh -G %s says %s %q instead of %q", host, key, found, want)
			}
		}
	}

	term := openSSC(t, dir, config, offline)
	term.sees("No SSH config found")
	term.send(down, enter)
	term.sees("config created")

	term.send("2n")
	term.sees("New jump host")
	term.send("gate.example.org", tab, tab, tab, "me", tab, tab, tab, "*.example.com")
	term.sees("zz-ssc-patterns.conf")
	term.send(ctrlS)
	term.sees("gate created", "disconnected")
	says("db07.example.com", "proxyjump gate")

	term.send("1n")
	term.sees("New host")
	term.send("web01.example.com")
	term.sees("Host web01 web01.example.com")
	term.send(ctrlS)
	term.sees("web01 created, also usable without ssc: ssh web01")
	says("web01", "hostname web01.example.com", "proxyjump gate")
	says("web01.example.com", "proxyjump gate")

	term.send("e")
	term.sees("Edit web01")
	term.send(tab, tab, tab, tab, ctrlU, "admin")
	term.sees("User admin")
	term.send(ctrlS)
	term.sees("web01 saved", "backup in")
	says("web01", "user admin", "proxyjump gate")
	if list, _ := filepath.Glob(filepath.Join(dir, "config.backup", "*hosts.conf.*")); len(list) != 2 { // the first one is empty
		t.Errorf("backups %q", list)
	}
	term.send("B")
	term.sees("Backups, from before each change", filepath.FromSlash("config.d/00-ssc-hosts.conf"))
	term.send(enter)
	term.sees("Restore the state from before", "│  User admin")
	term.send("\x1b[B" + enter)
	term.sees("Restored: " + filepath.FromSlash("config.d/00-ssc-hosts.conf"))
	says("web01", "proxyjump gate")
	if text, err := os.ReadFile(hosts); err != nil || strings.Contains(string(text), "User admin") {
		t.Errorf("%v\n%s", err, text)
	}

	service := freePort(t)
	term.send("T")
	term.sees("Open a service of the target here (-L)")
	term.send(enter)
	term.sees("Port on your computer")
	term.send(fmt.Sprint(service), tab, "localhost:80", ctrlS)
	term.sees("saved, Enter starts it", "stopped")
	says(fmt.Sprintf("web01-%d", service), fmt.Sprintf("localforward %d [localhost]:80", service), "proxyjump gate")

	// What only belongs to ssc: tags, filter, sorting, language.
	term.send("1t")
	term.sees("No tags yet")
	term.send("n")
	term.sees("Tag for web01:")
	term.send("ENV::prod", enter)
	term.sees("Tags of web01", "▌ ENV::prod")
	term.esc()
	term.send("f")
	term.sees("Filter", "prod (1)")
	term.pick("prod (1)")
	term.sees("■ prod (1)", "1 of 2")
	term.esc()
	term.send(",")
	term.sees("Settings")
	term.send("\x1b[Z", enter) // Shift+Tab wraps to Language, Enter opens dropdown
	term.sees("Deutsch")
	term.send(up, enter)
	term.sees("Einstellungen", "Deutsch")
	term.esc()
	term.sees("1 von 2")
	term.send("qq")
	term.exits()
	if got := read(t, filepath.Join(dir, "settings", "ssc", "config.yaml")); !strings.Contains(got, "language: de") {
		t.Errorf("settings:\n%s", got)
	}

	term = openSSC(t, dir, config, offline)
	term.sees("2 von 2", "prod") // the tag is there, the filter is gone
	term.send(down)
	term.sees("▌  · web01")
	term.send("D")
	term.sees("web01 wirklich löschen?")
	term.send(down, enter)
	term.sees("web01 gelöscht", "2 von 2")
	term.send("qq")
	term.exits()
	if got := read(t, hosts); strings.Contains(got, "web01") {
		t.Errorf("still there:\n%s", got)
	}
	says("web01", "hostname web01")
	says("web01.example.com", "proxyjump gate")
}

// TestMouse does with the mouse what the other tests do with the keyboard.
func TestMouse(t *testing.T) {
	dir := shortDir(t)
	config := filepath.Join(dir, "config")
	writeFile(t, config, "Host gate\n  HostName 192.0.2.1\nHost web01 web01.example.com\n  HostName web01.example.com\n  ProxyJump gate\n")
	term := openSSC(t, dir, config, offline)
	term.sees("2 of 2", "▌  · gate")
	term.click("web01.example.com")
	term.sees("▌  · web01", "gate → target")
	term.click("NAME") // turns the order
	term.sees("NAME ▼")
	term.click("Jump hosts")
	term.sees("STATE", "HOSTS", "Host key")
	term.click("edit")
	term.sees("Edit gate")
	term.click("cancel")
	term.sees("STATE")
	term.click("Tunnels") // the jump hosts have too many keys to show this one
	term.sees("KIND")
	term.click("quit")
	term.click("q again quits ssc.")
	term.exits()
}

// TestFixProblems lets ssc correct what it complains about.
func TestFixProblems(t *testing.T) {
	dir := shortDir(t)
	config := filepath.Join(dir, "config")
	if err := os.Mkdir(filepath.Join(dir, "config.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, config, "Include \""+filepath.ToSlash(dir)+"/config.d/*\"\n")
	work := filepath.Join(dir, "config.d", "10-work.conf")
	writeFile(t, work, `# keep me
Host gate
  HostName 192.0.2.1
Host web01 web01.example.com
  HostName web01.example.com
Host db[1-2].example.com
  User dba
Host *.example.com
  ProxyJump gate
`)
	term := openSSC(t, dir, config, offline)
	term.sees("0 Messages ✗1 !1")
	term.send("0", "c")
	term.sees("Replace db[1-2].example.com by")
	term.pick("Hosts: db1.example.com db2.example.com")
	term.sees("Host db1.example.com db2.example.com")
	term.pick("Save")
	term.sees("db1.example.com db2.example.com saved", "0 Messages !1")
	if got := ask(t, config, "db2.example.com"); !strings.Contains(got, "\nuser dba\n") {
		t.Errorf("the pattern still does not match:%s", got)
	}
	if got := read(t, work); !strings.HasPrefix(got, "# keep me\n") {
		t.Errorf("the comment is gone:\n%s", got)
	}

	term.send("c")
	term.sees("Treat short names like full names", "web01: ProxyJump gate")
	term.pick("Create ")
	term.sees("0 Messages (0)")
	term.send("qq")
	term.exits()
	if got := ask(t, config, "web01"); !strings.Contains(got, "\nproxyjump gate\n") {
		t.Errorf("the short name has no jump host:%s", got)
	}
}

// TestImportAndExport takes hosts from an Ansible inventory and writes them to a
// file for others.
func TestImportAndExport(t *testing.T) {
	dir := shortDir(t)
	ssh := filepath.Join(dir, "ssh")
	if err := os.MkdirAll(filepath.Join(ssh, "config.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(ssh, "config")
	writeFile(t, config, "Include \""+filepath.ToSlash(ssh)+"/config.d/*\"\nHost gate\n  HostName gate.example.com\nHost *.example.org\n  ProxyJump gate\n")
	inventory := filepath.Join(dir, "inventory")
	writeFile(t, inventory, "[web]\nweb01.example.org\nweb02.example.org ansible_port=2222\n")
	term := openSSC(t, dir, config, offline)
	term.sees("1 of 1")
	term.send("Ii")
	term.sees("Ansible inventory, a file or a folder:")
	term.send(ctrlU, inventory, enter)
	term.sees("· □ web01.example.org", "· □ web02.example.org") // not checked
	term.send("a")
	term.sees("■ web01.example.org", "■ web02.example.org")
	term.send(enter)
	term.sees("Create ", "did not answer", "Host web02 web02.example.org")
	term.pick("Create")
	term.sees("hosts created")
	if got := ask(t, config, "web02.example.org"); !strings.Contains(got, "\nport 2222\n") || !strings.Contains(got, "\nproxyjump gate\n") {
		t.Errorf("web02:%s", got)
	}

	list := filepath.Join(dir, "team.yaml")
	term.send("X")
	term.sees("entries can go to a file", "· □ web01.example.org")
	term.send("a", enter)
	term.sees("+ web02.example.org: Port 2222, ProxyJump gate")
	term.pick("Choose the file")
	term.sees("Write to this file:")
	term.send(ctrlU, list, enter)
	term.sees("entries written to")
	term.send("qq")
	term.exits()
	if out, err := exec.Command(program(t), "check-list", "--strict", list).CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, out)
	}
	if got := read(t, list); !strings.Contains(got, "  - name: gate\n    address: gate.example.com\n") || !strings.Contains(got, "  - name: web02.example.org\n    port: 2222\n    jump: gate\n") {
		t.Errorf("list:\n%s", got)
	}
}
