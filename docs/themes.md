# Themes and colors

A theme decides how ssc draws its parts, a color scheme decides in which colors. Every
theme works with every color scheme.

Press `,` in ssc and choose there, the change shows at once. Or write it into the
[settings file](settings.md#settings-file):

```yaml
# ~/.config/ssc/config.yaml
theme: frames             # frames, p10k or plain
color_theme: one-dark-pro # a name from the list below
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

## Color schemes

ssc draws its own background, so these look the same in every terminal with true color.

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

The darkest one. `color_theme: tokyo-night`

<img src="images/colors-tokyo-night.png" alt="ssc in the colors of Tokyo Night" width="850">

### Gruvbox Light

The light one, for bright rooms. `color_theme: gruvbox-light`

<img src="images/colors-gruvbox-light.png" alt="ssc in the colors of Gruvbox Light" width="850">

## Without a Nerd Font

With `nerd_font: false`, the default, ssc needs no special font. There are no icons then,
and tags have square ends. ssc cannot find out which font your terminal uses. Turn it on if
it is one from [Nerd Fonts](https://www.nerdfonts.com), version 3 or newer.

<img src="images/theme-without-nerd-font.png" alt="The theme frames without icons" width="850">
