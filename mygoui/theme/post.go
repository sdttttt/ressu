package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/mygoui/widget"
)

// postTextSize matches the article list and header's 13px text.
const postTextSize = 13

// nativeTextSize is MyGO's default text size before system text scaling.
var nativeTextSize = ui.LightTheme().FontSize

// PostTheme maps app appearance preferences to the article list palette.
func PostTheme(appearance, fontSize, uiFontFamily string) *ui.Theme {
	theme := New(Appearance{Theme: appearance, FontSize: fontSize, FontFamily: uiFontFamily})
	if nativeTextSize > 0 {
		theme.FontSize *= postTextSize / nativeTextSize
	}
	palette := NewPostPalette(*theme)
	theme.Background = palette.Background
	theme.Surface = s.Transparent
	theme.SurfaceHover = palette.Accent
	theme.SurfacePressed = palette.Accent
	theme.Text = palette.Foreground
	theme.TextMuted = palette.TextMuted
	theme.Border = palette.Border
	theme.Scrollbar = palette.TextMuted.Alpha(0.4)
	return theme
}

// PostPalette contains the article list and header colors.
type PostPalette struct {
	Background          s.Color
	Foreground          s.Color
	TextMuted           s.Color
	Secondary           s.Color
	Muted               s.Color
	SecondaryForeground s.Color
	Accent              s.Color
	AccentForeground    s.Color
	Border              s.Color
	Primary             s.Color
	Warning             s.Color
}

// NewPostPalette branches the article palette by appearance.
func NewPostPalette(base ui.Theme) PostPalette {
	if base.Dark {
		return PostPalette{
			Background:          s.Oklch(0.17, 0.005, 285),
			Foreground:          s.Oklch(0.93, 0.002, 285),
			TextMuted:           s.Oklch(0.68, 0.01, 285),
			Secondary:           s.Oklch(0.25, 0.006, 285),
			Muted:               s.Oklch(0.24, 0.006, 285),
			SecondaryForeground: s.Oklch(0.93, 0.002, 285),
			Accent:              s.Oklch(0.27, 0.008, 285),
			AccentForeground:    s.Oklch(0.95, 0.002, 285),
			Border:              s.Oklch(0.30, 0.006, 285),
			Primary:             base.Accent,
			Warning:             s.Oklch(0.80, 0.14, 80),
		}
	}
	if base.Background == s.Oklch(0.86, 0.025, 80) {
		return PostPalette{
			Background:          s.Oklch(0.86, 0.025, 80),
			Foreground:          s.Oklch(0.24, 0.02, 70),
			TextMuted:           s.Oklch(0.44, 0.022, 70),
			Secondary:           s.Oklch(0.82, 0.025, 80),
			Muted:               s.Oklch(0.82, 0.025, 80),
			SecondaryForeground: s.Oklch(0.28, 0.02, 70),
			Accent:              s.Oklch(0.80, 0.03, 78),
			AccentForeground:    s.Oklch(0.26, 0.02, 70),
			Border:              s.Oklch(0.77, 0.02, 78),
			Primary:             base.Accent,
			Warning:             s.Oklch(0.66, 0.13, 65),
		}
	}
	return PostPalette{
		Background:          s.Oklch(0.995, 0, 285),
		Foreground:          s.Oklch(0.22, 0.006, 285),
		TextMuted:           s.Oklch(0.53, 0.01, 285),
		Secondary:           s.Oklch(0.96, 0.002, 285),
		Muted:               s.Oklch(0.96, 0.002, 285),
		SecondaryForeground: s.Oklch(0.28, 0.006, 285),
		Accent:              s.Oklch(0.94, 0.004, 285),
		AccentForeground:    s.Oklch(0.25, 0.006, 285),
		Border:              s.Oklch(0.90, 0.003, 285),
		Primary:             base.Accent,
		Warning:             s.Oklch(0.78, 0.15, 78),
	}
}

// PostIconButtonColors maps the article palette to icon button states.
func PostIconButtonColors(palette PostPalette) widget.IconButtonColors {
	return widget.IconButtonColors{
		Rest:              palette.Foreground,
		Active:            palette.Primary,
		Accent:            palette.Warning,
		Hover:             palette.AccentForeground,
		HoverBackground:   palette.Accent,
		PressedBackground: palette.Accent,
		DisabledOpacity:   0.4,
	}
}
