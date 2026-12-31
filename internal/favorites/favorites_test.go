package favorites

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreMissingAndVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "favorites.json")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("missing file should open empty: %v", err)
	}
	if s.Has(Host, []string{"web01"}) || s.HasSnippet("", "uptime") {
		t.Fatal("empty store must not report favorites")
	}

	if err := os.WriteFile(path, []byte(`{"version": 99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "99") {
		t.Fatalf("expected unsupported version error, got %v", err)
	}

	if err := os.WriteFile(path, []byte(`{broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("expected parse error for invalid JSON")
	}
}

func TestStoreHostsAliasesAndKinds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "favorites.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set(Host, []string{"web", "web.example.com"}, true); err != nil {
		t.Fatal(err)
	}
	if !s.Has(Host, []string{"WEB", "web.example.com"}) || !s.Has(Host, []string{"WEB.EXAMPLE.COM"}) {
		t.Fatal("alias and case-insensitive lookup should match canonical name")
	}
	if s.Has(Bastion, []string{"web.example.com"}) || s.Has(Tunnel, []string{"web.example.com"}) {
		t.Fatal("favorites must be isolated per kind")
	}
	if err := s.Set(Bastion, []string{"gate"}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(Tunnel, []string{"db-tun"}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(Host, []string{"web", "web.example.com"}, false); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Has(Host, []string{"web.example.com"}) {
		t.Fatal("removing by names slice must remove canonical entry")
	}
	if !reloaded.Has(Bastion, []string{"gate"}) || !reloaded.Has(Tunnel, []string{"db-tun"}) {
		t.Fatal("bastion and tunnel favorites must persist")
	}
}

func TestStoreSetAllAndConcurrentEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "favorites.json")
	s1, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.SetAll(Host, [][]string{{"a"}, {"b"}}, true); err != nil {
		t.Fatal(err)
	}
	if err := s2.Set(Host, []string{"c"}, true); err != nil {
		t.Fatal(err)
	}
	if !s2.Has(Host, []string{"a"}) || !s2.Has(Host, []string{"b"}) || !s2.Has(Host, []string{"c"}) {
		t.Fatal("Set must preserve concurrent writes from another store")
	}
	// Duplicate SetAll keeps canonical name once.
	if err := s2.SetAll(Host, [][]string{{"A", "a.example.com"}, {"c"}}, true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), "a.example.com") != 1 || strings.Contains(string(data), `"a"`) {
		t.Fatalf("unexpected canonicalized content:\n%s", data)
	}
	if err := s2.SetAll(Host, [][]string{{"a.example.com"}, {"b"}}, false); err != nil {
		t.Fatal(err)
	}
	if s2.Has(Host, []string{"a.example.com"}) || s2.Has(Host, []string{"b"}) || !s2.Has(Host, []string{"c"}) {
		t.Fatal("bulk removal should only drop specified hosts")
	}
}

func TestStoreSnippets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "favorites.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSnippet("", "uptime", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSnippet("infra", "uptime", true); err != nil {
		t.Fatal(err)
	}
	if !s.HasSnippet("", "UPTIME") || !s.HasSnippet("INFRA", "uptime") {
		t.Fatal("snippet lookup should be case-insensitive")
	}
	if s.HasSnippet("other", "uptime") {
		t.Fatal("snippet list must match")
	}
	if err := s.SetSnippet("", "uptime", false); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.HasSnippet("", "uptime") || !reloaded.HasSnippet("infra", "uptime") {
		t.Fatal("removing local snippet must not affect shared list snippet with same name")
	}
}
