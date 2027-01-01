// Package fleet runs a command on several hosts at once, with the real ssh. Nothing can
// ask a question there: what needs an answer fails instead of waiting.
package fleet

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/NemesisRE/ssc/internal/connect"
	"github.com/NemesisRE/ssc/internal/detach"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

const (
	atOnce = 10
	// sshd allows ten sessions in a shared connection by default (MaxSessions), and ten
	// logins at the same time (MaxStartups). Others need some of them as well.
	behindJump = 5

	connectTimeout = "15" // seconds
)

// State is how far a host is.
type State int

// Waiting and Running are the only ones that change again.
const (
	Waiting State = iota
	Running
	Done         // the command has returned 0
	Failed       // the command has returned something else
	Disconnected // ssh could not connect, or has lost the connection
	TooSlow      // the time was over
	Stopped      // the user has stopped it
	Skipped      // the command was never started
)

// Ended reports whether nothing more will come from a host.
func (s State) Ended() bool { return s > Running }

// Target is a host to run the command on.
type Target struct {
	Host string // as ssh knows it
	Jump string // the first jump host, empty for a direct connection
	// Open says that ssh gets through the jump host without a login.
	Open bool
}

// Result is what is known about a host.
type Result struct {
	Host   string
	State  State
	Code   int       // of the command, if it has failed
	Reason string    // why there is no code
	At     time.Time // when it has started there
	Took   time.Duration
	Output
}

// Same reports whether two hosts have the same result, byte by byte.
func (r Result) Same(o Result) bool {
	return r.State == o.State && r.Code == o.Code && r.Reason == o.Reason && r.Sum == o.Sum
}

// Runner says how to run commands.
type Runner struct {
	SSH     sshconfig.Resolver
	Self    string        // the program of ssc, for connections that it holds
	Timeout time.Duration // for each host
	// Interactive runs the command in an interactive shell, see interactive.
	Interactive bool
}

// Run is a command that is running on several hosts.
type Run struct {
	// Results has news about the hosts, two for each at most. It is closed at the end.
	Results <-chan Result
	// Progress has more about those that are running. Some of it is lost if nobody reads it.
	Progress <-chan Result
	stop     context.CancelFunc
	done     chan struct{}
	ended    chan Result // the last news about each host, closed at the end
}

// Stop ends the command everywhere and starts it nowhere else. On a host, it can go on
// even so: ssh only closes the connection.
func (r *Run) Stop() { r.stop() }

// Wait returns when no ssh is left.
func (r *Run) Wait() { <-r.done }

// Final waits for the end and returns how it went on the hosts, whoever has read Results.
// It can be called once.
func (r *Run) Final() []Result {
	var out []Result
	for h := range r.ended {
		out = append(out, h)
	}
	return out
}

// Start runs the command on all targets, a few at a time.
func (r Runner) Start(ctx context.Context, targets []Target, command string) *Run {
	return Each(ctx, targets, func(ctx context.Context, t Target, _ func(Result)) (Result, bool) {
		return r.run(ctx, t, command)
	})
}

