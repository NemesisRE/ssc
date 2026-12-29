package tui

import (
	"context"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/diagnose"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/reach"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// whyMsg brings the result of one step of a diagnosis.
type whyMsg struct {
	d     *whyView
	steps []diagnose.Step
	more  bool
}

// whyView is the open window of a diagnosis.
type whyView struct {
	run     *diagnose.Run // only for the step that runs, or if none does
	name    string
	steps   []diagnose.Step
	running int // the step that is being checked, or -1
	ctx     context.Context
	stop    func()
	menu    *menu
}

// askWhy follows the way to the selected host until something is wrong.
func (m *model) askWhy() tea.Cmd {
	name, s, ok := m.keyTarget()
	if !ok || m.refuseLoop(s) {
		return nil
	}
	dest := name
	if m.tab == tabBastions {
		i, _ := m.selected()
		dest = m.survey.Bastions[i].Dest
	}
	way := diagnose.Way{Host: dest, Settings: s, Checker: reach.Checker{SSH: m.resolver, Timeout: reach.Timeout, Dial: m.control.Dial}}
	if hops := sshconfig.JumpHosts(s.ProxyJump); len(hops) > 0 {
		b, known := m.bastion(sshconfig.FirstHop(s.ProxyJump))
		if !known {
			b = sshconfig.Bastion{Name: sshconfig.FirstHop(s.ProxyJump), Dest: sshconfig.FirstHop(s.ProxyJump)}
		}
		way.Jump = &diagnose.Jump{Bastion: b, Shared: known && m.control.CanShare(b.Settings), Ask: !m.control.Children}
	}
	ctx, stop := context.WithCancel(m.ctx)
	d := &whyView{run: diagnose.New(way), name: name, ctx: ctx, stop: stop}
	d.steps, d.running = slices.Clone(d.run.Steps), d.run.Current()
	m.status = ""
	m.showWhy(d)
	return func() tea.Msg {
		if j := d.run.Jump; j != nil && j.Shared {
			j.Open = m.control.BastionOpen(ctx, j.Bastion)
		}
		return d.next()
	}
}

// next runs in the background.
func (d *whyView) next() tea.Msg {
	more := d.run.Next(d.ctx)
	return whyMsg{d: d, steps: slices.Clone(d.run.Steps), more: more}
}

func (m *model) gotWhy(msg whyMsg) tea.Cmd {
	d := msg.d
	if d.ctx.Err() != nil || m.menu != d.menu {
		d.stop()
		return nil // the window is closed
	}
	d.steps, d.running = msg.steps, -1
	if msg.more {
		d.running = d.run.Current()
	}
	m.showWhy(d)
	if msg.more {
		return d.next
	}
	return nil
}

func (m *model) showWhy(d *whyView) {
	w := &menu{title: i18n.Tf("Connection to %s", d.name), dialog: true, items: []menuItem{cancelItem()}}
	w.items[0].label, w.items[0].enter = i18n.T("Close"), i18n.T("close")
	if d.menu != nil {
		w.back = d.menu.back
	}
	w.cancel = func() tea.Cmd {
		d.stop()
		return m.goBack(w.back)
	}
	if d.running < 0 {
		m.offerWhy(d, w)
	}
	line := func(pieces ...piece) { w.items = append(w.items, menuItem{heading: true, pieces: pieces}) }
	width := 0
	for _, s := range d.steps {
		width = max(width, lipgloss.Width(s.Name))
	}
	line()
	for i, s := range d.steps {
		mark, look, text := "· ", dim, s.Text
		switch s.State {
		case diagnose.Good:
			mark, look = stateMark(true), good
		case diagnose.Notice:
			mark, look = stateMark(true), heading
		case diagnose.Bad:
			mark, look = stateMark(false), bad
		case diagnose.Unclear:
			if text == "" {
				text = i18n.T("no clear result")
			}
		default:
			text = i18n.T("not checked")
		}
		if i == d.running {
			mark, text = "… ", i18n.T("checking …")
		}
		textLook := look
		if s.State == diagnose.Good {
			textLook = base
		}
		line(piece{text: mark, style: look}, piece{text: pad(s.Name, width) + "  ", style: heading}, piece{text: sshconfig.Clean(text), style: textLook})
		for _, l := range wrapWords(s.Advice, whyWidth) {
			line(piece{text: strings.Repeat(" ", width+4) + l, style: dim})
		}
	}
	d.menu = w
	m.openMenu(w)
}

// whyWidth keeps the advice readable, also in a small window.
const whyWidth = 56

func wrapWords(text string, width int) []string {
	if text == "" {
		return nil
	}
	return strings.Split(lipgloss.Wrap(text, width, ""), "\n")
}

// offerWhy adds what the user can do next.
func (m *model) offerWhy(d *whyView, w *menu) {
	add := func(label string, run func() tea.Cmd) {
		w.items = append(w.items, menuItem{label: label, enter: label, run: run})
	}
	switch run := d.run; run.Offer {
	case diagnose.Connect:
		add(i18n.Tf("Connect %s and go on", run.Jump.Name), func() tea.Cmd {
			d.stop()
			cmd := m.toggleBastion(run.Jump.Bastion)
			if cmd != nil {
				m.why = m.askWhy
			}
			return cmd
		})
	case diagnose.CompareKey:
		name, s := d.name, run.Settings
		if run.OfJump {
			name, s = run.Jump.Name, run.Jump.Settings
		}
		add(i18n.T("Compare the host key"), func() tea.Cmd {
			d.stop()
			m.say(i18n.Tf("Asking %s for its host key …", name), false)
			return m.fetchKey(name, s, false)
		})
	case diagnose.Login:
		add(i18n.T("Try to log in once, without a question"), func() tea.Cmd {
			d.running = len(d.steps) - 1
			m.showWhy(d)
			return func() tea.Msg {
				run.Via = m.control.Via(d.ctx, run.Settings)
				run.Login(d.ctx)
				return whyMsg{d: d, steps: slices.Clone(run.Steps)}
			}
		})
	}
}
