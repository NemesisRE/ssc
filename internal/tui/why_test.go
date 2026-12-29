package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/diagnose"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func TestWhyWindow(t *testing.T) {
	m, _ := realConfig(t, mainText, workText)
	stopped := false
	view := func(offer diagnose.Offer) *whyView {
		run := diagnose.New(diagnose.Way{Host: "web01", Settings: sshconfig.Settings{Port: "22"}, Jump: &diagnose.Jump{Bastion: m.survey.Bastions[0]}})
		run.Offer = offer
		run.Steps[0].State, run.Steps[0].Text = diagnose.Good, "me@web01"
		run.Steps[3].State, run.Steps[3].Text, run.Steps[3].Advice = diagnose.Bad, "no answer", strings.Repeat("many words ", 20)
		run.Steps[4].State = diagnose.Unclear
		stopped = false
		return &whyView{run: run, name: "web01", steps: run.Steps, running: -1, ctx: context.Background(), stop: func() { stopped = true }}
	}
	for offer, want := range map[diagnose.Offer]string{
		diagnose.Nothing: "▌ Close", diagnose.Connect: "Connect gate and go on",
		diagnose.CompareKey: "Compare the host key", diagnose.Login: "Try to log in once",
	} {
		m.showWhy(view(offer))
		if s := screen(m); !strings.Contains(s, want) || !strings.Contains(s, "● SSH config") || !strings.Contains(s, "○ Port 22") ||
			!strings.Contains(s, "no clear result") || !strings.Contains(s, "not checked") {
			t.Errorf("no %q:\n%s", want, s)
		}
		checkPlaces(t, m, nil)
		if typed(m, "esc"); m.menu != nil || !stopped {
			t.Error("Esc has to close the window and stop the check")
		}
	}

	// While a step runs there is nothing to choose, and late answers open nothing.
	d := view(diagnose.Login)
	d.running = 5
	m.showWhy(d)
	if s := screen(m); !strings.Contains(s, "… Login") || strings.Contains(s, "Try to") {
		t.Errorf("while it runs:\n%s", s)
	}
	typed(m, "esc")
	if m.Update(whyMsg{d: d, steps: d.steps}); m.menu != nil {
		t.Error("the closed window came back")
	}

	i18n.SetLanguage("de")
	t.Cleanup(func() { i18n.SetLanguage("en") })
	m.width, m.height = 80, 24
	m.showWhy(view(diagnose.Connect))
	for l := range strings.Lines(screen(m)) {
		if strings.Contains(l, "→") {
			t.Errorf("a line does not fit: %s", l)
		}
	}
}
