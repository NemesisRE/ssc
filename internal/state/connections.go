package state

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/xdg"
)

type connection struct {
	At     time.Time `json:"at"`
	Host   string    `json:"host"`
	Config string    `json:"config"`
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

// Connections returns the last connection to each host of an SSH config, by the
// name that was used, in lower case. The file also has the ones before.
func Connections(path, config string) map[string]time.Time {
	events, size := readLines[connection](path)
	if size == 0 {
		return nil
	}
	if size > maxConnections {
		_ = shorten(path, maxConnections, events, func(c connection) string { return c.Config + "\n" + c.Host })
	}
	out := map[string]time.Time{}
	for _, c := range events {
		if c.Config == key(config) && c.At.After(out[c.Host]) {
			out[c.Host] = c.At
		}
	}
	return out
}
