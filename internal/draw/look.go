// Package draw is how the interface looks: colours, icons and frames, the small parts that
// every view is made of, and SSH config in colours. It knows nothing about the views.
package draw

import (
	"image/color"

	"charm.land/lipgloss/v2"

	"github.com/NemesisRE/ssc/internal/sshconfig"
	"github.com/NemesisRE/ssc/internal/tags"
	"github.com/NemesisRE/ssc/internal/theme"
)

// The current look. Only Use sets it.
var (
	Style    string // one of theme.Styles
	NerdFont bool

	Background color.Color
	Panel      color.Color // of windows
	Raised     color.Color // of keys, tags and the like
	Foreground color.Color
	CursorBack color.Color // of the row with the cursor
	Palette    []color.Color

	frameColour color.Color
	added       tint
	removed     tint
)

// The styles of the current look.
var (
	Base     lipgloss.Style
	Strong   lipgloss.Style
	Dim      lipgloss.Style
	Faint    lipgloss.Style
	Heading  lipgloss.Style
	Accent   lipgloss.Style
	Good     lipgloss.Style
	Bad      lipgloss.Style
	Warn     lipgloss.Style
	Jump     lipgloss.Style // jump hosts
	Active   lipgloss.Style // the current view
	Selected lipgloss.Style
	Line     lipgloss.Style // frames
	Chip     lipgloss.Style // on a raised background
)

func init() { Use("", "", false) }

// Use changes the look from the next drawing on. Empty means the default.
func Use(newStyle, scheme string, icons bool) {
	if Style = newStyle; Style == "" {
		Style = theme.Styles()[0]
	}
	NerdFont = icons
	s := theme.Find(scheme)
	Background, Panel, Raised = lipgloss.Color(s.Background), lipgloss.Color(s.Panel), lipgloss.Color(s.Raised)
	Foreground, frameColour = lipgloss.Color(s.Foreground), lipgloss.Color(s.Line)
	CursorBack = lipgloss.Color(s.CursorRow())
	added, removed = newTint(s.Added()), newTint(s.Removed())
	Palette = nil
	for _, c := range s.Palette {
		Palette = append(Palette, lipgloss.Color(c))
	}
	Base = lipgloss.NewStyle().Foreground(Foreground)
	Strong = Base.Foreground(lipgloss.Color(s.Bright)).Bold(true)
	Dim = Base.Foreground(lipgloss.Color(s.Muted))
	Faint = Base.Foreground(lipgloss.Color(s.Faint())).Italic(true)
	Heading = Base.Foreground(lipgloss.Color(s.Heading))
	Accent = Base.Foreground(lipgloss.Color(s.Accent))
	Good = Base.Foreground(lipgloss.Color(s.Good))
	Bad = Base.Foreground(lipgloss.Color(s.Bad))
	Warn = Base.Foreground(Palette[3])
	Jump = Base.Foreground(Palette[0])
	Active = Accent.Bold(true).Underline(true)
	Selected = lipgloss.NewStyle().Foreground(Background).Background(Accent.GetForeground())
	Line = Base.Foreground(frameColour)
	Chip = Base.Background(Raised)
}

