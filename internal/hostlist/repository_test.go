package hostlist

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// repo creates a repository with files and returns its address and a function that
// changes them.
func repo(t *testing.T, files map[string]string) (address string, write func(map[string]string)) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	dir := t.TempDir()
	address, work := filepath.Join(dir, "lists.git"), filepath.Join(dir, "work")
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", args, out)
		}
	}
	git("init", "-q", "--bare", "-b", "main", address)
	git("clone", "-q", address, work)
	git("-C", work, "checkout", "-q", "-B", "main")
	write = func(files map[string]string) {
		t.Helper()
		for name, text := range files {
			file := filepath.Join(work, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		git("-C", work, "add", "-A")
		git("-C", work, "-c", "commit.gpgsign=false", "commit", "-qm", "x")
		git("-C", work, "push", "-q", "origin", "main")
	}
	if files != nil {
		write(files)
	}
	return address, write
}

const (
	infraList = "version: 1\njump_hosts: [{name: gate, address: gate.example.com, domains: [example.com]}]\nhosts: [{name: ns1.example.com, jump: gate}]\n"
	kundeList = "version: 1\nhosts: [{name: web01.example.net, jump: gate}]\n"
)

// A file can have tunnels alone, through the jump host of another file.
func TestLooksLikeList(t *testing.T) {
	for text, want := range map[string]bool{
		infraList: true,
		kundeList: true,
		"version: 1\ntunnels: [{name: grafana, host: gate, local_port: 3000, target: 'localhost:3000'}]\n": true,
		"version: 1\nsnippets: [{name: kernel, command: uname -r}]\n":                                      true,
		"snippets:\n  - name: [\n":           true,
		"version: 1\n":                       true,
		"tunnels:\n  - name: [\n":            true, // broken, somebody has to see why
		"version: 3\nservices: {}\n":         false,
		"- hosts: all\n":                     false,
		"tunnels: {}\nservices: {web: {}}\n": false,
	} {
		if looksLikeList([]byte(text)) != want {
			t.Errorf("want %v for:\n%s", want, text)
		}
	}
}

func TestBorrow(t *testing.T) {
	address, write := repo(t, map[string]string{
		"infra.yaml": infraList, "kunde1.yaml": kundeList, "broken.yaml": "version: 1\nhosts: [{nme: x}]\n",
		"compose.yaml": "version: 3\nservices: {}\n", "play.yml": "- hosts: all\n", "README.md": "hosts:\n",
	})
	state := t.TempDir()
	source := func(name string) Source {
		return Source{Name: name, Git: address, Path: name + ".yaml", Dir: filepath.Join(state, name)}
	}
	infra, kunde := source("infra"), source("kunde1")
	if err := infra.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	files, all, err := kunde.Files(t.Context()) // one fetch is enough for both
	var names []string
	for _, f := range files {
		names = append(names, f.Path)
	}
	if err != nil || !slices.Equal(names, []string{"broken.yaml", "infra.yaml", "kunde1.yaml"}) || files[0].Err == nil || len(all) != 6 {
		t.Fatalf("lists: %v of %v, %v", names, all, err)
	}
	l, err := kunde.Read(t.Context())
	if err != nil || len(l.JumpHosts) != 0 || len(l.Borrowed) != 1 || l.Borrowed[0].File != "infra.yaml" {
		t.Fatalf("%+v, %v", l, err)
	}
	if jumps := l.Diff(List{}).Jumps; len(jumps) != 1 || jumps[0] != "+ gate: gate.example.com (*.example.com), from infra.yaml" {
		t.Errorf("the preview does not say where the jump host comes from: %q", jumps)
	}
	if data, _ := l.Encode(); strings.Contains(string(data), "gate.example.com") {
		t.Errorf("the jump host is in the list itself:\n%s", data)
	}
	if err := kunde.Accept(l); err != nil {
		t.Fatal(err)
	}
	used, since := kunde.Accepted()
	if since.IsZero() || len(used.Borrowed) != 1 {
		t.Fatalf("taken over: %+v", used)
	}
	if all := l.Diff(used); !all.None() {
		t.Errorf("taken over, but still new: %q", all.All())
	}
	nobody := func(string) bool { return false }
	alone := Combine([]Named{kunde.Named(used)}, nobody)
	if text := alone.Render("kunde1", nobody); len(alone.Hosts) != 1 || !strings.Contains(text, "HostName gate.example.com") || strings.Contains(text, "ns1") {
		t.Errorf("only the jump host may come along:\n%s", text)
	}

	// If the other list is in use as well, there is one jump host, and its state there counts.
	old := parse(t, strings.ReplaceAll(infraList, "gate.example.com", "old.example.com"))
	for _, order := range [][]Named{{kunde.Named(used), infra.Named(old)}, {infra.Named(old), kunde.Named(used)}} {
		both := Combine(order, nobody)
		if len(both.JumpHosts) != 1 || both.JumpHosts[0].Address != "old.example.com" || len(both.Hosts) != 2 || len(both.Notes) > 0 {
			t.Errorf("both lists: %+v", both)
		}
	}
	// A foreign one of the same name never gets the hosts.
	other := Named{Name: "other", List: parse(t, strings.ReplaceAll(infraList, "gate.example.com", "evil.example.org"))}
	if got := Combine([]Named{other, kunde.Named(used)}, nobody); len(got.Hosts) != 1 || len(got.Notes) != 1 {
		t.Errorf("the jump host of another repository: %+v", got)
	}

	// The change of a jump host is a change of every list that uses it. Two different
	// ones are reported.
	write(map[string]string{"mgmt.yaml": strings.ReplaceAll(infraList, "gate.example.com", "mgmt.example.com")})
	if err := kunde.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	l, err = kunde.Read(t.Context())
	if jumps := l.Diff(used).Jumps; err != nil || len(jumps) != 1 || !strings.Contains(jumps[0], "another one in infra.yaml than in mgmt.yaml") {
		t.Errorf("%q, %v", jumps, err)
	}
	if l.HasJump("gate") {
		t.Error("nobody can tell which one is meant")
	}
	if got := Combine([]Named{kunde.Named(l)}, nobody); len(got.Hosts) != 0 || len(got.JumpHosts) != 0 || len(got.Notes) != 1 {
		t.Errorf("guessed: %+v", got)
	}
	if got := Combine([]Named{kunde.Named(l)}, func(n string) bool { return n == "gate" }); len(got.Hosts) != 1 {
		t.Errorf("the own config decides: %+v", got)
	}

	copies := filepath.Join(state, ".repositories")
	if err := kunde.Forget(true); err != nil {
		t.Error(err)
	}
	if left, _ := os.ReadDir(copies); len(left) != 1 {
		t.Error("infra still needs the repository")
	}
	Tidy(state, nil)
	left, _ := os.ReadDir(copies)
	if len(left) != 1 {
		t.Fatal("another ssc may be looking at it")
	}
	yesterday := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(filepath.Join(copies, left[0].Name()), yesterday, yesterday); err != nil {
		t.Fatal(err)
	}
	Tidy(state, []Source{infra})
	if left, _ := os.ReadDir(copies); len(left) != 1 {
		t.Error("removed one in use")
	}
	Tidy(state, nil)
	if left, _ := os.ReadDir(copies); len(left) != 0 {
		t.Error("the copy is still there")
	}
}

// At the start, ssc fetches its lists while somebody already adds another one from the same
// repository. Git itself refuses two fetches at once into a shallow copy.
func TestFetchAtOnce(t *testing.T) {
	address, write := repo(t, nil)
	slashed := filepath.ToSlash(address)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed // C:/
	}
	s := Source{Name: "a", Git: "file://" + slashed, Dir: filepath.Join(t.TempDir(), "a")} // a plain path ignores the depth
	for i := range 5 {
		write(map[string]string{"hosts.yaml": fmt.Sprintf("version: 1\nhosts:\n  - name: web%d\n", i)})
		errs := make(chan error)
		for range 4 {
			go func() { errs <- s.Probe(t.Context(), nil, false).Read }()
		}
		for range 4 {
			if err := <-errs; err != nil {
				t.Errorf("round %d: %v", i, err)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	free, err := s.lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	for what, err := range map[string]error{
		"fetch":   s.Fetch(ctx),
		"login":   s.Probe(ctx, &Terminal{}, false).Read,
		"publish": s.Publish(ctx, nil, "", nil, nil, nil),
	} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: the end of ssc has to end the waiting, got %v", what, err)
		}
	}
	free()
}

func TestProbe(t *testing.T) {
	address, _ := repo(t, map[string]string{"infra.yaml": infraList})
	s := Source{Name: "x", Git: address, Dir: filepath.Join(t.TempDir(), "x")}
	for _, terminal := range []*Terminal{nil, {In: strings.NewReader(""), Out: io.Discard, ErrOut: io.Discard}} {
		if f := s.Probe(t.Context(), terminal, true); f.Read != nil || f.Write != nil || len(f.Files) != 1 {
			t.Errorf("%+v", f)
		}
	}
	if out, _ := exec.Command("git", "--git-dir="+address, "for-each-ref").Output(); strings.Count(string(out), "\n") != 1 {
		t.Errorf("the check has left something:\n%s", out)
	}
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+address+"-elsewhere.pushInsteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", address)
	if f := s.Probe(t.Context(), nil, true); f.Read != nil || f.Write == nil {
		t.Errorf("only to read: %+v", f)
	}
	s.Git += "-gone"
	if f := s.Probe(t.Context(), nil, true); f.Read == nil {
		t.Error("a repository that is not there")
	}

	empty, _ := repo(t, nil)
	s.Git = empty
	t.Setenv("GIT_CONFIG_COUNT", "0")
	if f := s.Probe(t.Context(), nil, true); f.Read != nil || f.Write != nil || len(f.Files) != 0 {
		t.Errorf("an empty repository: %+v", f)
	}

	file := Source{Name: "x", File: filepath.Join(t.TempDir(), "hosts.yaml")}
	if f := file.Probe(t.Context(), nil, true); !isMissing(f.Read) || f.Write != nil {
		t.Errorf("a new file: %+v", f)
	}
	file.File = filepath.Join(filepath.Dir(file.File), "gone", "hosts.yaml")
	if f := file.Probe(t.Context(), nil, true); !isMissing(f.Read) || f.Write == nil {
		t.Errorf("no folder: %+v", f)
	}
}

