package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/sshtest"
)

// lab has the hosts web01 and web02 with SFTP, old without it, noisy, which prints a text at the
// login, and off, where nobody answers.
func lab(t *testing.T) (s *Session, on map[string]fleet.Target) {
	t.Helper()
	s = &Session{SSH: sshconfig.Resolver{Config: sshtest.Lab(t, "noisy")}}
	t.Cleanup(s.Close)
	on = map[string]fleet.Target{}
	for _, name := range []string{"web01", "web02", "old", "noisy", "off"} {
		on[name] = fleet.Target{Host: name}
	}
	return s, on
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func results(run *fleet.Run) map[string]fleet.Result {
	out := map[string]fleet.Result{}
	for r := range run.Results {
		out[r.Host] = r
	}
	run.Wait()
	return out
}

func check(t *testing.T, s *Session, job Job, targets ...fleet.Target) []Plan {
	t.Helper()
	plans, err := s.Check(t.Context(), targets, job)
	if err != nil {
		t.Fatal(err)
	}
	return plans
}

// unix skips what needs a host with a shell and paths of Unix.
func unix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the host of this test is this computer, which has no paths of Unix")
	}
}

// useRsync takes a certain rsync: that of macOS has to work too where Homebrew has another one.
func useRsync(t *testing.T, s *Session, program string) {
	t.Helper()
	s.look()
	switch program {
	case "ssc": // by itself
		s.rsync = noRsync
		return
	case "rsync":
		if !s.HasRsync() {
			t.Skip("no rsync")
		}
		return
	}
	said, _ := exec.Command(program, "--version").Output()
	if s.rsyncProgram, s.rsync = program, kindOf(string(said)); s.rsync == noRsync {
		if runtime.GOOS == "darwin" {
			t.Fatalf("macOS has an rsync: %s", said)
		}
		t.Skip("no " + program)
	}
}

// oddNames would all go wrong if a shell or a pattern got hold of them.
var oddNames = []string{"with space.txt", "star*.txt", "a[1].txt", `quote'".txt`, "$HOME.txt", "-rf", `back\slash`, "umlaut-ä.txt", "semi;colon&.txt"}

func TestUploadAndDownload(t *testing.T) {
	unix(t)
	for _, with := range []string{"scp", "rsync", "/usr/bin/rsync", "ssc"} {
		t.Run(with, func(t *testing.T) {
			s, on := lab(t)
			rsync := with != "scp"
			if rsync {
				useRsync(t, s, with)
			}
			here, there, back := t.TempDir(), t.TempDir(), t.TempDir()
			for _, name := range oddNames {
				write(t, filepath.Join(here, name), "new "+name)
			}
			write(t, filepath.Join(here, "star-trap.txt"), "nobody asked for this")
			write(t, filepath.Join(here, "assets", "deep", "app.js"), "code")
			to := filepath.Join(there, "sub dir")
			write(t, filepath.Join(to, "assets", "deep", "app.js"), "old")
			write(t, filepath.Join(to, "assets", "stays.txt"), "stays")

			names := append([]string{"assets"}, oddNames...)
			plans := check(t, s, Job{Up: true, From: here, Names: names, To: to}, on["web01"])
			p := plans[0]
			if p.Skip != "" || p.Missing || p.Blind || len(p.Files) != len(names) {
				t.Fatalf("%+v", p)
			}
			if old := p.Replaces(); len(old) != 1 || old[0].Path != "assets/deep/app.js" || old[0].Old.Size != 3 {
				t.Fatalf("replaces %+v", old)
			}
			if got := results(s.Start(t.Context(), plans, !rsync))["web01"]; got.State != fleet.Done {
				t.Fatalf("%+v", got)
			}
			for _, name := range oddNames {
				if read(t, filepath.Join(to, name)) != "new "+name {
					t.Errorf("%s is wrong", name)
				}
			}
			if read(t, filepath.Join(to, "assets", "deep", "app.js")) != "code" || read(t, filepath.Join(to, "assets", "stays.txt")) != "stays" {
				t.Error("the folder was not merged")
			}
			if _, err := os.Stat(filepath.Join(to, "star-trap.txt")); err == nil {
				t.Error("a star was expanded")
			}

			// The other way, from two hosts that have the same files.
			write(t, filepath.Join(to, "star-trap.txt"), "nobody asked for this")
			plans = check(t, s, Job{From: to, Names: names, To: back, Apart: true}, on["web01"], on["web02"])
			for host, got := range results(s.Start(t.Context(), plans, !rsync)) {
				if got.State != fleet.Done {
					t.Fatalf("%+v", got)
				}
				for _, name := range oddNames {
					if read(t, filepath.Join(back, host, name)) != "new "+name {
						t.Errorf("%s of %s is wrong", name, host)
					}
				}
				if _, err := os.Stat(filepath.Join(back, host, "star-trap.txt")); err == nil {
					t.Error("a star was expanded")
				}
			}
			for _, p := range check(t, s, Job{From: to, Names: names, To: back, Apart: true}, on["web01"]) {
				if len(p.Changes()) != 0 {
					t.Errorf("after copying: %+v", p.Changes())
				}
				if old := p.Replaces(); len(old) != len(names)+1 || !old[0].Same(*old[0].Old) {
					t.Errorf("after copying: %+v", old)
				}
			}
		})
	}
}

