// Package panes opens sessions on several hosts side by side. It leaves the windows to the
// program that the user has for them: tmux, Zellij, Windows Terminal or kitty.
package panes

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/i18n"
)

// Command is what runs in each pane. It is not for users.
const Command = "internal-pane"

// Kind is a program that can show several sessions at once.
type Kind int

// The programs that ssc knows.
const (
	Tmux Kind = iota
	Zellij
	WindowsTerminal
	Kitty
)

// Name is how the program calls itself.
func (k Kind) Name() string {
	return [...]string{"tmux", "Zellij", "Windows Terminal", "kitty"}[k]
}

// ID is the name of the program in the settings.
func (k Kind) ID() string { return IDs()[k] }

// IDs returns the names of all programs in the settings.
func IDs() []string { return []string{"tmux", "zellij", "windows-terminal", "kitty"} }

// Place is where the sessions open.
type Place struct {
	Kind   Kind
	Inside bool // ssc itself runs in it. Otherwise it opens a window or session of its own.
	path   string
}

// CanTypeOnAll reports whether ssc can have the sessions opened so that they share what is
// typed. In the others, only the user can turn that on.
func (p Place) CanTypeOnAll() bool {
	return p.Kind == Tmux || p.Kind == Kitty || p.Kind == Zellij && p.Inside
}

// Find returns the places that can be used here. The first one fits best to how ssc was
// started.
func Find() []Place { return find(runtime.GOOS, os.Getenv, lookPath) }

func find(system string, env func(string) string, look func(string) (string, error)) (out []Place) {
	remote := env("SSH_CONNECTION") != "" || env("SSH_TTY") != "" // a new window would open at another computer
	inside := env("TMUX") != "" || env("ZELLIJ") != ""            // one in the other needs the keys of both
	desktop := system == "darwin" || system != "windows" && (env("DISPLAY") != "" || env("WAYLAND_DISPLAY") != "")
	for _, c := range []struct {
		can     bool
		place   Place
		program string
	}{
		{env("TMUX") != "", Place{Kind: Tmux, Inside: true}, "tmux"},
		{env("ZELLIJ") != "", Place{Kind: Zellij, Inside: true}, "zellij"},
		{system == "windows" && !remote, Place{Kind: WindowsTerminal, Inside: env("WT_SESSION") != ""}, "wt.exe"},
		{env("KITTY_WINDOW_ID") != "" && !remote, Place{Kind: Kitty}, "kitty"},
		{!inside, Place{Kind: Tmux}, "tmux"},
		{!inside, Place{Kind: Zellij}, "zellij"},
		{desktop && !remote, Place{Kind: Kitty}, "kitty"},
	} {
		if !c.can || slices.ContainsFunc(out, func(p Place) bool { return p.Kind == c.place.Kind }) {
			continue
		}
		if path, err := look(c.program); err == nil {
			c.place.path = path
			out = append(out, c.place)
		}
	}
	return out
}

// lookPath also finds the wt.exe of the Microsoft Store. It is a link that only Windows can
// follow, and its folder is not in every PATH.
func lookPath(program string) (string, error) {
	path, err := exec.LookPath(program)
	if err != nil && program == "wt.exe" {
		link := filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WindowsApps", program)
		if _, err := os.Lstat(link); err == nil { //nolint:gosec // the folder of the user
			return link, nil
		}
	}
	return path, err
}

// Job is what to open.
type Job struct {
	Self          string // the path of ssc
	Config        string // the value of -F, or empty
	Hosts         []string
	Title         string // of the tab or window
	Layout        string // one of Layouts, or empty
	TypeOnAll     bool   // what the user types goes to all hosts
	Width, Height int    // of the terminal, in cells
}

// Open starts the sessions. If it returns a command, that one has to run in the terminal of
// ssc to show them. done is for afterwards.
func (p Place) Open(ctx context.Context, j Job) (show *exec.Cmd, done func(), err error) {
	done = func() {}
	switch p.Kind {
	case Tmux:
		show, err = p.openTmux(ctx, j)
	case Zellij:
		return p.openZellij(ctx, j)
	case WindowsTerminal:
		_, err = run(ctx, p.path, windowsTerminalArgs(j, p.Inside)...)
	case Kitty:
		err = p.openKitty(ctx, j)
	}
	return show, done, err
}

// session is all that a pane has to know.
type session struct {
	Host   string `json:"h"`
	Config string `json:"c,omitempty"`
}

// command returns what runs in the pane of a host. Each program has other rules for quotes,
// and some hand the text to a shell. So the host, which can come from a shared list, and
// the config are in one word of harmless letters.
func (j Job) command(host string) []string {
	data, _ := json.Marshal(session{Host: host, Config: j.Config}) // two strings always work
	return []string{j.Self, Command, base64.RawURLEncoding.EncodeToString(data)}
}

// Session reads the argument of Command.
func Session(arg string) (host, config string, err error) {
	var s session
	data, err := base64.RawURLEncoding.DecodeString(arg)
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	if err == nil && s.Host == "" {
		err = os.ErrInvalid
	}
	return s.Host, s.Config, err
}

// label is a name that means nothing special to any of the programs.
func label(name string) string {
	return cmp.Or(strings.TrimLeft(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune(" ._:@-", r):
			return r
		}
		return '_'
	}, name), "- "), "host")
}

// The arrangements of the panes.
const (
	Grid    = "grid" // also if nothing is set
	Columns = "columns"
	Rows    = "rows"
)

// Layouts returns the names of all arrangements in the settings.
func Layouts() []string { return []string{Grid, Columns, Rows} }

// The smallest pane that is of any use.
const (
	minWidth  = 20
	minHeight = 5
)

// grid returns how many columns and rows n panes need. Each pane should be about as wide as
// a terminal usually is for its height. ok is false if the panes would be too small.
func grid(n, width, height int) (columns, rows int, ok bool) {
	best := math.Inf(1)
	for c := 1; c <= n; c++ {
		r := (n + c - 1) / c
		if width/c < minWidth || height/r < minHeight {
			continue
		}
		shape := math.Abs(math.Log(float64(width*r) / float64(height*c) / 3))
		if shape < best {
			best, columns, rows = shape, c, r
		}
	}
	return columns, rows, columns > 0
}

// Room is the number of panes that fit into a terminal in an arrangement.
func Room(layout string, width, height int) int {
	columns, rows := width/minWidth, height/minHeight
	switch layout {
	case Columns:
		rows = 1
	case Rows:
		columns = 1
	}
	return max(1, columns*rows)
}

// rowsOf splits the hosts into the rows of the grid.
func (j Job) rowsOf() [][]string {
	columns, _, ok := grid(len(j.Hosts), j.Width, j.Height)
	if !ok {
		columns = int(math.Ceil(math.Sqrt(float64(len(j.Hosts)))))
	}
	switch j.Layout {
	case Columns:
		columns = len(j.Hosts)
	case Rows:
		columns = 1
	}
	var out [][]string
	for rest := j.Hosts; len(rest) > 0; {
		n := min(columns, len(rest))
		out, rest = append(out, rest[:n]), rest[n:]
	}
	return out
}

// run runs a command that only tells the program what to open.
func run(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, program, args...).CombinedOutput() //nolint:gosec // no shell, and nothing from a list without label or command
	text := strings.TrimSpace(string(out))
	if err != nil {
		return "", failed(program, cmp.Or(text, err.Error()))
	}
	return text, nil
}

// failed says what a program has answered.
func failed(program, text string) error {
	return errors.New(i18n.Tf("%s: %v", strings.TrimSuffix(filepath.Base(program), ".exe"), strings.Join(strings.Fields(text), " ")))
}
