//go:build !darwin

package mygoui

import (
	"github.com/egoist/mygo"

	"github.com/sdttttt/ressu/core/app"
)

// setMenu removes the native menu bar, so no menu row sits above the page.
// showHelp opens the native keyboard shortcut modal; without a menu bar it
// stays behind the window shortcuts.
func setMenu(_ *app.App, _ func()) {
	mygo.App.SetMenu(nil)
}