func TestProbeRemote(t *testing.T) {
	for _, shell := range []string{"sh", "bash", "zsh", "fish", "tcsh"} {
		t.Run(shell, func(t *testing.T) {
			s, file := remoteSource(t, shell)
			program, _ := os.ReadFile(s.Resolver.SSH) // without its greeting, which Read would not take either
			if err := os.WriteFile(s.Resolver.SSH, []byte(strings.Replace(string(program), "echo Welcome\n", "", 1)), 0o700); err != nil {
				t.Fatal(err)
			}
			if f := s.Probe(t.Context(), nil, true); !isMissing(f.Read) || f.Write != nil {
				t.Errorf("a new file: %+v", f)
			}
			if err := os.WriteFile(file, []byte(infraList), 0o600); err != nil {
				t.Fatal(err)
			}
			if f := s.Probe(t.Context(), nil, true); f.Read != nil || f.Write != nil || len(f.List.Hosts) != 1 {
				t.Errorf("%+v", f)
			}
			s.Path = filepath.Join(filepath.Dir(file), "gone", "hosts.yaml")
			if f := s.Probe(t.Context(), nil, true); !isMissing(f.Read) || f.Write == nil {
				t.Errorf("no folder: %+v", f)
			}
		})
	}
}

func TestCreate(t *testing.T) {
	address, _ := repo(t, map[string]string{"infra.yaml": infraList, "README.md": "keep\n"})
	s := Source{Name: "kunde1", Git: address, Path: "kunde1.yaml", Dir: filepath.Join(t.TempDir(), "kunde1")}
	f := s.Probe(t.Context(), nil, true)
	if both := s.Pipelines(t.Context(), f, s.Path, ""); len(both) != 2 {
		t.Fatalf("nobody knows which one fits: %+v", both)
	}
	s.Git = strings.Replace(address, "lists.git", "gitlab.git", 1)
	if err := os.Rename(address, s.Git); err != nil {
		t.Fatal(err)
	}
	f = s.Probe(t.Context(), nil, true)
	p := s.Pipelines(t.Context(), f, s.Path, "v0.2.0")
	if len(p) != 1 || p[0].Path != ".gitlab-ci.yml" || p[0].Exists || !strings.Contains(p[0].Text, "check-list ./*.yaml\n") || !strings.Contains(p[0].Text, "/v0.2.0/ssc_0.2.0_linux_amd64.tar.gz") {
		t.Fatalf("%+v", p)
	}
	l := parse(t, kundeList).Near(f.Files)
	if !l.HasJump("gate") {
		t.Error("infra.yaml has the jump host")
	}
	create := func(c Create) error { return s.Publish(t.Context(), c, "", nil, io.Discard, io.Discard) }
	if err := create(Create{Name: "kunde1", List: l, Pipeline: &p[0]}); err != nil {
		t.Fatal(err)
	}
	if err := create(Create{Name: "kunde1", List: l}); err == nil {
		t.Error("the list exists by now")
	}
	f = s.Probe(t.Context(), nil, true)
	if want := []string{".gitlab-ci.yml", "README.md", "infra.yaml", "kunde1.yaml"}; !slices.Equal(f.Paths, want) {
		t.Errorf("files: %v", f.Paths)
	}
	if again := s.Pipelines(t.Context(), f, "x.yaml", ""); len(again) != 0 {
		t.Errorf("the lists are checked already: %+v", again)
	}
	// Even if somebody else was faster, a pipeline is never replaced.
	other := p[0]
	other.Text = "other: {}\n"
	s.Path = "empty.yaml"
	if err := create(Create{Name: "empty", Pipeline: &other}); err != nil {
		t.Fatal(err)
	}
	if text, _ := s.git(t.Context(), "cat-file", "blob", fetchedRef+":.gitlab-ci.yml").Output(); string(text) != p[0].Text {
		t.Errorf("replaced:\n%s", text)
	}
}

func TestChecked(t *testing.T) {
	f := Found{Files: []File{{Path: "infra.yaml"}, {Path: "teams/a.yml"}}, Paths: []string{".gitlab-ci.yml", "infra.yaml", "teams/a.yml", "teams/values.yml"}}
	if got := checked(f, "kunde1.yaml"); got != "./*.yaml teams/a.yml" {
		t.Error(got)
	}
	if got := checked(Found{}, "my lists/a.yaml"); got != "'my lists'/*.yaml" {
		t.Error(got)
	}
	for file, ok := range map[string]bool{"a.yaml": true, "x/a.yml": true, "a": false, "../a.yaml": false, "/a.yaml": false, ".a.yaml": false, "x//a.yaml": false} {
		if (ValidPath(file) == "") != ok {
			t.Errorf("%s: %q", file, ValidPath(file))
		}
	}
}
