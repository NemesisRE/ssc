package tui

import (
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/state"
)

// Servers count connections without a login and block an address that makes too
// many. So checks that nobody has asked for are rare and few at a time.
const (
	autoReachEvery  = 15 * time.Minute
	autoReachAtOnce = 3
)

// target names what a check asks: hosts with the same one share the result.
func (t reachTarget) target() string {
	return strings.ToLower(t.settings.HostName) + " " + t.settings.Port + " " + strings.ToLower(t.settings.ProxyJump)
}

// autoReach checks the next hosts that can be reached without a login: direct
// ones, and those behind a jump host that is connected. It says nothing.
func (m *model) autoReach() tea.Cmd {
	r := &m.reach
	if r.file == "" || !m.own.ChecksReachability() || m.survey == nil || len(r.waiting) > 0 || len(r.auto) >= autoReachAtOnce || m.jumpLoop() {
		return nil // without the file, every start would check all hosts again
	}
	next := m.dueForReach()
	if len(next) == 0 {
		return nil
	}
	m.readChecks() // another window may have checked them
	next = m.dueForReach()
	var now []tea.Cmd
	for _, t := range next[:min(len(next), autoReachAtOnce-len(r.auto))] {
		r.auto[t.target()] = true
		r.tried[t.target()] = m.now()
		now = append(now, m.reachCommand(t, nil, true))
	}
	return tea.Batch(now...)
}

// dueForReach returns the hosts without a recent result, visible ones first.
func (m *model) dueForReach() []reachTarget {
	r := &m.reach
	r.prepare()
	var out []reachTarget
	seen := map[string]bool{}
	add := func(t reachTarget) {
		key := t.target()
		if seen[key] || !m.quietlyReachable(t.settings) {
			return
		}
		if _, blocked := m.networkBlocked(t.names, t.settings); blocked {
			return
		}
		seen[key] = true
		last := r.tried[key]
		if at := r.results[key].at; at.After(last) {
			last = at
		}
		if !r.auto[key] && m.now().Sub(last) >= autoReachEvery {
			out = append(out, t)
		}
	}
	if m.tab.picks() { // hosts that nobody looks at are not worth a connection
		for _, i := range m.visible(m.tab) {
			add(m.imports.rows[i].target())
		}
	}
	for _, t := range m.hostTargets(m.visible(tabHosts)...) {
		add(t)
	}
	for i := range m.survey.Hosts {
		add(m.hostTargets(i)[0])
	}
	return out
}

// quietlyReachable reports whether a check needs no login anywhere.
func (m *model) quietlyReachable(s sshconfig.Settings) bool {
	switch hops := sshconfig.JumpHosts(s.ProxyJump); {
	case s.Err != nil || s.HostName == "":
		return false
	case len(hops) == 0:
		return s.ProxyCommand == "" || s.ProxyCommand == "none"
	case len(hops) > 1:
		return false
	}
	b, known := m.bastion(sshconfig.FirstHop(s.ProxyJump))
	return known && m.control.CanShare(b.Settings) && m.open.bastions[b.Dest]
}

// autoReached keeps the result of a check that nobody waits for.
func (m *model) autoReached(msg reachMsg) tea.Cmd {
	r := &m.reach
	delete(r.auto, msg.target)
	if msg.result.State != reach.Unknown { // such as a connection that has just ended
		r.results[msg.target] = reachResult{msg.result, m.now()}
		m.pickReachable()
	}
	next := m.autoReach()
	if len(r.auto) == 0 {
		m.saveChecks()
	}
	return next
}

// reasons are the errors that have a translation.
var reasons = []error{reach.ErrNoAnswer, reach.ErrHungUp, reach.ErrForbidden, reach.ErrNotFromJump, reach.ErrJumpSilent, reach.ErrProxyCommand}

// readChecks takes over newer results of earlier starts and other windows.
func (m *model) readChecks() {
	m.reach.prepare()
	for target, c := range state.Checks(m.reach.file, m.now()) {
		if !c.At.After(m.reach.results[target].at) {
			continue
		}
		result := reach.Result{State: reach.Up, Server: c.Server, Took: c.Took}
		if !c.Up {
			result = reach.Result{State: reach.Down, Err: errors.New(c.Reason)}
			for _, known := range reasons {
				if known.Error() == c.Reason {
					result.Err = known
				}
			}
		}
		m.reach.results[target] = reachResult{result, c.At}
	}
}

func (m *model) saveChecks() {
	if m.reach.file == "" {
		return
	}
	checks := map[string]state.Check{}
	for target, r := range m.reach.results {
		if r.State == reach.Unknown {
			continue
		}
		c := state.Check{At: r.at, Up: r.State == reach.Up, Server: r.Server, Took: r.Took}
		if r.Err != nil {
			c.Reason = r.Err.Error()
		}
		checks[target] = c
	}
	// It only saves some checks after the next start.
	_ = state.AddChecks(m.reach.file, m.now(), checks)
	if m.reach.history != "" {
		m.reach.answered, _ = state.AddHistory(m.reach.history, checks)
		m.readRecords()
	}
}
