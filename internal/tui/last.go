package tui

import (
	"strings"
	"time"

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

// lastConnected returns when a host was reached under any of its names, in a
// form that sorts by itself.
func (m *model) lastConnected(host int) string {
	h := m.survey.Hosts[host]
	last := m.last[strings.ToLower(h.Name)]
	for _, a := range h.Aliases {
		if t := m.last[strings.ToLower(a)]; t.After(last) {
			last = t
		}
	}
	if last.IsZero() {
		return ""
	}
	return last.In(time.Local).Format("2006-01-02 15:04")
}
