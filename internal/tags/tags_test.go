package tags

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]Tag{
		"important":         {Value: "important"},
		"Service:Web":       {Group: "Service", Value: "Web"},
		"Env::Prod":         {Group: "Env", Value: "Prod", Scoped: true},
		"Customer::A::Prod": {Group: "Customer::A", Value: "Prod", Scoped: true},
		"A:B::C":            {Group: "A:B", Value: "C", Scoped: true},
	} {
		if got := Parse(in); got != want {
			t.Errorf("Parse(%q) = %+v, want %+v", in, got, want)
		}
	}
}

func TestAdd(t *testing.T) {
	list := []string{"Env::Prod", "Service:Web"}
	got, err := Add(list, " Service:Nginx ", false)
	if err != nil || !reflect.DeepEqual(got, []string{"Env::Prod", "Service:Web", "Service:Nginx"}) {
		t.Errorf("grouped: %q, %v", got, err)
	}
	if got, err := Add(list, "service:web", false); err != nil || len(got) != 2 {
		t.Errorf("same tag in other case: %q, %v", got, err)
	}
	var conflict *ConflictError
	if _, err := Add(list, "env::Test", false); !errors.As(err, &conflict) || conflict.Old != "Env::Prod" {
		t.Errorf("scoped: %v", err)
	}
	if got, err := Add(list, "env::Test", true); err != nil || !reflect.DeepEqual(got, []string{"env::Test", "Service:Web"}) {
		t.Errorf("replace: %q, %v", got, err)
	}
	for _, bad := range []string{"", " ", ":x", "::x", "a:", "a::", "a,b", "a\x1b[2J"} {
		if _, err := Add(nil, bad, false); !errors.Is(err, ErrInvalid) {
			t.Errorf("Add(%q) = %v, want ErrInvalid", bad, err)
		}
	}
	if !reflect.DeepEqual(list, []string{"Env::Prod", "Service:Web"}) {
		t.Errorf("Add changed its argument: %q", list)
	}
}

func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "tags.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set([]string{"web01", "Web01.example.com"}, []string{"Env::Prod"}); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// The short name may change later without losing the tags.
	if got := s.Get([]string{"web01_example", "web01.example.com"}); len(got) != 1 {
		t.Errorf("tags after reopening: %q", got)
	}
	if err := s.Set([]string{"web01.example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := s.Get([]string{"web01.example.com"}); got != nil {
		t.Errorf("tags after removal: %q", got)
	}
}

func TestStoreRefusesUnknownFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tags.json")
	for _, text := range []string{"{broken", `{"version": 99, "hosts": {}}`} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(path); err == nil {
			t.Errorf("%q must not open: the next change would overwrite it", text)
		}
	}
}

func TestChange(t *testing.T) {
	list := []string{"a", "Env::Prod", "b", "Tier::1"}
	for _, c := range []struct{ old, text, want string }{
		{"env::prod", "Env::Test", "a|Env::Test|b|Tier::1"},
		{"a", "A", "A|Env::Prod|b|Tier::1"},
		{"a", "b", "Env::Prod|b|Tier::1"},
		{"b", "c", "a|Env::Prod|c|Tier::1"},
	} {
		if got, err := Change(list, c.old, c.text, false); err != nil || strings.Join(got, "|") != c.want {
			t.Errorf("%s to %s: %q, %v", c.old, c.text, got, err)
		}
	}
	var conflict *ConflictError
	if got, err := Change(list, "a", "Env::Test", false); !errors.As(err, &conflict) || len(got) != 4 {
		t.Errorf("no conflict: %q, %v", got, err)
	}
	if got, _ := Change(list, "a", "Env::Test", true); strings.Join(got, "|") != "Env::Test|b|Tier::1" {
		t.Errorf("replaced: %q", got)
	}
	if strings.Join(list, "|") != "a|Env::Prod|b|Tier::1" {
		t.Error("the list itself must not change")
	}
}

func TestTwoWindows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tags.json")
	one, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	two, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(one.Set([]string{"web01"}, []string{"a"}), two.Set([]string{"db01"}, []string{"b"})); err != nil {
		t.Fatal(err)
	}
	last, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(last.Get([]string{"web01"})) != 1 || len(last.Get([]string{"db01"})) != 1 {
		t.Errorf("the second window has overwritten the tags of the first: %v", last.hosts)
	}
}

func TestOrder(t *testing.T) {
	list := []string{
		"we", "web10", "SVC:mail", "SVC:api", "Customer::B", "Env::WAN", "important", "customer::a", "web2",
		"ENV::LAN", "env::dev", "SVC:web", "ENV:prod", "ENV::test",
	}
	slices.SortFunc(list, Order(Standard()))
	if got, want := strings.Join(list, " "), "ENV:prod ENV::test env::dev ENV::LAN Env::WAN SVC:web SVC:mail SVC:api customer::a Customer::B important we web2 web10"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestSpelling(t *testing.T) {
	for _, c := range []struct{ used, first, text, want string }{
		{"ENV::prod ENV::LAN Env::WAN", "", "env::Test", "ENV::Test"},
		{"Env::prod Env::LAN ENV::WAN", "ENV::prod", "ENV:x", "Env:x"}, // the number counts first
		{"Env::prod ENV::WAN", "ENV::prod", "env::x", "ENV::x"},
		{"env::prod Env::WAN", "Env::prod", "env::x", "Env::x"},
		{"SVC:web", "ENV::prod", "Env::x", "Env::x"}, // nobody uses the group
		{"We ENV::prod", "", "we", "we"},
		{"Customer::A::prod", "", "customer::a::test", "Customer::A::test"},
	} {
		if got := Spelling(strings.Fields(c.used), strings.Fields(c.first))(c.text); got != c.want {
			t.Errorf("%q with %q in use: %q, want %q", c.text, c.used, got, c.want)
		}
	}
}
