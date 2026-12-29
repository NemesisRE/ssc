package state

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "reachability.jsonl")
	start := time.Unix(1_800_000_000, 0).UTC()
	lines := func() int {
		data, _ := os.ReadFile(path)
		return strings.Count(string(data), "\n")
	}
	add := func(want int, checks map[string]Check) map[string]time.Time {
		t.Helper()
		up, err := AddHistory(path, checks)
		if err != nil {
			t.Fatal(err)
		}
		if lines() != want {
			t.Fatalf("%d lines instead of %d", lines(), want)
		}
		return up
	}
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }

	add(0, nil)
	add(0, map[string]Check{"a": {At: at(0), Reason: "no answer"}}) // perhaps there is no network
	add(2, map[string]Check{"a": {At: at(1), Reason: "no answer"}, "b": {At: at(1), Up: true}})
	add(2, map[string]Check{"a": {At: at(1), Reason: "no answer"}, "b": {At: at(1), Up: true}})
	add(2, map[string]Check{"b": {At: at(30), Up: true}}) // nothing new
	add(3, map[string]Check{"b": {At: at(61), Up: true}})
	add(4, map[string]Check{"b": {At: at(70)}, "a": {At: at(50), Up: true}}) // too long ago to say something about b
	up := add(5, map[string]Check{"b": {At: at(80)}, "a": {At: at(75), Up: true}})
	if !up["a"].Equal(at(75)) || !up["b"].Equal(at(61)) {
		t.Errorf("last answers: %v", up)
	}
	if up := add(5, nil); !up["a"].Equal(at(50)) || !up["b"].Equal(at(61)) { // exact to noteEvery
		t.Errorf("read again: %v", up)
	}
}

// A long history keeps every change of a host that hardly ever changes, and the last
// answer of one that is gone.
func TestLongHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reachability.jsonl")
	start := time.Unix(1_800_000_000, 0).UTC()
	events := []answer{{At: start, Target: "gone", Up: true}, {At: start.Add(time.Hour), Target: "gone"}}
	for i := range 12_000 {
		at := start.Add(time.Duration(i) * time.Hour)
		events = append(events, answer{At: at, Target: "steady", Up: i != 5_000}, answer{At: at, Target: "flaps", Up: i%2 == 0, Reason: "no answer"})
	}
	if err := appendLines(path, events...); err != nil {
		t.Fatal(err)
	}
	up, err := AddHistory(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	again, size := readLines[answer](path)
	if size > maxLog*3/4 || size < maxLog/4 {
		t.Errorf("%d bytes", size)
	}
	if later, _ := AddHistory(path, nil); fmt.Sprint(later) != fmt.Sprint(up) || !later["gone"].Equal(start) {
		t.Errorf("before %v, after %v", up, later)
	}
	count := map[string]int{}
	for i, a := range again {
		if count[a.Target]++; i > 0 && a.At.Before(again[i-1].At) {
			t.Fatal("the order is wrong")
		}
	}
	if count["gone"] != 2 || count["steady"] == 0 || count["steady"] > 5 || count["flaps"] < 1000 {
		t.Errorf("lines: %v", count)
	}
}

func TestLongConnections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connections.jsonl")
	start := time.Unix(1_800_000_000, 0).UTC()
	events := []connection{{At: start, Host: "old", Config: key("/a")}}
	for i := range 80_000 {
		events = append(events, connection{At: start.Add(time.Duration(i) * time.Minute), Host: "web01", Config: key("/a")})
	}
	if err := appendLines(path, events...); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got := Connections(path, "/a"); !got.Last("old").Equal(start) || !got.Last("web01").Equal(events[len(events)-1].At) {
			t.Errorf("got %v", got)
		}
	}
	if kept, size := readLines[connection](path); size > maxConnections || len(kept) < 1000 || kept[0].Host != "old" {
		t.Errorf("%d connections in %d bytes", len(kept), size)
	}
}

func TestRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reachability.jsonl")
	at := func(day int) time.Time { return time.Unix(1_800_000_000, 0).UTC().AddDate(0, 0, day) }
	if err := appendLines(path,
		answer{At: at(1), Target: "a", Up: true}, answer{At: at(3), Target: "a"}, answer{At: at(2), Target: "a"}, answer{At: at(9), Target: "a"},
		answer{At: at(1), Target: "b"}, answer{At: at(2), Target: "b", Up: true}, answer{At: at(5), Target: "new"}, answer{At: at(3), Target: "shy", Reason: "hung up"},
	); err != nil {
		t.Fatal(err)
	}
	want := map[string]Record{
		"a": {First: at(1), Answered: at(1), Since: at(2), Until: at(9)}, "new": {First: at(5), Since: at(5), Until: at(5)},
		"b": {First: at(1), Answered: at(2)}, "shy": {First: at(3), Answered: at(3)},
	}
	alive := func(reason string) bool { return reason == "hung up" }
	if got := Records(path, alive); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}
