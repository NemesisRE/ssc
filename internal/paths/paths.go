// Package paths lists all files and folders that ssc uses, for people.
package paths

import (
	"os"
	"path/filepath"

	"github.com/NemesisRE/ssc/internal/archive"
	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/favorites"
	"github.com/NemesisRE/ssc/internal/hostlist"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/release"
	"github.com/NemesisRE/ssc/internal/results"
	"github.com/NemesisRE/ssc/internal/snippets"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/state"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/transfer"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// Group has the entries that belong together.
type Group struct {
	Title   string
	Entries []Entry
}

// Entry is a file, a folder, or a pattern for several files.
type Entry struct {
	Path string
	What string // is there
	// Missing is set as long as there is nothing. ssc creates it when it needs it.
	Missing bool
}

// All returns the paths for this user and system. sshConfig is the main file of the SSH config.
func All(sshConfig string) []Group {
	ssh := Group{Title: i18n.T("SSH config, also without ssc")}
	ssh.add(sshConfig, i18n.T("your SSH config"))
	if c, err := sshconfig.Load(sshConfig); err == nil {
		// Without a folder that ssh reads, ssc creates no files there.
		if file := c.IncludedFile(edit.HostFile); file != "" {
			folder := filepath.Dir(file)
			ssh.add(filepath.Join(folder, "00-ssc-*.conf"), i18n.T("hosts, jump hosts and tunnels from ssc"))
			ssh.add(filepath.Join(folder, "zz-ssc*.conf"), i18n.T("patterns from ssc and the hosts of shared lists"))
		}
	}
	ssh.add(edit.BackupDir(sshConfig), i18n.T("backups, made before each change"))
	if home, err := sshconfig.HomeDir(); err == nil {
		ssh.add(filepath.Join(home, ".ssh", "known_hosts"), i18n.T("host keys, unless UserKnownHostsFile names another file"))
	}

	own := Group{Title: i18n.T("Your settings and entries")}
	own.find(config.DefaultPath, i18n.T("settings"))
	own.find(tags.DefaultPath, i18n.T("tags"))
	own.find(favorites.DefaultPath, i18n.T("favorites"))
	own.find(snippets.DefaultPath, i18n.T("your own snippets"))
	own.find(network.DefaultPath, i18n.T("your own networks, and which host needs which"))
	own.find(archive.DefaultPath, i18n.T("archived hosts, and what stays"))
	own.find(hostlist.DefaultDir, i18n.T("copies of the shared lists in use"))

	kept := Group{Title: i18n.T("What ssc remembers")}
	kept.find(state.DefaultPath, i18n.T("sorting, details on or off"))
	kept.find(state.ConnectionsPath, i18n.T("when you connected to which host"))
	kept.find(state.ChecksPath, i18n.T("last checks of hosts"))
	kept.find(state.HistoryPath, i18n.T("when hosts answered and when not"))
	kept.find(results.DefaultDir, i18n.T("results of snippets, can contain secrets"))
	kept.find(func() (string, error) {
		b, err := transfer.DefaultBackups()
		return b.Dir, err
	}, i18n.T("old versions of files that you have edited on hosts"))
	kept.find(release.DefaultPath, i18n.T("known versions of ssc"))

	short := Group{Title: i18n.T("Only for a while")}
	short.find(xdg.Runtime, i18n.T("open tunnels and logins"))
	// Most of the time there are none, which says nothing.
	short.Entries = append(short.Entries, Entry{Path: filepath.Join(os.TempDir(), "ssc-*"), What: i18n.T("temporary files, deleted after use")})
	return []Group{ssh, own, kept, short}
}

func (g *Group) add(path, what string) {
	found, err := filepath.Glob(path)
	if len(found) == 0 || err != nil { // a folder can have a name that looks like a pattern
		_, err = os.Lstat(path)
	}
	g.Entries = append(g.Entries, Entry{Path: path, What: what, Missing: err != nil})
}

// find leaves out what has no place, for example without a home directory.
func (g *Group) find(place func() (string, error), what string) {
	if path, err := place(); err == nil {
		g.add(path, what)
	}
}
