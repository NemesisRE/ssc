package panes

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
)

// The line above each pane names its host, whatever title the host sets, and says when the
// panes share what is typed.
const (
	hostOption   = "@ssc_host"
	borderFormat = " #{" + hostOption + "}#{?synchronize-panes, [SYNC],} "
)

// openTmux opens a window with a pane for each host. Outside of tmux it is in a session of
// its own, which the returned command shows.
func (p Place) openTmux(ctx context.Context, j Job) (*exec.Cmd, error) {
	tmux := func(args ...string) (string, error) { return run(ctx, p.path, args...) }
	ids := []string{"-P", "-F", "#{session_id} #{window_id} #{pane_id}", "-n", label(j.Title)}
	first := append([]string{"new-window", "-d"}, ids...)
	if !p.Inside {
		first = append([]string{"new-session", "-d", "-x", strconv.Itoa(j.Width), "-y", strconv.Itoa(j.Height)}, ids...)
	}
	out, err := tmux(append(first, j.command(j.Hosts[0])...)...)
	if err != nil {
		return nil, err
	}
	// A warning about the config can come first.
	id := strings.Fields(out[strings.LastIndexByte(out, '\n')+1:])
	if len(id) != 3 || id[0][0] != '$' || id[1][0] != '@' || id[2][0] != '%' {
		return nil, failed(p.path, out)
	}
	session, window, pane := id[0], id[1], id[2]
	fill := func() error {
		if _, err := tmux("set-option", "-p", "-t", pane, hostOption, label(j.Hosts[0])); err != nil {
			return err
		}
		layout := "tiled"
		switch j.Layout {
		case Columns:
			layout = "even-horizontal"
		case Rows:
			layout = "even-vertical"
		}
		last := pane // the next pane comes behind it, so that they have the order of the hosts
		for _, host := range j.Hosts[1:] {
			next, err := tmux(append([]string{"split-window", "-d", "-t", last, "-P", "-F", "#{pane_id}"}, j.command(host)...)...)
			if err != nil {
				return err
			}
			// After each pane, or there is soon no room for the next one.
			if _, err := tmux("set-option", "-p", "-t", next, hostOption, label(host), ";", "select-layout", "-t", window, layout); err != nil {
				return err
			}
			last = next
		}
		if _, err := tmux("set-option", "-w", "-t", window, "pane-border-format", borderFormat, ";",
			"set-option", "-w", "-t", window, "pane-border-status", "top"); err != nil {
			return err
		}
		if j.TypeOnAll {
			_, err := tmux("set-option", "-w", "-t", window, "synchronize-panes", "on")
			return err
		}
		return nil
	}
	if err := fill(); err != nil {
		_, _ = tmux("kill-window", "-t", window) // half of the hosts would look like all of them
		return nil, err
	}
	if p.Inside {
		_, err := tmux("select-window", "-t", window)
		return nil, err
	}
	// Whoever has no tmux open may not know its keys. This is only for the new session.
	if _, err := tmux("set-option", "-t", session, "mouse", "on"); err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, p.path, "attach-session", "-t", session), nil //nolint:gosec // tmux itself
}
