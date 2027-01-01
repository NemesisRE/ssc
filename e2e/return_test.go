package e2e

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"golang.org/x/term"

	"github.com/NemesisRE/ssc/internal/sshtest"
)

// inRaw names a program that the tests stand in for, see runInRaw.
const inRaw = "SSC_TEST_IN_RAW"

// runInRaw switches the terminal to raw, never back, and then runs the program. As ssh,
// it refuses the login itself.
func runInRaw(program string) int {
	cmd := exec.Command(program, os.Args[1:]...) //nolint:noctx // as long as the program
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	_ = os.Unsetenv(inRaw)
	ssh := isSSH(os.Args[0])
	if !ssh || !slices.Contains(os.Args, "-G") {
		if _, err := term.MakeRaw(int(os.Stdin.Fd())); err != nil {
			fmt.Println(err)
			return 1
		}
		if ssh {
			fmt.Print("Permission denied (publickey).\r\n")
			return 255
		}
	}
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return exit.ExitCode()
	case err != nil:
		fmt.Println(err)
		return 1
	}
	return 0
}

func isSSH(program string) bool {
	name := filepath.Base(program)
	return name == "ssh" || name == "ssh.exe"
}

// TestRefusedLogin comes back to ssc after ssh has failed, on every system and in every
// state of the terminal.
func TestRefusedLogin(t *testing.T) {
	dir := t.TempDir()
	wanted, _ := sshtest.Key(t, "")
	_, other := sshtest.Key(t, "")
	host, _ := sshtest.Key(t, "")
	port := sshtest.Serve(t, sshtest.Only(wanted.PublicKey(), nil), host, nil)
	key, config := filepath.Join(dir, "id"), filepath.Join(dir, "config")
	writeFile(t, key, string(other))
	writeFile(t, config, fmt.Sprintf(`
Host web01
  HostName 127.0.0.1
  Port %d
  User nobody
  IdentityFile "%s"
  IdentitiesOnly yes
  UserKnownHostsFile "%s"
  GlobalKnownHostsFile none
  StrictHostKeyChecking accept-new
`, port, filepath.ToSlash(key), filepath.ToSlash(filepath.Join(dir, "known_hosts"))))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	refused := func(t *testing.T, cmd *exec.Cmd) {
		t.Helper()
		term := open(t, cmd)
		term.sees("1 of 1")
		term.send(enter)
		term.expect("Permission denied")
		term.expect("Press Enter to return to ssc.")
		term.send(enter)
		term.sees("ended with an error", "1 of 1")
		term.send("qq")
		term.exits()
	}
	t.Run("usual terminal", func(t *testing.T) { refused(t, ssc(t, dir, config, offline)) })

	t.Run("raw before ssc", func(t *testing.T) {
		cmd := ssc(t, dir, config, offline)
		cmd.Env = append(cmd.Env, inRaw+"="+cmd.Path)
		cmd.Path, cmd.Args[0] = self, self
		refused(t, cmd)
	})

	t.Run("raw after ssh", func(t *testing.T) {
		program, err := os.ReadFile(self)
		if err != nil {
			t.Fatal(err)
		}
		ssh, err := exec.LookPath("ssh")
		if err != nil {
			t.Fatal(err)
		}
		bin, name := t.TempDir(), "ssh"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if err := os.WriteFile(filepath.Join(bin, name), program, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		cmd := ssc(t, dir, config, offline)
		cmd.Env = append(cmd.Env, inRaw+"="+ssh)
		refused(t, cmd)
	})
}
