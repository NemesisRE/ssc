package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/NemesisRE/ssc/internal/xdg"
)

// keepChecks is how long the result of a check is worth showing.
const keepChecks = time.Hour

// Check says whether an SSH server answered.
type Check struct {
	At     time.Time     `json:"at"`
	Up     bool          `json:"up"`
	Server string        `json:"server,omitempty"`
	Took   time.Duration `json:"took,omitempty"`
	Reason string        `json:"reason,omitempty"` // why it is not up
}

// ChecksPath returns the file with the last checks.
func ChecksPath() (string, error) {
	dir, err := xdg.State()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "checks.json"), nil
}

// Checks returns the last checks, by the address and the way to it.
func Checks(path string, now time.Time) map[string]Check {
	all := map[string]Check{}
	if data, err := os.ReadFile(path); err != nil || json.Unmarshal(data, &all) != nil || all == nil { //nolint:gosec // ssc's own file
		return map[string]Check{}
	}
	for target, c := range all {
		if age := now.Sub(c.At); age > keepChecks || age < 0 {
			delete(all, target)
		}
	}
	return all
}

// AddChecks stores checks and keeps newer ones of another window.
func AddChecks(path string, now time.Time, checks map[string]Check) error {
	all := Checks(path, now)
	for target, c := range checks {
		if c.At.After(all[target].At) {
			all[target] = c
		}
	}
	data, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return xdg.WriteFile(path, append(data, '\n'))
}