// Each does something with all targets, a few at a time. do returns how it went, and whether
// it did not even get through the jump host. Until then it can tell how far it is.
func Each(ctx context.Context, targets []Target, do func(ctx context.Context, t Target, news func(Result)) (out Result, noJump bool)) *Run {
	ctx, stop := context.WithCancel(ctx)
	results := make(chan Result, 2*len(targets)) // so that nobody has to read them
	progress := make(chan Result, len(targets))
	news := func(r Result) {
		select {
		case progress <- r:
		default: // there is soon something newer
		}
	}
	run := &Run{Results: results, Progress: progress, stop: stop, done: make(chan struct{}), ended: make(chan Result, len(targets))}
	end := func(r Result) { results <- r; run.ended <- r }

	all, jumps := make(chan struct{}, atOnce), map[string]*jump{}
	var wg sync.WaitGroup
	for _, t := range targets {
		j, first := jumps[t.Jump], false
		if j == nil {
			j, first = &jump{slots: make(chan struct{}, behindJump), tried: make(chan struct{})}, true
			jumps[t.Jump] = j
			if t.Jump == "" {
				j.slots = make(chan struct{}, atOnce)
			}
			if t.Jump == "" || t.Open {
				close(j.tried)
				first = false
			}
		}
		wg.Go(func() {
			if first {
				defer close(j.tried)
			} else {
				select {
				case <-j.tried:
				case <-ctx.Done():
				}
			}
			if !take(ctx, j.slots) {
				end(Result{Host: t.Host, State: Skipped})
				return
			}
			defer func() { <-j.slots }()
			if j.refuses && !first {
				end(Result{Host: t.Host, State: Skipped, Reason: i18n.Tf("no login to the jump host %s", t.Jump)})
				return
			}
			if !take(ctx, all) {
				end(Result{Host: t.Host, State: Skipped})
				return
			}
			defer func() { <-all }()
			at := time.Now()
			results <- Result{Host: t.Host, State: Running, At: at}
			out, refused := do(ctx, t, func(r Result) { r.At = at; news(r) })
			out.At = at
			if first {
				j.refuses = refused
			}
			end(out)
		})
	}
	go func() {
		wg.Wait()
		stop()
		close(results)
		close(run.ended)
		close(run.done)
	}()
	return run
}

// jump is what the hosts behind the same jump host share. Without an open connection, the
// first of them goes alone: a jump host that refuses the login is asked only once.
type jump struct {
	slots   chan struct{}
	tried   chan struct{} // closed when the others can start
	refuses bool          // set before that
}

