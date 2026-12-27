package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TagColors is the chip background and foreground pair of one tag.
type TagColors struct {
	Background s.Color
	Foreground s.Color
}

// tagChipScheme holds the chip colors of one keyword for the light and the
// dark appearance; the sepia appearance reuses the light entries dimmed to
// sit on the warm background.
var tagChipScheme = map[string][2]TagColors{
	"red": {
		{Background: s.Oklch(0.945, 0.025, 25), Foreground: s.Oklch(0.47, 0.13, 25)},
		{Background: s.Oklch(0.26, 0.05, 25), Foreground: s.Oklch(0.79, 0.10, 25)},
	},
	"orange": {
		{Background: s.Oklch(0.955, 0.03, 60), Foreground: s.Oklch(0.50, 0.12, 55)},
		{Background: s.Oklch(0.27, 0.05, 60), Foreground: s.Oklch(0.82, 0.10, 60)},
	},
	"amber": {
		{Background: s.Oklch(0.955, 0.045, 85), Foreground: s.Oklch(0.47, 0.10, 75)},
		{Background: s.Oklch(0.27, 0.055, 85), Foreground: s.Oklch(0.83, 0.10, 85)},
	},
	"yellow": {
		{Background: s.Oklch(0.96, 0.05, 105), Foreground: s.Oklch(0.48, 0.09, 95)},
		{Background: s.Oklch(0.28, 0.055, 105), Foreground: s.Oklch(0.85, 0.11, 105)},
	},
	"lime": {
		{Background: s.Oklch(0.955, 0.045, 130), Foreground: s.Oklch(0.46, 0.10, 130)},
		{Background: s.Oklch(0.28, 0.05, 130), Foreground: s.Oklch(0.84, 0.11, 130)},
	},
	"green": {
		{Background: s.Oklch(0.95, 0.04, 155), Foreground: s.Oklch(0.45, 0.10, 150)},
		{Background: s.Oklch(0.27, 0.045, 155), Foreground: s.Oklch(0.81, 0.10, 150)},
	},
	"teal": {
		{Background: s.Oklch(0.95, 0.03, 180), Foreground: s.Oklch(0.45, 0.08, 180)},
		{Background: s.Oklch(0.27, 0.04, 180), Foreground: s.Oklch(0.80, 0.09, 180)},
	},
	"cyan": {
		{Background: s.Oklch(0.95, 0.03, 210), Foreground: s.Oklch(0.45, 0.08, 210)},
		{Background: s.Oklch(0.27, 0.04, 210), Foreground: s.Oklch(0.80, 0.09, 210)},
	},
	"blue": {
		{Background: s.Oklch(0.945, 0.025, 255), Foreground: s.Oklch(0.47, 0.12, 260)},
		{Background: s.Oklch(0.26, 0.045, 260), Foreground: s.Oklch(0.78, 0.10, 260)},
	},
	"indigo": {
		{Background: s.Oklch(0.945, 0.025, 280), Foreground: s.Oklch(0.46, 0.12, 285)},
		{Background: s.Oklch(0.26, 0.05, 285), Foreground: s.Oklch(0.77, 0.09, 285)},
	},
	"violet": {
		{Background: s.Oklch(0.945, 0.03, 305), Foreground: s.Oklch(0.47, 0.12, 305)},
		{Background: s.Oklch(0.26, 0.05, 305), Foreground: s.Oklch(0.79, 0.09, 305)},
	},
	"pink": {
		{Background: s.Oklch(0.945, 0.03, 350), Foreground: s.Oklch(0.48, 0.12, 350)},
		{Background: s.Oklch(0.27, 0.05, 350), Foreground: s.Oklch(0.80, 0.10, 350)},
	},
}

// NewTagPalette maps every tag palette keyword to the low-saturation chip
// colors of the theme. Unknown keywords map to the muted text color on
// either background, so a database that predates a keyword still renders.
func NewTagPalette(base ui.Theme) map[string]TagColors {
	sepia := base.Background == s.Oklch(0.86, 0.025, 80)
	palette := make(map[string]TagColors, len(tagChipScheme))
	for keyword, scheme := range tagChipScheme {
		colors := scheme[0]
		if base.Dark {
			colors = scheme[1]
		} else if sepia {
			colors = TagColors{
				Background: colors.Background.Alpha(0.55),
				Foreground: s.Oklch(0.40, 0.09, 70),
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
		return TagColors{Background: s.Oklch(0.27, 0.006, 285), Foreground: base.TextMuted}
	}
	return TagColors{Background: s.Oklch(0.94, 0.004, 285), Foreground: base.TextMuted}
}

// tagSwatchColors holds the solid swatch color of every palette keyword;
// one saturated color per keyword works on light and dark backgrounds.
var tagSwatchColors = map[string]s.Color{
	"red":    s.Hex("#ef4444"),
	"orange": s.Hex("#f97316"),
	"amber":  s.Hex("#f59e0b"),
	"yellow": s.Hex("#eab308"),
	"lime":   s.Hex("#84cc16"),
	"green":  s.Hex("#22c55e"),
	"teal":   s.Hex("#14b8a6"),
	"cyan":   s.Hex("#06b6d4"),
	"blue":   s.Hex("#3b82f6"),
	"indigo": s.Hex("#6366f1"),
	"violet": s.Hex("#8b5cf6"),
	"pink":   s.Hex("#ec4899"),
}

// TagSwatch returns the solid swatch color of a palette keyword.
func TagSwatch(keyword string) (s.Color, bool) {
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