func TestMissingFolder(t *testing.T) {
	unix(t)
	s, on := lab(t)
	here, there := t.TempDir(), filepath.Join(t.TempDir(), "a", "b")
	write(t, filepath.Join(here, "x"), "x")
	job := Job{Up: true, From: here, Names: []string{"x"}, To: there}
	plans := check(t, s, job, on["web01"])
	if !plans[0].Missing || plans[0].Skip != "" {
		t.Fatalf("%+v", plans[0])
	}
	if s.HasRsync() {
		if got := s.Try(t.Context(), plans)[0]; len(got.Changes) != 1 || !got.Changes[0].New {
			t.Errorf("trial %+v", got)
		}
	}
	if got := results(s.Start(t.Context(), plans, true))["web01"]; got.State != fleet.Done || read(t, filepath.Join(there, "x")) != "x" {
		t.Errorf("%+v", got)
	}
	if p := check(t, s, Job{From: "/nope/nope", Names: []string{"x"}, To: here}, on["web01"])[0]; p.Skip == "" {
		t.Errorf("a download from nowhere: %+v", p)
	}
	if p := check(t, s, Job{From: there, Names: []string{"other"}, To: here}, on["web01"])[0]; p.Skip == "" {
		t.Errorf("a download of nothing: %+v", p)
	}
	job.Names = []string{"gone"}
	if _, err := s.Check(t.Context(), []fleet.Target{on["web01"]}, job); err == nil {
		t.Error("a file that is gone")
	}
	job.Names, job.To = []string{"x"}, filepath.Join(there, "x")
	if p := check(t, s, job, on["web01"])[0]; p.Skip == "" {
		t.Errorf("into a file: %+v", p)
	}
}

func TestTrial(t *testing.T) {
	unix(t)
	for _, program := range []string{"rsync", "/usr/bin/rsync", "ssc"} {
		t.Run(program, func(t *testing.T) { trial(t, program) })
	}
}

