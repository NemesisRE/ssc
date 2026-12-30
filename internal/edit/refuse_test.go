package edit

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// blockOf returns the block that starts with this pattern.
func (e Editor) blockOf(t *testing.T, pattern string) sshconfig.Block {
	t.Helper()
	at := slices.IndexFunc(e.Survey.Config.Blocks, func(b sshconfig.Block) bool { return b.Patterns[0] == pattern })
	if at < 0 {
		t.Fatalf("no block %s", pattern)
	}
	return e.Survey.Config.Blocks[at]
}

// files returns everything below the folder of the config.
func (e Editor) files(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(filepath.Dir(e.Path), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out[path] = get(t, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A plan is made from what ssc has read. If the lines are somewhere else now, a change
// would hit the wrong entry.
func TestPlansForAnotherFile(t *testing.T) {
	e, file := setup(t)
	db, gate := e.blockOf(t, "db01"), e.blockOf(t, "gate")
	h, _ := e.host(t, "db01")
	other, _ := e.host(t, "gate")
	v, err := e.Read(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	tunnels, _ := e.ReadTunnels(h)
	bracket := e.Survey.Problems[slices.IndexFunc(e.Survey.Problems, func(p sshconfig.Problem) bool { return p.Kind == sshconfig.BracketPattern })]
	put(t, file, "# new\n"+work)
	for name, plan := range map[string]func() error{
		"read":      func() error { _, err := e.Read(ctx, db); return err },
		"edit host": func() error { _, err := e.EditHost(ctx, h, db, v); return err },
		"edit pattern": func() error {
			_, err := e.EditPattern(ctx, e.blockOf(t, "*.example.com"), Entry{Name: "*.example.com", User: "x"})
			return err
		},
		"delete pattern": func() error { _, err := e.DeletePattern(ctx, e.blockOf(t, "*.example.com")); return err },
		"fix pattern":    func() error { _, err := e.FixPattern(ctx, bracket, "mgmt01"); return err },
		"edit tunnel":    func() error { _, err := e.EditTunnel(ctx, h, db, tunnels[0], nil); return err },
		"merge":          func() error { _, err := e.Merge(ctx, h, other, nil); return err },
		"move":           func() error { _, err := e.Move(ctx, []sshconfig.Block{gate}); return err },
		"take":           func() error { _, _, _, err := e.TakeHosts(ctx, []sshconfig.Host{h}); return err },
	} {
		if err := plan(); err == nil || !strings.Contains(err.Error(), "has changed in the meantime") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The line is right, but the forward is another one.
	put(t, file, strings.Replace(work, "LocalForward 5432", "LocalForward 5433", 1))
	if _, err := e.EditTunnel(ctx, h, db, tunnels[0], nil); err == nil {
		t.Error("the forward is no longer there")
	}
}

// Without an Include for a folder, ssh would never read what ssc writes.
func TestNothingReadsNewFiles(t *testing.T) {
	e, _ := setup(t)
	put(t, e.Path, work)
	e = editor(t, e.Path)
	before := e.files(t)
	db, _ := e.host(t, "db01")
	for name, plan := range map[string]func() error{
		"host":    func() error { _, err := e.NewHost(ctx, Entry{Address: "new.example.com"}, false); return err },
		"bastion": func() error { _, err := e.NewHost(ctx, Entry{Address: "new.example.com"}, true); return err },
		"hosts":   func() error { _, err := e.NewHosts(ctx, []Entry{{Address: "new.example.com"}}); return err },
		"pattern": func() error { _, err := e.NewPattern(ctx, Entry{Name: "*.example.net", User: "x"}); return err },
		"global":  func() error { _, err := e.EditGlobal(ctx, Entry{User: "x"}); return err },
		"tunnel": func() error {
			_, _, err := e.NewTunnel(ctx, Tunnel{Host: "db01", Kind: sshconfig.LocalForward, Listen: "8080", Target: "localhost:80"})
			return err
		},
		"move": func() error { _, err := e.Move(ctx, e.Blocks(db)); return err },
		"return": func() error {
			_, _, _, err := e.ReturnHosts(ctx, []Return{{Names: []string{"old"}, Parts: []Part{{File: filepath.Join(filepath.Dir(e.Path), "gone.conf"), Text: "Host old\n  User x"}}}})
			return err
		},
	} {
		if err := plan(); !errors.Is(err, ErrNoInclude) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if after := e.files(t); len(after) != len(before) {
		t.Errorf("files: %v", after)
	}
}

// Every value ends up in a line of the config, where a quote or a line break could turn
// into another option.
func TestValuesThatBreakTheConfig(t *testing.T) {
	e, _ := setup(t)
	for want, v := range map[string]Entry{
		"Control characters":     {User: "x\nProxyCommand evil"},
		"user name":              {User: "a b"},
		"port from 1":            {Port: "65536"},
		"quotes":                 {Key: `~/.ssh/a" b`},
		"separated by commas":    {Jump: "gate db01"},
		"create it first":        {Jump: "nowhere"},
		"is not an option":       {More: "Host evil"},
		"has a field of its own": {More: "port 23"},
	} {
		v.Address = "new.example.com"
		if _, err := e.NewHost(ctx, v, false); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("host, %s: %v", want, err)
		}
		if _, err := e.NewHosts(ctx, []Entry{v}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("hosts, %s: %v", want, err)
		}
		v.Name, v.Address = "*.example.net", ""
		if _, err := e.NewPattern(ctx, v); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("new pattern, %s: %v", want, err)
		}
		v.Name = "*.example.com"
		if _, err := e.EditPattern(ctx, e.blockOf(t, "*.example.com"), v); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("pattern, %s: %v", want, err)
		}
	}
}

func TestEditHostRefuses(t *testing.T) {
	e, file := setup(t)
	put(t, file, work+"\nHost all1 all1.example.org\n  HostName %h.example.org\n")
	e = editor(t, e.Path)
	for _, c := range []struct {
		host, want string
		change     func(*Entry)
	}{
		{"db01", "must not be empty", func(v *Entry) { v.Name = " " }},
		{"db01", "must not be empty", func(v *Entry) { v.Address = "" }},
		{"db01", "exists already", func(v *Entry) { v.Name = "gate" }},
		{"db01", "is already a name of gate", func(v *Entry) { v.Aliases = "gate.example.com" }},
		{"all1", "needs a fixed address", func(v *Entry) { v.Aliases = "one" }},
	} {
		h, _ := e.host(t, c.host)
		b := e.Blocks(h)[0]
		v, err := e.Read(ctx, b)
		if err != nil {
			t.Fatal(err)
		}
		c.change(&v)
		if _, err := e.EditHost(ctx, h, b, v); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s, %s: %v", c.host, c.want, err)
		}
	}
	// The address of a host as an alias would lead two names to one machine by accident.
	put(t, file, work+"\nHost nas\n  HostName 192.0.2.7\n")
	e = editor(t, e.Path)
	if _, err := e.NewHost(ctx, Entry{Address: "new.example.com", Aliases: "192.0.2.7"}, false); err == nil || !strings.Contains(err.Error(), "is the address of nas") {
		t.Errorf("error %v", err)
	}
}

// What was not announced must not happen: if a change reaches other hosts, everything
// goes back.
func TestUnexpectedChangesGoBack(t *testing.T) {
	e, _ := setup(t)
	before := e.files(t)
	p, err := e.NewPattern(ctx, Entry{Name: "db*.example.com", User: "dba"})
	if err != nil {
		t.Fatal(err)
	}
	p.Wide = false // as for a single host
	if _, err := e.Apply(ctx, p); err == nil || !strings.Contains(err.Error(), "Other hosts would change as well: db01") {
		t.Errorf("error %v", err)
	}
	after := e.files(t)
	for path, text := range before {
		if after[path] != text {
			t.Errorf("%s is different:\n%s", path, after[path])
		}
	}
	if _, err := os.Stat(e.Survey.Config.IncludedFile(PatternFile)); err == nil {
		t.Error("the new file is still there")
	}
}

func TestMatchBlocks(t *testing.T) {
	e, file := setup(t)
	put(t, file, work+"\nMatch host db01.example.com\n  User x\n")
	e = editor(t, e.Path)
	b := e.Survey.Config.Blocks[slices.IndexFunc(e.Survey.Config.Blocks, func(b sshconfig.Block) bool { return b.Match && b.File == file })]
	if _, err := e.EditPattern(ctx, b, Entry{Name: "x*", User: "y"}); err == nil {
		t.Error("ssc cannot show the conditions, so it must not edit them")
	}
	if _, err := e.DeletePattern(ctx, b); err == nil {
		t.Error("nor delete them")
	}
}

func TestRewrite(t *testing.T) {
	e, _ := setup(t)
	backups := func(folder string) []string {
		list, err := filepath.Glob(filepath.Join(folder, backupFolder, "known_hosts.*"))
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	inside, outside := filepath.Dir(e.Path), t.TempDir()
	for _, folder := range []string{inside, outside} {
		file := filepath.Join(folder, "known_hosts")
		put(t, file, "newer")
		if err := e.Rewrite(ctx, file, []byte("old"), []byte("mine")); err == nil || get(t, file) != "newer" || len(backups(folder)) != 0 {
			t.Errorf("the change of somebody else is lost: %v, %q", err, get(t, file))
		}
		if err := e.Rewrite(ctx, file, []byte("newer"), []byte("mine")); err != nil || get(t, file) != "mine" {
			t.Errorf("%v, %q", err, get(t, file))
		}
		if list := backups(folder); len(list) != 1 || get(t, list[0]) != "newer" {
			t.Errorf("backups beside the file: %q", list)
		}
	}
	if runtime.GOOS == "windows" {
		return // the fake chezmoi is a shell script
	}
	chezmoi(t, "echo /src/private_known_hosts")
	file := filepath.Join(inside, "known_hosts")
	if err := e.Rewrite(ctx, file, []byte("mine"), []byte("lost")); err == nil || !strings.Contains(err.Error(), "chezmoi") || get(t, file) != "mine" {
		t.Errorf("chezmoi would overwrite it: %v", err)
	}
	// An editor then has to open the source.
	m, err := e.Manually(ctx, file, 3)
	if err != nil || !m.Managed || !slices.Equal(m.Command, []string{"chezmoi", "edit", "--apply", "--", file}) {
		t.Errorf("%+v, %v", m, err)
	}
}

// chezmoi puts a program with this name in front of the others.
func chezmoi(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "chezmoi"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}
