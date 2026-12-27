package state

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/xdg"
)

// maxLog is the size at which only the last connection to each host is kept.
const maxLog = 256 << 10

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
	line, err := json.Marshal(connection{At: at.UTC().Truncate(time.Second), Host: strings.ToLower(host), Config: key(config)})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // ssc's own file
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// Connections returns the last connection to each host of an SSH config, by the
// name that was used, in lower case.
func Connections(path, config string) map[string]time.Time {
	data, err := os.ReadFile(path) //nolint:gosec // ssc's own file
	if err != nil {
		return nil
	}
	type name struct{ config, host string }
	last := map[name]connection{}
	for line := range bytes.Lines(data) {
		var c connection
		if json.Unmarshal(line, &c) != nil {
			continue // a broken line must not hide the others
		}
		if n := (name{c.Config, c.Host}); !c.At.Before(last[n].At) {
			last[n] = c
		}
	}
	if len(data) > maxLog {
		var short bytes.Buffer
		for _, c := range last {
			if line, err := json.Marshal(c); err == nil {
				short.Write(append(line, '\n'))
			}
		}
		_ = xdg.WriteFile(path, short.Bytes())
	}
	out := map[string]time.Time{}
	for n, c := range last {
		if n.config == key(config) {
			out[n.host] = c.At
		}
	}
	return out
}
