// Package diagnose follows the way to a host step by step and says in plain words
// where it ends. It never saves a host key and never asks for anything.
package diagnose

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/NemesisRE/ssc/internal/detach"
	"github.com/NemesisRE/ssc/internal/hostkeys"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/network"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// State is the result of a step.
type State int

// Unclear means that ssc cannot tell, and that the next steps still make sense.
// Warn means a required network is disconnected and stops further checks.
const (
	Open State = iota // not checked
	Good
	Notice // it works, but the user has to do something
	Unclear
	Bad
	Warn
)

// Step is one part of the way.
type Step struct {
	Name   string
	State  State
	Text   string // the result
	Advice string // what it means and what helps
}

// Offer is what the user can do next.
type Offer int

// The offers.
const (
	Nothing    Offer = iota
	Connect          // the jump host needs a login first
	CompareKey       // look at the host key
	Login            // everything else is fine, so try to log in
)

// Jump is the last jump host in front of the host.
type Jump struct {
	sshconfig.Bastion
	Shared bool // its login can be kept, and may need a code
	Open   bool // that login is there
	Ask    bool // commands can use it, which is not so on Windows
}

// Network describes the network check for a host.
type Network struct {
	Name    string
	Via     string // jump host requiring the network, empty if direct
	Unclear bool   // Name has several, and only the user can tell which one it is
	Defined bool
	Check   func(context.Context) network.Result
}

// Way is what the steps follow.
type Way struct {
	Host     string
	Settings sshconfig.Settings
	Network  *Network // nil if no network is required
	Jump     *Jump    // nil for a direct connection
	Checker  reach.Checker
	Via      []string // options that lead ssh through a login of ssc
}

type task struct {
	step int
	fn   func(context.Context)
}

// Run is one diagnosis.
type Run struct {
	Way
	Steps []Step
	Offer Offer
	// OfJump tells that the offer is about the host key of the jump host.
	OfJump bool

	configIdx, networkIdx, jumpIdx, nameIdx, portIdx, keyIdx, loginIdx int
	todo                                                               []task
}

// The default places in Run.Steps when no network step is inserted.
const (
	config = iota
	jump
	name
	port
	key
	login
)

// New prepares a diagnosis. Next does the steps.
func New(w Way) *Run {
	r := &Run{Way: w}
	add := func(title string) int {
		idx := len(r.Steps)
		r.Steps = append(r.Steps, Step{Name: title})
		return idx
	}
	r.configIdx = add(i18n.T("SSH config"))
	r.networkIdx = -1
	r.todo = []task{{r.configIdx, r.config}}
	if w.Network != nil {
		r.networkIdx = add(i18n.T("Network"))
		r.todo = append(r.todo, task{r.networkIdx, r.inNetwork})
	}
	r.jumpIdx = add(i18n.T("Jump host"))
	r.nameIdx = add(i18n.T("Name"))
	r.portIdx = add(i18n.Tf("Port %s", w.Settings.Port))
	r.keyIdx = add(i18n.T("Host key"))
	r.loginIdx = add(i18n.T("Login"))
	r.todo = append(r.todo,
		task{r.jumpIdx, r.jump},
		task{r.nameIdx, r.network},
		task{r.keyIdx, r.key},
	)
	return r
}

// Next does one step and reports whether there are more.
func (r *Run) Next(ctx context.Context) bool {
	if len(r.todo) > 0 {
		next := r.todo[0]
		r.todo = r.todo[1:]
		next.fn(ctx)
	}
	return len(r.todo) > 0
}

// Current is the step that Next does, or -1.
func (r *Run) Current() int {
	if len(r.todo) == 0 {
		return -1
	}
	return r.todo[0].step
}

func (r *Run) set(step int, state State, text, advice string) {
	r.Steps[step].State, r.Steps[step].Text, r.Steps[step].Advice = state, text, advice
	if state == Bad || state == Warn {
		r.todo = nil
	}
}

func (r *Run) config(context.Context) {
	s := r.Settings
	if s.Err != nil {
		r.set(r.configIdx, Bad, line(s.Err.Error()), i18n.T("ssh cannot read your config. The messages, 0, show more."))
		return
	}
	text := s.User + "@" + net.JoinHostPort(s.HostName, s.Port)
	if r.Jump != nil {
		text += ", " + i18n.Tf("through %s", r.Jump.Name)
	}
	r.set(r.configIdx, Good, text, "")
}

