package transfer

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/connect"
	"github.com/NemesisRE/ssc/internal/detach"
	"github.com/NemesisRE/ssc/internal/fleet"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// Way is how files get to a host or from it.
type Way int

// The ways. With rsync and by itself, ssc copies only what differs.
const (
	Scp Way = iota
	Rsync
	Direct // ssc by itself, over SFTP
)

// Way chooses the best way for a host: everything with scp, or only what differs.
func (s *Session) Way(p Plan, all bool) Way {
	s.look()
	switch {
	case s.Sudo(): // only this connection is one as root
		return Direct
	case all:
		return Scp
	case p.NoRsync == "" && s.rsync != noRsync:
		return Rsync
	case !p.Blind:
		return Direct
	}
	return Scp
}

// Arguments returns scp or rsync for a plan and its arguments, without what ssc adds so that
// nothing asks a question.
func (s *Session) Arguments(p Plan, way Way, dry bool) (program string, args []string) {
	s.look()
	rsync := way == Rsync
	shell := func(text string) string {
		return escape(text, func(r rune) bool { return r < 0x80 && !plain.MatchString(string(r)) })
	}
	host := p.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	there := func(dir, name string) string {
		full := upload(dir)
		if name != "" {
			full = Remote{}.Join(dir, name)
		}
		if rsync && s.rsync == oldRsync {
			return host + ":" + shell(full)
		}
		if rsync {
			return host + ":" + escapeRsync(full)
		}
		// From 9.0 on, scp speaks SFTP, and no shell reads the path.
		if s.scp[0] >= 9 && !p.Blind {
			if p.Job.Up {
				return host + ":" + full
			}
			return host + ":" + escape(full, func(r rune) bool { return strings.ContainsRune(`\*?[`, r) })
		}
		return host + ":" + shell(full)
	}
	if rsync {
		// Links are followed as by scp. -K is for those at the target that nobody has seen.
		program, args = s.rsyncProgram, []string{"-rLptK"}
		if s.rsync != oldRsync { // the path reaches the host without a shell
			args = []string{"-rLptzK", "--protect-args"}
		}
		switch {
		case dry:
			args = append(args, "--dry-run", "--itemize-changes")
		case s.rsync == newRsync:
			args = append(args, "--info=progress2")
		}
	} else {
		program, args = "scp", []string{"-rp"}
		if p.Blind && s.scp[0] >= 9 {
			args = append(args, "-O")
		}
	}
	args = append(args, "--")
	if rsync && s.rsync == oldRsync && !p.Job.Up {
		// 2.6.9 takes only one source from a host, which the shell there splits.
		paths := make([]string, len(p.Names))
		for i, name := range p.Names {
			paths[i] = shell(Remote{}.Join(p.Job.From, name))
		}
		return program, append(args, host+":"+strings.Join(paths, " "), withEnd(p.Into))
	}
	for _, name := range p.Names {
		if p.Job.Up {
			args = append(args, filepath.Join(p.Job.From, name))
		} else {
			args = append(args, there(p.Job.From, name))
		}
	}
	if p.Job.Up {
		return program, append(args, there(p.Job.To, ""))
	}
	return program, append(args, withEnd(p.Into))
}

func upload(dir string) string { return strings.TrimSuffix(dir, "/") + "/" }

func withEnd(dir string) string {
	return strings.TrimSuffix(dir, string(filepath.Separator)) + string(filepath.Separator)
}

