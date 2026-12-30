// Package e2e runs the built ssc program together with a real OpenSSH.
package e2e

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"
)

// tests removes what the tests share when they are done.
type tests struct{ *testing.M }

func (m tests) Run() int {
	defer func() { _ = os.RemoveAll(programs.dir) }()
	return m.M.Run()
}

func TestMain(m *testing.M) {
	if program := os.Getenv(inRaw); program != "" {
		os.Exit(runInRaw(program))
	}
	if file := os.Getenv(noteEnd); file != "" {
		os.Exit(runAndNoteEnd(file))
	}
	testscript.Main(tests{m}, map[string]func(){
		"fake-editor": fakeEditor,
	})
}

// TestScripts runs testdata/script/*.txtar on Linux, macOS and Windows, with
// the ssh of that system. @WORK@ in a config becomes the script's directory.
func TestScripts(t *testing.T) {
	ssc := program(t)
	testscript.Run(t, testscript.Params{
		Dir: "testdata/script",
		Setup: func(env *testscript.Env) error {
			env.Setenv("PATH", filepath.Dir(ssc)+string(os.PathListSeparator)+env.Getenv("PATH"))
			env.Setenv("SSC", ssc)
			env.Setenv("GOCOVERDIR", os.Getenv("GOCOVERDIR"))
			env.Setenv("SSC_LANG", "en")
			env.Setenv("XDG_STATE_HOME", filepath.Join(env.WorkDir, "state"))
			// testscript starts with an almost empty environment, but the ssh of
			// Windows ends silently without its system variables.
			if runtime.GOOS == "windows" {
				for _, name := range []string{"ProgramData", "SystemDrive", "USERPROFILE", "USERNAME", "LOCALAPPDATA"} {
					env.Setenv(name, os.Getenv(name))
				}
			}
			return filepath.WalkDir(env.WorkDir, func(path string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				work := filepath.ToSlash(env.WorkDir)
				return os.WriteFile(path, []byte(strings.ReplaceAll(string(data), "@WORK@", work)), 0o600)
			})
		},
	})
}