// Icons from Nerd Fonts, all from the sets "md" and "ple".
const (
	IconApp      = "\U000f018d"
	IconHost     = "\U000f048b"
	IconPattern  = "\U000f06c4"
	IconBastion  = "\U000f099d"
	IconTunnel   = "\U000f183d"
	IconNetwork  = "\U000f0582"
	IconCheck    = "\U000f05e0"
	IconProblem  = "\U000f0026"
	IconMessage  = "\U000f009c"
	IconError    = "\U000f015a"
	IconWarning  = "\U000f002a"
	IconInfo     = "\U000f02fd"
	IconSearch   = "\U000f0349"
	IconFilter   = "\U000f0232"
	IconNew      = "\U000f0415"
	IconPath     = "\U000f0d20"
	IconTag      = "\U000f04f9"
	IconName     = "\U000f0004"
	IconImport   = "\U000f02fa"
	IconExport   = "\U000f0207"
	IconShared   = "\U000f0318"
	IconKey      = "\U000f0306"
	IconCleanup  = "\U000f00e2"
	IconArchive  = "\U000f003c"
	IconCommand  = "\U000f018d"
	IconResult   = "\U000f0279"
	IconFile     = "\U000f0219"
	IconFolder   = "\U000f024b"
	IconComputer = "\U000f0322"
	IconHistory  = "\U000f02da"
	IconPicked   = "\U000f0132"
	IconOpen     = "\U000f0131"

	arrowRight = "\ue0b0"
	ArrowLeft  = "\ue0b2"
	roundLeft  = "\ue0b6"
	roundRight = "\ue0b4"

	// NetworkMark shows without colours that a required network is disconnected.
	NetworkMark = "◆ "
	// FavMark marks a favorited entry in lists.
	FavMark = "★ "
)

// Icon returns a symbol with a space behind it, or nothing without a Nerd Font.
func Icon(symbol string) string {
	if !NerdFont {
		return ""
	}
	return symbol + " "
}

// ColourOf gives the same text always the same colour.
func ColourOf(text string) lipgloss.Style {
	return Base.Foreground(Palette[tags.Colour(text, len(Palette))])
}

// StateMark shows without colours whether something is open.
func StateMark(open bool) string {
	if open {
		return "● "
	}
	return "○ "
}

// Title shows the title of a group in the details. A long one ends at the width.
func Title(symbol, text string, width int) string {
	text = Icon(symbol) + text
	switch Style {
	case theme.P10k:
	case theme.Pills:
		return pill(text, Heading.Background(Raised))
	default:
		return Heading.Render(text)
	}
	return Render(Powerline([]Segment{NewSegment(text, Heading.Background(Raised))}, true), width)
}

// pill renders a short text on a background, with round ends if the font has them.
func pill(text string, s lipgloss.Style) string {
	if !NerdFont {
		return s.Render(" " + text + " ")
	}
	end := lipgloss.NewStyle().Foreground(s.GetBackground())
	return end.Render(roundLeft) + s.Render(text) + end.Render(roundRight)
}

// OnCursor is the style on the row with the cursor. Only that row has a background, in lists as well as in menus. It is
// light, so that the row keeps its colours. The retro theme has a full bar instead.
func OnCursor(s lipgloss.Style) lipgloss.Style {
	if Style == theme.Retro {
		return Selected
	}
	return s.Background(CursorBack)
}

// Marker shows the row with the cursor also in terminals without colours.
func Marker() string {
	if Style == theme.Retro {
		return "› "
	}
	return "▌ "
}

// CursorEnd is the right end of the row with the cursor.
func CursorEnd() string {
	end := Base.Foreground(CursorBack)
	switch {
	case !NerdFont:
	case Style == theme.P10k:
		return end.Render(arrowRight)
	case Style == theme.Pills:
		return end.Render(roundRight)
	}
	return ""
}

// TagStyle gives each group of tags its colour.
func TagStyle(t tags.Tag) lipgloss.Style {
	if t.Group == "" {
		return Base
	}
	return ColourOf(t.Group)
}

// Tag shows a tag with a group as two parts. That a host can have only one value of a
// scoped group matters while editing, and only there the tag is shown as it is written.
func Tag(text string) string {
	t, look := tags.Parse(text), TagStyle(tags.Parse(text))
	value, group := sshconfig.Clean(t.Value), sshconfig.Clean(t.Group)
	switch {
	case t.Group != "" && NerdFont:
		colour := look.GetForeground()
		return look.Render(roundLeft) + Base.Foreground(Background).Background(colour).Render(group+" ") +
			look.Background(Raised).Render(" "+value) + Base.Foreground(Raised).Render(roundRight)
	case t.Group != "":
		return Base.Foreground(Background).Background(look.GetForeground()).Render(" "+group+" ") + look.Background(Raised).Render(" "+value+" ")
	}
	return pill(value, look.Background(Raised))
}
