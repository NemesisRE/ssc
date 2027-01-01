package panes

import (
	"context"
	"os"
	"os/exec"
	"strings"
)

// openZellij opens a tab with a pane for each host. Outside of Zellij, the returned command
// shows them in a session of its own.
func (p Place) openZellij(ctx context.Context, j Job) (show *exec.Cmd, done func(), err error) {
	file, err := os.CreateTemp("", "ssc-*.kdl")
	if err != nil {
		return nil, func() {}, err
	}
	remove := func() { _ = os.Remove(file.Name()) }
	_, err = file.WriteString(zellijLayout(j))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		remove()
		return nil, func() {}, err
	}
	if !p.Inside {
		return exec.CommandContext(ctx, p.path, "--new-session-with-layout", file.Name()), remove, nil //nolint:gosec // Zellij itself
	}
	defer remove()
	if err = p.action(ctx, "new-tab", "--name", label(j.Title), "--layout", file.Name()); err == nil && j.TypeOnAll {
		err = p.action(ctx, "toggle-active-sync-tab")
	}
	return nil, func() {}, err
}

// action sends an action to the Zellij around ssc. Zellij 0.46 looks up the name of the
// session in an index. On Windows, the session can be missing there, and then only its id
// leads to it.
func (p Place) action(ctx context.Context, args ...string) error {
	args = append([]string{"action"}, args...)
	_, err := run(ctx, p.path, args...)
	if id := os.Getenv("ZELLIJ_SESSION_ID"); err != nil && id != "" && strings.Contains(err.Error(), "session is not running") {
		if _, again := run(ctx, p.path, append([]string{"--session", id}, args...)...); again == nil {
			return nil
		}
	}
	return err
}

// zellijLayout also has the bars. A tab with a layout of its own has none otherwise.
func zellijLayout(j Job) string {
	var b strings.Builder
	b.WriteString("layout {\n  pane size=1 borderless=true {\n    plugin location=\"zellij:tab-bar\"\n  }\n")
	for _, row := range j.rowsOf() {
		b.WriteString("  pane split_direction=\"vertical\" {\n")
		for _, host := range row {
			command := j.command(host)
			b.WriteString("    pane name=" + kdl(label(host)) + " command=" + kdl(command[0]) + " close_on_exit=true {\n      args")
			for _, arg := range command[1:] {
				b.WriteString(" " + kdl(arg))
			}
			b.WriteString("\n    }\n")
		}
		b.WriteString("  }\n")
	}
	b.WriteString("  pane size=1 borderless=true {\n    plugin location=\"zellij:status-bar\"\n  }\n}\n")
	return b.String()
}

// kdl writes a string in the language of the layouts.
func kdl(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}
