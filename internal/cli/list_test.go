package cli

import (
	"io"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
)

func TestTagsOfPatterns(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	file, err := tags.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	store, err := tags.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetAll([]tags.Entry{
		{Names: []string{"web01.example.com"}, Tags: []string{"ENV::test"}},
		{Names: []string{"Host *.example.com"}, Tags: []string{"ENV::prod", "SVC:web"}},
	}); err != nil {
		t.Fatal(err)
	}
	block := sshconfig.Block{Patterns: []string{"*.example.com"}}
	of := hostTags(io.Discard, &sshconfig.Survey{Config: &sshconfig.Config{Blocks: []sshconfig.Block{block}}, Patterns: []sshconfig.Block{block}}, config.Config{})
	for name, want := range map[string]string{
		"web01.example.com": "ENV::test SVC:web", "web02.example.com": "ENV::prod SVC:web", "other": "",
	} {
		if got := strings.Join(of(sshconfig.Host{Name: name}, sshconfig.Settings{}), " "); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}
