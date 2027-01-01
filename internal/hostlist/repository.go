package hostlist

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/NemesisRE/ssc/internal/i18n"
)

// A repository can have several lists, one file for each topic. They share one copy
// here, so that one fetch and one login are enough for all of them.

// maxFiles limits the files of a repository that ssc looks into.
const maxFiles = 500

// File is a list in a repository.
type File struct {
	Path string
	List List
	Err  error // why it is not valid
}

// Borrowed is a jump host that the hosts of a list need, but which only another file
// of the same repository has.
type Borrowed struct {
	JumpHost `yaml:",inline"`

	File string `yaml:"file"`
	// Other is a further file that means another machine by the same name. Nobody can
	// tell which one is right, so ssc uses neither.
	Other string `yaml:"other,omitempty"`
}

// BorrowedNetwork is a network that entries of a list need, but which only another file
// of the same repository defines.
type BorrowedNetwork struct {
	Network `yaml:",inline"`

	File  string `yaml:"file"`
	Other string `yaml:"other,omitempty"`
}

// repository is the copy that all lists with the same address share. No list can
// have its folder, because names do not start with a dot.
func (s Source) repository() string {
	sum := sha256.Sum256([]byte(s.Git))
	return filepath.Join(filepath.Dir(s.Dir), ".repositories", hex.EncodeToString(sum[:8])+".git")
}

// fetches has a channel for each repository, which is full while one fetch uses it.
var fetches sync.Map

