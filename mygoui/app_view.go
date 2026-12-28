package mygoui

import (
	"sync/atomic"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	appdialog "github.com/sdttttt/ressu/mygoui/dialog"
	apppostheader "github.com/sdttttt/ressu/mygoui/postheader"
	apppostlist "github.com/sdttttt/ressu/mygoui/postlist"
	appsidebar "github.com/sdttttt/ressu/mygoui/sidebar"
	guitheme "github.com/sdttttt/ressu/mygoui/theme"
)

// AppView places the reader page above the native status bar.
//
// It also owns the window's state bridge (see bridge.go): the snapshot store
// the model's change callback funnels into, and the two splitter signals the
// docked panes bind to. The reader page is a signal too: page_lifecycle
// drops and recreates it when the window minimizes, and a run-once view
// would otherwise never mount the recreated page. The window context is
// captured when the view first runs; StatusChanged needs it to post
// snapshot updates onto the UI thread.
type AppView struct {
	model      *app.Model
	state      *ui.Store[app.Snapshot]
	sidebarPct *ui.Signal[float32]
	listPct    *ui.Signal[float32]
	page       *ui.Signal[ui.NativeWebView]
	ctx        atomic.Pointer[ui.Context]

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
	snapshot := statusModel.Snapshot()
	return &AppView{
		model:         statusModel,
		state:         ui.NewStore(snapshot),
		sidebarPct:    ui.NewSignal(snapshot.SidebarPercent),
		listPct:       ui.NewSignal(snapshot.ListPercent),
		page:          ui.NewSignal[ui.NativeWebView](nil),
		status:        NewStatusBar(onAbout),
		notifications: notifications,
		confirmations: confirmations,
		help:          help,
		sidebar:       sidebar,
		postHeader:    postHeader,
		postList:      postList,
		actions:       actions,
	}
}

// SetPage attaches the reader page shown above the status bar. Writing the
// signal remounts the page region, which is how a recreated page returns
// after the lifecycle dropped it; callers all run on the main thread.
func (a *AppView) SetPage(page *mygo.WebView) {
	a.page.Set(page)
}

// Page returns the reader page currently attached, if any. Test doubles
// (ui.TestWebView in bridge tests) read back as nil.
func (a *AppView) Page() *mygo.WebView {
	page, _ := a.page.Peek().(*mygo.WebView)
	return page
}

// View builds the native layout around the reader page.
func (a *AppView) View() {
	c := ui.Current()
	a.ctx.Store(c)
	// The model may have changed between the view's construction (which
	// seeded the store) and this first run: catch up with a full snapshot
	// before StatusChanged takes over the funneling.
	c.Post(a.SyncSnapshot)
	if a.sidebar != nil {
		bindSplitter(a.sidebarPct, a.sidebar.SplitPercent(), a.sidebar.SavePanePercent)
	}
	if a.postList != nil {
		bindSplitter(a.listPct, a.postList.SplitPercent(), a.postList.SavePanePercent)
	}
	collapsed := a.state.Select(func(s *app.Snapshot) bool { return s.SidebarCollapsed })
	docked := func() bool { return a.sidebar != nil && !collapsed.Get() }
	// The docked pane's theme follows the snapshot's appearance through a
	// function, so a theme or text-size change relays into the sidebar
	// without remounting it (Themed re-resolves the theme on its change).
	appearance := a.state.Select(func(s *app.Snapshot) guitheme.Appearance {
		return guitheme.Appearance{Theme: s.Theme, FontSize: s.FontSize, FontFamily: s.UIFontFamily}
	})
	sidebarTheme := func() *ui.Theme {
		if a.sidebar == nil {
			return nil
		}
		ap := appearance.Get()
		return appsidebar.Theme(ap.Theme, ap.FontSize, ap.FontFamily)
	}
	// drawReaderPane mounts the reader page once it exists, and takes it
	// down again while the lifecycle holds it dropped. The Dynamic re-runs
	// when the page signal changes — a plain if in the view body would read
	// the signal once and never follow the drop and recreate — which makes
	// it the one subtree that must track the page's lifetime.
	drawReaderPane := func() {
		ui.Dynamic(func() {
			if page := a.page.Get(); page != nil {
				ui.WebView(page).Style(s.Grow(1))
			} else {
				ui.Box().Style(s.Grow(1), s.Background(s.Palette.Background))
			}
		})
	}
	drawContent := func() {
		if a.postList == nil {
			drawReaderPane()
			return
		}

		ui.Themed(a.postList.Theme()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.SplitPercent(a.listPct, func() {
				a.postList.View(a.state)
			}, func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					if a.postHeader != nil {
						a.postHeader.View(a.state)
					}
					drawReaderPane()
				})
			}).Style(s.Width(s.Fill), s.Height(s.Fill))
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		// Follows the mirrored sidebar collapse: switching the branch tears
		// the other side down and mounts it anew, which the surface views
		// are written to survive (they run once per mount, never per frame).
		ui.Show(docked, func() {
			ui.Themed(sidebarTheme).Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
				ui.SplitPercent(a.sidebarPct, func() {
					a.sidebar.View(a.state)
				}, drawContent).Style(s.Width(s.Fill), s.Height(s.Fill))
			})
		}, func() {
			drawContent()
			if a.sidebar != nil {
				a.sidebar.DrawOverlay(a.state)
			}
		})
		a.status.View(a.state)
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
