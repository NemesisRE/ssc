# Themes and colors

A theme decides how ssc draws its parts, a color scheme decides in which colors. Every
theme works with every color scheme.

Press `,` in ssc and choose there, the change shows at once. Or write it into the
[settings file](settings.md#settings-file):

```yaml
# ~/.config/ssc/config.yaml
theme: frames             # a name from the list below
color_theme: one-dark-pro # and one from the colors
nerd_font: true           # only with a Nerd Font, see below
```

## Themes

All pictures here use One Dark Pro and a Nerd Font.

### `frames`

The default, with a box around each part.

<img src="images/theme-frames.png" alt="The theme frames: a box around the tabs, the search, the hosts and the details" width="850">

### `p10k`

Looks like the [powerlevel10k](https://github.com/romkatv/powerlevel10k) prompt.

<img src="images/theme-p10k.png" alt="The theme p10k: colored segments with arrows" width="850">

### `plain`

No decoration, and the most rows.

<img src="images/theme-plain.png" alt="The theme plain: no boxes, only a line before the details" width="850">

### `titled`

Boxes like `frames`, but the tabs, the buttons and the titles are in their edges. That
leaves three more rows for the hosts.

<img src="images/theme-titled.png" alt="The theme titled: boxes with the tabs and titles in their edges" width="850">

### `cards`

Areas with a background instead of lines.

<img src="images/theme-cards.png" alt="The theme cards: areas with different backgrounds, no lines" width="850">

### `pills`

Everything in round capsules. Without a Nerd Font their ends are square.

<img src="images/theme-pills.png" alt="The theme pills: tabs, search, buttons and keys in round capsules" width="850">

### `retro`

Double lines and bars, like the file managers for DOS. Made for the colors
[Commander](#commander).

<img src="images/theme-retro.png" alt="The theme retro: double lines, a bar with the tabs and a full bar for the current row" width="850">

## Color schemes

ssc draws its own background, so these look the same in every terminal with true color.
Where a color of the original was too weak for text, it is stronger here.

### One Dark Pro

The default, dark. `color_theme: one-dark-pro`

<img src="images/theme-frames.png" alt="ssc in the colors of One Dark Pro" width="850">

### Catppuccin Mocha

Dark. `color_theme: catppuccin-mocha`

<img src="images/colors-catppuccin-mocha.png" alt="ssc in the colors of Catppuccin Mocha" width="850">

### Dracula

Dark, with strong colors. `color_theme: dracula`

<img src="images/colors-dracula.png" alt="ssc in the colors of Dracula" width="850">

### Gruvbox Dark

Dark, with warm colors. `color_theme: gruvbox-dark`

<img src="images/colors-gruvbox-dark.png" alt="ssc in the colors of Gruvbox Dark" width="850">

### Nord

Dark, with soft, cool colors. `color_theme: nord`

<img src="images/colors-nord.png" alt="ssc in the colors of Nord" width="850">

### Tokyo Night

Dark and blue. `color_theme: tokyo-night`

<img src="images/colors-tokyo-night.png" alt="ssc in the colors of Tokyo Night" width="850">

### Rosé Pine

Dark, with muted colors. A host that answers has a turquoise dot, because the palette
has no green. `color_theme: rose-pine`

<img src="images/colors-rose-pine.png" alt="ssc in the colors of Rosé Pine" width="850">

### Everforest

Dark, with soft greens. `color_theme: everforest`

<img src="images/colors-everforest.png" alt="ssc in the colors of Everforest" width="850">

### Kanagawa

Dark, with the colors of old Japanese prints. `color_theme: kanagawa`

<img src="images/colors-kanagawa.png" alt="ssc in the colors of Kanagawa" width="850">

### Commander

Blue, made for the theme [`retro`](#retro). `color_theme: commander`

<img src="images/colors-commander.png" alt="ssc in the colors of Commander" width="850">

### High Contrast

Black, with the strongest colors. `color_theme: high-contrast`

<img src="images/colors-high-contrast.png" alt="ssc in the colors of High Contrast" width="850">

### Gruvbox Light

Light, with warm colors. `color_theme: gruvbox-light`

<img src="images/colors-gruvbox-light.png" alt="ssc in the colors of Gruvbox Light" width="850">

### One Light

Light, the counterpart of One Dark Pro. `color_theme: one-light`

<img src="images/colors-one-light.png" alt="ssc in the colors of One Light" width="850">

### Catppuccin Latte

Light, the counterpart of Catppuccin Mocha. `color_theme: catppuccin-latte`

<img src="images/colors-catppuccin-latte.png" alt="ssc in the colors of Catppuccin Latte" width="850">

### Tokyo Night Day

Light and blue, the counterpart of Tokyo Night. `color_theme: tokyo-night-day`

<img src="images/colors-tokyo-night-day.png" alt="ssc in the colors of Tokyo Night Day" width="850">

### Rosé Pine Dawn

Light and warm, the counterpart of Rosé Pine, also with turquoise dots. `color_theme: rose-pine-dawn`

<img src="images/colors-rose-pine-dawn.png" alt="ssc in the colors of Rosé Pine Dawn" width="850">

### Solarized Light

Light, on the well-known cream background. `color_theme: solarized-light`

<img src="images/colors-solarized-light.png" alt="ssc in the colors of Solarized Light" width="850">

## Without a Nerd Font

With `nerd_font: false`, the default, ssc needs no special font. There are no icons then,
and tags have square ends. ssc cannot find out which font your terminal uses. Turn it on if
it is one from [Nerd Fonts](https://www.nerdfonts.com), version 3 or newer.

<img src="images/theme-without-nerd-font.png" alt="The theme frames without icons" width="850">
