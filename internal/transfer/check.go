package transfer

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
)

const (
	// Nobody reads a longer list, and it would take long to find out.
	maxFiles   = 2000
	maxFolders = 300
)

// Job is what to copy.
type Job struct {
	Up    bool     // from here to the hosts, otherwise the other way round
	From  string   // the folder with the files
	Names []string // in it
	To    string   // the folder that gets them
	// Apart gives every host a folder of its own below To, because all have the same names.
	Apart bool
}

// into is the folder that gets the files of a host.
func (j Job) into(host string) string {
	if j.Up || !j.Apart {
		return j.To
	}
	return filepath.Join(j.To, folderFor(host))
}

// folderFor makes a name for a folder from that of a host.
func folderFor(host string) string {
	host = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, host)
	if strings.Trim(host, ".") == "" {
		return "_"
	}
	return host
}

// File is a file that would be copied.
type File struct {
	Entry
	Path string // below Job.From, always with /
	Old  *Entry // what it replaces
}

// Plan is what would happen with one host.
type Plan struct {
	fleet.Target
	Job   Job
	Into  string   // the folder that gets the files
	Names []string // those of the job that are there
	Files []File
	// More says that there are more files than ssc has looked at.
	More bool
	// Skip is why nothing can be copied, empty if it can.
	Skip string
	// Missing says that the folder on the host is not there yet.
	Missing bool
	// Blind says that the host has no SFTP, so nobody knows what is there.
	Blind bool
	// NoRsync is why rsync cannot be used with this host, empty if it can.
	NoRsync string
}

// Replaces returns the files that are there already.
func (p Plan) Replaces() (out []File) {
	for _, f := range p.Files {
		if f.Old != nil {
			out = append(out, f)
		}
	}
	return out
}

// Changes returns the files that differ.
func (p Plan) Changes() (out []File) {
	for _, f := range p.Files {
		if f.Old == nil || !f.Same(*f.Old) {
			out = append(out, f)
		}
	}
	return out
}

// walk finds all files below some names of a folder.
func walk(ctx context.Context, in Place, dir string, names []string) (files []File, found []string, more bool, err error) {
	list, err := in.List(ctx, dir)
	if err != nil {
		return nil, nil, false, err
	}
	type folder struct{ dir, rel string }
	var open []folder
	add := func(e Entry, dir, rel string) {
		rel = path.Join(rel, e.Name)
		switch {
		case e.Dir:
			open = append(open, folder{in.Join(dir, e.Name), rel})
		case len(files) >= maxFiles:
			more = true
		default:
			files = append(files, File{Entry: e, Path: rel})
		}
	}
	for _, e := range list {
		if slices.Contains(names, e.Name) {
			found = append(found, e.Name)
			add(e, dir, "")
		}
	}
	for n := 0; len(open) > 0 && !more; n++ {
		if n >= maxFolders { // a link can also lead back to the folder it is in
			return files, found, true, nil
		}
		next := open[0]
		open = open[1:]
		list, err := in.List(ctx, next.dir)
		if ctx.Err() != nil {
			return nil, nil, false, ctx.Err()
		}
		if err != nil { // copying says so as well, and why
			continue
		}
		for _, e := range list {
			add(e, next.dir, next.rel)
		}
	}
	return files, found, more, nil
}