func (r *Run) inNetwork(ctx context.Context) {
	v := r.Network
	if v.Unclear {
		r.set(r.networkIdx, Unclear, i18n.Tf("maybe %s", v.Name), i18n.T("The shared lists have different networks for this address. Choose the right one in the messages (0)."))
		return
	}
	if !v.Defined {
		r.set(r.networkIdx, Unclear, i18n.Tf("%s is not defined", v.Name), i18n.T("Define it in 6 or in a shared list so ssc can check it."))
		return
	}
	res := v.Check(ctx)
	if res.State == network.Up {
		text := i18n.Tf("%s connected", v.Name)
		if res.Via != "" {
			text += " (" + res.Via + ")"
		}
		r.set(r.networkIdx, Good, text, "")
		return
	}
	advice := i18n.Tf("%s needs the network %s. Connect to it, for example with its VPN, and try again.", r.Host, v.Name)
	if v.Via != "" {
		advice = i18n.Tf("%s needs the network %s (via %s). Connect to it, for example with its VPN, and try again.", r.Host, v.Name, v.Via)
	}
	text := i18n.Tf("%s is not connected", v.Name)
	if res.Reason != "" {
		text += " (" + res.Reason + ")"
	}
	r.set(r.networkIdx, Warn, text, advice)
}

// custom reports whether the way leads through a program that ssc does not know.
func (r *Run) custom() bool {
	return r.Jump == nil && r.Settings.ProxyCommand != "" && r.Settings.ProxyCommand != "none"
}

// jump looks at the jump host only as far as that needs no login.
func (r *Run) jump(ctx context.Context) {
	j := r.Jump
	switch {
	case r.custom():
		r.set(r.jumpIdx, Unclear, i18n.T("the host uses a ProxyCommand"), i18n.T("ssc does not know where that program leads, only a login can tell."))
		for _, step := range []int{r.nameIdx, r.portIdx, r.keyIdx} {
			r.Steps[step].State = Unclear
		}
		r.todo, r.Offer = nil, Login
		return
	case j == nil:
		r.set(r.jumpIdx, Good, i18n.T("none, the connection is direct"), "")
		return
	case j.Open && j.Ask && r.Checker.Stuck(ctx, r.Settings.ProxyJump):
		r.stuck()
		return
	case j.Open:
		r.set(r.jumpIdx, Good, i18n.Tf("%s is connected", j.Name), "")
		return
	case !j.Shared:
		r.set(r.jumpIdx, Good, j.Name, "") // the next step tells whether ssh can log in to it
		return
	}
	if len(sshconfig.JumpHosts(j.Settings.ProxyJump)) == 0 && (j.Settings.ProxyCommand == "" || j.Settings.ProxyCommand == "none") {
		if problem, advice := direct(ctx, j.Settings); problem != "" {
			r.set(r.jumpIdx, Bad, j.Name+": "+problem, advice)
			return
		}
		if state, text, advice := r.judge(ctx, j.Settings); state == Bad || state == Notice {
			r.Offer, r.OfJump = CompareKey, true
			if r.set(r.jumpIdx, state, j.Name+": "+i18n.Tf("Host key %s", text), advice); state == Bad {
				return
			}
		}
	}
	if r.Steps[r.jumpIdx].State == Open {
		r.set(r.jumpIdx, Notice, i18n.Tf("%s answers, but is not connected", j.Name), i18n.T("Everything behind it can only be checked after the login."))
		r.Offer = Connect
	}
	r.todo = nil
}

func (r *Run) stuck() {
	r.set(r.jumpIdx, Bad, i18n.Tf("%s is connected, but no longer answers", r.Jump.Name),
		i18n.T("The connection is dead, for example because the computer slept or changed its network. Disconnect the jump host and connect it again, both with b. With ServerAliveInterval, ssh notices this by itself."))
}

