package snippets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/hostlist"
)

func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ssc", "snippets.yaml")
	s, err := Open(path)
	if err != nil || len(s.All()) != 0 {
		t.Fatalf("a missing file: %v, %v", s, err)
	}
	other, err := Open(path) // another window
	if err != nil {
		t.Fatal(err)
	}
	a, b := hostlist.Snippet{Name: "a", Command: "one\ntwo"}, hostlist.Snippet{Name: "b", Command: "three"}
	if err := s.Change(hostlist.SnippetChange{New: &a}); err != nil {
		t.Fatal(err)
	}
	if err := other.Change(hostlist.SnippetChange{New: &b}); err != nil {
		t.Fatal(err)
	}
	if all := other.All(); len(all) != 2 || all[0] != a || all[1] != b {
		t.Errorf("the change of the other window is lost: %+v", all)
	}
	if err := other.Change(hostlist.SnippetChange{New: &hostlist.Snippet{Name: "A", Command: "x"}}); err == nil {
		t.Error("two snippets have the same name")
	}
	if err := other.Change(hostlist.SnippetChange{Old: &a}); err != nil || len(other.All()) != 1 {
		t.Errorf("%v, %+v", err, other.All())
	}
	if data, err := os.ReadFile(path); err != nil || !strings.HasPrefix(string(data), "# Your own") {
		t.Errorf("%v, %q", err, data)
	}
}

func TestNoHosts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snippets.yaml")
	if err := os.WriteFile(path, []byte("version: 1\nhosts:\n  - name: web01\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Error("hosts in the file for snippets are ignored without a word")
	}
}
