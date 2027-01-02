package e2e

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

// Keys as a terminal sends them.
const (
	up    = "\x1b[A"
	down  = "\x1b[B"
	tab   = "\t"
	enter = "\r"
	ctrlC = "\x03"
	ctrlS = "\x13"
	ctrlU = "\x15"
)

const (
	windowWidth  = 120
	windowHeight = 30
)

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// terminal is a program running in a pseudo terminal.
type terminal struct {
	t       *testing.T
	process *os.Process
	pty     io.ReadWriteCloser
	mu      sync.Mutex
	out     bytes.Buffer  // everything since the last expect
	emu     *cvt.Emulator // what a user would see
	done    chan error
}

func open(t *testing.T, cmd *exec.Cmd) *terminal {
	t.Helper()
	p, wait, err := startInTerminal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	term := &terminal{t: t, process: cmd.Process, pty: p, emu: cvt.NewEmulator(windowWidth, windowHeight), done: make(chan error, 1)}
	go func() { _, _ = io.Copy(term, p) }()
	go func() { _, _ = io.Copy(p, term.emu) }() // what a terminal answers by itself
	// Not after the copy: a tunnel in the background keeps the terminal open.
	go func() { term.done <- wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = p.Close()
	})
	return term
}

func (s *terminal) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.emu.Write(p)
	return s.out.Write(p)
}

func (s *terminal) send(keys ...string) {
	s.t.Helper()
	for _, k := range keys {
		if _, err := io.WriteString(s.pty, k); err != nil {
			s.t.Fatal(err)
		}
	}
}

// esc waits a little: what follows at once would be Alt with that key.
func (s *terminal) esc() {
	s.t.Helper()
	s.send("\x1b")
	time.Sleep(200 * time.Millisecond)
}

// expect waits for a text that a program prints, such as a question of ssh, and then
// forgets all output up to and including it. For the interface of ssc use sees: it
// only draws what changes, so a text may never come in one piece.
func (s *terminal) expect(text string) {
	s.t.Helper()
	var screen string
	s.wait(fmt.Sprintf("%q", text), func() bool {
		var rest string
		var found bool
		screen = ansi.Strip(s.out.String())
		if _, rest, found = strings.Cut(screen, text); found {
			s.out.Reset()
			s.out.WriteString(rest)
		}
		return found
	})
}

// sees waits until all texts are on the screen at the same time, and misses until
// none of them is.
func (s *terminal) sees(texts ...string) {
	s.t.Helper()
	s.wait(fmt.Sprintf("%q", texts), func() bool {
		screen := s.emu.String()
		for _, text := range texts {
			if !strings.Contains(screen, text) {
				return false
			}
		}
		return true
	})
}

func (s *terminal) screen() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.emu.String()
}

func (s *terminal) wait(what string, ready func() bool) {
	s.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		s.mu.Lock()
		ok, screen := ready(), s.emu.String()
		s.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("%s did not appear, the screen is:\n%s", what, screen)
		}
	}
}

