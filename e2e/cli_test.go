// Package e2e runs the built ssc program together with a real OpenSSH.
package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"

	"github.com/NemesisRE/ssc/internal/cli"
)

func TestMain(m *testing.M) {
	testscript.Main(m, map[string]func(){
		"ssc": func() {
			os.Exit(cli.Run(context.Background(), "v0.0.0-test", os.Args[1:], os.Stdout, os.Stderr))
		},
	})
}

// TestScripts runs testdata/script/*.txtar on Linux, macOS and Windows, with
// the ssh of that system. @WORK@ in a config becomes the script's directory.
func TestScripts(t *testing.T) {
	testscript.Run(t, testscript.Params{
		Dir: "testdata/script",
		Setup: func(env *testscript.Env) error {
			env.Setenv("SSC_LANG", "en")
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
