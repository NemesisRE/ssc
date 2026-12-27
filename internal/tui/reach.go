package tui

import (
	"errors"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// reachAtOnce limits how many hosts are checked at the same time.
const reachAtOnce = 6

type (
	// reachState is what the checks have found out, by host name.
	reachState struct {
		results map[string]reachResult
		waiting map[string]bool
		run     []string // hosts of the checks since nothing was waiting
		skipped string   // why hosts were left out
		slots   chan struct{}
	}
	reachResult struct {
		reach.Result
		at time.Time
	}
	reachTarget struct {
		name     string
		settings sshconfig.Settings
	}
	reachMsg struct {
		host   string
		result reach.Result
		// rest are more hosts behind the same jump host. They wait for the first
		// one, so that a jump host that refuses the login is asked only once.
		rest []reachTarget
	}
)

// checkReach checks hosts of the survey. It never runs by itself: servers count
// connections without a login, and may block an address that makes too many.
func (m *model) checkReach(hosts []int) tea.Cmd {
	r := &m.reach
	if r.results == nil {
		r.results, r.waiting = map[string]reachResult{}, map[string]bool{}
		r.slots = make(chan struct{}, reachAtOnce)
	}
	if len(r.waiting) == 0 {
		r.run, r.skipped = nil, ""
	}
	loop := slices.ContainsFunc(m.survey.Problems, func(p sshconfig.Problem) bool { return p.Kind == sshconfig.JumpLoop })
	behind := map[string][]reachTarget{}
	var now []tea.Cmd
	for _, i := range hosts {
		t := reachTarget{m.survey.Hosts[i].Name, m.survey.Settings[i]}
		if r.waiting[t.name] {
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
		delete(r.results, t.name)
		r.waiting[t.name] = true
		r.run = append(r.run, t.name)
		if dest == "" || shared {
			now = append(now, m.reachCommand(t, nil))
		} else {
			behind[dest] = append(behind[dest], t)
		}
	}
	for _, list := range behind {
		now = append(now, m.reachCommand(list[0], list[1:]))
	}
	if len(now) == 0 {
		if len(r.waiting) == 0 && r.skipped != "" {
			m.say(r.skipped, true)
		}
		return nil
	}
	m.sayWaiting()
	return tea.Batch(now...)
}

func (m *model) bastion(dest string) (sshconfig.Bastion, bool) {
	for _, b := range m.survey.Bastions {
		if dest != "" && strings.EqualFold(b.Dest, dest) {
			return b, true
		}
	}
	return sshconfig.Bastion{}, false
}

func (m *model) reachCommand(t reachTarget, rest []reachTarget) tea.Cmd {
	checker, slots := reach.Checker{SSH: m.resolver, Timeout: reach.Timeout, Dial: m.control.Dial}, m.reach.slots
	return func() tea.Msg {
		slots <- struct{}{}
		defer func() { <-slots }()
		return reachMsg{host: t.name, result: checker.Check(m.ctx, t.settings), rest: rest}
	}
}

func (m *model) reached(msg reachMsg) tea.Cmd {
	r := &m.reach
	set := func(name string) {
		delete(r.waiting, name)
		r.results[name] = reachResult{msg.result, m.now()}
	}
	set(msg.host)
	var next []tea.Cmd
	for _, t := range msg.rest {
		if msg.result.State == reach.Unknown {
			set(t.name)
		} else {
			next = append(next, m.reachCommand(t, nil))
		}
	}
	if len(r.waiting) > 0 {
		m.sayWaiting()
		return tea.Batch(next...)
	}
	if len(r.run) == 1 {
		text, why, _ := m.reachText(r.run[0])
		m.say(i18n.Tf("%s reachable: %s", r.run[0], text+", "+why), r.results[r.run[0]].State != reach.Up)
		return nil
	}
	count := map[reach.State]int{}
	for _, name := range r.run {
		count[r.results[name].State]++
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
		m.say(i18n.Tf("Checking %s …", r.run[0]), false)
		return
	}
	m.say(i18n.Tf("Checking hosts, %d of %d done …", len(r.run)-len(r.waiting), len(r.run)), false)
}

// reachText describes what is known about a host and why. Both are "" if it was
// not checked.
func (m *model) reachText(host string) (text, why string, look lipgloss.Style) {
	if m.reach.waiting[host] {
		return i18n.T("checking …"), "", dim
	}
	r, ok := m.reach.results[host]
	if !ok {
		return "", "", dim
	}
	at := " (" + r.at.Format("15:04") + ")"
	switch r.State {
	case reach.Up:
		return i18n.T("yes") + at, i18n.Tf("%s after %d ms", r.Server, r.Took.Milliseconds()), good
	case reach.Down:
		return i18n.T("no") + at, reachReason(r.Err), bad
	}
	return i18n.T("unknown") + at, reachReason(r.Err), dim
}

func reachReason(err error) string {
	switch {
	case errors.Is(err, reach.ErrNoAnswer):
		return i18n.T("no answer")
	case errors.Is(err, reach.ErrNotFromJump):
		return i18n.T("the jump host cannot connect to it")
	case errors.Is(err, reach.ErrProxyCommand):
		return i18n.T("the host uses a ProxyCommand")
	}
	return sshconfig.Clean(oneLine(err.Error()))
}

// reachMark is shown in front of a host that was checked.
func (m *model) reachMark(host string) (string, lipgloss.Style) {
	if m.reach.waiting[host] {
		return "… ", dim
	}
	switch m.reach.results[host].State {
	case reach.Up:
		return "✓ ", good
	case reach.Down:
		return "× ", bad
	}
	return noMarker, dim
}
