package panes

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/NemesisRE/ssc/internal/detach"
	"github.com/NemesisRE/ssc/internal/i18n"
)

// paneVariable marks the windows with a host for the one that types on all of them.
const paneVariable = "SSC_PANE"

// openKitty starts another kitty with a window for each host. To open them in the kitty of
// ssc, the user would have to allow remote control, which is off by default.
func (p Place) openKitty(ctx context.Context, j Job) error {
	cmd := exec.CommandContext(context.WithoutCancel(ctx), p.path, "--session", "-") //nolint:gosec // kitty itself
	detach.FromTerminal(cmd)                                                         // it stays when ssc ends
	cmd.Stdin = strings.NewReader(p.kittySession(j, j.TypeOnAll && p.hasDocks(ctx)))
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		if err != nil {
			return failed(p.path, strings.TrimSpace(out.String()+" "+err.Error()))
		}
	case <-time.After(time.Second):
	}
	return nil
}

// hasDocks reports whether kitty can keep a window of a few lines at an edge, which came
// with 0.50.
func (p Place) hasDocks(ctx context.Context) bool {
	out, err := run(ctx, p.path, "--version")
	var major, minor int
	if _, scanErr := fmt.Sscanf(out, "kitty %d.%d", &major, &minor); err != nil || scanErr != nil {
		return false
	}
	return major > 0 || minor >= 50
}

// kittySession describes the windows. With TypeOnAll there is one more at the bottom, with the
// focus: what is typed there goes to all others. Only this window may control kitty. Without
// docks, the only arrangement that keeps it low has the hosts side by side.
func (p Place) kittySession(j Job, docks bool) string {
	layout := "grid"
	switch {
	case j.TypeOnAll && !docks:
		layout = "fat:bias=12;full_size=1;mirrored=true"
	case j.Layout == Columns:
		layout = "horizontal"
	case j.Layout == Rows:
		layout = "vertical"
	}
	var b strings.Builder
	b.WriteString("new_tab " + label(j.Title) + "\nenabled_layouts " + layout + ",*\nlayout " + layout + "\n")
	field := func(how string) {
		b.WriteString("launch " + how + "--allow-remote-control --title " + word(i18n.T("All hosts")) + " " + word(p.path) + " +kitten broadcast --match env:" + paneVariable + "=1\nfocus\n")
	}
	if j.TypeOnAll && !docks {
		field("") // the first window is the low one
	}
	for _, host := range j.Hosts {
		b.WriteString("launch --env " + paneVariable + "=1 --title " + word(label(host)))
		for _, arg := range j.command(host) {
			b.WriteString(" " + word(arg))
		}
		b.WriteByte('\n')
	}
	if j.TypeOnAll && docks {
		field("--type=tab-dock --dock-edge bottom --dock-size 3 ")
	}
	return b.String()
}

// word quotes an argument as a POSIX shell would read it. kitty does the same.
func word(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
