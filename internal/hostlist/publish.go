package hostlist

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/xdg"
)

// Publish makes a change in the current version of the list and saves it: in the
// file, or as a commit in the repository. branch is a new branch for a review,
// or empty for the default branch. Git may ask for a login on the terminal.
//
// ssc never forces a push. If somebody else was faster, the server refuses it.
func (s Source) Publish(ctx context.Context, e Edit, branch string, in io.Reader, out, errOut io.Writer) error {
	if s.SSH != "" {
		return s.publishRemote(ctx, e, errOut)
	}
	if s.Git == "" {
		data, err := s.apply(ctx, e)
		if err != nil {
			return err
		}
		return xdg.WriteFile(s.File, data)
	}
	run := func(cmd *exec.Cmd) error {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, errOut
		return cmd.Run()
	}
	free, err := s.lock(ctx) // until the end: another fetch would also change what this is based on
	if err != nil {
		return err
	}
	defer free()
	fetch, err := s.FetchCommand(ctx)
	if err != nil {
		return err
	}
	empty := false
	if err := run(fetch); err != nil {
		if empty = s.Empty(ctx, in, errOut); !empty {
			return errors.New(i18n.T("Git could not fetch the list."))
		}
		if branch != "" {
			return errors.New(i18n.T("The repository is empty. The first version can only be saved for everybody at once."))
		}
	}
	data, err := s.apply(ctx, e)
	if err != nil {
		return err
	}
	target := branch
	if empty {
		target = "main"
	} else if target == "" {
		cmd := s.git(ctx, "ls-remote", "--symref", "--", s.Git, "HEAD")
		cmd.Stdin, cmd.Stderr = in, errOut
		refs, err := cmd.Output()
		if err != nil {
			return errors.New(i18n.T("Git could not fetch the list."))
		}
		if target = defaultBranch(string(refs)); target == "" {
			return errors.New(i18n.T("The repository does not tell its default branch."))
		}
	}
	commit, err := s.commit(ctx, data, e)
	if err != nil {
		return err
	}
	if err := run(s.git(ctx, "push", "--", s.Git, commit+":refs/heads/"+target)); err != nil {
		return errors.New(i18n.Tf("The server did not accept the change on %s. If the branch is protected, save it on a branch of its own.", target))
	}
	if branch != "" {
		return nil // counts after the review
	}
	_, err = s.output(s.git(ctx, "update-ref", fetchedRef, commit))
	return err
}

// newList is what a list starts with.
const newList = "version: 1\n"

// apply makes a change in the last known text. A missing list is a new one.
func (s Source) apply(ctx context.Context, e Edit) ([]byte, error) {
	data, err := s.content(ctx)
	if _, ok := errors.AsType[*MissingError](err); ok {
		data, err = []byte(newList), nil
	}
	if err != nil {
		return nil, err
	}
	return e.Apply(data)
}

func defaultBranch(refs string) string {
	for l := range strings.Lines(refs) {
		if ref, ok := strings.CutPrefix(l, "ref: refs/heads/"); ok {
			name, _, _ := strings.Cut(ref, "\t")
			return name
		}
	}
	return ""
}

// commit creates a commit on top of the fetched one, if any, without a working copy.
func (s Source) commit(ctx context.Context, data []byte, e Edit) (string, error) {
	dir, err := os.MkdirTemp(s.repository(), "index-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	index := func(args ...string) *exec.Cmd {
		cmd := s.git(ctx, args...)
		cmd.Env = append(cmd.Environ(), "GIT_INDEX_FILE="+filepath.Join(dir, "index"))
		return cmd
	}
	message, parent := []string{"commit-tree", "-m", e.Title()}, false
	if s.git(ctx, "rev-parse", "--quiet", "--verify", fetchedRef).Run() == nil {
		parent = true
		if _, err = s.output(index("read-tree", fetchedRef)); err != nil {
			return "", err
		}
		message = append(message, "-p", fetchedRef)
	}
	add := func(file string, data []byte, replace bool) error {
		mode := ""
		if parent {
			entry, err := s.output(s.git(ctx, "ls-tree", fetchedRef, "--", file))
			if err != nil {
				return err
			}
			mode, _, _ = strings.Cut(entry, " ")
		}
		if mode != "" && !replace {
			return nil
		}
		hash := s.git(ctx, "hash-object", "-w", "--stdin")
		hash.Stdin = strings.NewReader(string(data))
		blob, err := s.output(hash)
		if err != nil {
			return err
		}
		_, err = s.output(index("update-index", "--add", "--cacheinfo", cmp.Or(mode, "100644")+","+blob+","+file))
		return err
	}
	if err := add(s.repoPath(), data, true); err != nil {
		return "", err
	}
	if c, ok := e.(Create); ok && c.Pipeline != nil {
		if err := add(c.Pipeline.Path, []byte(c.Pipeline.Text), false); err != nil {
			return "", err
		}
	}
	tree, err := s.output(index("write-tree"))
	if err != nil {
		return "", err
	}
	return s.output(s.git(ctx, append(message, tree)...))
}

func (s Source) output(cmd *exec.Cmd) (string, error) {
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			return "", errors.New(message(exit.Stderr, err))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}
