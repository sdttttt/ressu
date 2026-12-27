package mygoui

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	appdialog "github.com/sdttttt/ressu/mygoui/dialog"
	apppostheader "github.com/sdttttt/ressu/mygoui/postheader"
	apppostlist "github.com/sdttttt/ressu/mygoui/postlist"
	appsidebar "github.com/sdttttt/ressu/mygoui/sidebar"
)

// AppView places the reader page above the native status bar.
type AppView struct {
	page          *mygo.WebView
	status        *StatusBar
	notifications *appdialog.Notifications
	confirmations *appdialog.Confirmations
	help          *appdialog.Help
	sidebar       *appsidebar.Sidebar
	postHeader    *apppostheader.Header
	postList      *apppostlist.List
	actions       *app.App
}

// NewAppView creates the main window's native layout.
func NewAppView(
	statusModel *app.Model,
	onAbout func(),
	notifications *appdialog.Notifications,
	confirmations *appdialog.Confirmations,
	help *appdialog.Help,
	sidebar *appsidebar.Sidebar,
	postHeader *apppostheader.Header,
	postList *apppostlist.List,
	actions *app.App,
) *AppView {
	return &AppView{
		status:        NewStatusBar(statusModel, onAbout),
		notifications: notifications,
		confirmations: confirmations,
		help:          help,
		sidebar:       sidebar,
		postHeader:    postHeader,
		postList:      postList,
		actions:       actions,
	}
}

// SetPage attaches the reader page shown above the status bar.
func (a *AppView) SetPage(page *mygo.WebView) {
	a.page = page
}

// Page returns the reader page currently attached, if any.
func (a *AppView) Page() *mygo.WebView { return a.page }

// View builds the native layout around the reader page.
func (a *AppView) View() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.page == nil {
			ui.Box().Style(s.Grow(1), s.Background(s.Palette.Background))
		} else {
			drawContent := func() {
				if a.postList == nil {
					ui.WebView(a.page).Style(s.Grow(1))
					return
				}

				ui.Themed(a.postList.Theme()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					// TODO(mygo1.0 S2): placeholder signal seeded from the saved
					// percent; S2 binds the splitter's writes back to the list
					// (Watch → SavePanePercent) and mirrors model writes into it.
					ui.SplitPercent(ui.NewSignal(*a.postList.SplitPercent()), func() {
						a.postList.View()
					}, func() {
						ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
							if a.postHeader != nil {
								a.postHeader.View()
							}
							ui.WebView(a.page).Style(s.Grow(1))
						})
					}).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			}

			if a.sidebar != nil && !a.sidebar.IsCollapsed() {
				ui.Themed(a.sidebar.Theme()).Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
					// TODO(mygo1.0 S2): placeholder signal seeded from the saved
					// percent; S2 binds the splitter's writes back to the sidebar
					// (Watch → SavePanePercent) and mirrors model writes into it.
					ui.SplitPercent(ui.NewSignal(*a.sidebar.SplitPercent()), func() {
						a.sidebar.View()
					}, drawContent).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			} else {
				drawContent()
				if a.sidebar != nil {
					a.sidebar.DrawOverlay()
				}
			}
		}
		a.status.View()
	})
	a.installShortcuts()
	if a.notifications != nil {
		a.notifications.Draw()
	}
	if a.confirmations != nil {
		a.confirmations.Draw()
	}
	if a.help != nil {
		a.help.Draw()
	}
}

// installShortcuts wires cross-surface navigation and the help modal.
func (a *AppView) installShortcuts() {
	c := ui.Current()
	if c.FocusTakesText() {
		return
	}
	if a.help != nil {
		ui.Shortcut(ui.Shift, ui.KeySlash, a.help.Show)
		// An input method rebuilds Shift+/ outside text fields with the
		// character stripped: the event then carries no logical key, which
		// no intact key produces with Shift alone, so it can only be a
		// rebuilt question mark. Keyboard layouts whose letters the engine
		// cannot name (as Cyrillic) produce the same shape; this reader
		// targets CJK input methods, where the letters keep theirs.
		ui.Shortcut(ui.Shift, ui.KeyUnknown, a.help.Show)
	}
	if a.sidebar != nil {
		ui.Shortcut(0, ui.KeyH, func() { a.sidebar.SelectNeighbour(-1) })
		ui.Shortcut(0, ui.KeyL, func() { a.sidebar.SelectNeighbour(1) })
	}
	installMenuShortcuts(a.actions, a.help.Show)
}
