//go:build !windows

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"syscall"
	"testing"
)

// sftpServer returns the program of this system and the name of the user.
func sftpServer(t *testing.T) (server, me string) {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/usr/lib/openssh/sftp-server", "/usr/libexec/sftp-server", "/usr/libexec/openssh/sftp-server", "/usr/lib/ssh/sftp-server"} {
		if _, err := os.Stat(path); err == nil {
			return path, u.Username
		}
	}
	t.Skip("needs sftp-server")
	return "", ""
}

// TestFiles copies files to hosts behind a jump host that is not connected yet, and back.
func TestFiles(t *testing.T) {
	dir := shortDir(t)
	server, me := sftpServer(t)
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
`, gate, filepath.Join(dir, "cm-%C"), web, me, key, filepath.Join(dir, "known_hosts")))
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
	term.send("G", enter) // it only looks into a file
	term.sees("1│hello")
	term.send("d", "z")
	term.sees("Copy to 2 hosts?", "Overwritten files", "None", " -- ")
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

// TestEditFiles looks into a file on a host and changes it in the real editor of the user,
// and then one of root with the real sudo.
func TestEditFiles(t *testing.T) {
	dir := shortDir(t)
	server, me := sftpServer(t)
	key := keygen(t, dir, "id", "")
	web := sshd(t, dir, "web", key+".pub", "Subsystem sftp "+server)
	config := filepath.Join(dir, "config")
	writeFile(t, config, fmt.Sprintf(`
Host web01
  HostName 127.0.0.1
  Port %d
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  ControlPath none
  UserKnownHostsFile %s
`, web, me, key, filepath.Join(dir, "known_hosts")))
	if out, err := exec.Command("ssh", "-F", config, "-o", "StrictHostKeyChecking=accept-new", "web01", "true").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	srv := filepath.Join(dir, "srv")
	if err := os.Mkdir(srv, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(srv, "app.ini")
	writeFile(t, file, "[server]\nport = 80\n")
	t.Setenv("VISUAL", "fake-editor")
	t.Setenv("FAKE_EDITOR", dir)
	writeFile(t, filepath.Join(dir, "change"), "80|8080")

	term := openSSC(t, dir, config, offline)
	term.sees("NAME", "web01")
	term.send("z")
	term.sees("To: web01")
	// The editor changes a file of this computer in its place.
	own := filepath.Join(dir, "own")
	if err := os.Mkdir(own, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(own, "my.ini"), "port = 80\n")
	term.send("s"+own, enter)
	term.sees("my.ini")
	term.send("G", "d")
	term.sees("1│port = 80")
	term.send("e")
	term.sees("my.ini saved, B has the old version", "1│port = 8080")
	if got := read(t, filepath.Join(own, "my.ini")); got != "port = 8080\n" {
		t.Errorf("saved %q", got)
	}
	term.send("d", "\t", "d")
	term.sees("Preview")
	term.send("s"+srv, enter)
	term.sees("app.ini")
	term.send("G")
	term.sees("│port = 80")
	term.send("e")
	term.sees("Save app.ini on web01?", "│port = 8080")
	term.pick("Save")
	term.sees("app.ini saved on web01")
	if got := read(t, file); got != "[server]\nport = 8080\n" {
		t.Errorf("saved %q", got)
	}
	term.send("B")
	term.sees("Backups of app.ini")
	term.esc()

	if exec.Command("sudo", "-n", "true").Run() == nil {
		if out, err := exec.Command("sudo", "-n", "sh", "-c", `chown 0:0 "$1" && chmod 600 "$1"`, "-", file).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if os.Getuid() != 0 {
			term.send("r")
			term.sees("No permission. # tries it with sudo.")
		}
		term.send("#")
		term.sees("(sudo)", "│port = 8080")
		writeFile(t, filepath.Join(dir, "change"), "8080|443")
		term.send("e")
		term.sees("Save app.ini on web01?", "With sudo", "│port = 443")
		term.pick("Save")
		term.sees("app.ini saved on web01")
		out, err := exec.Command("sudo", "-n", "cat", file).Output()
		if err != nil || string(out) != "[server]\nport = 443\n" {
			t.Errorf("saved with sudo %q, %v", out, err)
		}
		if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 || info.Sys().(*syscall.Stat_t).Uid != 0 {
			t.Errorf("another owner or other rights: %v, %v", info, err)
		}
	}
	term.esc()
	term.sees("NAME", "ADDRESS")
	term.send("qq")
	term.exits()
}
