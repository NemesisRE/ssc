package tui

import (
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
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
