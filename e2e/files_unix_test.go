//go:build !windows

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"testing"
)

// TestFiles copies files to hosts behind a jump host that is not connected yet, and back.
func TestFiles(t *testing.T) {
	dir := shortDir(t)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	server := ""
	for _, path := range []string{"/usr/lib/openssh/sftp-server", "/usr/libexec/sftp-server", "/usr/libexec/openssh/sftp-server", "/usr/lib/ssh/sftp-server"} {
		if _, err := os.Stat(path); err == nil {
			server = path
		}
	}
	if server == "" {
		t.Skip("needs sftp-server")
	}
	key := keygen(t, dir, "id", "")
	web := sshd(t, dir, "web", key+".pub", "Subsystem sftp "+server)
	gate := sshd(t, dir, "gate", key+".pub")
	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host gate
  Port %d
  ControlPath %s
Host web01 web02
  Port %d
  ProxyJump gate
Host *
  HostName 127.0.0.1
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  UserKnownHostsFile %s
`, gate, filepath.Join(dir, "cm-%C"), web, me.Username, key, filepath.Join(dir, "known_hosts")))
	for _, args := range [][]string{{"-J", "none", "web01"}, {"-o", "ControlPath=none", "gate"}} { // ssc never trusts a host key by itself
		args = append(append([]string{"-F", config, "-o", "StrictHostKeyChecking=accept-new"}, args...), "true")
		if out, err := exec.Command("ssh", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	t.Cleanup(func() { _ = exec.Command("ssh", "-F", config, "-O", "exit", "gate").Run() })

	site, srv := filepath.Join(dir, "site"), filepath.Join(dir, "srv")
	for _, d := range []string{site, srv} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(site, "index.html"), "hello")
	writeFile(t, filepath.Join(srv, "app.log"), "a line")

	term := openSSC(t, dir, config, offline)
	term.sees("NAME", "web02")
	term.send("sweb", enter)
	term.send("a", "z")
	term.sees("A jump host is not connected yet", "Not connected to gate")
	term.pick("Connect gate and go on")
	term.sees("From: this computer", "To: 2 hosts", "shown: web01")
	term.send("s"+site, enter)
	term.sees("index.html")
	term.send("\t")
	term.send("s"+srv, enter)
	term.sees("app.log")

	term.send("\t")
	term.sees("From: this computer")
	term.send("G", enter) // on a file, it does nothing
	term.send("z")
	term.sees("Copy to 2 hosts?", "Overwritten files", "None", "scp -rp")
	term.pick("Copy")
	term.sees("Copying: 2 ok, 0 not", "copied", "1 file, 5 B")
	if data, err := os.ReadFile(filepath.Join(srv, "index.html")); err != nil || string(data) != "hello" {
		t.Errorf("uploaded %q, %v", data, err)
	}
	term.esc()
	term.sees("From: this computer")

	term.send("\t")
	term.sees("From: 2 hosts")
	term.send("g", "g")
	term.send(down, " ")
	term.sees("download (1)")
	term.send("z")
	term.sees("Copy from 2 hosts?", "with a folder for each host")
	term.pick("Copy")
	term.sees("Copying: 2 ok, 0 not")
	for _, host := range []string{"web01", "web02"} {
		if data, err := os.ReadFile(filepath.Join(site, host, "app.log")); err != nil || string(data) != "a line" {
			t.Errorf("downloaded from %s %q, %v", host, data, err)
		}
	}
	term.esc()
	term.esc()
	term.esc()
	term.sees("NAME", "ADDRESS")
	term.send("qq")
	term.exits()
}
