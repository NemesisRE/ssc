package tui

import (
	"os"
	"slices"

	"github.com/NemesisRE/ssc/internal/config"
	"github.com/NemesisRE/ssc/internal/connect"
	"github.com/NemesisRE/ssc/internal/draw"
	"github.com/NemesisRE/ssc/internal/i18n"
	"github.com/NemesisRE/ssc/internal/keyboard"
	"github.com/NemesisRE/ssc/internal/panes"
	"github.com/NemesisRE/ssc/internal/theme"
)

func styleName(id string) string {
	switch id {
	case theme.Frames:
		return i18n.T("Frames")
	case theme.P10k:
		return i18n.T("Segments like p10k")
	case theme.Titled:
		return i18n.T("Titles in the frames")
	case theme.Cards:
		return i18n.T("Areas without lines")
	case theme.Pills:
		return i18n.T("Round capsules")
	case theme.Retro:
		return i18n.T("Like in DOS times")
	}
	return i18n.T("Plain")
}

// settingsForm changes ssc's own settings in a compact form. Changes apply at once.
func (m *model) settingsForm(cursor int) *form {
	f := &form{title: i18n.T("Settings"), live: true, cursor: cursor}

	styles := theme.Styles()
	styleLabels := make([]string, len(styles))
	styleChosen := 0
	for i, id := range styles {
		styleLabels[i] = styleName(id)
		if id == draw.Style {
			styleChosen = i
		}
	}
	themeIn := &input{
		label:    i18n.T("Theme"),
		choices:  styleLabels,
		chosen:   styleChosen,
		dropdown: true,
	}
	f.fields = append(f.fields, themeIn)

	var schemeIDs, schemeLabels []string
	schemeChosen := 0
	currentScheme := theme.Find(m.own.ColorTheme).ID
	for _, light := range []bool{false, true} {
		for _, s := range theme.Schemes() {
			if s.Light != light {
				continue
			}
			if s.ID == currentScheme {
				schemeChosen = len(schemeIDs)
			}
			schemeIDs = append(schemeIDs, s.ID)
			schemeLabels = append(schemeLabels, s.Name)
		}
	}
	colorIn := &input{
		label:    i18n.T("Colors"),
		choices:  schemeLabels,
		chosen:   schemeChosen,
		dropdown: true,
	}
	f.fields = append(f.fields, colorIn)

	onOff := []string{i18n.T("off"), i18n.T("on")}
	boolIdx := func(on bool) int {
		if on {
			return 1
		}
		return 0
	}
	iconsIn := &input{
		label:    i18n.T("Icons"),
		choices:  onOff,
		chosen:   boolIdx(draw.NerdFont),
		note:     i18n.T("Icons and arrows, need a Nerd Font"),
		onChange: func(c int) { m.set("nerd_font", c == 1) },
	}
	f.fields = append(f.fields, iconsIn)
	// What is saved counts, also if saving fails or another window changes it meanwhile.
	restoreLook := func() { draw.Use(m.own.Theme, m.own.ColorTheme, m.own.NerdFont) }
	themeIn.onPreview = func(c int) { draw.Use(styles[c], m.own.ColorTheme, m.own.NerdFont) }
	themeIn.onCancel = restoreLook
	themeIn.onChange = func(c int) {
		m.set("theme", styles[c])
		restoreLook()
	}
	colorIn.onPreview = func(c int) { draw.Use(m.own.Theme, schemeIDs[c], m.own.NerdFont) }
	colorIn.onCancel = restoreLook
	colorIn.onChange = func(c int) {
		m.set("color_theme", schemeIDs[c])
		restoreLook()
	}
	f.fields = append(f.fields, &input{
		label:    i18n.T("Reachability"),
		choices:  onOff,
		chosen:   boolIdx(m.own.ChecksReachability()),
		note:     i18n.T("Check by itself which hosts can be reached"),
		onChange: func(c int) { m.set("check_reachability", c == 1) },
	})
	f.fields = append(f.fields, &input{
		label:    i18n.T("Updates"),
		choices:  onOff,
		chosen:   boolIdx(m.own.ChecksUpdates()),
		note:     i18n.T("Ask GitHub once a day for a new version"),
		onChange: func(c int) { m.set("check_updates", c == 1) },
	})

	days := []int{30, 90, 180, 365}
	if now := m.own.UnusedAfter(); !slices.Contains(days, now) {
		days = append(days, now)
	}
	dayLabels := make([]string, len(days))
	dayChosen := 0
	for i, n := range days {
		dayLabels[i] = i18n.Count(n, "%d day", "%d days", n)
		if n == m.own.UnusedAfter() {
			dayChosen = i
		}
	}
	f.fields = append(f.fields, &input{
		label:    i18n.T("Clean up"),
		choices:  dayLabels,
		chosen:   dayChosen,
		dropdown: true,
		note:     i18n.T("Suggest hosts to clean up without an answer or a connection for"),
		onChange: func(c int) { m.set("unused_after_days", days[c]) },
	})

	seconds, limit := []int{30, 60, 300, 900}, int(m.own.SnippetTimeout().Seconds())
	if !slices.Contains(seconds, limit) {
		seconds = append(seconds, limit)
	}
	secLabels := make([]string, len(seconds))
	secChosen := 0
	for i, n := range seconds {
		secLabels[i] = limitText(n)
		if n == limit {
			secChosen = i
		}
	}
	f.fields = append(f.fields, &input{
		label:    i18n.T("Snippet timeout"),
		choices:  secLabels,
		chosen:   secChosen,
		dropdown: true,
		note:     i18n.T("Time that a snippet may take on a host"),
		onChange: func(c int) { m.set("snippet_timeout", seconds[c]) },
	})

	keep, now := []int{0, 1, 7, 30, 90}, m.own.KeepResults()
	if !slices.Contains(keep, now) {
		keep = append(keep, now)
	}
	keepLabels := make([]string, len(keep))
	for i, n := range keep {
		keepLabels[i] = i18n.Count(n, "%d day", "%d days", n)
	}
	keepLabels[0] = i18n.T("do not save")
	f.fields = append(f.fields, &input{
		label:    i18n.T("Results"),
		choices:  keepLabels,
		chosen:   slices.Index(keep, now),
		dropdown: true,
		note:     i18n.T("How long results of snippets are saved, older ones are deleted at once"),
		onChange: func(c int) { m.set("keep_results", keep[c]) },
	})

	// Only what works here, and what is set although it does not.
	placeIDs, placeLabels := []string{""}, []string{i18n.T("Automatic")}
	for _, p := range m.findPlaces() {
		placeIDs, placeLabels = append(placeIDs, p.Kind.ID()), append(placeLabels, p.Kind.Name())
	}
	if now := m.own.SessionsIn; !slices.Contains(placeIDs, now) {
		placeIDs, placeLabels = append(placeIDs, now), append(placeLabels, i18n.Tf("%s (not available here)", kindName(now)))
	}
	if len(placeIDs) > 1 {
		f.fields = append(f.fields, &input{
			label:    i18n.T("Side by side"),
			choices:  placeLabels,
			chosen:   slices.Index(placeIDs, m.own.SessionsIn),
			dropdown: true,
			note:     i18n.T("Program in which M opens sessions on several hosts"),
			onChange: func(c int) { m.set("sessions_in", placeIDs[c]) },
		}, &input{
			label:    i18n.T("Arrangement"),
			choices:  []string{i18n.T("Grid"), i18n.T("Columns"), i18n.T("Rows")}, // as in panes.Layouts
			chosen:   max(0, slices.Index(panes.Layouts(), m.own.SessionsLayout)),
			dropdown: true,
			note:     i18n.T("How these sessions share the window"),
			onChange: func(c int) { m.set("sessions_layout", panes.Layouts()[c]) },
		})
	}

	if m.own.KittenSSH || connect.Kitten(os.Getenv) != "" {
		chosen := 0
		if m.own.KittenSSH {
			chosen = 1
		}
		f.fields = append(f.fields, &input{
			label:    "kitten ssh",
			choices:  onOff,
			chosen:   chosen,
			note:     i18n.T("In kitty, sessions bring its terminfo and shell integration along. kitten writes them to the home directory on the host."),
			onChange: func(c int) { m.set("kitten_ssh", c == 1) },
		})
	}

	langIDs := append([]string{""}, i18n.Languages()...)
	langLabels := make([]string, len(langIDs))
	langChosen := 0
	own, _ := i18n.Match(m.own.Language) // the file can also say de_AT
	for i, lang := range langIDs {
		if lang == "" {
			langLabels[i] = i18n.T("Same as the system")
		} else {
			langLabels[i] = i18n.Name(lang)
		}
		if m.own.Language != "" && lang == own {
			langChosen = i
		}
	}
	langIdx := len(f.fields)
	f.fields = append(f.fields, &input{
		label:    i18n.T("Language"),
		choices:  langLabels,
		chosen:   langChosen,
		dropdown: true,
		onChange: func(c int) {
			m.set("language", langIDs[c])
			m.form = m.settingsForm(langIdx)
		},
	})
	return f
}

// set changes a setting now and in the file.
func (m *model) set(key string, value any) {
	if m.settings == "" {
		m.say(i18n.T("There is no folder for the settings"), true)
		return
	}
	if err := config.Set(m.settings, key, value); err != nil {
		m.say(oneLine(err.Error()), true)
		return
	}
	own, err := config.Load(m.settings)
	m.settingsErr = ""
	m.use(own)
	m.findSuspects()
	m.clamp()
	switch {
	case err != nil: // something else in the file
		m.settingsErr = oneLine(err.Error())
		m.say(m.settingsErr, true)
	case key == "language" && i18n.Overridden():
		m.say(i18n.Tf("Saved in %s, but SSC_LANG is set and wins", m.settings), true)
	default:
		m.say(i18n.Tf("Saved in %s", m.settings), false)
	}
	m.tidyResults()
}

// use follows settings that are new in the file.
func (m *model) use(own config.Config) {
	m.own = own
	if !own.ChecksUpdates() {
		m.updates.newer = nil
	}
	draw.Use(own.Theme, own.ColorTheme, own.NerdFont)
	i18n.Use(own.Language)
	i18n.UseFormats(own.DateFormat, own.TimeFormat)
	m.keyboard = keyboard.New(own.Keyboard)
}
