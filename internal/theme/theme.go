// Package theme knows the styles and colour schemes of the interface.
package theme

import "slices"

// Styles decide how the interface is drawn, independent of its colours.
const (
	Frames = "frames" // boxes around each part
	P10k   = "p10k"   // coloured segments, like the powerlevel10k prompt
	Plain  = "plain"  // no decoration, the most rows
	Titled = "titled" // boxes with the tabs and titles in their edges
	Cards  = "cards"  // areas with a background instead of lines
	Pills  = "pills"  // everything in round capsules
	Retro  = "retro"  // double lines and bars, like a file manager for DOS
)

// Styles returns all styles, the default first.
func Styles() []string { return []string{Frames, P10k, Plain, Titled, Cards, Pills, Retro} }

// Scheme is a set of colours, each as "#rrggbb".
type Scheme struct {
	ID, Name string
	Light    bool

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
		ID: "rose-pine", Name: "Rosé Pine",
		Background: "#191724", Panel: "#1f1d2e", Raised: "#403d52", Line: "#524f67",
		Foreground: "#e0def4", Bright: "#f2f0ff", Muted: "#908caa", Accent: "#c4a7e7",
		Heading: "#f6c177", Good: "#9ccfd8", Bad: "#eb6f92",
		Palette: [5]string{"#9ccfd8", "#c4a7e7", "#4995b4", "#f6c177", "#ebbcba"},
	},
	{
		ID: "everforest", Name: "Everforest",
		Background: "#2d353b", Panel: "#232a2e", Raised: "#475258", Line: "#56635f",
		Foreground: "#d3c6aa", Bright: "#f0e6cc", Muted: "#9da9a0", Accent: "#a7c080",
		Heading: "#dbbc7f", Good: "#83c092", Bad: "#e78385",
		Palette: [5]string{"#7fbbb3", "#d699b6", "#a7c080", "#e69875", "#83c092"},
	},
	{
		ID: "kanagawa", Name: "Kanagawa",
		Background: "#1f1f28", Panel: "#16161d", Raised: "#363646", Line: "#54546d",
		Foreground: "#dcd7ba", Bright: "#f2ecd0", Muted: "#9a98a6", Accent: "#7e9cd8",
		Heading: "#e6c384", Good: "#98bb6c", Bad: "#e46876",
		Palette: [5]string{"#7aa89f", "#957fb8", "#98bb6c", "#ffa066", "#7fb4ca"},
	},
	{
		ID: "commander", Name: "Commander",
		Background: "#00107a", Panel: "#000b5c", Raised: "#1a2f9c", Line: "#5f74d8",
		Foreground: "#c8d0f0", Bright: "#ffffff", Muted: "#a3aee6", Accent: "#55e0e8",
		Heading: "#ffff55", Good: "#6dff8a", Bad: "#ff9d9d",
		Palette: [5]string{"#55e0e8", "#ff9cf5", "#6dff8a", "#ffc266", "#9ec5ff"},
	},
	{
		ID: "high-contrast", Name: "High Contrast",
		Background: "#000000", Panel: "#0c0c0c", Raised: "#303030", Line: "#a0a0a0",
		Foreground: "#ffffff", Bright: "#ffffff", Muted: "#d0d0d0", Accent: "#ffd700",
		Heading: "#5fd7ff", Good: "#5fff5f", Bad: "#ff8787",
		Palette: [5]string{"#5fd7ff", "#ffafff", "#5fff5f", "#ffaf5f", "#87afff"},
	},
	{
		ID: "gruvbox-light", Name: "Gruvbox Light", Light: true,
		Background: "#fbf1c7", Panel: "#f9f5d7", Raised: "#ebdbb2", Line: "#bdae93",
		Foreground: "#3c3836", Bright: "#282828", Muted: "#665c54", Accent: "#076678",
		Heading: "#8f3f71", Good: "#686309", Bad: "#9d0006",
		Palette: [5]string{"#356a49", "#8f3f71", "#686309", "#af3a03", "#076678"},
	},
	{
		ID: "one-light", Name: "One Light", Light: true,
		Background: "#fafafa", Panel: "#f0f0f1", Raised: "#e5e5e6", Line: "#b9bac0",
		Foreground: "#383a42", Bright: "#202227", Muted: "#595b62", Accent: "#3665cc",
		Heading: "#926401", Good: "#3c783b", Bad: "#b7453b",
		Palette: [5]string{"#0172a2", "#a626a4", "#3c783b", "#926401", "#3665cc"},
	},
	{
		ID: "catppuccin-latte", Name: "Catppuccin Latte", Light: true,
		Background: "#eff1f5", Panel: "#e6e9ef", Raised: "#ccd0da", Line: "#9ca0b0",
		Foreground: "#5c5f77", Bright: "#4c4f69", Muted: "#555766", Accent: "#1c5ee2",
		Heading: "#8f5b13", Good: "#307720", Bad: "#ce0f38",
		Palette: [5]string{"#127278", "#8638eb", "#307720", "#b24608", "#1c5ee2"},
	},
	{
		ID: "tokyo-night-day", Name: "Tokyo Night Day", Light: true,
		Background: "#e1e2e7", Panel: "#d0d5e3", Raised: "#c4c8da", Line: "#a8aecb",
		Foreground: "#3257ac", Bright: "#223c78", Muted: "#464c67", Accent: "#225aa8",
		Heading: "#705732", Good: "#4a6330", Bad: "#9f3636",
		Palette: [5]string{"#006282", "#6f42ae", "#4a6330", "#8e4a00", "#225aa8"},
	},
	{
		ID: "rose-pine-dawn", Name: "Rosé Pine Dawn", Light: true,
		Background: "#faf4ed", Panel: "#fffaf3", Raised: "#f2e9e1", Line: "#cecacd",
		Foreground: "#575279", Bright: "#3f3b5c", Muted: "#615f78", Accent: "#286983",
		Heading: "#966522", Good: "#457780", Bad: "#a25a6e",
		Palette: [5]string{"#457780", "#79678e", "#286983", "#966522", "#9b5e5b"},
	},
	{
		ID: "solarized-light", Name: "Solarized Light", Light: true,
		Background: "#fdf6e3", Panel: "#f7f0dc", Raised: "#eee8d5", Line: "#93a1a1",
		Foreground: "#586e75", Bright: "#073642", Muted: "#4f5f64", Accent: "#1f70a8",
		Heading: "#866600", Good: "#637200", Bad: "#cb2e2c",
		Palette: [5]string{"#207871", "#6266b1", "#637200", "#bb4515", "#1f70a8"},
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