func trial(t *testing.T, program string) {
	t.Helper()
	s, on := lab(t)
	useRsync(t, s, program)
	here, there := t.TempDir(), t.TempDir()
	for _, name := range []string{"same", "changed", "new"} {
		write(t, filepath.Join(here, "d", name), name)
	}
	then := time.Now().Add(-time.Hour).Truncate(time.Second)
	write(t, filepath.Join(there, "d", "same"), "same")
	write(t, filepath.Join(there, "d", "changed"), "old")
	for _, p := range []string{filepath.Join(here, "d", "same"), filepath.Join(there, "d", "same")} {
		if err := os.Chtimes(p, then, then); err != nil {
			t.Fatal(err)
		}
	}
	plans := check(t, s, Job{Up: true, From: here, Names: []string{"d"}, To: there}, on["web01"], on["web02"])
	for _, got := range s.Try(t.Context(), plans) {
		if got.Err != "" || !slices.Equal(got.Changes, []Change{{Path: "d/changed"}, {Path: "d/new", New: true}}) {
			t.Errorf("%+v", got)
		}
	}
	if read(t, filepath.Join(there, "d", "changed")) != "old" {
		t.Error("a trial has changed a file")
	}
	plans[0].Names = []string{"gone"}
	if got := s.Try(t.Context(), plans[:1])[0]; got.Err == "" {
		t.Errorf("a trial that fails: %+v", got)
	}
}

// Links at the target stay, because ssc follows them and rsync would not.
func TestLinksAtTheTarget(t *testing.T) {
	unix(t)
	s, on := lab(t)
	if !s.HasRsync() {
		t.Skip("no rsync")
	}
	here, there, behind := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, filepath.Join(here, "d", "x"), "new")
	write(t, filepath.Join(here, "f"), "new")
	write(t, filepath.Join(behind, "f"), "before")
	for link, to := range map[string]string{"d": behind, "f": filepath.Join(behind, "f")} {
		if err := os.Symlink(to, filepath.Join(there, link)); err != nil {
			t.Fatal(err)
		}
	}
	plans := check(t, s, Job{Up: true, From: here, Names: []string{"d", "f"}, To: there}, on["web01"])
	if old := plans[0].Replaces(); len(old) != 1 || plans[0].NoRsync == "" || s.Way(plans[0], false) != Direct || s.Way(plans[0], true) != Scp {
		t.Errorf("%+v", plans[0])
	}
	if got := results(s.Start(t.Context(), plans, false))["web01"]; got.State != fleet.Done {
		t.Fatalf("%+v", got)
	}
	if read(t, filepath.Join(behind, "x")) != "new" || read(t, filepath.Join(behind, "f")) != "new" {
		t.Error("the links were not followed")
	}
}

func TestHostWithTextAtLogin(t *testing.T) {
	unix(t)
	s, on := lab(t)
	for range 2 {
		_, err := s.On(on["noisy"]).Home(t.Context())
		if err == nil || errors.Is(err, ErrNoSFTP) || !strings.HasSuffix(err.Error(), "~/.bashrc: Welcome to noisy") {
			t.Fatal(err)
		}
	}
	here := t.TempDir()
	write(t, filepath.Join(here, "f"), "x")
	plans := check(t, s, Job{Up: true, From: here, Names: []string{"f"}, To: t.TempDir()}, on["noisy"])
	if plans[0].Blind || !strings.Contains(plans[0].Skip, "Welcome") {
		t.Errorf("%+v", plans[0])
	}
}

func TestHostWithoutSFTP(t *testing.T) {
	unix(t)
	s, on := lab(t)
	if _, err := s.On(on["old"]).Home(t.Context()); !errors.Is(err, ErrNoSFTP) {
		t.Fatal(err)
	}
	here, there, back := t.TempDir(), t.TempDir(), t.TempDir()
	for _, name := range oddNames {
		write(t, filepath.Join(here, name), name)
	}
	plans := check(t, s, Job{Up: true, From: here, Names: oddNames, To: there}, on["old"])
	if !plans[0].Blind || plans[0].Skip != "" {
		t.Fatalf("%+v", plans[0])
	}
	if _, err := exec.LookPath("scp"); err != nil {
		t.Skip("no scp")
	}
	if got := results(s.Start(t.Context(), plans, true))["old"]; got.State != fleet.Done {
		t.Fatalf("%+v", got)
	}
	plans = check(t, s, Job{From: there, Names: oddNames, To: back}, on["old"])
	if got := results(s.Start(t.Context(), plans, true))["old"]; got.State != fleet.Done {
		t.Fatalf("%+v", got)
	}
	for _, name := range oddNames {
		if read(t, filepath.Join(back, name)) != name {
			t.Errorf("%s is wrong", name)
		}
	}
}

