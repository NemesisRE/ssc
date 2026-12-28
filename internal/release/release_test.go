package release

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func at(text string) time.Time {
	t, err := time.Parse(time.RFC3339, text)
	if err != nil {
		panic(err)
	}
	return t
}

const (
	oldCommit = "1111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	newCommit = "2222222aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func TestNewer(t *testing.T) {
	release := func(tag, date string) Release { return Release{Tag: tag, Date: at(date)} }
	pre := func(commit, date string) Release { return Release{Tag: "preview", Commit: commit, Date: at(date)} }
	noon := at("2026-12-28T12:00:00Z")
	for _, c := range []struct {
		name  string
		build Build
		found []Release
		want  string
	}{
		{"release, next one", Build{Version: "v0.9.0"}, []Release{release("v0.10.0", "2026-12-28T12:00:00Z")}, "v0.10.0"},
		{"release, same", Build{Version: "v0.10.0"}, []Release{release("v0.10.0", "2026-12-28T12:00:00Z")}, ""},
		{"release, older", Build{Version: "v1.0.0"}, []Release{release("v0.10.0", "2026-12-28T12:00:00Z")}, ""},
		{"release, only a preview", Build{Version: "v0.1.0"}, []Release{pre(newCommit, "2027-01-01T00:00:00Z")}, ""},
		{"preview, next one", Build{"preview (1111111, 2026-12-28)", noon}, []Release{pre(newCommit, "2026-12-28T13:00:00Z")}, "preview"},
		{"preview, same", Build{"preview (1111111, 2026-12-28)", noon}, []Release{pre(oldCommit, "2026-12-28T12:00:00Z")}, ""},
		{"preview, GitHub is behind", Build{"preview (2222222, 2026-12-28)", noon}, []Release{pre(oldCommit, "2026-12-28T11:00:00Z")}, ""},
		{"preview, release and preview", Build{"preview (1111111, 2026-12-28)", noon}, []Release{release("v0.1.0", "2026-12-28T13:00:00Z"), pre(newCommit, "2026-12-28T14:00:00Z")}, "v0.1.0 preview"},
		{"preview, release of the same commit", Build{"preview (1111111, 2026-12-28)", noon}, []Release{release("v0.1.0", "2026-12-28T12:00:00Z")}, ""},
		{"preview without the time", Build{Version: "preview (1111111, 2026-12-28)"}, []Release{pre(newCommit, "2026-12-28T00:30:00Z")}, "preview"},
	} {
		var got []string
		for _, r := range c.build.Newer(c.found) {
			got = append(got, r.Tag)
		}
		if strings.Join(got, " ") != c.want || !c.build.Known() {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	for _, v := range []string{"", "unknown", "(devel)", "v0.0.0-20261228120000-111111111111", "v0.0.0-test"} {
		if (Build{Version: v}).Known() {
			t.Errorf("%q is no release", v)
		}
	}
}

func TestAsk(t *testing.T) {
	latest, asked := "", 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if agent := r.UserAgent(); agent != "ssc" {
			t.Errorf("user agent %q", agent)
		}
		switch r.URL.Path {
		case "/repos/NemesisRE/ssc/releases/latest":
			if latest == "" {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(latest))
		case "/repos/NemesisRE/ssc/releases/tags/preview":
			_, _ = w.Write([]byte(`{"tag_name":"preview","target_commitish":"` + newCommit + `","created_at":"2026-12-28T13:00:00Z","assets":[{}]}`))
		default:
			t.Errorf("path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	s := Source{API: server.URL, File: filepath.Join(t.TempDir(), "ssc", "releases.json")}
	now := at("2026-12-28T15:00:00Z")
	if _, old := s.Kept(now); !old {
		t.Error("nothing is kept yet")
	}
	for _, c := range []struct{ latest, want string }{
		{"", "preview"},
		{`{"tag_name":"v0.1.0","created_at":"2026-12-28T12:00:00Z","assets":[]}`, "preview"}, // no files yet
		{`{"tag_name":"v0.1.0","target_commitish":"main","created_at":"2026-12-28T12:00:00Z","assets":[{}]}`, "v0.1.0 preview"},
	} {
		latest = c.latest
		list, err := s.Ask(context.Background(), now)
		kept, old := s.Kept(now.Add(time.Hour))
		if err != nil || tagsOf(list) != c.want || tagsOf(kept) != c.want || old {
			t.Errorf("%s: %v, kept %v %v, %v", c.latest, list, kept, old, err)
		}
	}
	if _, old := s.Kept(now.Add(25 * time.Hour)); !old {
		t.Error("after a day it is time to ask again")
	}
	if asked != 6 {
		t.Errorf("%d requests", asked)
	}
	latest = `{"tag_name":"v1.0.0\u001b[31m","created_at":"2026-12-28T12:00:00Z","assets":[{}]}`
	if _, err := s.Ask(context.Background(), now); err == nil {
		t.Error("a strange name must be an error")
	}
	server.Close()
	if _, err := s.Ask(context.Background(), now); err == nil {
		t.Error("no network must be an error")
	}
	if kept, _ := s.Kept(now); tagsOf(kept) != "v0.1.0 preview" {
		t.Errorf("an error must keep the last answer, not %v", kept)
	}
}

func tagsOf(list []Release) string {
	var out []string
	for _, r := range list {
		out = append(out, r.Tag)
	}
	return strings.Join(out, " ")
}
