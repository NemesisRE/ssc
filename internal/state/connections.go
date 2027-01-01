package state

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/xdg"
)

type connection struct {
	At     time.Time `json:"at"`
	Host   string    `json:"host"`
	Config string    `json:"config"`
	// Was is set if nobody has connected, but the host has got a new name instead of this one.
	Was string `json:"was,omitempty"`
}

// ConnectionsPath returns the file that lists connections.
func ConnectionsPath() (string, error) {
	dir, err := xdg.State()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "connections.jsonl"), nil
}

// AddConnection notes a connection. It only appends a line, so that several ssh
// can do it at the same time.
func AddConnection(path, config, host string, at time.Time) error {
	return appendLines(path, connection{At: at.UTC().Truncate(time.Second), Host: strings.ToLower(host), Config: key(config)})
}

// RenameHost notes that a host has a new name, which gets the connections of the old one. As it
// only appends a line as well, an ssh that connects right now loses nothing.
func RenameHost(path, config, old, name string, at time.Time) error {
	return appendLines(path, connection{At: at.UTC().Truncate(time.Second), Host: strings.ToLower(name), Config: key(config), Was: strings.ToLower(old)})
}

// Log has the times of the connections to each host, oldest first, by the name that was
// used, in lower case.
type Log map[string][]time.Time

// Connections returns the connections to the hosts of an SSH config. A long file keeps
// only the last one of those that are too old, see maxConnections.
func Connections(path, config string) Log {
	events, size := readLines[connection](path)
	if size == 0 {
		return nil
	}
	if size > maxConnections {
		_ = shorten(path, maxConnections, events, func(c connection) string { return c.Config + "\n" + c.Host + "\n" + c.Was })
	}
	out := Log{}
	for _, c := range events {
		switch {
		case c.Config != key(config) || c.At.IsZero() || c.Was == c.Host:
		case c.Was == "":
			out[c.Host] = append(out[c.Host], c.At)
		case len(out[c.Was]) > 0:
			out[c.Host] = append(out[c.Host], out[c.Was]...)
			delete(out, c.Was)
		}
	}
	for _, times := range out { // the clock may have been changed in between
		slices.SortFunc(times, time.Time.Compare)
	}
	return out
}

// Last returns the last connection under any of the names, or the zero time.
func (l Log) Last(names ...string) time.Time {
	var last time.Time
	for _, n := range names {
		if times := l[strings.ToLower(n)]; len(times) > 0 && times[len(times)-1].After(last) {
			last = times[len(times)-1]
		}
	}
	return last
}

// Times returns all connections under any of the names, name by name.
func (l Log) Times(names ...string) []time.Time {
	var out []time.Time
	seen := map[string]bool{}
	for _, n := range names {
		if n = strings.ToLower(n); !seen[n] {
			seen[n] = true
			out = append(out, l[n]...)
		}
	}
	return out
}

// Since returns the first connection to any host, or the zero time.
func (l Log) Since() time.Time {
	var first time.Time
	for _, times := range l {
		if len(times) > 0 && (first.IsZero() || times[0].Before(first)) {
			first = times[0]
		}
	}
	return first
}
