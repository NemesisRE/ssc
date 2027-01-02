package tui

import (
	"errors"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// reachAtOnce limits how many hosts are checked at the same time.
const reachAtOnce = 6

type (
	// reachState is what the checks have found out.
	reachState struct {
		results map[string]reachResult // by reachTarget.target
		waiting map[string]bool
		run     []reachTarget // hosts of the checks since nothing was waiting
		skipped string        // why hosts were left out
		slots   chan struct{}

		file     string               // keeps results between starts
		history  string               // when hosts did and did not answer
		answered map[string]time.Time // when they did last, by target

		auto  map[string]bool      // checks in the background that nobody asked for
		tried map[string]time.Time // when they started last
	}
	reachResult struct {
		reach.Result
		at time.Time
	}
	reachTarget struct {
		name     string
		names    []string
		settings sshconfig.Settings
	}
	reachMsg struct {
		host   string
		target string
		result reach.Result
		auto   bool
		// rest are more hosts behind the same jump host. They wait for the first
		// one, so that a jump host that refuses the login is asked only once.
		rest []reachTarget
	}
)

func (r *reachState) prepare() {
	if r.results == nil {
		r.results, r.waiting = map[string]reachResult{}, map[string]bool{}
		r.auto, r.tried = map[string]bool{}, map[string]time.Time{}
		r.slots = make(chan struct{}, reachAtOnce)
	}
}

// jumpLoop reports whether ssh would start itself without end.
func (m *model) jumpLoop() bool {
	return slices.ContainsFunc(m.survey.Problems, func(p sshconfig.Problem) bool { return p.Kind == sshconfig.JumpLoop })
}

// refuseLoop reports whether the way to a host leads back to itself, and says so.
// ssh would start itself until the computer has no memory left.
func (m *model) refuseLoop(s sshconfig.Settings) bool {
	seen := map[string]bool{}
	for hop := sshconfig.FirstHop(s.ProxyJump); hop != ""; {
		if seen[strings.ToLower(hop)] {
			m.say(i18n.T("A jump host leads back to itself, see 0."), true)
			return true
		}
		seen[strings.ToLower(hop)] = true
		b, _ := m.bastion(hop)
		hop = sshconfig.FirstHop(b.Settings.ProxyJump)
	}
	return false
}

// hostTargets returns hosts of the survey for checkReach.
func (m *model) hostTargets(hosts ...int) []reachTarget {
	out := make([]reachTarget, 0, len(hosts))
	for _, i := range hosts {
		h := m.survey.Hosts[i]
		out = append(out, reachTarget{name: h.Name, names: h.Names(), settings: m.survey.Settings[i]})
	}
	return out
}

// bastionTargets returns jump hosts of the survey for checkReach.
func (m *model) bastionTargets(rows ...int) []reachTarget {
	out := make([]reachTarget, 0, len(rows))
	for _, i := range rows {
		b := m.survey.Bastions[i]
		out = append(out, reachTarget{name: b.Name, names: b.Names(), settings: b.Settings})
	}
	return out
}

// checkReach checks hosts that the user has asked for.
func (m *model) checkReach(hosts []reachTarget) tea.Cmd {
	r := &m.reach
	r.prepare()
	if len(r.waiting) == 0 {
		r.run, r.skipped = nil, ""
	}
	loop := m.jumpLoop()
	behind := map[string][]reachTarget{}
	var now []tea.Cmd
	networkSkipped := false
	for _, t := range hosts {
		if r.waiting[t.name] {
			continue
		}
		if req, blocked := m.networkBlocked(t.names, t.settings); blocked {
			r.skipped = i18n.Tf("Connect to the network %s first.", req.Name)
			networkSkipped = true
			continue
		}
		dest := sshconfig.FirstHop(t.settings.ProxyJump)
		b, known := m.bastion(dest)
		shared := known && m.control.CanShare(b.Settings)
		switch {
		case dest != "" && loop: // ssh would start itself without end
			r.skipped = i18n.T("A jump host leads back to itself, see 0.")
			continue
		case shared && !m.open.bastions[b.Dest]: // it may need a code
			r.skipped = i18n.Tf("Connect %s first, with b.", b.Name)
			continue
		}
		delete(r.results, t.target())
		r.waiting[t.name] = true
		r.run = append(r.run, t)
		if dest == "" || shared {
			now = append(now, m.reachCommand(t, nil, false))
		} else {
			behind[dest] = append(behind[dest], t)
		}
	}
	for _, list := range behind {
		now = append(now, m.reachCommand(list[0], list[1:], false))
	}
	if networkSkipped {
		if cmd := m.checkNetworks(false); cmd != nil {
			now = append(now, cmd)
		}
	}
	if len(now) == 0 {
		if len(r.waiting) == 0 && r.skipped != "" {
			m.say(r.skipped, true)
		}
		return nil
	}
	if len(r.waiting) > 0 {
		m.sayWaiting()
	} else if r.skipped != "" {
		m.say(r.skipped, true)
	}
	return tea.Batch(now...)
}

func (m *model) bastion(dest string) (sshconfig.Bastion, bool) {
	for _, b := range m.survey.Bastions {
		if b.Is(dest) {
			return b, true
		}
	}
	return sshconfig.Bastion{}, false
}

func (m *model) reachCommand(t reachTarget, rest []reachTarget, auto bool) tea.Cmd {
	checker, slots := reach.Checker{SSH: m.resolver, Timeout: reach.Timeout, Dial: m.control.Dial, NoLogin: auto}, m.reach.slots
	return func() tea.Msg {
		slots <- struct{}{}
		defer func() { <-slots }()
		return reachMsg{host: t.name, target: t.target(), result: checker.Check(m.ctx, t.settings), rest: rest, auto: auto}
	}
}

func (m *model) reached(msg reachMsg) tea.Cmd {
	r := &m.reach
	if msg.auto {
		return m.autoReached(msg)
	}
	set := func(name, target string) {
		delete(r.waiting, name)
		r.results[target] = reachResult{msg.result, m.now()}
	}
	defer m.pickReachable()
	set(msg.host, msg.target)
	var next []tea.Cmd
	for _, t := range msg.rest {
		if msg.result.State == reach.Unknown {
			set(t.name, t.target())
		} else {
			next = append(next, m.reachCommand(t, nil, false))
		}
	}
	if len(r.waiting) > 0 {
		m.sayWaiting()
		return tea.Batch(next...)
	}
	m.saveChecks()
	if len(r.run) == 1 {
		text, why, _ := m.reachText(r.run[0])
		result := r.results[r.run[0].target()]
		m.say(i18n.Tf("%s reachable: %s", r.run[0].name, text+", "+why), result.State != reach.Up)
		return nil
	}
	count := map[reach.State]int{}
	for _, t := range r.run {
		count[r.results[t.target()].State]++
	}
	text := i18n.Tf("%d reachable, %d not", count[reach.Up], count[reach.Down])
	if n := count[reach.Unknown]; n > 0 {
		text += ", " + i18n.Tf("%d unknown", n)
	}
	if r.skipped != "" {
		text += ". " + r.skipped
	}
	m.say(text, count[reach.Up] < len(r.run) || r.skipped != "")
	return nil
}

func (m *model) sayWaiting() {
	r := &m.reach
	if len(r.run) == 1 {
		m.say(i18n.Tf("Checking %s …", r.run[0].name), false)
		return
	}
	m.say(i18n.Tf("Checking hosts, %d of %d done …", len(r.run)-len(r.waiting), len(r.run)), false)
}

// reachText describes what is known about a host and why. Both are "" if it was
// not checked.
func (m *model) reachText(host reachTarget) (text, why string, look lipgloss.Style) {
	if req, blocked := m.networkBlocked(host.names, host.settings); blocked {
		why = i18n.Tf("Needs the network %s", req.Name)
		if req.Via != "" {
			why = i18n.Tf("Needs the network %s (via %s)", req.Name, req.Via)
		}
		return i18n.T("network disconnected"), why, draw.Warn
	}
	if m.reach.waiting[host.name] {
		return i18n.T("checking …"), "", draw.Dim
	}
	r, ok := m.reach.results[host.target()]
	if !ok {
		if dest := sshconfig.FirstHop(host.settings.ProxyJump); dest != "" {
			if b, known := m.bastion(dest); known && m.control.CanShare(b.Settings) && !m.open.bastions[b.Dest] {
				return i18n.Tf("%s disconnected (b)", b.Name), "", draw.Dim
			}
		}
		return "", "", draw.Dim
	}
	at := " (" + i18n.Clock(r.at) + ")"
	switch r.State {
	case reach.Up:
		return i18n.T("yes") + at, i18n.Tf("%s after %d ms", r.Server, r.Took.Milliseconds()), draw.Good
	case reach.Down:
		return i18n.T("no") + at, reachReason(r.Err), draw.Bad
	}
	return i18n.T("unknown") + at, reachReason(r.Err), draw.Dim
}

func reachReason(err error) string {
	switch {
	case errors.Is(err, reach.ErrNoAnswer):
		return i18n.T("no answer")
	case errors.Is(err, reach.ErrHungUp):
		return i18n.T("the connection was closed at once")
	case errors.Is(err, reach.ErrForbidden):
		return i18n.T("the jump host does not allow it")
	case errors.Is(err, reach.ErrJumpSilent):
		return i18n.T("the jump host no longer answers")
	case errors.Is(err, reach.ErrNotFromJump):
		return i18n.T("the jump host cannot connect to it")
	case errors.Is(err, reach.ErrProxyCommand):
		return i18n.T("the host uses a ProxyCommand")
	}
	return sshconfig.Clean(oneLine(err.Error()))
}

// reachMark is shown in front of every host: a dot if it answers, a circle if
// not, a diamond if its network is disconnected, so that they differ without colours.
func (m *model) reachMark(host reachTarget) (string, lipgloss.Style) {
	if _, blocked := m.networkBlocked(host.names, host.settings); blocked {
		return draw.NetworkMark, draw.Warn
	}
	if m.reach.waiting[host.name] {
		return "… ", draw.Dim
	}
	switch m.reach.results[host.target()].State {
	case reach.Up:
		return draw.StateMark(true), draw.Good
	case reach.Down:
		return draw.StateMark(false), draw.Bad
	}
	return "· ", draw.Dim
}
