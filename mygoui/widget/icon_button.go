// Package widget contains reusable stateless native interface controls.
package widget

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// IconButtonColors contains the palette needed to draw an icon button.
type IconButtonColors struct {
	Rest              s.Color
	Active            s.Color
	Accent            s.Color
	Hover             s.Color
	HoverBackground   s.Color
	PressedBackground s.Color
	DisabledOpacity   float32
}

// ThemeIconButtonColors creates the default icon-button palette for a theme.
func ThemeIconButtonColors(theme *ui.Theme) IconButtonColors {
	return IconButtonColors{
		Rest:              theme.Text,
		Active:            theme.AccentText,
		Accent:            theme.Warning,
		Hover:             theme.AccentText,
		HoverBackground:   theme.SurfaceHover,
		PressedBackground: theme.SurfacePressed,
		DisabledOpacity:   0.4,
	}
}

// IconButtonOptions describes the geometry and state of an icon button.
type IconButtonOptions struct {
	Icon     *ui.SVG
	Label    string
	Size     float32
	IconSize float32
	Radius   float32
	Enabled  bool
	Active   bool
	Accent   bool
	Action   func()
}

// IconButton draws a themed icon button and runs Action only when enabled.
func IconButton(colors IconButtonColors, options IconButtonOptions) ui.Element {
	// TODO(mygo 1.0 S2): the size/radius attrs below are static on purpose — options are
	// fixed at construction time so a once-made style is correct; revisit only if
	// IconButton ever takes signal-backed options.
	button := ui.ButtonBase().
		Style(s.Width(options.Size), s.Height(options.Size), s.Radius(options.Radius), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent),
			s.Hover(s.Background(colors.HoverBackground)),
			s.Pressed(s.Background(colors.PressedBackground))).
		Label(options.Label).
		Tooltip(options.Label).
		Disabled(!options.Enabled)

	iconColor := colors.Rest
	if options.Active {
		iconColor = colors.Active
	}
	if options.Accent {
		iconColor = colors.Accent
	}

	button.Children(func() {
		ui.Icon(options.Icon).Style(s.Width(options.IconSize), s.Height(options.IconSize), s.TextColor(iconColor),
			s.Hover(s.TextColor(colors.Hover)), s.Pressed(s.TextColor(colors.Hover)))
	})
	if !options.Enabled {
		button.Style(ui.LiveOpacity(colors.DisabledOpacity))
	}
	button.OnClick(func() {
		if options.Enabled {
			options.Action()
		}
	})
	return button
}
