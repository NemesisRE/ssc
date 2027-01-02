package transfer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"

	"github.com/NemesisRE/ssc/internal/fleet"
)

// onHost is a path of this computer as the server of the tests wants it, also on Windows.
func onHost(dir string) string {
	if dir = filepath.ToSlash(dir); !strings.HasPrefix(dir, "/") {
		return "/" + dir
	}
	return dir
}

func itself(t *testing.T) (s *Session, web fleet.Target) {
	t.Helper()
	s, on := lab(t)
	s.look()
	s.rsync = noRsync
	return s, on["web01"]
}

func one(t *testing.T, s *Session, p Plan) fleet.Result {
	t.Helper()
	if s.Way(p, false) != Direct {
		t.Fatal("not over SFTP")
	}
	return results(s.Start(t.Context(), []Plan{p}, false))[p.Host]
}

// TestDirect runs on all systems, also on Windows, where it is the usual way.
func TestDirect(t *testing.T) {
	s, web := itself(t)
	here, there, back := t.TempDir(), t.TempDir(), t.TempDir()
	then := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	large := bytes.Repeat([]byte("0123456789abcdef"), 40_000)
	write(t, filepath.Join(here, "d", "deep", "large"), string(large))
	write(t, filepath.Join(here, "d", "same"), "same")
	write(t, filepath.Join(here, "d", "changed"), "new")
	write(t, filepath.Join(here, "empty"), "")
	write(t, filepath.Join(here, "not me"), "")
	write(t, filepath.Join(there, "d", "same"), "SAME")
	write(t, filepath.Join(there, "d", "changed"), "much longer than before")
	write(t, filepath.Join(there, "d", "stays"), "stays")
	for _, name := range []string{"d/deep/large", "d/same", "d/deep"} {
		if err := os.Chtimes(filepath.Join(here, filepath.FromSlash(name)), then, then); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(filepath.Join(there, "d", "same"), then, then); err != nil {
		t.Fatal(err)
	}
	up := Plan{Target: web, Job: Job{Up: true, From: here, To: onHost(there)}, Names: []string{"d", "empty"}}
	if got := s.Try(t.Context(), []Plan{up})[0]; got.Err != "" || len(got.Changes) != 3 || got.Changes[0] != (Change{Path: "d/changed"}) || !got.Changes[1].New {
		t.Errorf("trial %+v", got)
	}
	if got := one(t, s, up); got.State != fleet.Done {
		t.Fatalf("%+v", got)
	}
	for name, want := range map[string]string{"d/deep/large": string(large), "d/same": "SAME", "d/changed": "new", "d/stays": "stays", "empty": ""} {
		if read(t, filepath.Join(there, filepath.FromSlash(name))) != want {
			t.Errorf("%s is wrong", name)
		}
	}
	if _, err := os.Stat(filepath.Join(there, "not me")); err == nil {
		t.Error("nobody asked for this file")
	}
	for _, name := range []string{"deep", "deep/large"} {
		if info, err := os.Stat(filepath.Join(there, "d", filepath.FromSlash(name))); err != nil || !info.ModTime().Equal(then) {
			t.Errorf("the time of %s: %v, %v", name, info, err)
		}
	}
	if got := s.Try(t.Context(), []Plan{up})[0]; got.Err != "" || len(got.Changes) != 0 {
		t.Errorf("after copying: %+v", got)
	}

	down := Plan{Target: web, Job: Job{From: onHost(there), To: back}, Into: filepath.Join(back, "web01"), Names: []string{"d"}}
	var told []string
	d, err := s.direct(t.Context(), Plan{Target: web, Job: down.Job, Into: back, Names: []string{"d"}}, func(d *direct) {
		d.copy(func(text string) { told = append(told, text) })
	})
	if err != nil || d.count != 0 || len(told) < 2 || told[len(told)-1] != "100" {
		t.Errorf("%v, %v, told %q", err, d.failed, told)
	}
	if got := one(t, s, down); got.State != fleet.Done {
		t.Fatalf("%+v", got)
	}
	if read(t, filepath.Join(back, "web01", "d", "deep", "large")) != string(large) || read(t, filepath.Join(back, "d", "stays")) != "stays" {
		t.Error("the download is wrong")
	}
}

func TestDirectRights(t *testing.T) {
	unix(t)
	s, web := itself(t)
	here, there, back := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, filepath.Join(here, "bin", "run"), "#!/bin/sh")
	write(t, filepath.Join(here, "key"), "secret")
	write(t, filepath.Join(there, "key"), "old")
	for name, mode := range map[string]os.FileMode{
		filepath.Join(here, "bin", "run"): 0o755, filepath.Join(here, "bin"): 0o550, filepath.Join(there, "key"): 0o644,
	} {
		if err := os.Chmod(name, mode); err != nil {
			t.Fatal(err)
		}
	}
	for dir, p := range map[string]Plan{
		there: {Target: web, Job: Job{Up: true, From: here, To: there}, Names: []string{"bin", "key"}},
		back:  {Target: web, Job: Job{From: here, To: back}, Into: back, Names: []string{"bin", "key"}},
	} {
		if got := one(t, s, p); got.State != fleet.Done {
			t.Fatalf("%+v", got)
		}
		for name, want := range map[string]os.FileMode{"bin": 0o550, "bin/run": 0o755, "key": 0o600} {
			if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s: %v, %v", name, info, err)
			}
		}
		_ = os.Chmod(filepath.Join(dir, "bin"), 0o700) // so that it can be deleted
	}
	_ = os.Chmod(filepath.Join(here, "bin"), 0o700)
}

