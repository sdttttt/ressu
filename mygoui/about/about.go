// Package about renders the native application metadata window.
package about

import (
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	guitheme "github.com/sdttttt/ressu/mygoui/theme"
	appwindow "github.com/sdttttt/ressu/mygoui/window"
)

const (
	// aboutWidth is the content width of the About window.
	aboutWidth = 440

	// aboutHeight is the content height of the About window.
	aboutHeight = 465
)

var aboutWindow struct {
	sync.Mutex
	window *mygo.Window
}

// Info is the metadata shown by the native About window.
type Info struct {
	Version      string
	BuildDate    string
	SourceCode   string
	Developer    string
	Email        string
	Theme        string
	FontSize     string
	UIFontFamily string
}

// Open opens the single native About window.
func Open(parent *mygo.Window, info Info) {
	aboutWindow.Lock()
	if window := aboutWindow.window; window != nil && !window.IsDestroyed() {
		aboutWindow.Unlock()
		window.Show()
		window.Focus()
		return
	}
	aboutWindow.Unlock()

	view := &aboutView{info: info}
	view.openLicenses = func() { openLicenses(parent, info) }
	window := appwindow.New(parent, mygo.WindowOptions{
		Title:           "关于 Ressu",
		Width:           aboutWidth,
		Height:          aboutHeight,
		UseContentSize:  true,
		DisableResize:   true,
		DisableMinimize: true,
		DisableMaximize: true,
		Parent:          parent,
		BackgroundColor: "light-dark(#ffffff, #101012)",
		Content:         ui.View(func() { view.draw() }),
	})
	aboutWindow.Lock()
	aboutWindow.window = window
	aboutWindow.Unlock()
	window.OnClosed(func() {
		aboutWindow.Lock()
		if aboutWindow.window == window {
			aboutWindow.window = nil
		}
		aboutWindow.Unlock()
	})
}

// aboutView draws the metadata in the About window.
type aboutView struct {
	info Info

	// openLicenses shows the open-source licenses window; nil in tests.
	openLicenses func()
}

// draw renders one frame of the About window.
func (a *aboutView) draw() {
	theme := guitheme.New(guitheme.Appearance{Theme: a.info.Theme, FontSize: a.info.FontSize, FontFamily: a.info.UIFontFamily})

	ui.Themed(theme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24, 28), s.Gap(12)).Children(func() {
			ui.Column().Style(s.Gap(3)).Children(func() {
				ui.Text("Ressu").Style(s.FontWeight(s.Bold), s.FontSize(26))
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("版本 %s", a.info.Version).Style(s.TextColor(theme.TextMuted))
			})
			// TODO(mygo 1.0): .Background(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(theme.Border))
			aboutField(theme, "Source Code", a.info.SourceCode, a.info.SourceCode)
			aboutField(theme, "构建日期", a.info.BuildDate)
			// TODO(mygo 1.0): .Background(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(theme.Border))
			aboutField(theme, "邮箱", a.info.Email, "mailto:"+a.info.Email)
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("听见了吗，那远方的汽笛声。").Style(s.TextColor(theme.TextMuted))
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Grow(1))
				ui.Button("开源许可…").OnClick(func() {
					if a.openLicenses != nil {
						a.openLicenses()
					}
				})
			})
		})
	})
}

// aboutField renders one label and value pair in the About window. A link
// is added when the value is also an address that can be opened.
func aboutField(theme *ui.Theme, label, value string, link ...string) {
	ui.Column().Style(s.Gap(2)).Children(func() {
		// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(s.TextColor(theme.TextMuted))
		if len(link) > 0 && link[0] != "" && value != "" {
			ui.Link(value, link[0])
			return
		}
		ui.Text(value).Selectable()
	})
}
