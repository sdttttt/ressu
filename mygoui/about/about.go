// Package about renders the native application metadata window.
package about

import (
	"sync"

	"github.com/egoist/mygo"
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
		Content:         ui.View(func(c *ui.Context) { view.draw(c) }),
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
func (a *aboutView) draw(c *ui.Context) {
	theme := guitheme.New(c, guitheme.Appearance{Theme: a.info.Theme, FontSize: a.info.FontSize, FontFamily: a.info.UIFontFamily})

	ui.Themed(c, theme).Fill().Children(func() {
		ui.Column(c).Fill().Padding(24, 28).Gap(12).Children(func() {
			ui.Column(c).Gap(3).Children(func() {
				ui.Text(c, "Ressu").Bold().FontSize(26)
				ui.Textf(c, "版本 %s", a.info.Version).TextColor(theme.TextMuted)
			})
			ui.Box(c).Height(1).Shrink(0).Background(theme.Border)
			aboutField(c, theme, "Source Code", a.info.SourceCode, a.info.SourceCode)
			aboutField(c, theme, "构建日期", a.info.BuildDate)
			ui.Box(c).Height(1).Shrink(0).Background(theme.Border)
			aboutField(c, theme, "邮箱", a.info.Email, "mailto:"+a.info.Email)
			ui.Text(c, "听见了吗，那远方的汽笛声。").TextColor(theme.TextMuted)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Grow(1)
				if ui.Button(c, "开源许可…").Clicked() && a.openLicenses != nil {
					a.openLicenses()
				}
			})
		})
	})
}

// aboutField renders one label and value pair in the About window. A link
// is added when the value is also an address that can be opened.
func aboutField(c *ui.Context, theme *ui.Theme, label, value string, link ...string) {
	ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, label).TextColor(theme.TextMuted)
		if len(link) > 0 && link[0] != "" && value != "" {
			ui.Link(c, value, link[0])
			return
		}
		ui.Text(c, value).Selectable()
	})
}