// network finds the host and opens its port.
func (r *Run) network(ctx context.Context) {
	s := r.Settings
	_, err := netip.ParseAddr(s.HostName)
	address := err == nil
	named := func() {
		if address {
			r.set(r.nameIdx, Good, i18n.T("is an address, there is nothing to look up"), "")
		} else if r.Jump != nil {
			r.set(r.nameIdx, Good, i18n.Tf("%s knows %s", r.Jump.Name, s.HostName), "")
		}
	}
	if r.Jump == nil {
		if !address {
			found, err := lookUp(ctx, s.HostName)
			if err != nil {
				text, advice := explain(noName, s, "")
				r.set(r.nameIdx, Bad, text, advice+" "+i18n.T("If only a jump host knows the name, the host needs that jump host, e sets it."))
				return
			}
			r.set(r.nameIdx, Good, s.HostName+" → "+strings.Join(found[:min(len(found), 3)], ", "), "")
		}
		named()
		if text, advice := direct(ctx, s); text != "" {
			r.set(r.portIdx, Bad, text, advice)
			return
		}
		r.set(r.portIdx, Good, i18n.T("an SSH server answers"), "")
		return
	}

	result := r.Checker.Check(ctx, s)
	if result.State == reach.Up {
		named()
		r.set(r.portIdx, Good, i18n.Tf("%s after %d ms", result.Server, result.Took.Milliseconds()), "")
		return
	}
	if errors.Is(result.Err, reach.ErrJumpSilent) {
		r.stuck()
		return
	}
	if result.State == reach.Unknown && !errors.Is(result.Err, reach.ErrForbidden) { // ssh has not even reached the jump host
		r.set(r.jumpIdx, Bad, r.Jump.Name+": "+line(result.Err.Error()), i18n.T("ssh cannot log in to the jump host without a question. Connect to it like to a host to see what it asks."))
		return
	}
	problem := classify(result.Err)
	if errors.Is(result.Err, reach.ErrNotFromJump) && r.Jump.Ask {
		problem = r.askJump(ctx)
	}
	text, advice := explain(problem, s, r.Jump.Name)
	switch problem {
	case noName:
		r.set(r.nameIdx, Bad, text, advice)
		return
	case unknown:
		r.Steps[r.nameIdx].State = Unclear
		text = i18n.Tf("%s cannot connect to %s", r.Jump.Name, net.JoinHostPort(s.HostName, s.Port))
		advice = i18n.Tf("The jump host does not say why. Log in to %s and try it there.", r.Jump.Name)
	case forbidden, silent:
		r.Steps[r.nameIdx].State = Unclear
	default:
		named()
	}
	r.set(r.portIdx, Bad, text, advice)
}

// plain is a name that no shell can misunderstand.
var plain = regexp.MustCompile(`^[A-Za-z0-9_:][A-Za-z0-9_.:-]*$`)

// askJump finds out on the jump host why it cannot connect. A shared connection does
// not tell. The commands only look: getent asks for the name, and bash opens the port. macOS
// has neither getent nor timeout.
func (r *Run) askJump(ctx context.Context) problem {
	host, number := r.Settings.HostName, r.Settings.Port
	if !plain.MatchString(host) || !plain.MatchString(number) {
		return unknown
	}
	script := "LC_ALL=C; export LC_ALL; getent ahosts " + host + " >/dev/null 2>&1; echo name $?; " +
		"t=; command -v timeout >/dev/null 2>&1 && t=\"timeout 5\"; $t bash -c \"exec 3<>/dev/tcp/" + host + "/" + number + "\" 2>&1; echo port $?"
	ctx, cancel := context.WithTimeout(ctx, r.Checker.Timeout)
	defer cancel()
	ssh := r.Checker.SSH
	cmd := exec.CommandContext(ctx, ssh.Program(), append(ssh.Args(r.Jump.Dest, //nolint:gosec // the names are plain
		"-T", "-o", "BatchMode=yes", "-o", "ControlMaster=no", "-o", "ClearAllForwardings=yes", "-o", "RemoteCommand=none",
		"-o", "ProxyCommand=false"), // use the login that is there, but make no new one
		"sh -c '"+script+"'")...)
	detach.FromTerminal(cmd)
	cmd.WaitDelay = time.Second
	out, _ := cmd.Output()
	return judgeAnswer(string(out))
}

func judgeAnswer(out string) problem {
	switch {
	case strings.Contains(out, "name 2\n"): // 127 if there is no getent
		return noName
	case strings.Contains(out, "port 124\n"):
		return silent
	}
	return classify(errors.New(out))
}

// key compares the host key with the saved ones.
func (r *Run) key(ctx context.Context) {
	state, text, advice := r.judge(ctx, r.Settings)
	r.set(r.keyIdx, state, text, advice)
	switch state {
	case Bad, Notice:
		r.Offer = CompareKey
	default:
		r.Offer = Login
	}
}

func (r *Run) judge(ctx context.Context, s sshconfig.Settings) (state State, text, advice string) {
	place, lines, k, err := AskKey(ctx, r.Checker, s)
	switch {
	case errors.Is(err, hostkeys.ErrCommand):
		return Unclear, i18n.T("A program knows the host keys (KnownHostsCommand)."), ""
	case err != nil:
		return Unclear, line(err.Error()), i18n.T("The server ended the talk before it showed its key. It may be overloaded, or block this address for a while.")
	}
	switch hostkeys.Judge(lines, place.Name, k) {
	case hostkeys.Known:
		return Good, i18n.T("is the saved one"), ""
	case hostkeys.Changed:
		return Bad, i18n.T("has changed"), i18n.T("ssh refuses to connect. The server was set up again, or somebody is listening.")
	case hostkeys.Bad:
		return Bad, i18n.T("is revoked"), i18n.T("Do not connect. Whoever has this key may not be the server.")
	}
	return Notice, i18n.T("is not known yet"), i18n.T("ssh asks once whether you trust it.")
}