// lock waits until no other part of ssc fetches into the same repository. Git would end with
// "shallow file has changed since we read it".
func (s Source) lock(ctx context.Context) (free func(), err error) {
	one, _ := fetches.LoadOrStore(s.repository(), make(chan struct{}, 1))
	busy := one.(chan struct{})
	select {
	case busy <- struct{}{}:
		return func() { <-busy }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s Source) git(ctx context.Context, args ...string) *exec.Cmd {
	// Bare: the files are never checked out, so no hook or filter can run.
	return exec.CommandContext(ctx, "git", append([]string{"--git-dir=" + s.repository()}, args...)...) //nolint:gosec // no shell
}

// repoPath is the file in the repository.
func (s Source) repoPath() string { return cmp.Or(s.Path, DefaultPath) }

func isYAML(file string) bool {
	ext := strings.ToLower(path.Ext(file))
	return ext == ".yaml" || ext == ".yml"
}

// Files returns the lists in the repository as it was fetched last, and the paths of
// all files.
func (s Source) Files(ctx context.Context) (lists []File, all []string, err error) {
	if s.git(ctx, "rev-parse", "--quiet", "--verify", fetchedRef).Run() != nil {
		return nil, nil, nil // empty
	}
	out, err := s.output(s.git(ctx, "ls-tree", "-r", "-l", "-z", fetchedRef))
	if err != nil {
		return nil, nil, err
	}
	var ask strings.Builder
	for line := range strings.SplitSeq(out, "\x00") {
		about, file, ok := strings.Cut(line, "\t") // mode, type, object, size
		if !ok {
			continue
		}
		all = append(all, file)
		f := strings.Fields(about)
		if len(f) != 4 || !strings.HasPrefix(f[0], "100") || !isYAML(file) || len(lists) == maxFiles {
			continue
		}
		if size, err := strconv.Atoi(f[3]); err != nil || size > maxFile {
			continue
		}
		lists = append(lists, File{Path: file})
		ask.WriteString(f[2] + "\n")
	}
	if len(lists) == 0 {
		return nil, all, nil
	}
	cat := s.git(ctx, "cat-file", "--batch")
	cat.Stdin = strings.NewReader(ask.String())
	data, err := cat.Output()
	if err != nil {
		return nil, nil, err
	}
	in := bufio.NewReader(strings.NewReader(string(data)))
	for i := range lists {
		head, err := in.ReadString('\n')
		if err != nil {
			return nil, nil, err
		}
		f := strings.Fields(head)
		size, err := strconv.Atoi(f[len(f)-1])
		if err != nil {
			return nil, nil, err
		}
		text := make([]byte, size+1) // with the line break behind it
		if _, err := io.ReadFull(in, text); err != nil {
			return nil, nil, err
		}
		if !looksLikeList(text) {
			lists[i].Path = ""
			continue
		}
		lists[i].List, lists[i].Err = Parse(text[:size])
	}
	return slices.DeleteFunc(lists, func(f File) bool { return f.Path == "" }), all, nil
}

// looksLikeList tells a list from other YAML files, such as those of a pipeline or of
// Ansible. A list that is not valid still counts, so that somebody can see why.
func looksLikeList(text []byte) bool {
	var top map[string]yaml.Node
	if yaml.Unmarshal(text, &top) != nil {
		return listKey.Match(text)
	}
	_, versioned := top["version"]
	_, networks := top[keyNetworks]
	_, hosts := top[keyHosts]
	_, jumps := top[keyJumps]
	_, tunnels := top[keyTunnels]
	_, snippets := top[keySnippets]
	return versioned && (networks || hosts || jumps || tunnels || snippets || len(top) == 1)
}

var listKey = regexp.MustCompile(`(?m)^(networks|hosts|jump_hosts|tunnels|snippets):`)

// borrow finds the jump hosts and networks that l needs from the other files of the repository.
func (s Source) borrow(ctx context.Context, l *List) error {
	files, _, err := s.Files(ctx)
	if err != nil {
		return err
	}
	l.near = nearby(files, s.repoPath())
	l.Borrowed = nil
	for _, b := range l.near {
		needed := slices.ContainsFunc(l.Hosts, func(h Host) bool { return strings.EqualFold(h.Jump, b.Name) }) ||
			slices.ContainsFunc(l.Tunnels, func(t Tunnel) bool { return strings.EqualFold(t.Host, b.Name) })
		if needed && !l.hasOwnJump(b.Name) {
			l.Borrowed = append(l.Borrowed, b)
		}
	}
	l.nearNetworks = nearbyNetworks(files, s.repoPath())
	l.BorrowedNetworks = nil
	for _, b := range l.nearNetworks {
		needed := slices.ContainsFunc(l.JumpHosts, func(j JumpHost) bool { return strings.EqualFold(j.Network, b.Name) }) ||
			slices.ContainsFunc(l.Borrowed, func(j Borrowed) bool { return strings.EqualFold(j.Network, b.Name) }) ||
			slices.ContainsFunc(l.Hosts, func(h Host) bool { return strings.EqualFold(h.Network, b.Name) })
		if needed && !l.hasOwnNetwork(b.Name) {
			l.BorrowedNetworks = append(l.BorrowedNetworks, b)
		}
	}
	return nil
}

// nearby returns the jump hosts of all files but one.
func nearby(files []File, except string) []Borrowed {
	var out []Borrowed
	for _, f := range files {
		if f.Path == path.Clean(except) || f.Err != nil {
			continue
		}
		for _, j := range f.List.JumpHosts {
			at := slices.IndexFunc(out, func(b Borrowed) bool { return strings.EqualFold(b.Name, j.Name) })
			switch {
			case at < 0:
				out = append(out, Borrowed{JumpHost: j, File: f.Path})
			case !out[at].sameMachine(j) && out[at].Other == "":
				out[at].Other = f.Path
			}
		}
	}
	return out
}

// nearbyNetworks returns the networks of all files but one.
func nearbyNetworks(files []File, except string) []BorrowedNetwork {
	var out []BorrowedNetwork
	for _, f := range files {
		if f.Path == path.Clean(except) || f.Err != nil {
			continue
		}
		for _, v := range f.List.Networks {
			at := slices.IndexFunc(out, func(b BorrowedNetwork) bool { return strings.EqualFold(b.Name, v.Name) })
			switch {
			case at < 0:
				out = append(out, BorrowedNetwork{Network: v, File: f.Path})
			case !out[at].sameChecks(v) && out[at].Other == "":
				out[at].Other = f.Path
			}
		}
	}
	return out
}

// borrowedNetworks resolves borrowed networks against other lists from the same repository
// that are already in use, so a network is taken from their accepted state.
func (src Named) borrowedNetworks(lists []Named) (networks []Network, unclear []BorrowedNetwork) {
	for _, b := range src.List.BorrowedNetworks {
		if b.Other != "" {
			unclear = append(unclear, b)
			continue
		}
		v := b.Network
		for _, l := range lists {
			if l.Git != src.Git || l.Path != b.File {
				continue
			}
			for _, o := range l.List.Networks {
				if strings.EqualFold(o.Name, v.Name) {
					v = o
				}
			}
		}
		networks = append(networks, v)
	}
	return networks, unclear
}

// Near makes the jump hosts and networks of files known to a new list in the same repository.
func (l List) Near(files []File) List {
	l.near = nearby(files, "")
	l.nearNetworks = nearbyNetworks(files, "")
	return l
}

func (j JumpHost) sameMachine(o JumpHost) bool {
	return strings.EqualFold(j.Address, o.Address) && cmp.Or(j.Port, 22) == cmp.Or(o.Port, 22)
}

func (l List) hasOwnJump(name string) bool {
	return slices.ContainsFunc(l.JumpHosts, func(j JumpHost) bool { return strings.EqualFold(j.Name, name) })
}

// HasJump reports whether hosts of the list can go through a jump host, because the
// list itself or another file of its repository has it.
func (l List) HasJump(name string) bool {
	return strings.EqualFold(name, NoJump) || l.hasOwnJump(name) || slices.ContainsFunc(l.near, func(b Borrowed) bool { return strings.EqualFold(b.Name, name) && b.Other == "" })
}

func (l List) hasOwnNetwork(name string) bool {
	return slices.ContainsFunc(l.Networks, func(v Network) bool { return strings.EqualFold(v.Name, name) })
}

// HasNetwork reports whether entries of the list can use a network, because the list itself
// or another file of its repository defines it.
func (l List) HasNetwork(name string) bool {
	return l.hasOwnNetwork(name) || slices.ContainsFunc(l.nearNetworks, func(b BorrowedNetwork) bool { return strings.EqualFold(b.Name, name) && b.Other == "" })
}

// Follow keeps for a changed list what is known of the other files.
func (l List) Follow(before List) List {
	l.near, l.Borrowed = before.near, before.Borrowed
	l.nearNetworks, l.BorrowedNetworks = before.nearNetworks, before.BorrowedNetworks
	return l
}

// Found is what Probe learns of a place.
type Found struct {
	List  List
	Read  error // a MissingError if there is no file yet
	Write error // why nobody can save there

	Files []File   // the lists in a repository
	Paths []string // all its files
}

// Terminal is where git and ssh can ask for a login.
type Terminal struct {
	In          io.Reader
	Out, ErrOut io.Writer
}

// Probe finds out whether the user can read and write a list, without changing
// anything. It asks for a login only with a terminal. Without write, it does not try
// whether a server would take a change, which can need a login of its own.
func (s Source) Probe(ctx context.Context, t *Terminal, write bool) Found {
	if err := s.Check(); err != nil {
		return Found{Read: err}
	}
	switch {
	case s.SSH != "":
		return s.probeRemote(ctx, t)
	case s.Git == "":
		var f Found
		f.List, f.Read = s.Read(ctx)
		f.Write = canWrite(s.File)
		return f
	}
	if err := s.fetchWith(ctx, t); err != nil {
		return Found{Read: err}
	}
	var f Found
	if f.Files, f.Paths, f.Read = s.Files(ctx); f.Read == nil && write {
		f.Write = s.canPush(ctx, t)
	}
	return f
}

func (s Source) fetchWith(ctx context.Context, t *Terminal) error {
	if t == nil {
		return s.Fetch(ctx)
	}
	free, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer free()
	cmd, err := s.FetchCommand(ctx)
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = t.In, t.Out, t.ErrOut
	if cmd.Run() != nil && !s.Empty(ctx, t.In, t.ErrOut) {
		return errors.New(i18n.T("Git could not fetch the list."))
	}
	return nil
}

// canPush asks the server whether it would take a new branch. Nothing is sent.
func (s Source) canPush(ctx context.Context, t *Terminal) error {
	if _, err := s.output(s.git(ctx, "var", "GIT_AUTHOR_IDENT")); err != nil {
		return errors.New(i18n.T("Git does not know your name yet, which every commit needs: git config --global user.name and user.email"))
	}
	commit := fetchedRef
	if s.git(ctx, "rev-parse", "--quiet", "--verify", fetchedRef).Run() != nil {
		tree, err := s.output(s.git(ctx, "mktree"))
		if err != nil {
			return err
		}
		if commit, err = s.output(s.git(ctx, "commit-tree", "-m", "ssc", tree)); err != nil {
			return err
		}
	}
	push := []string{"push", "--dry-run", "--quiet", "--", s.Git, commit + ":refs/heads/ssc-check"}
	if t != nil {
		cmd := s.git(ctx, push...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = t.In, t.Out, t.ErrOut
		if cmd.Run() != nil {
			return errors.New(i18n.T("The server lets you read the repository, but not change it."))
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	cmd := s.git(ctx, push...)
	withoutLogin(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return errors.New(message(out, err))
	}
	return nil
}

// canWrite checks a local file like a later save, which replaces it.
func canWrite(file string) error {
	probe, err := os.CreateTemp(filepath.Dir(file), ".ssc-*")
	if err != nil {
		return err
	}
	return errors.Join(probe.Close(), os.Remove(probe.Name()))
}

// Tidy removes the copies of repositories that no list uses, for example because
// somebody only had a look at one. Another ssc may just be looking at one, so it
// keeps those of the last day.
func Tidy(dir string, used []Source) {
	keep := map[string]bool{}
	for _, s := range used {
		if s.Git != "" {
			keep[filepath.Base(s.repository())] = true
		}
	}
	copies := filepath.Join(dir, ".repositories")
	entries, _ := os.ReadDir(copies)
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && !keep[e.Name()] && time.Since(info.ModTime()) > 24*time.Hour {
			_ = os.RemoveAll(filepath.Join(copies, e.Name()))
		}
	}
}