// What cannot be copied has a reason, and all the rest is copied.
func TestDirectFailures(t *testing.T) {
	unix(t)
	s, web := itself(t)
	here, there := t.TempDir(), t.TempDir()
	write(t, filepath.Join(here, "file"), "x")
	write(t, filepath.Join(here, "folder", "x"), "x")
	write(t, filepath.Join(here, "loop", "x"), "x")
	write(t, filepath.Join(here, "good"), "good")
	write(t, filepath.Join(there, "file", "x"), "x")
	write(t, filepath.Join(there, "folder"), "x")
	if err := exec.Command("mkfifo", filepath.Join(here, "pipe")).Run(); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{"loop/again": "../loop", "nowhere": "gone", "link": "folder"} {
		if err := os.Symlink(to, filepath.Join(here, link)); err != nil {
			t.Fatal(err)
		}
	}
	names := []string{"file", "folder", "good", "gone", "link", "loop", "nowhere", "pipe"}
	got := one(t, s, Plan{Target: web, Job: Job{Up: true, From: here, To: there}, Names: names})
	if got.State != fleet.Failed || read(t, filepath.Join(there, "good")) != "good" || read(t, filepath.Join(there, "link", "x")) != "x" {
		t.Errorf("%+v", got)
	}
	for _, want := range []string{
		"file: this is not a file there", "folder: this is not a folder there", "gone: not there any more",
		"loop/again: this link leads back to a folder above it", "nowhere: this is not a file", "pipe: this is not a file",
	} {
		if !strings.Contains(got.Text+"\n", want+"\n") {
			t.Errorf("%q is missing in\n%s", want, got.Text)
		}
	}
	if got := s.Try(t.Context(), []Plan{{Target: web, Job: Job{Up: true, From: here, To: there}, Names: []string{"gone"}}})[0]; got.Err != "gone: not there any more" {
		t.Errorf("%+v", got)
	}
	// A folder that leads to itself on the host, whose server does not resolve links.
	if got := one(t, s, Plan{Target: web, Job: Job{From: here, To: there}, Into: t.TempDir(), Names: []string{"loop"}}); got.State != fleet.Failed {
		t.Errorf("%+v", got)
	}
}

