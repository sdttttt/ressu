//go:build darwin

package mygoui

import (
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
)

// installMenuShortcuts registers the Command accelerators the system menu
// bar does not carry. Command+/ works wherever the focus is: input methods
// never take Command chords, while a plain Shift+/ loses its character to
// them outside text fields, so neither the engine nor the menu ever sees
// the "?" to match.
func installMenuShortcuts(c *ui.Context, _ *app.App, showHelp func()) {
	c.OnWindowShortcut(ui.Super, ui.KeySlash, showHelp)
}
