// Package theme maps application appearance preferences to native UI themes.
package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
)

// StatusBarHeight returns the rendered status bar height for a font size.
func StatusBarHeight(fontSize string) float32 {
	return 1 + StatusBarContentHeight*FontScale(fontSize)
}

// Appearance bundles the preference values that shape a native theme.
type Appearance struct {
	Theme      string
	FontSize   string
	FontFamily string // UIFontFamily preference: preset keyword or custom CSS list
}

// New maps appearance preferences to the colors and fonts used by native UI.
//
// The ThemeSystem branch reads Context.Theme, which tracks the desktop's
// appearance: called inside a Themed theme function (the windows and
// surfaces do), the branch re-runs when the system switches light/dark and
// the themed subtree re-resolves. A view body calling it directly just sees
// the current value, same as 0.11's per-frame redraw saw.
func New(appearance Appearance) *ui.Theme {
	c := ui.Current()
	base := ui.LightTheme()
	switch appearance.Theme {
	case app.ThemeDark:
		base = ui.DarkTheme()
	case app.ThemeSepia:
		base = ui.LightTheme()
	case app.ThemeSystem:
		if c.Theme().Dark {
			base = ui.DarkTheme()
		}
	}

	nativeTheme := *base
	nativeTheme.FontSize *= FontScale(appearance.FontSize)
	nativeTheme.Font = app.ResolveFontFamily(appearance.FontFamily)
	if appearance.Theme == app.ThemeSepia {
		// Sepia is the reader's fixed warm palette: it keeps its own
		// accent and metrics instead of the desktop's preferences.
		ApplySepia(&nativeTheme)
	} else {
		// Follow the desktop's accessibility preferences the way the
		// default theme does: shades, stronger borders and secondary
		// text under high contrast, and the system text scaling on top
		// of the font-size preference. WithPreferences also applies the
		// desktop accent color, which would replace the reader's brand
		// blue, so WithAccent pins the base theme's accent back on. That
		// recomputes the accent shades for this appearance (a near match
		// of the base theme's) and resets the focus ring to translucent,
		// so the high-contrast opaque ring needs reapplying after it.
		prefs := c.Preferences()
		followed := nativeTheme.WithPreferences(prefs).WithAccent(base.Accent)
		nativeTheme = *followed
		if prefs.HighContrast {
			nativeTheme.Focus.A = 255
		}
	}
	return &nativeTheme
}

// ApplySepia replaces the dark native palette with warm light colors.
func ApplySepia(theme *ui.Theme) {
	accent := s.Oklch(0.53, 0.09, 65)
	theme.Dark = false
	theme.Background = s.Oklch(0.86, 0.025, 80)
	theme.Surface = s.Oklch(0.82, 0.025, 80)
	theme.SurfaceHover = s.Oklch(0.79, 0.028, 78)
	theme.SurfacePressed = s.Oklch(0.75, 0.032, 77)
	theme.Border = s.Oklch(0.77, 0.02, 78)
	theme.Text = s.Oklch(0.24, 0.02, 70)
	theme.TextMuted = s.Oklch(0.44, 0.022, 70)
	theme.Accent = accent
	theme.AccentHover = s.Oklch(0.47, 0.095, 65)
	theme.AccentPressed = s.Oklch(0.42, 0.095, 63)
	theme.AccentText = s.Oklch(0.97, 0.012, 80)
	theme.Danger = s.Oklch(0.58, 0.22, 27)
	theme.Warning = s.Oklch(0.66, 0.13, 65)
	theme.Success = s.Oklch(0.55, 0.12, 145)
	theme.Selection = accent.Alpha(0.22)
	theme.Focus = accent.Alpha(0.55)
	theme.Scrollbar = s.Oklch(0.42, 0.02, 70).Alpha(0.32)
}

// FontScale converts the interface font preference to a scale.
func FontScale(fontSize string) float32 {
	switch fontSize {
	case app.FontSizeMedium:
		return 1.15
	case app.FontSizeLarge:
		return 1.3
	default:
		return 1
	}
}
