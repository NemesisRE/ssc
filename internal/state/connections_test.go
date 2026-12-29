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
	_, _ = f.WriteString("{broken\n" + strings.Repeat("x", maxConnections) + "\n")
	_ = f.Close()
	add("/a", "db01", old)

	for range 2 { // the first call shortens the file
		got := Connections(path, "/a")
		if len(got) != 2 || !got.Last("none", "WEB01").Equal(recent) || !got.Last("db01").Equal(old) || !got.Since().Equal(old) {
			t.Errorf("got %v", got)
		}
	}
	add("/a", "web01.example.com", recent)
	add("/a", "web01", old) // the clock was wrong
	got := Connections(path, "/a")
	if all := got.Times("web01", "web01.example.com", "Web01"); len(all) != 4 || !got.Last("web01").Equal(recent) {
		t.Errorf("got %v", all)
	}
	if info, err := os.Stat(path); err != nil || info.Size() > 1000 {
		t.Errorf("the file was not shortened: %v, %v", info, err)
	}
	if got := Connections(filepath.Join(t.TempDir(), "none"), "/a"); got != nil {
		t.Errorf("got %v", got)
	}
}

// What people did with a host in the last year is lost for good once it is gone.
func TestConnectionsKeepAYear(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connections.jsonl")
	now := time.Now().UTC().Truncate(time.Second)
	first := now.AddDate(-4, 0, 0)
	var events []connection
	for at := first; at.Before(now); at = at.Add(24 * time.Hour / 40) {
		events = append(events, connection{At: at, Host: "app-worker-prod-10.example.com", Config: `C:\Users\somebody\.ssh\config`})
	}
	if err := appendLines(path, events...); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	Connections(path, "/a")
	t.Logf("%d connections read in %v", len(events), time.Since(start))
	kept, size := readLines[connection](path)
	if size > maxConnections || kept[0].At.After(now.AddDate(-1, 0, 0)) || !kept[len(kept)-1].At.Equal(events[len(events)-1].At) {
		t.Errorf("%d bytes from %v to %v", size, kept[0].At, kept[len(kept)-1].At)
	}
}