func TestDirectStops(t *testing.T) {
	s, web := itself(t)
	here, there := t.TempDir(), t.TempDir()
	for _, name := range []string{"a", "b"} {
		write(t, filepath.Join(here, name), strings.Repeat("x", 1<<20))
	}
	p := Plan{Target: web, Job: Job{Up: true, From: here, To: onHost(there)}, Names: []string{"a", "b"}}
	ctx, cancel := context.WithCancel(t.Context())
	got := s.copyDirect(ctx, p, func(string) { cancel() })
	if got.State != fleet.Stopped {
		t.Errorf("%+v", got)
	}
	// Half a file differs, so that the next try copies it.
	if got := one(t, s, p); got.State != fleet.Done || len(read(t, filepath.Join(there, "b"))) != 1<<20 {
		t.Errorf("%+v", got)
	}
	d, err := s.direct(t.Context(), p, func(d *direct) {
		_ = d.to.(hostSide).c.Close()
		d.files = []step{{Name: "a", rel: "a"}}
		d.copy(func(string) {})
	})
	if got := d.result(t.Context(), "web01", err); got.State != fleet.Disconnected || got.Reason == "" {
		t.Errorf("%+v", got)
	}
	p.Target = fleet.Target{Host: "off"}
	if got := one(t, s, p); got.State != fleet.Disconnected || !strings.Contains(got.Reason, "refused") {
		t.Errorf("%+v", got)
	}
}

func TestNamesForThisComputer(t *testing.T) {
	for name, want := range map[string][2]bool{ // Unix, Windows
		"a.txt": {true, true}, "..": {}, "": {}, "a/b": {}, `..\x`: {true, false}, "C:x": {true, false}, "a:b": {true, false},
		"dot.": {true, false}, "what?": {true, false},
	} {
		if fits(name, "linux") != want[0] || fits(name, "windows") != want[1] {
			t.Errorf("%q", name)
		}
	}
	if fits("a ", "windows") {
		t.Error("Windows drops a space at the end")
	}
	if runtime.GOOS == "windows" && fits("NUL", "windows") {
		t.Error("NUL is a device")
	}
	for dir, want := range map[string]bool{"/a/b": true, "/a": true, "/ab": false, "/": false} {
		if within(dir, "/a") != want {
			t.Errorf("%s in /a: not %v", dir, want)
		}
	}
	if !within("/a", "/") {
		t.Error("everything is in /")
	}
}

// broken is a side on which something does not work.
type broken struct {
	side
	on  string
	err error
}

func (b broken) List(ctx context.Context, dir string) ([]Entry, error) {
	if b.on == "list" && filepath.Base(dir) == "d" {
		return nil, b.err
	}
	return b.side.List(ctx, dir)
}

func (b broken) open(name string) (source, error) {
	if b.on == "open" {
		return nil, b.err
	}
	return b.side.open(name)
}

func (b broken) create(name string, mode fs.FileMode, known *Entry) (target, error) {
	if b.on == "create" {
		return nil, b.err
	}
	f, err := b.side.create(name, mode, known)
	return brokenFile{f, b}, err
}

func (b broken) mkdir(name string, mode fs.FileMode) error {
	if b.on == "mkdir" {
		return b.err
	}
	return b.side.mkdir(name, mode)
}

type brokenFile struct {
	target
	b broken
}

func (f brokenFile) from(r io.Reader) error {
	if f.b.on == "write" {
		return f.b.err
	}
	return f.target.from(r)
}

func (f brokenFile) Close() error {
	err := f.target.Close()
	if f.b.on == "close" {
		return f.b.err
	}
	return err
}

