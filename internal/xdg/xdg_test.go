package xdg

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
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

func TestWriteFileKeepsPermissions(t *testing.T) {
	dir := t.TempDir()
	shared, link, fresh := filepath.Join(dir, "shared"), filepath.Join(dir, "link"), filepath.Join(dir, "new", "file")
	if err := os.WriteFile(shared, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o664); err != nil {
		t.Fatal(err)
	}
	path := shared
	if err := os.Symlink(shared, link); err == nil { // Windows may not allow it
		path = link
	}
	for _, p := range []string{path, fresh} {
		if err := WriteFile(p, []byte("text")); err != nil {
			t.Fatal(err)
		}
	}
	for p, want := range map[string]os.FileMode{shared: 0o664, fresh: 0o600} {
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode() != want {
			t.Errorf("%s has the mode %v, want %v", p, info.Mode(), want)
		}
		if data, _ := os.ReadFile(p); string(data) != "text" {
			t.Errorf("%s contains %q", p, data)
		}
	}
	if list, _ := filepath.Glob(filepath.Join(dir, ".ssc-*")); len(list) != 0 {
		t.Errorf("left behind: %q", list)
	}
}

// Windows refuses to replace a file while another program reads it, such as ssh or a
// virus scanner, and to read it while it is replaced.
func TestWhileOthersRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	if err := WriteFile(path, []byte("x")); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var others sync.WaitGroup
	for range 2 {
		others.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
					_, _ = os.ReadFile(path)
					time.Sleep(time.Millisecond)
				}
			}
		})
	}
	others.Go(func() {
		defer close(done)
		for i := range 300 {
			if err := WriteFile(path, []byte("x")); err != nil {
				t.Errorf("write %d: %v", i, err)
				return
			}
		}
	})
	for reading := true; reading; {
		select {
		case <-done:
			reading = false
		default:
			time.Sleep(time.Millisecond)
			if data, err := ReadFile(path); err != nil || string(data) != "x" {
				t.Errorf("read %q: %v", data, err)
				<-done
				reading = false
			}
		}
	}
	others.Wait()
}
