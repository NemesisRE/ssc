package cli

import (
	"bytes"
	"io"
	"os"
	"testing"
)

func TestUseANSI(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "ansi")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })

	tests := []struct {
		name   string
		w      io.Writer
		env    map[string]string
		isTerm bool
		enable bool
		want   bool
	}{
		{name: "terminal enabled", w: f, isTerm: true, enable: true, want: true},
		{name: "NO_COLOR set", w: f, env: map[string]string{"NO_COLOR": "1"}, isTerm: true, enable: true, want: false},
		{name: "TERM dumb", w: f, env: map[string]string{"TERM": "dumb"}, isTerm: true, enable: true, want: false},
		{name: "non-file writer", w: &bytes.Buffer{}, isTerm: true, enable: true, want: false},
		{name: "not a terminal", w: f, isTerm: false, enable: true, want: false},
		{name: "console refuses ANSI", w: f, isTerm: true, enable: false, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := useANSI(
				tc.w,
				func(k string) string { return tc.env[k] },
				func(*os.File) bool { return tc.isTerm },
				func(*os.File) bool { return tc.enable },
			)
			if got != tc.want {
				t.Errorf("useANSI() = %v, want %v", got, tc.want)
			}
		})
	}
}
