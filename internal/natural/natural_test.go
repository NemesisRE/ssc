package natural

import (
	"slices"
	"testing"
)

func TestCompare(t *testing.T) {
	want := []string{
		"10.0.0.2", "10.0.0.10", "10.0.1.1", "192.0.2.1",
		"app", "App-master-prod-1", "app-worker-prod-1", "app-worker-prod-1.example.com", "app-worker-prod-2", "app-worker-prod-10",
		"db7", "db07", "db007b", "db8", "web99999999999999999999998", "web99999999999999999999999",
	}
	for i, a := range want {
		for j, b := range want {
			if got := Compare(a, b); got < 0 != (i < j) || got == 0 != (i == j) {
				t.Errorf("Compare(%q, %q) = %d", a, b, got)
			}
		}
	}
	if Compare("WEB1", "web1") != 0 {
		t.Error("case must not matter")
	}
	got := slices.Clone(want)
	slices.Reverse(got)
	if slices.SortFunc(got, Compare); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