func escape(text string, special func(rune) bool) string {
	var b strings.Builder
	for _, r := range text {
		if special(r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// escapeRsync protects a path from the rsync of the host. It takes a backslash as a part of
// the name, unless there is something to expand.
func escapeRsync(text string) string {
	if !strings.ContainsAny(text, "*?[") {
		return text
	}
	return escape(text, func(r rune) bool { return strings.ContainsRune(`\*?[`, r) })
}

// Command is Arguments as somebody would type it, or empty if ssc copies by itself.
func (s *Session) Command(p Plan, way Way) string {
	if way == Direct {
		return ""
	}
	program, args := s.Arguments(p, way, false)
	home, _ := sshconfig.HomeDir()
	for i, a := range args {
		if rest, ok := strings.CutPrefix(a, home+string(filepath.Separator)); ok && home != "" && runtime.GOOS != "windows" {
			args[i] = "~/" + quote(rest)
			if rest == "" {
				args[i] = "~/"
			}
			continue
		}
		args[i] = quote(a)
	}
	return program + " " + strings.Join(args, " ")
}

// Start copies, a few hosts at a time, everything or only what differs. A missing folder on a host is created.
func (s *Session) Start(ctx context.Context, plans []Plan, all bool) *fleet.Run {
	byHost := map[string]Plan{}
	targets := make([]fleet.Target, len(plans))
	for i, p := range plans {
		byHost[p.Host], targets[i] = p, p.Target
	}
	return fleet.Each(ctx, targets, func(ctx context.Context, t fleet.Target, news func(fleet.Result)) (fleet.Result, bool) {
		return s.copy(ctx, byHost[t.Host], s.Way(byHost[t.Host], all), news), false
	})
}

func (s *Session) copy(ctx context.Context, p Plan, way Way, news func(fleet.Result)) (out fleet.Result) {
	start := time.Now()
	defer func() { out.Took = time.Since(start) }()
	var err error
	switch {
	case p.Job.Up && p.Missing:
		err = s.On(p.Target).mkdir(ctx, p.Job.To)
	case !p.Job.Up:
		err = os.MkdirAll(p.Into, 0o755) //nolint:gosec // as mkdir does, and the umask still applies
	}
	if err != nil {
		if ctx.Err() != nil {
			return fleet.Result{Host: p.Host, State: fleet.Stopped}
		}
		if errors.Is(err, os.ErrPermission) {
			err = i18n.Error("no permission to write")
		}
		return fleet.Result{Host: p.Host, State: fleet.Failed, Code: 1, Output: fleet.Said([]byte(i18n.Tf("The folder cannot be created: %v", err)))}
	}
	tell := func(text string) { news(fleet.Result{Host: p.Host, State: fleet.Running, Text: text}) }
	if way == Direct {
		return s.copyDirect(ctx, p, tell)
	}
	_, out = s.run(ctx, p, way, false, &progress{tell: tell})
	return out
}

// run starts scp or rsync, both with the real ssh.
func (s *Session) run(ctx context.Context, p Plan, way Way, dry bool, watch *progress) (stdout string, out fleet.Result) {
	rsync := way == Rsync
	out = fleet.Result{Host: p.Host, State: fleet.Disconnected}
	fail := func(err error) (string, fleet.Result) { out.Reason = err.Error(); return "", out }
	name, args := s.Arguments(p, way, dry)
	// A host that is gone must not keep a run going forever.
	options := append(fleet.Unattended(), "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=4")
	ssh, own, env, err := connect.Quiet(ctx, s.Self, s.SSH.Args(p.Host, options...))
	if err != nil {
		return fail(err)
	}
	own = own[:len(own)-2] // "--" and the host, which scp and rsync add by themselves
	program, err := exec.LookPath(name)
	if err != nil {
		return fail(err)
	}
	if rsync {
		shell := make([]string, 0, len(own)+1)
		for _, a := range append([]string{ssh}, own...) {
			shell = append(shell, "'"+strings.ReplaceAll(a, "'", "''")+"'")
		}
		args = append([]string{"-e", strings.Join(shell, " ")}, args...)
	} else {
		if runtime.GOOS != "windows" { // there, scp finds the ssh beside it
			own = append(own, "-S", ssh)
		}
		args = append(own, args...)
	}
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // no shell here
	cmd.Env = append(slices.Clip(env), "LC_ALL=C")
	detach.FromTerminal(cmd)
	detach.Gently(cmd)
	cmd.WaitDelay = 3 * time.Second
	cmd.Stdin = strings.NewReader("")
	var said, listed bytes.Buffer
	cmd.Stderr, cmd.Stdout = &said, &listed
	if watch != nil {
		cmd.Stdout = watch
	}
	err = cmd.Run()
	exit, exited := errors.AsType[*exec.ExitError](err)
	text := fleet.Said(said.Bytes())
	switch {
	case err == nil:
		out.State = fleet.Done
	case ctx.Err() != nil:
		out.State = fleet.Stopped
	case !exited:
		return fail(err)
	case exit.ExitCode() == 255 || rsync && noShell.MatchString(text.Text):
		lines := strings.Split(text.Text, "\n")
		for len(lines) > 1 && after.MatchString(lines[len(lines)-1]) {
			lines = lines[:len(lines)-1]
		}
		why := strings.Join(lines, "\n")
		if ofScp.MatchString(lines[len(lines)-1]) { // it uses this code for its own errors as well
			out.State, out.Code, out.Output = fleet.Failed, exit.ExitCode(), text
			break
		}
		if out.Reason = fleet.Why(p.Target, why, why); out.Reason == "" {
			out.Reason = i18n.T("the host has closed the connection")
		}
	default:
		out.State, out.Code, out.Output = fleet.Failed, exit.ExitCode(), text
	}
	return listed.String(), out
}

// noShell is how the output of rsync tells that ssh has given up. rsync does not always wait
// for the code of ssh: if it notices first that the connection is gone, it ends with a code of
// its own.
var noShell = regexp.MustCompile(`unexplained error \(code 255\)|(?m)^(?:ssh: connect to host |ssh: Could not resolve hostname |Host key verification failed\.|\S+: Permission denied \([^)]*\)\.|kex_exchange_identification: )`)

// after is what scp and rsync say when ssh has already said why.
var after = regexp.MustCompile(`^(?:\S*scp: Connection closed|lost connection|rsync: connection unexpectedly closed .*|rsync error: .*|rsync: \[.*|rsync\(\d+\): (?:error|warning): .*)\s*$`)

var ofScp = regexp.MustCompile(`^\S*scp(?:\.exe)?: `)

// progress reads how far rsync is.
type progress struct {
	tell func(string)
	last string
}

var percent = regexp.MustCompile(`\s(\d{1,3})%\s`)

func (w *progress) Write(p []byte) (int, error) {
	if all := percent.FindAllSubmatch(p, -1); len(all) > 0 {
		now, _ := strconv.Atoi(string(all[len(all)-1][1]))
		w.reached(now)
	}
	return len(p), nil
}

func (w *progress) reached(percent int) {
	if now := strconv.Itoa(percent); now != w.last {
		w.last = now
		w.tell(now)
	}
}

// Change is what would happen to a file.
type Change struct {
	Path string
	New  bool
}

// Trial is the answer to a dry run.
type Trial struct {
	Host    string
	Changes []Change
	Err     string
}

// Try finds out what copying only what differs would do, and is not for scp. Where the folder is
// not there yet, all is new.
func (s *Session) Try(ctx context.Context, plans []Plan) []Trial {
	out := make([]Trial, len(plans))
	at := map[string]int{}
	targets := make([]fleet.Target, len(plans))
	for i, p := range plans {
		at[p.Host], targets[i] = i, p.Target
	}
	fleet.Each(ctx, targets, func(ctx context.Context, t fleet.Target, _ func(fleet.Result)) (fleet.Result, bool) {
		out[at[t.Host]] = s.try(ctx, plans[at[t.Host]])
		return fleet.Result{Host: t.Host, State: fleet.Done}, false
	}).Wait()
	return out
}

func (s *Session) try(ctx context.Context, p Plan) Trial {
	t := Trial{Host: p.Host}
	missing := p.Missing
	if !p.Job.Up {
		_, err := os.Stat(p.Into)
		missing = errors.Is(err, os.ErrNotExist)
	}
	if missing {
		for _, f := range p.Files {
			t.Changes = append(t.Changes, Change{Path: f.Path, New: true})
		}
		return t
	}
	if s.Way(p, false) == Direct {
		return s.tryDirect(ctx, p)
	}
	text, got := s.run(ctx, p, Rsync, true, nil)
	if got.State != fleet.Done {
		if t.Err = got.Reason; t.Err == "" {
			t.Err, _, _ = strings.Cut(strings.TrimSpace(got.Text), "\n")
		}
		if t.Err == "" {
			t.Err = "rsync: " + strconv.Itoa(got.Code)
		}
		return t
	}
	t.Changes = changes(text)
	return t
}

// changes reads lines such as "<f+++++++++ dist/index.html". Other letters than f are folders
// and rights.
func changes(text string) (out []Change) {
	for l := range strings.Lines(text) {
		what, name, ok := strings.Cut(strings.TrimRight(l, "\r\n"), " ")
		if ok && len(what) >= 3 && strings.ContainsRune("<>", rune(what[0])) && what[1] == 'f' {
			out = append(out, Change{Path: name, New: what[2] == '+'})
		}
	}
	return out
}