// TestEveryErrorIsSaid breaks one thing after the other. The file must never look complete.
func TestEveryErrorIsSaid(t *testing.T) {
	unix(t)
	full := &fs.PathError{Op: "write", Path: "x", Err: errors.New("no space left on device")}
	for _, c := range []struct {
		on, want string
		err      error
		source   bool
	}{
		{"list", "d: no permission", fs.ErrPermission, true},
		{"list", "d: no permission", fs.ErrPermission, false},
		{"open", "d/f: not there any more", fs.ErrNotExist, true},
		{"create", "d/f: no permission", fs.ErrPermission, false},
		{"mkdir", "d/new: no permission", fs.ErrPermission, false},
		{"write", "d/f: no space left on device", full, false},
		{"close", "d/f: the host refuses it without a reason, its disk may be full", &sftp.StatusError{Code: 4}, false},
		{"close", "d/f: something else", errors.New("something else"), false},
	} {
		here, there := t.TempDir(), t.TempDir()
		write(t, filepath.Join(here, "d", "f"), "new text")
		write(t, filepath.Join(here, "d", "new", "x"), "x")
		write(t, filepath.Join(there, "d", "f"), "old")
		before := time.Now().Add(-time.Hour)
		if err := os.Chtimes(filepath.Join(here, "d", "f"), before, before); err != nil {
			t.Fatal(err)
		}
		d := &direct{ctx: t.Context(), from: localSide{}, to: localSide{}, src: here, dst: there}
		if c.source {
			d.from = broken{d.from, c.on, c.err}
		} else {
			d.to = broken{d.to, c.on, c.err}
		}
		d.look([]string{"d"})
		d.copy(func(string) {})
		got := d.result(t.Context(), "web01", nil)
		if got.State != fleet.Failed || !strings.Contains(got.Text+"\n", c.want+"\n") {
			t.Errorf("%s: %+v, not %q", c.on, got, c.want)
		}
		if info, err := os.Stat(filepath.Join(there, "d", "f")); c.on != "mkdir" && err == nil && info.ModTime().Unix() == before.Unix() {
			t.Errorf("%s: the file looks complete", c.on)
		}
	}

	// Nobody reads a list without end.
	var names []string
	for i := range mostErrors + 3 {
		names = append(names, fmt.Sprintf("gone%d", i))
	}
	d := &direct{ctx: t.Context(), from: localSide{}, to: localSide{}, src: t.TempDir(), dst: t.TempDir()}
	d.look(names)
	if got := d.result(t.Context(), "web01", nil); !strings.HasSuffix(got.Text, "\nand 3 more") || strings.Count(got.Text, "\n") != mostErrors {
		t.Errorf("%s", got.Text)
	}
}

// TestRsyncOfTheHost changes the rsync that the host finds.
func TestRsyncOfTheHost(t *testing.T) {
	unix(t)
	s, on := lab(t)
	s.look()
	s.rsync = newRsync
	here, there, bin := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, filepath.Join(here, "x"), "x")
	job := Job{Up: true, From: here, Names: []string{"x"}, To: there}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for says, want := range map[string]string{
		"rsync  version 3.4.1  protocol version 32": "",
		"rsync version 2.6.9 compatible":            "the rsync of the host is too old",
		"":                                          "no rsync on the host",
	} {
		write(t, filepath.Join(bin, "rsync"), "#!/bin/sh\necho '"+says+"'\n")
		if err := os.Chmod(filepath.Join(bin, "rsync"), 0o700); err != nil {
			t.Fatal(err)
		}
		p := check(t, s, job, on["web01"])[0]
		if p.NoRsync != want || (s.Way(p, false) == Rsync) != (want == "") {
			t.Errorf("%q: %q", says, p.NoRsync)
		}
	}
}

// noRights is a host that refuses to change the rights of a file.
type noRights struct{ sftp.FileCmder }

func (n noRights) Filecmd(r *sftp.Request) error {
	if r.Method == "Setstat" {
		return sftp.ErrSSHFxPermissionDenied
	}
	return n.FileCmder.Filecmd(r)
}

// Without the rights of the source, a file could be open to others, so its content stays here.
func TestHostRefusesRights(t *testing.T) {
	files := sftp.InMemHandler()
	files.FileCmd = noRights{files.FileCmd}
	near, far := net.Pipe()
	s := sftp.NewRequestServer(far, files)
	go func() { _ = s.Serve() }()
	c, err := sftp.NewClientPipe(near, near)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = near.Close(); _ = s.Close() })
	if f, err := (hostSide{c: c}).create("/secret", 0o600, nil); !errors.Is(err, fs.ErrPermission) || f != nil {
		t.Errorf("%v, %v", f, err)
	}
	if f, err := (hostSide{c: c}).create("/secret", 0, nil); err != nil {
		t.Error(err)
	} else {
		_ = f.Close()
	}
}
