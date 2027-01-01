package hostlist

import (
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/detach"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/xdg"
	"github.com/NemesisRE/ssc/internal/yamlfile"
)

const (
	fetchTimeout = 30 * time.Second
	maxFile      = 16 << 20
	fetchedRef   = "refs/heads/fetched"

	// DefaultPath is the file in a repository.
	DefaultPath = "hosts.yaml"
)

// Source is where a list comes from: a Git repository, a file on another computer
// or a local file.
type Source struct {
	Name string
	Git  string // address of the repository
	SSH  string // host that has the file, as ssh knows it
	Path string // file in the repository, DefaultPath if empty, or on the host
	File string // local file, instead of Git
	Dir  string // where ssc keeps the last state

	Resolver sshconfig.Resolver // runs ssh for SSH
}

// MissingError says that a list does not exist yet. Saving creates it.
type MissingError struct{ Path string }

func (e *MissingError) Error() string { return i18n.Tf("There is no file %s yet.", e.Path) }

// DefaultDir returns the folder for the lists of the current user.
func DefaultDir() (string, error) {
	dir, err := xdg.Data()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "lists"), nil
}

// Place is where the list is, for people.
func (s Source) Place() string { return cmp.Or(s.Git, s.File, s.SSH+":"+s.Path) }

// Kind says how ssc reads a list, for its file name.
func (s Source) Kind() string {
	switch {
	case s.Git != "":
		return "git"
	case s.SSH != "":
		return "ssh"
	}
	return "file"
}

// ValidName reports whether a source can have this name, which is also that of
// its folder.
func ValidName(name string) bool {
	return validName.MatchString(name) && !strings.HasSuffix(name, ".")
}

// Check refuses sources that cannot work or would be a risk.
func (s Source) Check() error {
	switch {
	case !ValidName(s.Name):
		return errors.New(i18n.Tf("A list needs a name of letters, digits, dots and dashes, not %q", s.Name))
	case len(slices.DeleteFunc([]string{s.Git, s.SSH, s.File}, func(v string) bool { return v == "" })) != 1:
		return errors.New(i18n.Tf("The list %s needs one of git, ssh or file", s.Name))
	case s.SSH != "":
		return s.checkRemote()
	case s.File != "" && s.Path != "":
		return errors.New(i18n.Tf("The list %s has a path, which belongs to git or ssh", s.Name))
	case s.Git == "":
		return nil
	case strings.HasPrefix(s.Git, "-") || strings.Contains(s.Git, "::"):
		return errors.New(i18n.T("This is not the address of a Git repository."))
	}
	u, err := url.Parse(s.Git)
	if err != nil || u.Scheme == "" {
		return nil // git@host:path or a folder
	}
	if _, secret := u.User.Password(); secret {
		return errors.New(i18n.T("The address must not contain a password or token. Git keeps it with a credential helper."))
	}
	if u.Scheme == "http" || u.Scheme == "git" {
		return errors.New(i18n.T("Please use https or ssh. Anybody on the way could change the list otherwise."))
	}
	return nil
}

