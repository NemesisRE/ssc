package terminal

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
)

// TestMain lets the test program take the place of ssh.
func TestMain(m *testing.M) {
	switch what := os.Getenv("SSC_TEST_EXIT"); what {
	case "":
		i18n.SetLanguage("en")
		os.Exit(m.Run())
	case "never":
		time.Sleep(time.Minute)
	default:
		_, _ = io.WriteString(os.Stdout, "said something\n")
		code, _ := strconv.Atoi(what)
		os.Exit(code)
	}
}

func program(t *testing.T, exit string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), "SSC_TEST_EXIT="+exit)
	return cmd
}

// Only a failure of ssh itself keeps its message on the screen. The exit code of the last
// command in a session says nothing.
func TestProgram(t *testing.T) {
	for _, c := range []struct {
		name         string
		exit         string
		change       func(*Program)
		fails, waits bool
	}{
		{"success", "0", nil, false, false},
		{"the last command failed", "1", nil, false, false},
		{"ssh failed", "255", nil, true, true},
		{"strict", "1", func(p *Program) { p.Strict = true }, true, true},
		{"strict success", "0", func(p *Program) { p.Strict = true }, false, false},
		{"expected", "44", func(p *Program) { p.Strict, p.Quiet = true, 44 }, true, false},
		{"other than expected", "45", func(p *Program) { p.Strict, p.Quiet = true, 44 }, true, true},
		{"the session was lost", "255", func(p *Program) { p.LoggedIn = func() bool { return true } }, true, false},
		{"no session", "255", func(p *Program) { p.LoggedIn = func() bool { return false } }, true, true},
		{"ended before it was ready", "1", func(p *Program) { p.Ready = func() bool { return false } }, true, true},
	} {
		p := &Program{Cmd: program(t, c.exit)}
		if c.change != nil {
			c.change(p)
		}
		var out bytes.Buffer
		p.SetStdin(strings.NewReader("\r"))
		p.SetStdout(&out)
		err := p.Run()
		if (err != nil) != c.fails || strings.Contains(out.String(), "Press Enter") != c.waits {
			t.Errorf("%s: %v, output %q", c.name, err, out.String())
		}
		if !strings.Contains(out.String(), "said something") {
			t.Errorf("%s: the output is missing: %q", c.name, out.String())
		}
	}
}

func TestOutputElsewhere(t *testing.T) {
	var screen, file bytes.Buffer
	p := &Program{Cmd: program(t, "0"), Output: true}
	p.Cmd.Stdout = &file
	p.SetStdout(&screen)
	if err := p.Run(); err != nil || screen.Len() > 0 || !strings.Contains(file.String(), "said something") {
		t.Errorf("%v, screen %q, file %q", err, screen.String(), file.String())
	}
}

// A tunnel never ends by itself. Once it is there, ssc goes on.
func TestReady(t *testing.T) {
	asked := 0
	p := &Program{Cmd: program(t, "never"), Ready: func() bool { asked++; return asked == 3 }}
	if err := p.Run(); err != nil || asked != 3 {
		t.Errorf("asked %d times, %v", asked, err)
	}
	if err := p.Cmd.Process.Kill(); err != nil {
		t.Error("the program should still run:", err)
	}
}

func TestTask(t *testing.T) {
	for _, c := range []struct {
		err   error
		wait  bool
		waits bool
	}{{nil, false, false}, {nil, true, true}, {errors.New("not\nsaved \x1b[2J"), false, true}} {
		var out bytes.Buffer
		p := &Task{Wait: c.wait, Do: func(_ io.Reader, out, _ io.Writer) error {
			_, _ = io.WriteString(out, "working\n")
			return c.err
		}}
		p.SetStdin(strings.NewReader("\n"))
		p.SetStdout(&out)
		p.SetStderr(&out)
		if err := p.Run(); !errors.Is(err, c.err) || !strings.HasPrefix(out.String(), "working\n") || strings.Contains(out.String(), "Press Enter") != c.waits {
			t.Errorf("%v: %v, output %q", c, err, out.String())
		}
		if c.err != nil && (!strings.Contains(out.String(), "not saved") || strings.Contains(out.String(), "\x1b")) {
			t.Errorf("output %q", out.String())
		}
	}
}

func TestWaitForEnter(t *testing.T) {
	for _, key := range []string{"\n", "\r", "\x03"} {
		in, keys := io.Pipe()
		done := make(chan struct{})
		go func() { waitForEnter(in, io.Discard, ""); close(done) }()
		_, _ = io.WriteString(keys, "x")
		select {
		case <-done:
			t.Fatal("any key is enough")
		case <-time.After(20 * time.Millisecond):
		}
		_, _ = io.WriteString(keys, key)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("%q does not count", key)
		}
	}
}
