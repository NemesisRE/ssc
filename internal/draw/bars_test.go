package draw

import (
	"slices"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestBars(t *testing.T) {
	for _, c := range []struct {
		unknown int
		values  []int
		rows    int
		want    []string
	}{
		{2, []int{0, 1, 4, 8}, 1, []string{"·· ▁▄█"}},
		{1, []int{0, 1, 500, 1000}, 2, []string{"    █", "· ▁██"}},
		{0, []int{3, 2}, 3, []string{"█ ", "██", "██"}},
		{1, []int{0, 0}, 1, []string{"·  "}},
		{3, nil, 1, []string{"···"}},
	} {
		got := Bars(c.unknown, c.values, c.rows, Accent)
		for i := range got {
			got[i] = ansi.Strip(got[i])
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%v: %q", c, got)
		}
	}
}
