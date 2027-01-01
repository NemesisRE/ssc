package transfer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// Backups of files are in a folder of ssc on this computer: beside the file, some programs would
// read them as well, for example in /etc/cron.d. Files of this computer have no host.

// keepBackups is how many old versions of a file stay.
const keepBackups = 10

// longest is how much of a path the name of a folder has.
const longest = 120

const stampFormat = "20060102-150405.000000"

// Backup is an old version of a file.
type Backup struct {
	Time time.Time
	Path string // on this computer
}

// Backups is the folder for the old versions.
type Backups struct{ Dir string }

// DefaultBackups returns the folder of the current user.
func DefaultBackups() (Backups, error) {
	dir, err := xdg.State()
	return Backups{filepath.Join(dir, "files")}, err
}

// folder is where the versions of a file are. The sum keeps names apart that this computer
// would take for the same, or that are too long.
func (b Backups) folder(host, name string) string {
	sum := sha256.Sum256([]byte(name))
	short := strings.ReplaceAll(url.PathEscape(strings.TrimPrefix(name, "/")), ":", "%3A")
	if len(short) > longest {
		short = short[len(short)-longest:]
	}
	return filepath.Join(b.Dir, folderFor(host), short+"-"+hex.EncodeToString(sum[:4]))
}

// Keep saves the content of a file before it changes, and returns where.
func (b Backups) Keep(host, name string, data []byte, at time.Time) (string, error) {
	if b.Dir == "" {
		return "", i18n.Error("no folder for backups")
	}
	dir := b.folder(host, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, at.Format(stampFormat))
	if err := xdg.WriteFile(path, data); err != nil {
		return "", err
	}
	list, err := b.List(host, name)
	for _, old := range list[min(len(list), keepBackups):] {
		_ = xdg.Remove(old.Path)
	}
	return path, err
}

// List returns the old versions of a file, the newest first.
func (b Backups) List(host, name string) ([]Backup, error) {
	if b.Dir == "" {
		return nil, nil
	}
	dir := b.folder(host, name)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var out []Backup
	for _, e := range entries {
		if at, err := time.ParseInLocation(stampFormat, e.Name(), time.Local); err == nil {
			out = append(out, Backup{Time: at, Path: filepath.Join(dir, e.Name())})
		}
	}
	slices.SortFunc(out, func(a, b Backup) int { return b.Time.Compare(a.Time) })
	return out, err
}
