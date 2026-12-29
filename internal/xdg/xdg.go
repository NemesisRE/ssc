// Package xdg finds the folders for ssc's own files after the XDG Base
// Directory Specification. The SSH config is not among them: it stays in ~/.ssh,
// where ssh looks for it.
//
// The XDG variables count on every system. Without them, macOS uses the same
// defaults as Linux, and Windows its own application folders.
package xdg

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const app = "ssc"

// Data returns the folder for what the user creates in ssc, such as tags.
func Data() (string, error) {
	return dir("XDG_DATA_HOME", "APPDATA", ".local", "share")
}

// Config returns the folder for ssc's settings.
func Config() (string, error) {
	return dir("XDG_CONFIG_HOME", "APPDATA", ".config")
}

// State returns the folder for what ssc remembers between two starts.
func State() (string, error) {
	return dir("XDG_STATE_HOME", "LOCALAPPDATA", ".local", "state")
}

// Runtime returns the folder for sockets. XDG_RUNTIME_DIR has no default, so
// the state folder takes its place where it is not set.
func Runtime() (string, error) {
	if base := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(base) {
		return filepath.Join(base, app), nil
	}
	return State()
}

// dir follows the rule of the specification that relative paths are ignored.
func dir(variable, windows string, fallback ...string) (string, error) {
	if base := os.Getenv(variable); filepath.IsAbs(base) {
		return filepath.Join(base, app), nil
	}
	if runtime.GOOS == "windows" {
		if base := os.Getenv(windows); base != "" {
			return filepath.Join(base, app), nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(append(append([]string{home}, fallback...), app)...), nil
}

// Expand replaces a leading ~ in a path from the settings.
func Expand(path string) string {
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || rest[0] == '/' || rest[0] == filepath.Separator) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}

// WriteFile replaces a file in one step, so a crash never leaves half a file. The
// permissions stay, a new file is only for its owner.
func WriteFile(path string, data []byte) error {
	// Follow a link, as dotfile managers use them, instead of replacing it.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	mode := fs.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	// The name starts with a dot, so that no Include of ssh reads the unfinished file.
	tmp, err := os.CreateTemp(dir, ".ssc-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Sync(), tmp.Close(), os.Chmod(tmp.Name(), mode)); err != nil {
		return err
	}
	return patiently(func() error { return os.Rename(tmp.Name(), path) })
}

// ReadFile is os.ReadFile, for files that somebody may be replacing right now.
func ReadFile(path string) (data []byte, err error) {
	err = patiently(func() error {
		data, err = os.ReadFile(path) //nolint:gosec // the caller has chosen the file
		return err
	})
	return data, err
}

// Remove is os.Remove, for files that somebody may be reading right now.
func Remove(path string) error {
	return patiently(func() error { return os.Remove(path) })
}

// patiently tries again for up to a second while another program uses the file. Only
// Windows refuses access then, for example while a virus scanner reads the file.
func patiently(do func() error) error {
	for start, pause := time.Now(), time.Millisecond; ; pause = min(2*pause, 50*time.Millisecond) {
		err := do()
		if err == nil || !inUse(err) || time.Since(start) > time.Second {
			return err
		}
		time.Sleep(pause)
	}
}
