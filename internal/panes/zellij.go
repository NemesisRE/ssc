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
	if _, err = run(ctx, p.path, "action", "new-tab", "--name", label(j.Title), "--layout", file.Name()); err == nil && j.TypeOnAll {
		_, err = run(ctx, p.path, "action", "toggle-active-sync-tab")
	}
	return nil, func() {}, err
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
