// Package state remembers how the user left the interface. Nothing depends on
// it: a missing or broken file only means that ssc starts with its defaults.
package state

import (
	"encoding/json"
	"path/filepath"

	"github.com/NemesisRE/ssc/internal/xdg"
)

// View is how the host list is shown.
type View struct {
	Sort       string `json:"sort,omitempty"` // column, empty for the default
	Descending bool   `json:"descending,omitempty"`
	NoDetails  bool   `json:"no_details,omitempty"`
	Preview    bool   `json:"preview,omitempty"` // of the files

	Cleanup Order `json:"cleanup,omitzero"`
	Archive Order `json:"archive,omitzero"`
}

// Order is how a view is sorted.
type Order struct {
	Sort       string `json:"sort,omitempty"`
	Descending bool   `json:"descending,omitempty"`
}

type file struct {
	Views map[string]View `json:"views"` // SSH config -> view
}

// DefaultPath returns the state file of the current user.
func DefaultPath() (string, error) {
	dir, err := xdg.State()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "state.json"), nil
}

func read(path string) file {
	var f file
	if data, err := xdg.ReadFile(path); err != nil || json.Unmarshal(data, &f) != nil {
		f = file{}
	}
	if f.Views == nil {
		f.Views = map[string]View{}
	}
	return f
}

// Load returns the view that was saved for an SSH config.
func Load(path, config string) View { return read(path).Views[key(config)] }

// Save stores the view for an SSH config and keeps those of other configs.
func Save(path, config string, v View) error {
	f := read(path)
	f.Views[key(config)] = v
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return xdg.WriteFile(path, append(data, '\n'))
}

func key(config string) string {
	if abs, err := filepath.Abs(config); err == nil {
		return abs
	}
	return config
}
