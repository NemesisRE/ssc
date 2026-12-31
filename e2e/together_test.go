package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshtest"
)

// TestSeveralWindows changes something in one window. The others follow by themselves, also
// one that is in a session at that time.
func TestSeveralWindows(t *testing.T) {
	dir := shortDir(t)
	me, private := sshtest.Key(t, "")
	hostKey, _ := sshtest.Key(t, "")
	port := sshtest.Serve(t, sshtest.Only(me.PublicKey(), nil), hostKey, greet)
	id, config := filepath.Join(dir, "id"), filepath.Join(dir, "config")
	writeFile(t, id, string(private))
	if err := os.Mkdir(filepath.Join(dir, "config.d"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, config, fmt.Sprintf(`Include "%s/config.d/*"
Host web01
  HostName 127.0.0.1
  Port %d
  User me
  IdentityFile "%s"
  IdentitiesOnly yes
  UserKnownHostsFile "%s"
  GlobalKnownHostsFile none
  StrictHostKeyChecking accept-new
`, filepath.ToSlash(dir), port, filepath.ToSlash(id), filepath.ToSlash(filepath.Join(dir, "known_hosts"))))

	idle, busy, writer := openSSC(t, dir, config, offline), openSSC(t, dir, config, offline), openSSC(t, dir, config, offline)
	idle.sees("1 of 1")
	writer.sees("1 of 1")
	busy.sees("1 of 1")
	busy.send(enter)
	busy.expect("[target-reached]")

	writer.send("n")
	writer.sees("New host")
	writer.send("db01.example.com")
	writer.sees("Host db01 db01.example.com")
	writer.send(ctrlS)
	writer.sees("db01 created", "of 2")
	idle.sees("db01", "of 2")

	busy.send("bye" + enter)
	busy.sees("db01", "of 2")

	// The other way round, and something that is not in the SSH config.
	busy.send(",")
	busy.sees("Settings")
	busy.send(enter) // open Theme dropdown
	busy.sees("Frames")
	busy.send(down, enter) // Plain -> Titles in the frames
	busy.esc()
	idle.sees("╭")
	writer.sees("╭")
}
