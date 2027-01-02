package tui

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// ssh uses an open connection without asking whether it still leads anywhere. After the
// computer slept or changed its network, everything through it would hang. So ssc asks the
// other side first, which takes no longer than one way there and back.

// askingPause is how long an answer may take before ssc says what it waits for.
const askingPause = 300 * time.Millisecond

type (
	// asking is the wait for the answers of open connections.
	asking struct {
		ctx  context.Context
		stop func()
		then func() tea.Cmd // what the user wanted to do
		back *menu          // where Esc leads from what comes next
		name string
		slow bool // the user sees that ssc waits
	}
	// answeredMsg names the connections that have given no answer.
	answeredMsg struct {
		asking *asking
		silent []sshconfig.Bastion
	}
	stillAskingMsg struct{ asking *asking }
	// droppedMsg says that silent connections are closed.
	droppedMsg struct {
		silent []sshconfig.Bastion
		then   func() tea.Cmd
		err    error
	}
)

// ifAnswered goes on with then, unless an open connection on the way to one of the hosts no
// longer answers. through leaves out connections to the hosts themselves, which a tunnel
// does not use.
func (m *model) ifAnswered(hosts []string, through bool, then func() tea.Cmd) tea.Cmd {
	var ways [][]sshconfig.Bastion
	var all []sshconfig.Bastion
	for i, h := range m.survey.Hosts {
		if !slices.Contains(hosts, h.Name) {
			continue
		}
		way := m.openWay(i, through)
		for _, b := range way {
			if !slices.ContainsFunc(all, sameDest(b)) {
				all = append(all, b)
			}
		}
		ways = append(ways, way)
	}
	m.stopAsking()
	if len(all) == 0 {
		return then()
	}
	a := &asking{then: then, name: bastionNames(all)}
	a.ctx, a.stop = context.WithCancel(m.ctx)
	m.asking = a
	cmds := []tea.Cmd{func() tea.Msg {
		return answeredMsg{asking: a, silent: firstSilent(ways, m.askAll(a.ctx, all))}
	}}
	if m.after != nil {
		cmds = append(cmds, m.after(askingPause, stillAskingMsg{a}))
	}
	return tea.Batch(cmds...)
}

func sameDest(b sshconfig.Bastion) func(sshconfig.Bastion) bool {
	return func(o sshconfig.Bastion) bool { return strings.EqualFold(o.Dest, b.Dest) }
}

func bastionNames(list []sshconfig.Bastion) string {
	names := make([]string, len(list))
	for i, b := range list {
		names[i] = sshconfig.Clean(b.Name)
	}
	return shortList(names)
}

// openWay returns the open connections that ssh could use for a host, the one that it takes
// first.
func (m *model) openWay(i int, through bool) (out []sshconfig.Bastion) {
	name, s := m.survey.Hosts[i].Name, m.survey.Settings[i]
	if !through {
		own, known := m.bastion(name)
		if !known {
			own = sshconfig.Bastion{Name: name, Dest: name, Settings: s}
		}
		if m.control.Kept(own) {
			out = append(out, own)
		}
	}
	const most = 10 // a jump host could lead back to itself
	jump := s.ProxyJump
	for range most {
		hops := strings.Split(jump, ",")
		jump = ""
		for _, hop := range slices.Backward(hops) {
			b, known := m.bastion(sshconfig.FirstHop(hop))
			if !known {
				continue
			}
			if m.control.Kept(b) && !slices.ContainsFunc(out, sameDest(b)) {
				out = append(out, b)
			}
			jump = b.Settings.ProxyJump // in the end that of the first hop, all others have their way from here
		}
	}
	return out
}

// askAll asks all connections at once and returns the destinations of those without an answer.
func (m *model) askAll(ctx context.Context, all []sshconfig.Bastion) map[string]bool {
	const atOnce = 10
	slots, out := make(chan struct{}, atOnce), map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, b := range all {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if ctx.Err() == nil && m.control.Silent(ctx, b) {
				mu.Lock()
				defer mu.Unlock()
				out[b.Dest] = true
			}
		})
	}
	wg.Wait()
	return out
}

// firstSilent returns the connections that are in the way. One that answers needs none of those
// behind it.
func firstSilent(ways [][]sshconfig.Bastion, silent map[string]bool) (out []sshconfig.Bastion) {
	for _, way := range ways {
		for _, b := range way {
			if !silent[b.Dest] {
				break
			}
			if !slices.ContainsFunc(out, sameDest(b)) {
				out = append(out, b)
			}
		}
	}
	return out
}

func (m *model) stopAsking() {
	if m.asking == nil {
		return
	}
	m.asking.stop()
	if m.status == m.asking.text() {
		m.status = ""
	}
	m.asking = nil
}

func (a *asking) text() string { return i18n.Tf("Waiting for an answer of %s …", a.name) }

func (m *model) stillAsking(msg stillAskingMsg) {
	if m.asking == msg.asking {
		msg.asking.slow = true
		m.say(msg.asking.text(), false)
	}
}

func (m *model) answered(msg answeredMsg) tea.Cmd {
	a := msg.asking
	if m.asking != a {
		return nil // the user has stopped it or wanted something else
	}
	m.stopAsking()
	if m.menu != nil || m.form != nil || m.prompt != nil {
		return nil // the same: nothing may take the place of what is open now
	}
	var cmd tea.Cmd
	if len(msg.silent) == 0 {
		cmd = a.then()
	} else {
		m.askReconnect(msg.silent, a.then)
	}
	m.leadsBack(a.back)
	return cmd
}

// askReconnect offers a new connection in place of those that no longer answer.
func (m *model) askReconnect(silent []sshconfig.Bastion, then func() tea.Cmd) {
	names := bastionNames(silent)
	again, anyway := i18n.Tf("Connect %s again and go on", names), i18n.T("Go on anyway")
	d := &menu{title: i18n.Tf("The open connection to %s no longer answers", names), dialog: true, items: []menuItem{
		cancelItem(),
		{label: again, enter: again, run: func() tea.Cmd { return m.reconnect(silent, then) }},
		{label: anyway, enter: anyway, run: then},
	}}
	line, _ := d.report(m.dialogWidth())
	line(draw.Piece{Text: " "})
	for _, text := range []string{
		i18n.T("It is probably dead, for example because the computer slept or changed its network. ssh would not notice that and wait."),
		i18n.T("A new one ends all sessions, copies and tunnels in the old one, also in other windows."),
	} {
		for _, l := range draw.WrapWords(text, m.dialogWidth()) {
			line(draw.Piece{Text: l, Style: draw.Dim})
		}
	}
	m.openMenu(d)
}

func (m *model) reconnect(silent []sshconfig.Bastion, then func() tea.Cmd) tea.Cmd {
	return func() tea.Msg {
		for _, b := range silent {
			if err := m.control.Drop(m.ctx, b); err != nil {
				return droppedMsg{err: err}
			}
		}
		return droppedMsg{silent: silent, then: then}
	}
}

// dropped logs in to the first jump host again. If there are more, what comes then asks for
// their login.
func (m *model) dropped(msg droppedMsg) tea.Cmd {
	if msg.err != nil {
		m.say(oneLine(msg.err.Error()), true)
		return m.refresh("")
	}
	for _, b := range msg.silent {
		delete(m.open.bastions, b.Dest)
	}
	for _, b := range msg.silent {
		if known, ok := m.bastion(b.Dest); ok {
			return tea.Batch(m.refresh(""), m.loginAnd(known, msg.then))
		}
	}
	return tea.Batch(m.refresh(""), msg.then()) // ssh itself logs in again
}
