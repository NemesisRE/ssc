// Package theme knows the styles and colour schemes of the interface.
package theme

import "slices"

// Styles decide how the interface is drawn, independent of its colours.
const (
	Frames = "frames" // boxes around each part
	P10k   = "p10k"   // coloured segments, like the powerlevel10k prompt
	Plain  = "plain"  // no decoration, the most rows
)

// Styles returns all styles, the default first.
func Styles() []string { return []string{Frames, P10k, Plain} }

// Scheme is a set of colours, each as "#rrggbb".
type Scheme struct {
	ID, Name string

	Background string
	Panel      string // menus
	Raised     string // keys, tags and segments
	Line       string // frames
	Foreground string
	Bright     string
	Muted      string
	Accent     string // selection and keys
	Heading    string
	Good       string
	Bad        string
	Palette    [5]string // told apart by tags and jump hosts
}

// The colours come from the projects of the same name. Where one was too weak for
// text, it is stronger here. TestContrast has the limits.
var schemes = []Scheme{
	{
		ID: "one-dark-pro", Name: "One Dark Pro",
		Background: "#282c34", Panel: "#21252b", Raised: "#404754", Line: "#4f5666",
		Foreground: "#abb2bf", Bright: "#e6e6e6", Muted: "#9da5b4", Accent: "#61afef",
		Heading: "#e5c07b", Good: "#98c379", Bad: "#e9868f",
		Palette: [5]string{"#56b6c2", "#c678dd", "#98c379", "#e5c07b", "#61afef"},
	},
	{
		ID: "catppuccin-mocha", Name: "Catppuccin Mocha",
		Background: "#1e1e2e", Panel: "#181825", Raised: "#313244", Line: "#585b70",
		Foreground: "#bac2de", Bright: "#cdd6f4", Muted: "#9399b2", Accent: "#89b4fa",
		Heading: "#f9e2af", Good: "#a6e3a1", Bad: "#f38ba8",
		Palette: [5]string{"#94e2d5", "#cba6f7", "#a6e3a1", "#fab387", "#89b4fa"},
	},
	{
		ID: "dracula", Name: "Dracula",
		Background: "#282a36", Panel: "#21222c", Raised: "#44475a", Line: "#6272a4",
		Foreground: "#e2e2dc", Bright: "#f8f8f2", Muted: "#a4aed0", Accent: "#bd93f9",
		Heading: "#f1fa8c", Good: "#50fa7b", Bad: "#ff7a7a",
		Palette: [5]string{"#8be9fd", "#ff79c6", "#50fa7b", "#ffb86c", "#bd93f9"},
	},
	{
		ID: "gruvbox-dark", Name: "Gruvbox Dark",
		Background: "#282828", Panel: "#1d2021", Raised: "#3c3836", Line: "#665c54",
		Foreground: "#d5c4a1", Bright: "#fbf1c7", Muted: "#a89984", Accent: "#83a598",
		Heading: "#fabd2f", Good: "#b8bb26", Bad: "#fb6a55",
		Palette: [5]string{"#8ec07c", "#d3869b", "#b8bb26", "#fe8019", "#83a598"},
	},
	{
		ID: "nord", Name: "Nord",
		Background: "#2e3440", Panel: "#272c36", Raised: "#434c5e", Line: "#4c566a",
		Foreground: "#d8dee9", Bright: "#eceff4", Muted: "#a7b1c2", Accent: "#88c0d0",
		Heading: "#ebcb8b", Good: "#a3be8c", Bad: "#e08f96",
		Palette: [5]string{"#8fbcbb", "#c9a6c3", "#a3be8c", "#ebcb8b", "#81a1c1"},
	},
	{
		ID: "tokyo-night", Name: "Tokyo Night",
		Background: "#1a1b26", Panel: "#16161e", Raised: "#292e42", Line: "#414868",
		Foreground: "#a9b1d6", Bright: "#c0caf5", Muted: "#8089b3", Accent: "#7aa2f7",
		Heading: "#e0af68", Good: "#9ece6a", Bad: "#f7768e",
		Palette: [5]string{"#7dcfff", "#bb9af7", "#9ece6a", "#ff9e64", "#7aa2f7"},
	},
	{
		ID: "gruvbox-light", Name: "Gruvbox Light",
		Background: "#fbf1c7", Panel: "#f9f5d7", Raised: "#ebdbb2", Line: "#bdae93",
		Foreground: "#3c3836", Bright: "#282828", Muted: "#665c54", Accent: "#076678",
		Heading: "#8f3f71", Good: "#686309", Bad: "#9d0006",
		Palette: [5]string{"#356a49", "#8f3f71", "#686309", "#af3a03", "#076678"},
	},
}

// Schemes returns all colour schemes, the default first.
func Schemes() []Scheme { return slices.Clone(schemes) }

// SchemeIDs returns the names for the settings file.
func SchemeIDs() []string {
	out := make([]string, len(schemes))
	for i, s := range schemes {
		out[i] = s.ID
	}
	return out
}

// Find returns the scheme with that ID, or the default.
func Find(id string) Scheme {
	if i := slices.IndexFunc(schemes, func(s Scheme) bool { return s.ID == id }); i >= 0 {
		return schemes[i]
	}
	return schemes[0]
}
