package xdg

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestVariablesWin(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, "data"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "run"))
	if got, err := Data(); err != nil || got != filepath.Join(base, "data", "ssc") {
		t.Errorf("Data() = %q, %v", got, err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "conf"))
	if got, err := Config(); err != nil || got != filepath.Join(base, "conf", "ssc") {
		t.Errorf("Config() = %q, %v", got, err)
	}
	if got, err := Runtime(); err != nil || got != filepath.Join(base, "run", "ssc") {
		t.Errorf("Runtime() = %q, %v", got, err)
	}
}

func TestDefaults(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has its own defaults")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "relative/is/ignored")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("XDG_RUNTIME_DIR", "")
	if got, err := Data(); err != nil || got != filepath.Join(home, ".local", "share", "ssc") {
		t.Errorf("Data() = %q, %v", got, err)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	if got, err := Config(); err != nil || got != filepath.Join(home, ".config", "ssc") {
		t.Errorf("Config() = %q, %v", got, err)
	}
	if got, err := Runtime(); err != nil || got != filepath.Join(home, ".local", "state", "ssc") {
		t.Errorf("Runtime() = %q, %v", got, err)
	}
}
