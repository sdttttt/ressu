package theme

import (
	"github.com/egoist/mygo/ui"
)

// TagColors is the chip background and foreground pair of one tag.
type TagColors struct {
	Background ui.Color
	Foreground ui.Color
}

// tagChipScheme holds the chip colors of one keyword for the light and the
// dark appearance; the sepia appearance reuses the light entries dimmed to
// sit on the warm background.
var tagChipScheme = map[string][2]TagColors{
	"red": {
		{Background: ui.Oklch(0.945, 0.025, 25), Foreground: ui.Oklch(0.47, 0.13, 25)},
		{Background: ui.Oklch(0.26, 0.05, 25), Foreground: ui.Oklch(0.79, 0.10, 25)},
	},
	"orange": {
		{Background: ui.Oklch(0.955, 0.03, 60), Foreground: ui.Oklch(0.50, 0.12, 55)},
		{Background: ui.Oklch(0.27, 0.05, 60), Foreground: ui.Oklch(0.82, 0.10, 60)},
	},
	"amber": {
		{Background: ui.Oklch(0.955, 0.045, 85), Foreground: ui.Oklch(0.47, 0.10, 75)},
		{Background: ui.Oklch(0.27, 0.055, 85), Foreground: ui.Oklch(0.83, 0.10, 85)},
	},
	"yellow": {
		{Background: ui.Oklch(0.96, 0.05, 105), Foreground: ui.Oklch(0.48, 0.09, 95)},
		{Background: ui.Oklch(0.28, 0.055, 105), Foreground: ui.Oklch(0.85, 0.11, 105)},
	},
	"lime": {
		{Background: ui.Oklch(0.955, 0.045, 130), Foreground: ui.Oklch(0.46, 0.10, 130)},
		{Background: ui.Oklch(0.28, 0.05, 130), Foreground: ui.Oklch(0.84, 0.11, 130)},
	},
	"green": {
		{Background: ui.Oklch(0.95, 0.04, 155), Foreground: ui.Oklch(0.45, 0.10, 150)},
		{Background: ui.Oklch(0.27, 0.045, 155), Foreground: ui.Oklch(0.81, 0.10, 150)},
	},
	"teal": {
		{Background: ui.Oklch(0.95, 0.03, 180), Foreground: ui.Oklch(0.45, 0.08, 180)},
		{Background: ui.Oklch(0.27, 0.04, 180), Foreground: ui.Oklch(0.80, 0.09, 180)},
	},
	"cyan": {
		{Background: ui.Oklch(0.95, 0.03, 210), Foreground: ui.Oklch(0.45, 0.08, 210)},
		{Background: ui.Oklch(0.27, 0.04, 210), Foreground: ui.Oklch(0.80, 0.09, 210)},
	},
	"blue": {
		{Background: ui.Oklch(0.945, 0.025, 255), Foreground: ui.Oklch(0.47, 0.12, 260)},
		{Background: ui.Oklch(0.26, 0.045, 260), Foreground: ui.Oklch(0.78, 0.10, 260)},
	},
	"indigo": {
		{Background: ui.Oklch(0.945, 0.025, 280), Foreground: ui.Oklch(0.46, 0.12, 285)},
		{Background: ui.Oklch(0.26, 0.05, 285), Foreground: ui.Oklch(0.77, 0.09, 285)},
	},
	"violet": {
		{Background: ui.Oklch(0.945, 0.03, 305), Foreground: ui.Oklch(0.47, 0.12, 305)},
		{Background: ui.Oklch(0.26, 0.05, 305), Foreground: ui.Oklch(0.79, 0.09, 305)},
	},
	"pink": {
		{Background: ui.Oklch(0.945, 0.03, 350), Foreground: ui.Oklch(0.48, 0.12, 350)},
		{Background: ui.Oklch(0.27, 0.05, 350), Foreground: ui.Oklch(0.80, 0.10, 350)},
	},
}

// NewTagPalette maps every tag palette keyword to the low-saturation chip
// colors of the theme. Unknown keywords map to the muted text color on
// either background, so a database that predates a keyword still renders.
func NewTagPalette(base ui.Theme) map[string]TagColors {
	sepia := base.Background == ui.Oklch(0.86, 0.025, 80)
	palette := make(map[string]TagColors, len(tagChipScheme))
	for keyword, scheme := range tagChipScheme {
		colors := scheme[0]
		if base.Dark {
			colors = scheme[1]
		} else if sepia {
			colors = TagColors{
				Background: colors.Background.Alpha(0.55),
				Foreground: ui.Oklch(0.40, 0.09, 70),
			}
		}
		palette[keyword] = colors
	}
	return palette
}

// TagChipColors returns the chip colors of one keyword, falling back to the
// muted text color on the theme background when the keyword is unknown.
func TagChipColors(base ui.Theme, keyword string) TagColors {
	palette := NewTagPalette(base)
	if colors, ok := palette[keyword]; ok {
		return colors
	}
	if base.Dark {
		return TagColors{Background: ui.Oklch(0.27, 0.006, 285), Foreground: base.TextMuted}
	}
	return TagColors{Background: ui.Oklch(0.94, 0.004, 285), Foreground: base.TextMuted}
}

// tagSwatchColors holds the solid swatch color of every palette keyword;
// one saturated color per keyword works on light and dark backgrounds.
var tagSwatchColors = map[string]ui.Color{
	"red":    ui.Hex("#ef4444"),
	"orange": ui.Hex("#f97316"),
	"amber":  ui.Hex("#f59e0b"),
	"yellow": ui.Hex("#eab308"),
	"lime":   ui.Hex("#84cc16"),
	"green":  ui.Hex("#22c55e"),
	"teal":   ui.Hex("#14b8a6"),
	"cyan":   ui.Hex("#06b6d4"),
	"blue":   ui.Hex("#3b82f6"),
	"indigo": ui.Hex("#6366f1"),
	"violet": ui.Hex("#8b5cf6"),
	"pink":   ui.Hex("#ec4899"),
}

// TagSwatch returns the solid swatch color of a palette keyword.
func TagSwatch(keyword string) (ui.Color, bool) {
	color, ok := tagSwatchColors[keyword]
	return color, ok
}

// TagColorLabels names the palette keywords in the interface language, for
// tooltips and the context menu of the sidebar's tag rows.
var TagColorLabels = map[string]string{
	"red":    "红",
	"orange": "橙",
	"amber":  "琥珀",
	"yellow": "黄",
	"lime":   "青柠",
	"green":  "绿",
	"teal":   "青绿",
	"cyan":   "青",
	"blue":   "蓝",
	"indigo": "靛",
	"violet": "紫",
	"pink":   "粉",
}
