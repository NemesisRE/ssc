package e2e

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/term"

	"github.com/NemesisRE/ssc/internal/sshtest"
)

// realSSH is set for a copy of the tests that stands in for ssh.
const realSSH = "SSC_TEST_REAL_SSH"

// rawSSH fails after it has switched the terminal to raw, and leaves it like that.
// Everything that needs no terminal goes to the real ssh.
func rawSSH(program string) {
	if !slices.Contains(os.Args, "-G") {
		if _, err := term.MakeRaw(int(os.Stdin.Fd())); err != nil {
			fmt.Println(err)
		}
		fmt.Print("Permission denied (publickey).\r\n")
		os.Exit(255)
	}
	cmd := exec.Command(program, os.Args[1:]...) //nolint:gosec,noctx // the call of ssc
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		os.Exit(exit.ExitCode())
	case err != nil:
		os.Exit(1)
	}
	os.Exit(0)
}

// TestRefusedLogin comes back to ssc after ssh has failed, on every system.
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

	refused := func(t *testing.T) {
		log := filepath.Join(t.TempDir(), "dbg")
		t.Setenv("SSC_DBG", log)
		defer func() { b, _ := os.ReadFile(log); t.Errorf("DBG\n%s", b) }()
		term := openSSC(t, dir, config, offline)
		term.sees("1 of 1")
		for range 2 {
			term.send(enter)
			term.expect("Permission denied")
			term.expect("Press Enter to return to ssc.")
			term.send(enter)
			term.sees("ended with an error", "1 of 1")
		}
		term.send("q")
		term.exits()
	}
	t.Run("ssh", refused)

	// Some builds of ssh do not clean up behind them.
	t.Run("raw terminal", func(t *testing.T) {
		real, err := exec.LookPath("ssh")
		if err != nil {
			t.Fatal(err)
		}
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		program, err := os.ReadFile(self) //nolint:gosec // this test
		if err != nil {
			t.Fatal(err)
		}
		name := "ssh"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, name), program, 0o700); err != nil { //nolint:gosec // a program
			t.Fatal(err)
		}
		t.Setenv(realSSH, real)
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		refused(t)
	})
	t.Run("stress", func(t *testing.T) {
		log := filepath.Join(t.TempDir(), "dbg")
		t.Setenv("SSC_DBG", log)
		defer func() {
			b, _ := os.ReadFile(log)
			parts := strings.SplitAfter(string(b), "before")
			for i, part := range parts {
				if strings.Contains(part, "HANG") {
					t.Errorf("DBG run %d of %d\n%s", i, len(parts), part)
				}
			}
			t.Errorf("DBG %d runs", len(parts))
		}()
		for range 40 {
			term := openSSC(t, dir, config)
			term.sees("1 of 1")
			for range 4 {
				term.send(enter)
				term.expect("Press Enter to return to ssc.")
				for range 8 {
					term.send(enter)
					back := false
					for end := time.Now().Add(2 * time.Second); !back && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
						back = strings.Contains(term.screen(), "ended with an error")
					}
					if back {
						break
					}
				}
				term.sees("ended with an error", "1 of 1")
			}
			term.send("q")
			term.exits()
		}
	})
}
