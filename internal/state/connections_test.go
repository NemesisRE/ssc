package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConnections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "connections.jsonl")
	old, recent := time.Unix(1_700_000_000, 0), time.Unix(1_800_000_000, 0)
	add := func(config, host string, at time.Time) {
		t.Helper()
		if err := AddConnection(path, config, host, at); err != nil {
			t.Fatal(err)
		}
	}
	add("/a", "Web01", old)
	add("/a", "web01", recent)
	add("/b", "web01", old)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{broken\n" + strings.Repeat("x", maxLog) + "\n")
	_ = f.Close()
	add("/a", "db01", old)

	for range 2 { // the first call shortens the file
		got := Connections(path, "/a")
		if len(got) != 2 || !got["web01"].Equal(recent) || !got["db01"].Equal(old) {
			t.Errorf("got %v", got)
		}
	}
	if info, err := os.Stat(path); err != nil || info.Size() > 1000 {
		t.Errorf("the file was not shortened: %v, %v", info, err)
	}
	if got := Connections(filepath.Join(t.TempDir(), "none"), "/a"); got != nil {
		t.Errorf("got %v", got)
	}
}
