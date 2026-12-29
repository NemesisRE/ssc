package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshtest"
)

// TestRefusedLogin comes back to ssc after ssh has failed, on every system: what
// ssh leaves behind in the terminal must not get in the way.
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

	log := filepath.Join(dir, "dbg")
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
