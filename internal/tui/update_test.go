package tui

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/release"
	"github.com/NemesisRE/ssc/internal/theme"
)

func TestUpdateNotice(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests++; !strings.HasSuffix(r.URL.Path, "/latest") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"tag_name":"v0.2.0","created_at":"2026-12-28T12:00:00Z","assets":[{}]}`))
	}))
	defer server.Close()

	m := start(t, 140, 30)
	m.updates.source = release.Source{API: server.URL, File: filepath.Join(t.TempDir(), "releases.json")}
	m.updates.build = release.Build{Version: "v0.0.0-test"}
	if m.checkUpdates() != nil {
		t.Error("a build from the source must not ask")
	}
	m.updates.build.Version = "v0.1.0"
	off := false
	m.own.CheckUpdates = &off
	if m.checkUpdates() != nil {
		t.Error("the setting must turn it off")
	}
	m.own.CheckUpdates = nil
	cmd := m.checkUpdates()
	if cmd == nil {
		t.Fatal("no check")
	}
	m.Update(cmd())
	for _, look := range theme.Styles() {
		for _, font := range []bool{false, true} {
			draw.Use(look, "", font)
			want := "0 Messages ✗1 " + levelInfo.mark() + "1"
			if font {
				want = "0 Messages " + draw.IconError + " 1 " + draw.IconInfo + " 1"
			}
			if lines := strings.Split(screen(m), "\n"); !strings.Contains(strings.Join(lines[:3], "\n"), want) {
				t.Errorf("%s: no %q:\n%s", look, want, strings.Join(lines, "\n"))
			}
		}
	}
	draw.Use("", "", false)
	press(m, "0", "end", "enter")
	if got := screen(m); !strings.Contains(got, "Here: v0.1.0") {
		t.Errorf("Enter shows no details:\n%s", got)
	}
	press(m, "esc", "1")
	if m.updates.newer = nil; m.checkUpdates() != nil || len(m.updates.newer) != 1 || requests != 2 {
		t.Errorf("the answer must do for a day, %d requests", requests)
	}
	press(m, "U")
	if got := screen(m); !strings.Contains(got, "Here: v0.1.0") || !strings.Contains(got, "https://github.com/NemesisRE/ssc/releases/tag/v0.2.0") {
		t.Errorf("no details:\n%s", got)
	}
	press(m, "esc")

	m.updates.build.Version, m.updates.newer = "v0.2.0", nil
	m.Update(m.showUpdates()())
	if !strings.Contains(m.status, "newest version") {
		t.Errorf("status %q", m.status)
	}
	server.Close()
	m.status = ""
	m.Update(m.askReleases(false)())
	if m.status != "" {
		t.Errorf("no network must be silent, not %q", m.status)
	}
	m.Update(m.askReleases(true)())
	if !m.statusBad {
		t.Error("whoever asks must see the error")
	}
}
