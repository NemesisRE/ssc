package tui

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/results"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/state"
)

// readConnections looks up the last connections, also those from `ssc ssh`.
func (m *model) readConnections() {
	if m.connections == "" {
		return
	}
	keep, had := m.selectedHost()
	m.last = state.Connections(m.connections, m.path)
	if had { // the order may have changed
		m.selectHost(keep.Name)
	}
}

// lastTime returns when a host was reached under any of its names.
func (m *model) lastTime(host int) time.Time {
	h := m.survey.Hosts[host]
	return m.last.Last(h.Names()...)
}

func (m *model) lastConnected(host int) string {
	last := m.lastTime(host)
	if last.IsZero() {
		return ""
	}
	return i18n.DateTime(last)
}

// moveConnections keeps the connections and results of a host whose names have changed, and
// notes the change for Ctrl+Z.
func (m *model) moveConnections(old []string, name string) {
	for _, h := range m.survey.Hosts {
		if containsFold(h.Names(), name) && !slices.Equal(h.Names(), old) {
			m.steps.moved = moved{old, h.Names()}
			m.steps.lost = m.moveHistory(old, h.Names())
			return
		}
	}
}

// moveHistory hands what ssc knows about the names that are gone to the first new one. It
// stays with a name that another host has now. It returns what went wrong.
func (m *model) moveHistory(from, to []string) string {
	var errs []error
	for _, old := range from {
		if containsFold(to, old) || slices.ContainsFunc(m.survey.Hosts, func(h sshconfig.Host) bool { return containsFold(h.Names(), old) }) {
			continue
		}
		if m.connections != "" && len(m.last.Times(old)) > 0 {
			errs = append(errs, state.RenameHost(m.connections, m.path, old, to[0], m.now()))
		}
		if m.saved.dir != "" && len(m.saved.byHost[strings.ToLower(old)]) > 0 {
			errs = append(errs, results.Rename(m.saved.dir, m.saved.runs, old, to[0]))
		}
	}
	if len(errs) == 0 {
		return ""
	}
	m.readConnections()
	m.readResults()
	if err := errors.Join(errs...); err != nil {
		return ", " + i18n.Tf("but without its connections and results: %s", oneLine(err.Error()))
	}
	return ""
}
