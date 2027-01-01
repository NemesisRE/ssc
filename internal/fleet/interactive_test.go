package fleet

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/sshconfig"
)

// A host whose .bashrc is only for people: it greets, and only there a program is in the PATH.
func TestInteractive(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	l := newLab(t)
	home := t.TempDir()
	rc := "case $- in *i*) ;; *) return ;; esac\necho welcome\nhello() { echo hello; }\n"
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte(rc), 0o600); err != nil {
		t.Fatal(err)
	}
	l.host("web01", l.serve(func(command string, _ io.Reader, out io.Writer) uint32 {
		if strings.Contains(command, "broken") {
			command = "echo no shell; exit 1"
		}
		cmd := exec.CommandContext(t.Context(), bash, "-c", command)
		cmd.Env = append(os.Environ(), "HOME="+home, "SHELL="+bash)
		cmd.Stdout, cmd.Stderr = out, out
		_ = cmd.Run()
		return uint32(cmd.ProcessState.ExitCode())
	}), "")
	l.write("known", l.known.String())
	r := Runner{SSH: sshconfig.Resolver{Config: l.write("config", l.config.String())}, Timeout: time.Minute}
	run := func(command string, interactive bool) Result {
		r.Interactive = interactive
		return r.Start(t.Context(), []Target{{Host: "web01"}}, command).Final()[0]
	}
	if got := run("hello", false); got.State != Failed || got.Code != 127 {
		t.Errorf("%+v", got)
	}
	command := "hello\nprintf '%s|\\\\|\\n' \"it's\" # $HOME\necho oops >&2\n(exit 5)\n"
	if got := run(command, true); got.State != Failed || got.Code != 5 || got.Text != "hello\nit's|\\|\noops" {
		t.Errorf("%+v", got)
	}
	if got := run("true", true); got.State != Done || got.Text != "" {
		t.Errorf("%+v", got)
	}
	if got := run("broken", true); got.Code != 1 || got.Text != "no shell" {
		t.Errorf("what went wrong before the command is gone: %+v", got)
	}
}

func TestAfter(t *testing.T) {
	for _, c := range []struct {
		name  string
		parts []string
		want  string
	}{
		{"in pieces", []string{"noise\nMA", "RK\non", "e\n", "MARK\n"}, "one\nMARK\n"},
		{"no mark", []string{"no", "ise"}, "noise"},
		{"too much", []string{strings.Repeat("x", keepBytes+1), "MARK\ny"}, strings.Repeat("x", keepBytes+1) + "MARK\ny"},
	} {
		var to collector
		a := after{to: &to, mark: "MARK"}
		for _, p := range c.parts {
			if n, err := a.Write([]byte(p)); n != len(p) || err != nil {
				t.Errorf("%s: %d, %v", c.name, n, err)
			}
		}
		a.end()
		if got := string(append(to.head, to.tail...)); got != c.want {
			t.Errorf("%s: %.40q", c.name, got)
		}
	}
}