// AskKey gets the key that the server of a host shows, and what is saved for it.
func AskKey(ctx context.Context, c reach.Checker, s sshconfig.Settings) (place hostkeys.Place, lines []hostkeys.Line, k ssh.PublicKey, err error) {
	if place, err = hostkeys.PlaceOf(s); err != nil {
		return place, nil, nil, err
	}
	if lines, err = place.Lines(hostkeys.Read); err != nil {
		return place, nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, hostkeys.Timeout)
	defer cancel()
	conn, failed := c.Connect(ctx, s)
	if conn == nil {
		return place, lines, nil, failed.Err
	}
	if k, err = hostkeys.Ask(ctx, conn, lines); err != nil {
		err = reach.Why(ctx, conn, err)
	}
	return place, lines, k, err
}

// direct opens the port from this computer. The texts are empty if an SSH server
// answers.
func direct(ctx context.Context, s sshconfig.Settings) (text, advice string) {
	result := reach.Checker{Timeout: reach.Timeout}.Check(ctx, sshconfig.Settings{HostName: s.HostName, Port: s.Port})
	if result.State == reach.Up {
		return "", ""
	}
	if text, advice = explain(classify(result.Err), s, ""); text == "" {
		text = line(result.Err.Error())
	}
	return text, advice
}

// lookUp asks as ssh would. On Linux, the C library knows more sources of names than
// Go does without it, so getent has the last word there.
func lookUp(ctx context.Context, host string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, reach.Timeout)
	defer cancel()
	found, err := net.DefaultResolver.LookupHost(ctx, host)
	if err == nil || runtime.GOOS != "linux" {
		return found, err
	}
	out, failed := exec.CommandContext(ctx, "getent", "ahosts", "--", host).Output() //nolint:gosec // no shell, the host follows "--"
	if fields := strings.Fields(string(out)); failed == nil && len(fields) > 0 {
		return fields[:1], nil
	}
	return nil, err
}

type problem int

const (
	unknown problem = iota
	noName
	refused
	silent
	unreachable
	forbidden
	notSSH
)

// classify reads the reason that the system, ssh or a jump host gives.
func classify(err error) problem {
	text := strings.ToLower(err.Error())
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(text, p) {
				return true
			}
		}
		return false
	}
	switch {
	case errors.Is(err, reach.ErrForbidden), has("prohibited"):
		return forbidden
	case errors.Is(err, reach.ErrHungUp):
		return notSSH
	case errors.Is(err, reach.ErrNoAnswer), has("timed out", "i/o timeout", "did not properly respond"):
		return silent
	case has("name or service not known", "no such host", "name resolution", "could not resolve", "nodename nor servname", "no address associated"):
		return noName
	case has("refused"):
		return refused
	case has("no route to host", "unreachable"):
		return unreachable
	}
	return unknown
}

// explain says what a problem means. from is the jump host that has it, or "" for this
// computer.
func explain(p problem, s sshconfig.Settings, from string) (text, advice string) {
	address := net.JoinHostPort(s.HostName, s.Port)
	switch p {
	case noName:
		if from != "" {
			return i18n.Tf("%s does not know the name %s", from, s.HostName), i18n.Tf("Is the address of the host right? A new name may not be in the DNS server of %s yet.", from)
		}
		return i18n.Tf("this computer does not know the name %s", s.HostName), i18n.T("Is it spelled right, and is the VPN on?")
	case refused:
		return i18n.Tf("%s refuses the connection", address), i18n.T("The computer is there, but no SSH server uses this port, or a firewall refuses it. Is the port right, and is the SSH server running?")
	case silent:
		advice = i18n.T("The computer is off, the address is wrong, or a firewall drops the connection. From here, these look the same.")
		if from == "" {
			advice += " " + i18n.T("Is the VPN on?")
		}
		return i18n.Tf("no answer from %s", address), advice
	case unreachable:
		return i18n.Tf("no way through the network to %s", address), i18n.T("The computer is off, or a route to its network is missing.")
	case forbidden:
		return i18n.Tf("%s does not allow connections to %s", from, address), i18n.T("Its SSH server forbids them (AllowTcpForwarding or PermitOpen). Only its administrator can change that.")
	case notSSH:
		return i18n.Tf("%s hangs up without a word of SSH", address), i18n.T("Another program may use this port. Or the SSH server is overloaded, or blocks this address for a while, as fail2ban does.")
	}
	return "", ""
}

// line is the last line of an error, which says most.
func line(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return sshconfig.Clean(i18n.System(strings.TrimSpace(lines[len(lines)-1])))
}