func TestWhatGoesWrong(t *testing.T) {
	unix(t)
	s, on := lab(t)
	here := t.TempDir()
	write(t, filepath.Join(here, "x"), "x")
	job := Job{Up: true, From: here, Names: []string{"x"}, To: "/"}
	plans := check(t, s, job, on["off"])
	if !strings.Contains(plans[0].Skip, "refused") {
		t.Errorf("%+v", plans[0])
	}
	for _, rsync := range []bool{false, s.HasRsync()} {
		plans[0].Skip = ""
		if got := results(s.Start(t.Context(), plans, !rsync))["off"]; got.State != fleet.Disconnected || !strings.Contains(got.Reason, "refused") {
			t.Errorf("rsync=%v: %+v", rsync, got)
		}
		gone := check(t, s, job, on["web01"])
		gone[0].Names, gone[0].Skip = []string{"gone"}, ""
		if got := results(s.Start(t.Context(), gone, !rsync))["web01"]; got.State != fleet.Failed || !strings.Contains(got.Text, "No such file") {
			t.Errorf("rsync=%v: %+v", rsync, got)
		}
	}
	if os.Getuid() != 0 {
		if p := check(t, s, job, on["web01"])[0]; p.Skip == "" {
			t.Errorf("no right to write: %+v", p)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Check(ctx, []fleet.Target{on["web01"]}, job); err == nil {
		t.Error("stopped, but without an error")
	}
	if got := results(s.Start(ctx, plans, true))["off"]; got.State != fleet.Skipped {
		t.Errorf("stopped before: %+v", got)
	}
}

// TestLostConnection ends the connection between two questions.
func TestLostConnection(t *testing.T) {
	unix(t)
	s, on := lab(t)
	r := s.On(on["web01"])
	if _, err := r.Home(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.link("web01", false).stop()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "b"), "")
	write(t, filepath.Join(dir, ".a"), "")
	write(t, filepath.Join(dir, "z", "x"), "")
	if err := os.Symlink(filepath.Join(dir, "z"), filepath.Join(dir, "y")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nowhere", filepath.Join(dir, "c")); err != nil {
		t.Fatal(err)
	}
	for _, in := range []Place{r, Local{}} {
		list, err := in.List(t.Context(), dir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range list {
			names = append(names, fmt.Sprint(e.Name, e.Dir))
		}
		if got := strings.Join(names, " "); got != "ytrue ztrue bfalse cfalse .afalse" {
			t.Errorf("%T: %s", in, got)
		}
		if _, err := in.List(t.Context(), filepath.Join(dir, "nope")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%T: %v", in, err)
		}
		if in.Up("/") != "" || in.Up("/a") != "/" || in.Up("/a/b") != "/a" || in.Join("/a", "b") != "/a/b" {
			t.Errorf("%T: the folder above", in)
		}
	}
}

// TestManyFiles stops to look at some point, also in a link that leads back.
func TestManyFiles(t *testing.T) {
	unix(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "d", "x"), "")
	if err := os.Symlink(filepath.Join(dir, "d"), filepath.Join(dir, "d", "again")); err != nil {
		t.Fatal(err)
	}
	if _, _, more, err := walk(t.Context(), Local{}, dir, []string{"d"}); err != nil {
		t.Errorf("%v %v", more, err)
	}
	for i := range maxFiles + 1 {
		write(t, filepath.Join(dir, "d", strconv.Itoa(i)), "")
	}
	if files, _, more, err := walk(t.Context(), Local{}, dir, []string{"d"}); err != nil || !more || len(files) != maxFiles {
		t.Errorf("%d %v %v", len(files), more, err)
	}
}

func TestArguments(t *testing.T) {
	home, err := sshconfig.HomeDir()
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no home directory of Unix")
	}
	s := &Session{}
	s.look()
	s.rsyncProgram = "rsync"
	up := Plan{Host: "web01", Job: Job{Up: true, From: filepath.Join(home, "my files"), To: "/srv/w*w"}, Names: []string{"a"}}
	down := Plan{Host: "::1", Job: Job{From: "/srv/it's"}, Names: []string{"a*"}, Into: home}
	blind, without := up, up
	blind.Blind, without.NoRsync = true, "none there"
	for _, c := range []struct {
		version     int
		plan        Plan
		rsync       rsyncKind
		want, never string
	}{
		{9, up, noRsync, `scp -rp -- ~/'my files/a' 'web01:/srv/w*w/'`, "-O"},
		{9, blind, noRsync, `scp -rp -O -- ~/'my files/a' 'web01:/srv/w\*w/'`, ""},
		{8, up, noRsync, `scp -rp -- ~/'my files/a' 'web01:/srv/w\*w/'`, "-O"},
		{9, down, noRsync, `scp -rp -- '[::1]:/srv/it'\''s/a\*' ~/`, ""},
		{8, down, noRsync, `scp -rp -- '[::1]:/srv/it\'\''s/a\*' ~/`, ""},
		{rsync: newRsync, plan: up, want: `rsync -rLptzK --protect-args --info=progress2 -- ~/'my files/a' 'web01:/srv/w\*w/'`},
		{rsync: middleRsync, plan: up, want: `rsync -rLptzK --protect-args -- ~/'my files/a' 'web01:/srv/w\*w/'`},
		{rsync: oldRsync, plan: up, want: `rsync -rLptK -- ~/'my files/a' 'web01:/srv/w\*w/'`},
		{rsync: oldRsync, plan: down, want: `rsync -rLptK -- '[::1]:/srv/it\'\''s/a\*' ~/`},
		{version: 9, rsync: newRsync, plan: without, want: `scp -rp -- ~/'my files/a' 'web01:/srv/w*w/'`},
	} {
		way := Scp
		if c.rsync != noRsync && c.plan.NoRsync == "" {
			way = Rsync
		}
		s.scp, s.rsync = [2]int{c.version, 0}, c.rsync
		if got := s.Command(c.plan, way); got != c.want || c.never != "" && strings.Contains(got, c.never) {
			t.Errorf("%d: %s\nwant %s", c.version, got, c.want)
		}
	}
	for host, want := range map[string]string{"web01": "web01", "a:b/c": "a_b_c", "..": "_"} {
		if got := folderFor(host); got != want {
			t.Errorf("%s: %s", host, got)
		}
	}
	for text, want := range map[string][2]int{"OpenSSH_9.6p1 Ubuntu": {9, 6}, "OpenSSH_for_Windows_8.1p1, LibreSSL": {8, 1}, "Sun": {}} {
		if got := version(sshVersion, text); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
	for text, want := range map[string]rsyncKind{
		"rsync  version 3.2.7  protocol version 31":                                newRsync,
		"rsync  version v3.4.1  protocol version 32":                               newRsync,
		"rsync  version 3.0.9  protocol version 30":                                middleRsync,
		"ssc-unix\nopenrsync: protocol version 29\nrsync version 2.6.9 compatible": oldRsync,
		"sh: rsync: not found":                                                     noRsync,
	} {
		if got := kindOf(text); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
}

// The rsync of Homebrew comes before that of macOS, also outside of PATH.
func TestFindRsync(t *testing.T) {
	unix(t)
	dir := t.TempDir()
	fake := func(name, says string) string {
		path := filepath.Join(dir, name, "rsync")
		write(t, path, "#!/bin/sh\necho '"+says+"'\n")
		if err := os.Chmod(path, 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	mac, brew := fake("mac", "rsync version 2.6.9 compatible"), fake("brew", "rsync  version 3.4.1  protocol version 32")
	broken, gone := fake("broken", ""), filepath.Join(dir, "gone", "rsync")
	for _, c := range []struct {
		path    string
		before  []string
		program string
		kind    rsyncKind
	}{
		{mac, []string{gone, brew}, brew, newRsync},
		{brew, []string{brew}, "rsync", newRsync},
		{mac, []string{broken, gone}, "rsync", oldRsync},
		{gone, nil, "rsync", noRsync},
	} {
		t.Setenv("PATH", filepath.Dir(c.path))
		if program, kind := findRsync(t.Context(), c.before); program != c.program || kind != c.kind {
			t.Errorf("%+v: %s, %d", c, program, kind)
		}
	}
}

// What rsync says after ssh has given up is not the reason, also in the words of openrsync.
func TestAfterSSH(t *testing.T) {
	for text, want := range map[string]bool{
		"rsync(6634): error: unexpected end of file":         true,
		"rsync error: unexplained error (code 255)":          true,
		"ssh: connect to host a port 22: Connection refused": false,
	} {
		if after.MatchString(text) != want {
			t.Errorf("%s: not %v", text, want)
		}
	}
}

// rsync either waits for the code of ssh or only sees that the connection is gone.
func TestNoShell(t *testing.T) {
	end := "\nrsync: connection unexpectedly closed (0 bytes received so far) [sender]\nrsync error: error in rsync protocol data stream (code 12) at io.c(303) [sender=3.5.2]"
	for text, want := range map[string]bool{
		"rsync error: unexplained error (code 255) at io.c(303)":              true,
		"ssh: connect to host 192.0.2.1 port 22: Connection refused" + end:    true,
		"Banner\nme@192.0.2.1: Permission denied (publickey,password)." + end: true,
		"bash: line 1: rsync: command not found" + end:                        false,
		"rsync: [sender] link_stat \"/x\" failed: No such file or directory":  false,
		"rsync: [receiver] mkstemp \"/x\" failed: Permission denied (13)":     false,
	} {
		if noShell.MatchString(text) != want {
			t.Errorf("%s: not %v", text, want)
		}
	}
}

func TestProgress(t *testing.T) {
	var got []string
	w := &progress{tell: func(s string) { got = append(got, s) }}
	for _, text := range []string{"\r         32,768   3%    0.00kB/s    0:00:00  ", "\r  1 3%  1kB/s ", "\r 900  40%  1kB/s \r 1000 100%  1kB/s (xfr#1)"} {
		_, _ = w.Write([]byte(text))
	}
	if strings.Join(got, " ") != "3 100" {
		t.Error(got)
	}
}

func TestHas(t *testing.T) {
	s, on := lab(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "file"), "")
	web := s.On(on["web01"])
	if err := web.Has(t.Context(), dir); err != nil {
		t.Error(err)
	}
	for _, name := range []string{"file", "nothing"} {
		if err := web.Has(t.Context(), filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if here, err := (Local{}).Home(t.Context()); err != nil || here == "" {
		t.Errorf("%q, %v", here, err)
	}
}

// Where the folder cannot be created, nothing is copied.
func TestFolderCannotBeCreated(t *testing.T) {
	s, on := lab(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a"), "text")
	to := filepath.Join(dir, "a", "b")
	up := Plan{Target: on["web01"], Job: Job{Up: true, From: dir, To: to}, Names: []string{"a"}, Missing: true}
	down := Plan{Target: on["web02"], Job: Job{From: dir, To: to}, Into: to, Names: []string{"a"}}
	for r := range s.Start(t.Context(), []Plan{up, down}, true).Results {
		if r.State.Ended() && (r.State != fleet.Failed || !strings.HasPrefix(r.Text, "The folder cannot be created")) {
			t.Errorf("%+v", r)
		}
	}
}
