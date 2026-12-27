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
	// keep the reader's brand accent.
	// TODO(mygo 1.0): style.Color{…} literals are ignored by style attributes in 1.0 (unexported set flag): use s.RGB, s.RGBA or s.Hex
	prefs := ui.Preferences{
		Accent:       s.Color{R: 219, G: 39, B: 119, A: 255},
		HighContrast: true,
		TextScale:    1.5,
	}
	var native *ui.Theme
	view := func() {
		native = theme.New(theme.Appearance{Theme: app.ThemeDark, FontSize: app.FontSizeSmall})
	}

	tester := ui.NewTester(view, 100, 100)
	tester.SetPreferences(prefs)
	tester.SetDark(true)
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
	if native.Focus.A != 255 {
		t.Errorf("focus ring translucent under high contrast: %v", native.Focus)
	}
}

func TestNewKeepsSepiaFixed(t *testing.T) {
	// Sepia keeps its warm palette whatever the desktop asks for.
	// TODO(mygo 1.0): style.Color{…} literals are ignored by style attributes in 1.0 (unexported set flag): use s.RGB, s.RGBA or s.Hex
	prefs := ui.Preferences{
		Accent:       s.Color{R: 219, G: 39, B: 119, A: 255},
		HighContrast: true,
		TextScale:    1.5,
	}
	var native *ui.Theme
	view := func() {
		native = theme.New(theme.Appearance{Theme: app.ThemeSepia, FontSize: app.FontSizeSmall})
	}

	tester := ui.NewTester(view, 100, 100)
	tester.SetPreferences(prefs)
	tester.SetDark(true)
	tester.Frame()

	if native.Accent != s.Oklch(0.53, 0.09, 65) {
		t.Errorf("sepia accent changed: %v", native.Accent)
	}
	if native.FontSize != ui.DarkTheme().FontSize*theme.FontScale(app.FontSizeSmall) {
		t.Errorf("sepia font size picked up the system scaling: %v", native.FontSize)
	}
}