// marked returns the lines with the marker of the selection.
func (s *terminal) marked() string {
	var out []string
	for line := range strings.SplitSeq(s.screen(), "\n") {
		if _, after, found := strings.CutLast(line, "▌ "); found &&
			!strings.HasPrefix(after, " · ") &&
			!strings.HasPrefix(after, " ● ") &&
			!strings.HasPrefix(after, " ○ ") &&
			!strings.HasPrefix(after, "★ ") {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// pick moves the cursor of a menu down to the entry that starts like this and
// presses Enter. It does not look above the cursor.
func (s *terminal) pick(entry string) {
	s.t.Helper()
	s.sees("▌ ")
	for {
		before := s.marked()
		for line := range strings.SplitSeq(before, "\n") {
			if _, after, found := strings.CutLast(line, "▌ "); found && strings.HasPrefix(strings.TrimLeft(after, "■□◉○ "), entry) {
				s.send(enter)
				return
			}
		}
		s.send(down)
		// A key that the screen does not show yet would move the cursor too far.
		// The screen can also be half drawn, without the mark at its new place.
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			now := s.marked()
			time.Sleep(50 * time.Millisecond)
			if now != "" && now != before && now == s.marked() {
				break
			}
		}
		if s.marked() == before {
			break // the last one
		}
	}
	s.t.Fatalf("no entry %q, the screen is:\n%s", entry, s.screen())
}

// position returns where a text is on the screen.
func (s *terminal) position(text string) (x, y int) {
	s.t.Helper()
	s.sees(text)
	s.mu.Lock()
	defer s.mu.Unlock()
	for y, line := range strings.Split(s.emu.String(), "\n") {
		if before, _, found := strings.Cut(line, text); found {
			return ansi.StringWidth(before), y
		}
	}
	s.t.Fatalf("%q is gone", text)
	return 0, 0
}

// click presses and releases the left button on a text.
func (s *terminal) click(text string) {
	s.t.Helper()
	x, y := s.position(text)
	s.send(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", x+1, y+1, x+1, y+1))
}

func (s *terminal) exits() {
	s.t.Helper()
	if err := s.ends(); err != nil {
		s.t.Fatalf("ssc ended with %v", err)
	}
}

func (s *terminal) ends() error {
	s.t.Helper()
	select {
	case err := <-s.done:
		return err
	case <-time.After(10 * time.Second):
		s.t.Fatal("ssc did not end")
		return nil
	}
}

var programs = struct {
	once sync.Once
	dir  string
	err  error
}{}

// program builds ssc as for a release. If GOCOVERDIR is set, ssc also writes there
// which of its lines ran, because the tests cannot count them in another program.
func program(t *testing.T) string {
	t.Helper()
	name := "ssc"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	programs.once.Do(func() {
		if programs.dir, programs.err = os.MkdirTemp("", "ssc-e2e"); programs.err != nil {
			return
		}
		args := []string{"build", "-ldflags", "-X main.version=v0.0.0-test", "-o", filepath.Join(programs.dir, name)}
		if os.Getenv("GOCOVERDIR") != "" {
			args = append(args, "-cover", "-coverpkg=github.com/NemesisRE/ssc/...")
		}
		build := exec.Command("go", append(args, "../cmd/ssc")...)
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			programs.err = fmt.Errorf("build: %w\n%s", err, out)
		}
	})
	if programs.err != nil {
		t.Fatal(programs.err)
	}
	return filepath.Join(programs.dir, name)
}

// openSSC starts ssc in a terminal. Its settings are the lines in more, as long as
// a test has not changed them in ssc.
func openSSC(t *testing.T, dir, config string, more ...string) *terminal {
	t.Helper()
	return open(t, ssc(t, dir, config, more...))
}

func ssc(t *testing.T, dir, config string, more ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	settings := filepath.Join(dir, "settings", "ssc")
	if err := os.MkdirAll(settings, 0o700); err != nil {
		t.Fatal(err)
	}
	if file := filepath.Join(settings, "config.yaml"); !exists(file) {
		// The plain theme redraws whole texts, which the tests wait for.
		writeFile(t, file, "theme: plain\nlanguage: en\n"+strings.Join(more, ""))
	}
	cmd := exec.CommandContext(ctx, program(t), "-F", config)
	// ssc's own files go to the test directory. ssh does not look at HOME.
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "SSC_LANG=",
		"HOME="+dir, "XDG_CONFIG_HOME="+filepath.Join(dir, "settings"), "XDG_DATA_HOME="+filepath.Join(dir, "data"), "XDG_STATE_HOME="+filepath.Join(dir, "state"), "XDG_RUNTIME_DIR="+filepath.Join(dir, "run"), "SSH_AUTH_SOCK=")
	return cmd
}

// shortDir is a folder for a test. The usual ones are too long on macOS: for the
// path of a socket, and for a screen that shows it.
func shortDir(t *testing.T) string {
	t.Helper()
	parent := "/tmp"
	if runtime.GOOS == "windows" {
		parent = ""
	}
	dir, err := os.MkdirTemp(parent, "ssc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
