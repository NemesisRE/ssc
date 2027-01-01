package tui

import (
	"fmt"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func lineWidth(s string) int { return ansi.StringWidth(s) }

func largeModel(b *testing.B) *model {
	b.Helper()
	s := &sshconfig.Survey{Config: &sshconfig.Config{}}
	for i := range 2000 {
		s.Hosts = append(s.Hosts, sshconfig.Host{Name: fmt.Sprintf("web%04d", i), Aliases: []string{fmt.Sprintf("web%04d.k%d.example.com", i, i%20)}, File: "/c/hosts.conf", Line: i})
		s.Settings = append(s.Settings, sshconfig.Settings{HostName: s.Hosts[i].Aliases[0], User: "me", Port: "22", ProxyJump: "gate"})
	}
	draw.Use("", "", false)
	m := newModel(b.Context(), "/c/config", sshconfig.Resolver{})
	m.openTags(b.TempDir() + "/tags.json")
	for i, h := range s.Hosts[:200] {
		_ = m.tags.Set(h.Names(), []string{fmt.Sprintf("Customer:%d", i%20), "ENV::prod"})
	}
	m.width, m.height = 160, 50
	m.loaded(surveyMsg{survey: s})
	return m
}

// BenchmarkRender draws the host list of a large config, which happens after
// every key.
func BenchmarkRender(b *testing.B) {
	m := largeModel(b)
	for b.Loop() {
		m.move(1)
		m.render()
	}
}
