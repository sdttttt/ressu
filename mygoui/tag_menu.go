package mygoui

import (
	"strings"

	"github.com/egoist/mygo"

	"github.com/sdttttt/ressu/core/app"
	appaddtag "github.com/sdttttt/ressu/mygoui/addtag"
)

// tagMenuItemMaxRunes bounds how much of the selection a context-menu item
// shows.
const tagMenuItemMaxRunes = 24

// attachTagContextMenu adds the create-tag item to the reader page's native
// context menu when the menu opens over a selection. A menu without a
// selection is left untouched, so the web view keeps its default items.
// The page drops and recreates itself when the main window is minimized and
// restored, so the resume path must call this again.
func attachTagContextMenu(page *mygo.WebView, win *mygo.Window, statusModel *app.Model, actions *app.App) {
	page.Page().OnContextMenu(func(e *mygo.ContextMenuEvent) {
		selection := tagMenuSelection(e.SelectionText)
		if selection == "" {
			return
		}
		// The menu is built for this opening only, and the item's click
		// runs on the main thread while the menu tracks: capture the
		// selection here and open the window asynchronously.
		e.Menu.Append(mygo.Separator(), &mygo.MenuItem{
			Label: "创建标签 「" + tagMenuItemLabel(selection) + "」",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				current := statusModel.Snapshot().CurrentPost
				selection := selection
				go appaddtag.OpenPrefilled(
					win,
					selection,
					app.PostRef{FeedID: current.FeedID, GUID: current.GUID},
					TagCallbacks(actions),
				)
			},
		})
	})
}

// tagMenuSelection trims the selection and flattens its line breaks and
// tabs, so a multi-line selection names one menu item. It returns "" when
// nothing readable remains.
func tagMenuSelection(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	return strings.Join(strings.Fields(text), " ")
}

// tagMenuItemLabel shortens a selection for the menu item label.
func tagMenuItemLabel(selection string) string {
	runes := []rune(selection)
	if len(runes) <= tagMenuItemMaxRunes {
		return selection
	}
	return string(runes[:tagMenuItemMaxRunes]) + "…"
}