// compare finds what is there already. rsync would replace links, or fail because of them,
// while ssc and scp follow them.
func compare(ctx context.Context, in Place, dir string, p *Plan) error {
	files, links := p.Files, false
	known := map[string]map[string]Entry{} // the folders that the files go to
	var read func(rel string) (map[string]Entry, error)
	read = func(rel string) (map[string]Entry, error) {
		if got, ok := known[rel]; ok {
			return got, nil
		}
		known[rel] = nil
		if rel != "." {
			above, err := read(path.Dir(rel))
			if err != nil || !above[path.Base(rel)].Dir {
				return nil, err
			}
			links = links || above[path.Base(rel)].Link
		}
		list, err := in.List(ctx, in.Join(dir, filepath.FromSlash(rel)))
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		known[rel] = map[string]Entry{}
		for _, e := range list {
			known[rel][e.Name] = e
		}
		return known[rel], nil
	}
	for i, f := range files {
		there, err := read(path.Dir(f.Path))
		if err != nil {
			return err
		}
		if old, ok := there[f.Name]; ok {
			files[i].Old = &old
			links = links || old.Link
		}
	}
	if links && p.NoRsync == "" {
		p.NoRsync = i18n.T("there are links, which rsync would replace")
	}
	return nil
}

// Check finds out what the job would do with each of the hosts. It changes nothing.
func (s *Session) Check(ctx context.Context, targets []fleet.Target, job Job) ([]Plan, error) {
	s.look()
	var files []File
	var more bool
	if job.Up {
		var found []string
		var err error
		if files, found, more, err = walk(ctx, Local{}, job.From, job.Names); err != nil {
			return nil, err
		}
		if len(found) < len(job.Names) {
			return nil, i18n.Error("some of the files are gone, r reads the folder again")
		}
	}
	out := make([]Plan, len(targets))
	at := map[string]int{}
	for i, t := range targets {
		at[t.Host] = i
	}
	run := fleet.Each(ctx, targets, func(ctx context.Context, t fleet.Target, _ func(fleet.Result)) (fleet.Result, bool) {
		p := Plan{Target: t, Job: job, Into: job.into(t.Host), Names: job.Names, Files: slices.Clone(files), More: more}
		if err := s.check(ctx, &p); err != nil {
			p.Skip = err.Error()
		}
		out[at[t.Host]] = p
		return fleet.Result{Host: t.Host, State: fleet.Done}, false
	})
	run.Wait()
	return out, ctx.Err()
}

func (s *Session) check(ctx context.Context, p *Plan) error {
	on := s.On(p.Target)
	dir := p.Job.To
	if !p.Job.Up {
		dir = p.Job.From
	}
	e, err := on.stat(ctx, dir)
	switch {
	case errors.Is(err, ErrNoSFTP):
		p.Blind = true
	case errors.Is(err, os.ErrNotExist):
		p.Missing = true
	case err != nil:
		return err
	case !e.Dir:
		return i18n.Error("this is not a folder")
	}
	if p.Missing && !p.Job.Up {
		return i18n.Error("the folder is not there")
	}
	var can abilities
	if !on.root {
		can = on.abilities(ctx, dir)
	}
	switch {
	case on.root: // rsync would need a sudo of its own, which cannot ask for the password
		p.NoRsync = i18n.T("with sudo, ssc copies by itself")
	case s.rsync == noRsync:
		p.NoRsync = i18n.T("no rsync on this computer")
	case can.rsync == noRsync: // also without a shell
		p.NoRsync = i18n.T("no rsync on the host")
	case can.rsync == oldRsync && s.rsync > oldRsync: // it does not know --protect-args
		p.NoRsync = i18n.T("the rsync of the host is too old")
	}
	if p.Job.Up {
		if p.Blind || p.Missing {
			return nil
		}
		if can.known && !can.writable {
			return i18n.Error("no permission to write")
		}
		return compare(ctx, on, p.Into, p)
	}
	if p.Blind {
		return nil
	}
	if p.Files, p.Names, p.More, err = walk(ctx, on, dir, p.Job.Names); err != nil {
		return err
	}
	if len(p.Names) == 0 {
		return i18n.Error("nothing of this is there")
	}
	return compare(ctx, Local{}, p.Into, p)
}

// LocalName is a name on this computer for a file from a host, the same one if possible.
func LocalName(name string) string {
	if fits(name, runtime.GOOS) {
		return name
	}
	return strings.TrimRight(folderFor(name), ". ") + "_"
}