// NameFor suggests a name for a source, from the last part of its address.
func NameFor(address string, taken func(string) bool) string {
	base := path.Base(strings.ReplaceAll(strings.TrimRight(address, `/\`), `\`, "/"))
	base = base[strings.LastIndex(base, ":")+1:]
	base = strings.TrimSuffix(base, path.Ext(base))
	base = strings.Trim(strings.Map(func(r rune) rune {
		if validName.MatchString("a" + string(r)) {
			return r
		}
		return '-'
	}, base), "-.")
	base = cmp.Or(base, "team")
	name := base
	for n := 2; taken(name); n++ {
		name = base + "-" + strconv.Itoa(n)
	}
	return name
}

// FetchCommand returns the command that gets the current state from Git. It may
// ask for a login on the terminal.
func (s Source) FetchCommand(ctx context.Context) (*exec.Cmd, error) {
	if err := s.Check(); err != nil {
		return nil, err
	}
	if _, err := exec.LookPath("git"); err != nil {
		return nil, errors.New(i18n.T("This list needs git, which is not installed."))
	}
	if err := os.MkdirAll(s.repository(), 0o700); err != nil {
		return nil, err
	}
	if out, err := s.git(ctx, "init", "--quiet", "--bare").CombinedOutput(); err != nil {
		return nil, errors.New(message(out, err))
	}
	return s.git(ctx, "fetch", "--quiet", "--depth=1", "--no-tags", "--no-recurse-submodules", "--force",
		"--", s.Git, "+HEAD:"+fetchedRef), nil
}

// Fetch gets the current state without asking anything.
func (s Source) Fetch(ctx context.Context) error {
	if s.SSH != "" {
		return s.fetchRemote(ctx)
	}
	if s.Git == "" {
		return s.Check()
	}
	free, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer free()
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	cmd, err := s.FetchCommand(ctx)
	if err != nil {
		return err
	}
	withoutLogin(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return errors.New(i18n.T("The Git server does not answer."))
		}
		if s.Empty(ctx, nil, nil) {
			return nil // Read reports the missing file
		}
		return errors.New(message(out, err))
	}
	return nil
}

// Empty reports whether the repository answers, but has no commit yet. Without
// in, it asks for no login.
func (s Source) Empty(ctx context.Context, in io.Reader, errOut io.Writer) bool {
	cmd := s.git(ctx, "ls-remote", "--", s.Git)
	if cmd.Stdin, cmd.Stderr = in, errOut; in == nil {
		withoutLogin(cmd)
	}
	refs, err := cmd.Output()
	if err != nil || len(refs) > 0 {
		return false
	}
	_ = s.git(ctx, "update-ref", "-d", fetchedRef).Run() // what was there before
	return true
}

// withoutLogin keeps git from asking anything.
func withoutLogin(cmd *exec.Cmd) {
	detach.FromTerminal(cmd)
	// An empty GIT_ASKPASS also turns off the windows of SSH_ASKPASS.
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "GCM_INTERACTIVE=never")
	cmd.WaitDelay = time.Second
}

func message(out []byte, err error) string {
	return cmp.Or(strings.TrimSpace(string(out)), err.Error())
}

// Read returns the list as it was fetched last, or as it is in the file.
func (s Source) Read(ctx context.Context) (List, error) {
	data, err := s.content(ctx)
	if err != nil {
		return List{}, err
	}
	if len(data) > maxFile {
		return List{}, errors.New(i18n.T("The file is too large."))
	}
	l, err := Parse(data)
	if err == nil && s.Git != "" {
		err = s.borrow(ctx, &l)
	}
	return l, err
}

func (s Source) content(ctx context.Context) ([]byte, error) {
	if s.Git == "" {
		file := s.File
		if s.SSH != "" {
			file = s.remoteFile()
		}
		f, err := os.Open(file) //nolint:gosec // from the settings
		if errors.Is(err, fs.ErrNotExist) {
			return nil, &MissingError{Path: cmp.Or(s.File, s.SSH+":"+s.Path)}
		} else if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		return io.ReadAll(io.LimitReader(f, maxFile+1))
	}
	file := s.repoPath()
	object := fetchedRef + ":" + file
	out, err := s.git(ctx, "cat-file", "-s", object).Output()
	if err != nil {
		return nil, &MissingError{Path: file}
	}
	if size, err := strconv.Atoi(strings.TrimSpace(string(out))); err != nil || size > maxFile {
		return nil, errors.New(i18n.T("The file is too large."))
	}
	return s.git(ctx, "cat-file", "blob", object).Output()
}

// AcceptedFile has the list as the user has taken it over last.
func (s Source) AcceptedFile() string { return filepath.Join(s.Dir, "accepted.yaml") }

// accepted is the file of the list in use. It also has the jump hosts and networks from other
// files, because these can change or go away before the user agrees to that.
type accepted struct {
	List             `yaml:",inline"`
	Borrowed         []Borrowed        `yaml:"borrowed,omitempty"`
	BorrowedNetworks []BorrowedNetwork `yaml:"borrowed_networks,omitempty"`
}

// Accepted returns the list that the user has taken over last, and when. The time
// is zero if there is none.
func (s Source) Accepted() (List, time.Time) {
	data, err := xdg.ReadFile(s.AcceptedFile())
	if err != nil {
		return List{}, time.Time{}
	}
	var a accepted
	_, err = yamlfile.Decode(data, &a)
	info, statErr := os.Stat(s.AcceptedFile())
	if err != nil || statErr != nil {
		return List{}, time.Time{}
	}
	if err := a.valid(); err != nil {
		return List{}, time.Time{}
	}
	a.List.Borrowed = a.Borrowed
	a.List.BorrowedNetworks = a.BorrowedNetworks
	return a.List, info.ModTime()
}

// Accept remembers the list that is in use now.
func (s Source) Accept(l List) error {
	l.Version = version
	data, err := yamlfile.Encode(accepted{List: l, Borrowed: l.Borrowed, BorrowedNetworks: l.BorrowedNetworks})
	if err != nil {
		return err
	}
	return xdg.WriteFile(s.AcceptedFile(), data)
}

// Forget removes everything that ssc keeps of the list. The copy of its repository
// stays if another list still needs it.
func (s Source) Forget(shared bool) error {
	err := os.RemoveAll(s.Dir)
	if s.Git != "" && !shared {
		err = errors.Join(err, os.RemoveAll(s.repository()))
	}
	return err
}

// Named returns a state of the list for Combine.
func (s Source) Named(l List) Named {
	n := Named{Name: s.Name, List: l}
	if s.Git != "" {
		n.Git, n.Path = s.Git, s.repoPath()
	}
	return n
}
