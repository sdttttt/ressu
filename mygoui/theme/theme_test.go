package theme_test

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	"github.com/sdttttt/ressu/mygoui/theme"
)

func TestApplySepiaUsesWarmInteractiveColors(t *testing.T) {
	native := ui.DarkTheme()
	theme.ApplySepia(native)

	if native.Dark {
		t.Fatal("sepia theme must use light widget behavior")
	}
	tests := []struct {
		name string
		got  s.Color
		want s.Color
	}{
		{"surface hover", native.SurfaceHover, s.Oklch(0.79, 0.028, 78)},
		{"surface pressed", native.SurfacePressed, s.Oklch(0.75, 0.032, 77)},
		{"accent", native.Accent, s.Oklch(0.53, 0.09, 65)},
		{"accent hover", native.AccentHover, s.Oklch(0.47, 0.095, 65)},
		{"accent pressed", native.AccentPressed, s.Oklch(0.42, 0.095, 63)},
	}
	for _, test := range tests {
		if test.got != test.want {
			t.Errorf("%s = %v, want %v", test.name, test.got, test.want)
		}
	}
}

func TestNewResolvesFontFamily(t *testing.T) {
	var got string
	view := func() {
		native := theme.New(theme.Appearance{Theme: app.ThemeSystem, FontSize: app.FontSizeMedium, FontFamily: app.FontFamilyMono})
		got = native.Font
	}

	tester := ui.NewTester(view, 100, 100)
	tester.Frame()

	if want := app.ResolveFontFamily(app.FontFamilyMono); got != want {
		t.Errorf("mono font = %q, want %q", got, want)
	}
}

func TestNewFollowsDesktopPreferences(t *testing.T) {
	// The desktop offers its own accent color, asks for high contrast and
	// scales text up; the theme must take the accessibility settings but
	// keep the reader's brand accent. The preferences must be in place
	// from the first frame (TesterOptions): a view runs once, so
	// SetPreferences after NewTester lands too late for theme.New.
	prefs := ui.Preferences{
		Accent:       s.RGB(219, 39, 119),
		HighContrast: true,
		TextScale:    1.5,
	}
	var native *ui.Theme
	view := func() {
		native = theme.New(theme.Appearance{Theme: app.ThemeDark, FontSize: app.FontSizeSmall})
	}

	tester := ui.NewTesterWith(view, 100, 100, ui.TesterOptions{Preferences: prefs, Dark: true})
	tester.Frame()

	base := ui.DarkTheme()
	if native.Accent != base.Accent {
		t.Errorf("accent followed the desktop: %v, want the brand %v", native.Accent, base.Accent)
	}
	if want := base.FontSize * theme.FontScale(app.FontSizeSmall) * prefs.TextScale; native.FontSize != want {
		t.Errorf("font size = %v, want %v (preference scale times system scaling)", native.FontSize, want)
	}
	if native.Border != base.Border.Mix(base.Text, 0.45) {
		t.Errorf("high contrast not applied to borders: %v", native.Border)
	}
	// The opaque focus ring is re-pinned after WithAccent, which resets it
	// to a translucent shade while recomputing the brand accent (0ba3364).
	if native.Focus.A != 255 {
		t.Errorf("focus ring translucent under high contrast: %v", native.Focus)
	}
}

func TestNewKeepsSepiaFixed(t *testing.T) {
	// Sepia keeps its warm palette whatever the desktop asks for.
	prefs := ui.Preferences{
		Accent:       s.RGB(219, 39, 119),
		HighContrast: true,
		TextScale:    1.5,
	}
	var native *ui.Theme
	view := func() {
		native = theme.New(theme.Appearance{Theme: app.ThemeSepia, FontSize: app.FontSizeSmall})
	}

	tester := ui.NewTesterWith(view, 100, 100, ui.TesterOptions{Preferences: prefs, Dark: true})
	tester.Frame()

	if native.Accent != s.Oklch(0.53, 0.09, 65) {
		t.Errorf("sepia accent changed: %v", native.Accent)
	}
	if native.FontSize != ui.DarkTheme().FontSize*theme.FontScale(app.FontSizeSmall) {
		t.Errorf("sepia font size picked up the system scaling: %v", native.FontSize)
	}
}

func TestNewFollowsSystemAppearance(t *testing.T) {
	// A ThemeSystem appearance re-resolves through Context.Theme inside a
	// Themed theme function: switching the desktop's appearance re-runs
	// the function and the themed subtree paints the other palette.
	var themed *ui.Theme
	themeFn := func() *ui.Theme {
		themed = theme.New(theme.Appearance{Theme: app.ThemeSystem, FontSize: app.FontSizeSmall})
		return themed
	}

	tester := ui.NewTesterWith(func() {
		ui.Themed(themeFn).Children(func() {})
	}, 100, 100, ui.TesterOptions{Dark: false})
	tester.Frame()
	if themed.Dark {
		t.Fatal("system appearance resolved dark in a light window")
	}

	// The desktop switches to dark: the theme function re-runs inside the
	// Themed (Context.Theme is a tracked read) and the subtree re-resolves.
	tester.SetDark(true)
	if !themed.Dark {
		t.Fatal("system appearance stayed light on a dark desktop")
	}
}
