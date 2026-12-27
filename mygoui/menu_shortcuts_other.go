//go:build !darwin

package mygoui

import (
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
)

// installMenuShortcuts registers the accelerators the macOS menu bar provides,
// since other platforms have no native menu row.
func installMenuShortcuts(actions *app.App, showHelp func()) {
	c := ui.Current()
	if actions == nil || c.FocusTakesText() {
		return
	}
	ui.Shortcut(ui.Ctrl, ui.KeyN, func() {
		actions.OpenAddFeed(app.NewWindowHandle(nil))
	})
	ui.Shortcut(ui.Ctrl, ui.KeyR, func() { refreshAllWithNotice(actions) })
	ui.Shortcut(ui.Ctrl, ui.KeyComma, func() {
		actions.OpenSettings(app.NewWindowHandle(nil))
	})
	ui.Shortcut(ui.Ctrl, ui.KeySlash, showHelp)
}