func take(ctx context.Context, slots chan struct{}) bool {
	select {
	case <-ctx.Done():
		return false
	default:
	}
	select {
	case slots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

// options make sure that ssh asks nothing, changes nothing and does nothing but run the
// command. They come before the config of the user, so they win.
func options(log string) []string {
	return append([]string{"-T", "-E", log}, Unattended()...) // messages of ssh itself do not belong to the output
}

// Unattended are the options with which ssh asks nothing and changes nothing. Programs that
// start ssh, such as scp, take them as well.
func Unattended() []string {
	var out []string
	for _, o := range []string{
		// INFO would mix the banner of the server into the output. But only there ssh says that
		// a connection was closed, so ssh from 8.5 on says it extra.
		"LogLevel=ERROR", "IgnoreUnknown=LogVerbose", "LogVerbose=*sshpkt_vfatal*",
		"BatchMode=yes", "ConnectTimeout=" + connectTimeout,
		"StrictHostKeyChecking=yes", "UpdateHostKeys=no", // whom to trust is not decided here
		"ControlMaster=no", // use a shared connection, but do not become one
		"PermitLocalCommand=no", "RemoteCommand=none", "ClearAllForwardings=yes", "ForwardAgent=no", "ForwardX11=no",
	} {
		out = append(out, "-o", o)
	}
	return out
}

// run runs the command on one host. noJump reports that ssh did not even get through the
// jump host.
func (r Runner) run(ctx context.Context, t Target, command string) (out Result, noJump bool) {
	out = Result{Host: t.Host, State: Disconnected}
	fail := func(err error) (Result, bool) { out.Reason = err.Error(); return out, false }
	dir, err := os.MkdirTemp("", "ssc-run-")
	if err != nil {
		return fail(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	log := filepath.Join(dir, "log")
	if strings.HasPrefix(command, "-") {
		command = " " + command // never an option of ssh
	}
	start := time.Now()
	limited, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	var text collector
	var output io.Writer = &text
	if r.Interactive {
		from := &after{to: &text, mark: rand.Text()}
		command, output = interactive(command, from.mark), from
	}
	program, args, env, err := connect.Quiet(limited, r.Self, append(r.SSH.Args(t.Host, options(log)...), command))
	if err != nil {
		return fail(err)
	}
	cmd := exec.CommandContext(limited, program, args...) //nolint:gosec // no shell here, the host follows "--"
	cmd.Env = env
	detach.FromTerminal(cmd)
	cmd.WaitDelay = time.Second
	// An empty input ends at once. On Windows, ssh never passes on the end of the null
	// device, and a command that reads its input would wait until the time is over.
	cmd.Stdin = strings.NewReader("")
	cmd.Stdout, cmd.Stderr = output, output // in the order in which they come
	err = cmd.Run()
	if from, ok := output.(*after); ok {
		from.end()
	}
	out.Took, out.Output = time.Since(start), text.output()
	said, _ := os.ReadFile(log) //nolint:gosec // our own file
	exit, exited := errors.AsType[*exec.ExitError](err)
	switch {
	case err == nil:
		out.State = Done
	case ctx.Err() != nil:
		out.State = Stopped
	case limited.Err() != nil:
		out.State = TooSlow
	case !exited:
		return fail(err)
	case exit.ExitCode() == 255 && noWay(t, string(said), out.Text):
		// The other ssh, which goes to the jump host, has said why.
		why := reach.Failure(out.Text)
		out.Reason, out.Output, noJump = why.Err.Error(), Output{}, why.State == reach.Unknown
	case exit.ExitCode() == 255 && lost.MatchString(out.Text): // in the middle of the command
		text := lost.ReplaceAllString(out.Text, "")
		out.Reason, out.Output = i18n.T("the host has closed the connection"), Output{Text: text, Sum: sha256.Sum256([]byte(text))}
	case exit.ExitCode() == 255 && len(strings.TrimSpace(string(said))) > 0: // the command can return 255 as well
		out.Reason = reason(string(said))
	default:
		out.State, out.Code = Failed, exit.ExitCode()
	}
	return out, noJump
}

// Why says why ssh has not connected, from its log and from what stood in the output.
func Why(t Target, log, output string) string {
	if noWay(t, log, output) {
		return reach.Failure(output).Err.Error()
	}
	return reason(log)
}

// lost is what ssh writes where the output of the command stands.
var lost = regexp.MustCompile(`(?:^|\n)Connection to \S+ closed by remote host\.$`)

// refusal is how the ssh for the jump host ends without a login or a way.
var refusal = regexp.MustCompile(`(?:Permission denied \([^)]*\)\.|Host key verification failed\.|[Ss]tdio forwarding (?:request )?failed.*)$`)

// noWay reports whether the connection has ended before the host itself said anything.
func noWay(t Target, log, output string) bool {
	switch {
	case t.Jump == "":
		return false
	case strings.TrimSpace(log) == "": // an old ssh does not tell
		return !t.Open && refusal.MatchString(output)
	}
	return strings.Contains(log, "UNKNOWN port 65535") || strings.Contains(log, "kex_exchange_identification")
}

// The parts that name the host are in the way when hosts with the same problem should get
// the same text.
var (
	where  = regexp.MustCompile(`^(?:ssh: connect to host|banner exchange: Connection to) \S+ port -?\d+: `)                                                                               // the second one on Windows
	prefix = regexp.MustCompile(`^\S*sshpkt_vfatal\S* \((?:bin=.*, )?pid=\d+\): `)                                                                                                         // newer versions of ssh name the program
	closed = regexp.MustCompile(`^(?:ssh_dispatch_run_fatal: )?Connection (?:closed|reset) by |^kex_exchange_identification: |closed by remote host|^banner exchange: .*: Unknown error$`) // the last one on Windows
	silent = regexp.MustCompile(`^Connection (?:to|with) .* timed out|^Connection timed out|Operation timed out$`)
)

// reason finds in the messages of ssh why there was no connection.
func reason(log string) string {
	last := ""
	for l := range strings.Lines(log) {
		if l = strings.TrimSpace(l); l != "" {
			last = prefix.ReplaceAllString(l, "")
		}
	}
	broken := closed.MatchString(last)
	last = where.ReplaceAllString(last, "")
	switch {
	case strings.Contains(log, "IDENTIFICATION HAS CHANGED"):
		return i18n.T("the host key is not the known one, H compares them")
	case strings.Contains(log, "Host key verification failed"):
		return i18n.T("the host key is not known yet, connect once to check it")
	case strings.Contains(last, "Permission denied ("):
		return i18n.T("the login does not work without a question") + strings.TrimSuffix(last[strings.LastIndex(last, " ("):], ".")
	case broken || closed.MatchString(last):
		return i18n.T("the host has closed the connection")
	case silent.MatchString(last):
		return reach.ErrNoAnswer.Error()
	}
	return sshconfig.Clean(last)
}
