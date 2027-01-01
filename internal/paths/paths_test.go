package paths

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NemesisRE/ssc/internal/edit"
	"github.com/NemesisRE/ssc/internal/sshconfig"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// entries returns what All lists, by path.
func entries(config string) map[string]Entry {
	out := map[string]Entry{}
	for _, g := range All(config) {
		for _, e := range g.Entries {
			out[e.Path] = e
		}
	}
	return out
}

func TestMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	config, folder := filepath.Join(dir, "config"), filepath.Join(dir, "config.d")
	write(t, config, "Include "+filepath.ToSlash(folder)+"/*\n")
	write(t, filepath.Join(folder, edit.HostFile), "Host web01\n")
	write(t, filepath.Join(dir, "data", "ssc", "tags.json"), "{}")

	all := entries(config)
	for path, missing := range map[string]bool{
		config:                                              false,
		filepath.Join(folder, "00-ssc-*.conf"):              false,
		filepath.Join(folder, "zz-ssc*.conf"):               true,
		filepath.Join(dir, "config.backup"):                 true,
		filepath.Join(dir, "data", "ssc", "tags.json"):      false,
		filepath.Join(dir, "data", "ssc", "favorites.json"): true,
	} {
		if e, ok := all[path]; !ok || e.Missing != missing {
			t.Errorf("%s: listed %v, missing %v", path, ok, e.Missing)
		}
	}

	// ssc creates files only where ssh reads them.
	write(t, config, "Host web01\n")
	for path := range entries(config) {
		if strings.HasPrefix(path, folder) {
			t.Errorf("%s has no Include", path)
		}
	}
}

// The patterns have to cover all files that ssc creates for ssh.
func TestPatterns(t *testing.T) {
	for _, name := range []string{
		edit.HostFile, edit.BastionFile, edit.TunnelFile, edit.PatternFile,
		sshconfig.ShortNameFile, sshconfig.ListFile(1, "git", "x"), sshconfig.ListTunnelFile(1, "git", "x"),
	} {
		dir := t.TempDir()
		config := filepath.Join(dir, "config")
		write(t, config, "Include "+filepath.ToSlash(dir)+"/config.d/*\n")
		write(t, filepath.Join(dir, "config.d", name), "")
		found := 0
		for path, e := range entries(config) {
			if filepath.Dir(path) == filepath.Join(dir, "config.d") && !e.Missing {
				found++
			}
		}
		if found != 1 {
			t.Errorf("%s fits %d patterns", name, found)
		}
	}
}

// The table in the docs lists the same files.
func TestDocs(t *testing.T) {
	docs, err := os.ReadFile("../../docs/settings.md")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, variable := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(variable, filepath.Join(t.TempDir(), variable))
	}
	for path := range entries(filepath.Join(t.TempDir(), "config")) {
		if at := strings.Index(path, "XDG_"); at >= 0 {
			listed["$"+filepath.ToSlash(path[at:])] = true
		}
	}
	rows := 0
	for line := range strings.Lines(string(docs)) {
		cells := strings.Split(line, "|")
		if len(cells) < 3 || !strings.HasPrefix(cells[2], " `$XDG_") {
			continue
		}
		rows++
		if path := strings.Trim(cells[2], " `"); !listed[path] {
			t.Errorf("only the docs have %s", path)
		}
	}
	if rows != len(listed) {
		t.Errorf("the docs have %d paths, ssc %d: %v", rows, len(listed), listed)
	}
}
