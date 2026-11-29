//go:build darwin

package mygoui

import (
	"github.com/egoist/mygo"

	"github.com/sdttttt/ressu/core/app"
)

// setMenu installs the system menu bar, which macOS owns. showHelp opens the
// native keyboard shortcut modal.
func setMenu(actions *app.App, showHelp func()) {
	mygo.App.SetMenu(newMenu(actions, showHelp))
}

// newMenu builds the menu bar. Its items call application actions directly.
// The help item carries "CmdOrCtrl+/" as a menu key equivalent: AppKit
// matches those before the event reaches the input method or the first
// responder. A plain Shift+/ cannot serve here — input methods rebuild such
// keys outside text fields with the character stripped, so neither the menu
// nor the engine ever sees a "?" to match — while Command chords pass
// through untouched.
func newMenu(actions *app.App, showHelp func()) *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu},
		{Label: "File", Submenu: []*mygo.MenuItem{
			{Label: "Add Feed…", Accelerator: "CmdOrCtrl+N", Click: func(_ *mygo.MenuItem, window *mygo.Window) {
				actions.OpenAddFeed(app.NewWindowHandle(window))
			}},
			{Label: "Refresh All", Accelerator: "CmdOrCtrl+R", Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				refreshAllWithNotice(actions)
			}},
			mygo.Separator(),
			{Label: "Settings…", Accelerator: "CmdOrCtrl+,", Click: func(_ *mygo.MenuItem, window *mygo.Window) {
				actions.OpenSettings(app.NewWindowHandle(window))
			}},
			mygo.Separator(),
			{Role: mygo.RoleClose},
		}},
		{Role: mygo.RoleEditMenu},
		{Role: mygo.RoleViewMenu},
		{Role: mygo.RoleWindowMenu},
		{Label: "Help", Submenu: []*mygo.MenuItem{
			{Label: "Keyboard Shortcuts", Accelerator: "CmdOrCtrl+/", Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				showHelp()
			}},
		}},
	})
}
