// Package sidebar renders the native subscription list and floating overlay.
package sidebar

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	appicon "github.com/sdttttt/ressu/mygoui/icon"
	guitheme "github.com/sdttttt/ressu/mygoui/theme"
	"github.com/sdttttt/ressu/mygoui/widget"
)

const (
	aggregateFeedID = 0

	// Floating sidebar geometry, in DIPs.
	hotZoneWidth  = 20
	floatingInset = 8
	floatingWidth = 300
	paneSaveDelay = 500 * time.Millisecond

	// textSize matches the webview's 13px list titles.
	textSize = 13

	// iconSlot is the side of the framework sidebar's icon square, which
	// each row's leading decoration fills.
	iconSlot = float32(16)

	// tagDotSize is the side of a tag row's color dot.
	tagDotSize = float32(10)

	// Icons are revalidated weekly, matching the webview cache.
	iconTTL = 7 * 24 * time.Hour
)

// selectionAll is the sidebar id of the aggregate view, which shows the
// posts of every subscription.
const selectionAll = "all"

// feedPrefix and tagPrefix prefix the selection ids of the feed and the tag
// rows, which the selection id scheme keeps apart.
const (
	feedPrefix = "feed-"
	tagPrefix  = "tag-"
)

// selectionID derives the sidebar's selection id from the snapshot: the
// feed and the tag view name their row, everything else is the aggregate.
func selectionID(snapshot app.Snapshot) string {
	switch {
	case snapshot.CurrentFeedID != 0:
		return "feed-" + formatFeedID(snapshot.CurrentFeedID)
	case snapshot.CurrentTagID != 0:
		return "tag-" + formatFeedID(snapshot.CurrentTagID)
	default:
		return selectionAll
	}
}

// placeholderIcon is an empty SVG occupying a sidebar item's icon square,
// which keeps the framework label clear of the row's leading decoration:
// a favicon the framework cannot draw (it only takes vectors), or a tag
// dot, drawn on top of the slot instead.
var placeholderIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"/>`))

// poseSnap lands a pose at once, for the reduce-motion preference: a timed
// animation of a millisecond instead of the Snappy spring.
var poseSnap = ui.Animation{Duration: time.Millisecond}

// nativeTextSize is MyGO's default text size before system text scaling.
var nativeTextSize = ui.LightTheme().FontSize

// Callbacks connects the native sidebar to application actions.
type Callbacks struct {
	Icon           func(context.Context, int64) (app.Icon, error)
	Select         func(int64)
	SelectTag      func(tagID int64)
	SetTab         func(tab string)
	Move           func(draggedID int64, to int)
	RefreshAll     func()
	RefreshFeed    func(int64)
	MarkAllRead    func(parent *mygo.Window, feedID int64)
	Remove         func(parent *mygo.Window, feedID int64)
	Edit           func(parent *mygo.Window, feedID int64)
	OpenAddFeed    func(parent *mygo.Window)
	OpenAddTag     func(parent *mygo.Window)
	RemoveTag      func(parent *mygo.Window, tagID int64)
	SetTagColor    func(tagID int64, color string)
	OpenSettings   func(parent *mygo.Window)
	SetCollapsed   func(collapsed bool)
	SetPanePercent func(percent float32)
}

// sidebarTab is the pane the sidebar's content area shows.
type sidebarTab int

const (
	// tabFeeds shows the subscription list.
	tabFeeds sidebarTab = iota
	// tabTags shows the tag list.
	tabTags
)

// paneOf maps the preference keyword to the sidebar pane it shows. Anything
// unknown means the subscription list, matching the preference's Normalize.
func paneOf(tab string) sidebarTab {
	if tab == app.SidebarTabTags {
		return tabTags
	}
	return tabFeeds
}

// keywordOf maps a sidebar pane back to its preference keyword.
func keywordOf(tab sidebarTab) string {
	if tab == tabTags {
		return app.SidebarTabTags
	}
	return app.SidebarTabFeeds
}

// sidebarIcon is one decoded feed icon.
type sidebarIcon struct {
	source  ui.ImageSource
	feedURL string
	fetched time.Time
	missing bool
}

// feedRow is one subscription's row data: the feed beside whether its
// favicon is on show. Carrying the icon state in the row data (and the row
// key) is what makes an icon landing — or its weekly TTL lapsing — rebuild
// just that row, as the 0.11 per-frame redraw did.
type feedRow struct {
	feed   app.Feed
	iconed bool
}

// feedRowKey identifies a feed row across rebuilds: the subscription, its
// icon state, and whether the list can be reordered (a filter narrows it,
// whose relative order does not map onto the full list).
type feedRowKey struct {
	id          int64
	iconed      bool
	reorderable bool
}

// tagRow is one tag's row data: the fields its row shows beside the unread
// count of its badge. It keeps to comparable fields so the rows memo can
// diff the pane by value.
type tagRow struct {
	id     int64
	name   string
	color  string
	unread int
}

// Sidebar renders subscriptions and their actions natively.
//
// The reactive state splits by thread: the signals and stores the views
// read live on the UI thread (Search, the floating panel's Shown, the icon
// version); panePercent stays a mirrored field under mu because the
// splitter watch writes it from bindSplitter's apply, and the model stays
// the access for handler and goroutine code, whose app.Snapshot() reads are
// lock-guarded. Views take the snapshot store as a parameter (bridge.go);
// they never read model.Snapshot() per frame, as 0.11 did.
type Sidebar struct {
	mu        sync.Mutex
	model     *app.Model
	callbacks Callbacks
	window    *mygo.Window
	ctx       atomic.Pointer[ui.Context]

	panePercent   float32
	paneSaveTimer *time.Timer

	search     *ui.Signal[string]
	searchOpen *ui.Signal[bool]

	// icons and loadingIcons are UI-thread state, guarded by mu because
	// the loader writes its results back from a Context.Post. iconVersion
	// bumps when a load lands and wakes the row memos that read it.
	icons        map[int64]sidebarIcon
	loadingIcons map[int64]bool
	iconVersion  *ui.Signal[int]

	// shown mounts the floating panel; its Enter and Exit poses slide it
	// in and out, in place of the 0.11 frame state machine.
	shown *ui.Signal[bool]
}

// New creates the native subscription sidebar.
func New(model *app.Model, callbacks Callbacks) *Sidebar {
	return &Sidebar{
		model:        model,
		callbacks:    callbacks,
		panePercent:  model.Snapshot().SidebarPercent,
		search:       ui.NewSignal(""),
		searchOpen:   ui.NewSignal(false),
		icons:        make(map[int64]sidebarIcon),
		loadingIcons: make(map[int64]bool),
		iconVersion:  ui.NewSignal(0),
		shown:        ui.NewSignal(false),
	}
}

// Attach connects the sidebar to the main window for child surfaces.
func (s *Sidebar) Attach(window *mygo.Window) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.window = window
}

// Theme returns the theme sized the way the sidebar shows it: the
// webview's 13px list titles against MyGO's default text size.
func (s *Sidebar) Theme() *ui.Theme {
	snapshot := s.model.Snapshot()
	return Theme(snapshot.Theme, snapshot.FontSize, snapshot.UIFontFamily)
}

// Theme sizes the native sidebar text like the webview's list titles.
func Theme(appearance, fontSize, uiFontFamily string) *ui.Theme {
	theme := guitheme.New(guitheme.Appearance{Theme: appearance, FontSize: fontSize, FontFamily: uiFontFamily})
	if nativeTextSize > 0 {
		theme.FontSize *= textSize / nativeTextSize
	}
	return theme
}

// SyncLayout copies the mirrored sidebar layout into the splitter. The
// percent field is the bridge's mirror — bindSplitter compares against it
// so a model-driven change cannot loop back as a preference save — and the
// docked pane itself reads the sidebarPct signal, so nothing else needs
// invalidating here.
func (s *Sidebar) SyncLayout() {
	snapshot := s.model.Snapshot()
	s.mu.Lock()
	s.panePercent = snapshot.SidebarPercent
	s.mu.Unlock()
}

// SplitPercent exposes the docked sidebar's splitter position.
func (s *Sidebar) SplitPercent() *float32 {
	return &s.panePercent
}

// SavePanePercent schedules a pane-width preference update after dragging.
// The docked pane follows the splitter signal itself, so a settled drag
// needs no invalidation — the 0.11 code asked for one here.
func (s *Sidebar) SavePanePercent() {
	s.mu.Lock()
	percent := s.panePercent
	if s.paneSaveTimer != nil {
		s.paneSaveTimer.Stop()
	}
	callbacks := s.callbacks
	s.paneSaveTimer = time.AfterFunc(paneSaveDelay, func() {
		s.mu.Lock()
		s.paneSaveTimer = nil
		s.mu.Unlock()
		callbacks.SetPanePercent(percent)
	})
	s.mu.Unlock()
}

// SelectNeighbour selects the next or previous subscription without wrapping.
// In the tags pane it moves across the tag rows instead.
func (s *Sidebar) SelectNeighbour(delta int) {
	snapshot := s.model.Snapshot()
	if paneOf(snapshot.SidebarTab) == tabTags {
		s.selectNeighbourTag(delta, snapshot)
		return
	}
	if len(snapshot.Feeds) == 0 {
		return
	}

	index := slices.IndexFunc(snapshot.Feeds, func(feed app.Feed) bool {
		return feed.ID == snapshot.CurrentFeedID
	})
	if index == -1 {
		if delta < 0 {
			index = len(snapshot.Feeds) - 1
		} else {
			index = 0
		}
	} else {
		index = min(max(index+delta, 0), len(snapshot.Feeds)-1)
	}

	feedID := snapshot.Feeds[index].ID
	s.runAsync(func() { s.callbacks.Select(feedID) })
}

// selectNeighbourTag moves the tag selection within the filtered tag rows.
// The all-posts row is reached only by clicking it, mirroring how the feeds
// pane reaches its aggregate view.
func (s *Sidebar) selectNeighbourTag(delta int, snapshot app.Snapshot) {
	tags := visibleSidebarTags(snapshot.Tags, s.search.Get())
	if len(tags) == 0 {
		return
	}

	index := slices.IndexFunc(tags, func(tag app.Tag) bool {
		return tag.ID == snapshot.CurrentTagID
	})
	if index == -1 {
		if delta < 0 {
			index = len(tags) - 1
		} else {
			index = 0
		}
	} else {
		index = min(max(index+delta, 0), len(tags)-1)
	}

	tagID := tags[index].ID
	if tagID == snapshot.CurrentTagID {
		return
	}
	s.runAsync(func() { s.callbacks.SelectTag(tagID) })
}

// View builds the docked sidebar content.
func (s *Sidebar) View(st *ui.Store[app.Snapshot]) {
	s.ctx.Store(ui.Current())
	appearance := st.Select(func(snap *app.Snapshot) guitheme.Appearance {
		return guitheme.Appearance{Theme: snap.Theme, FontSize: snap.FontSize, FontFamily: snap.UIFontFamily}
	})
	theme := func() *ui.Theme {
		a := appearance.Get()
		return Theme(a.Theme, a.FontSize, a.FontFamily)
	}
	tab := st.Select(func(snap *app.Snapshot) sidebarTab { return paneOf(snap.SidebarTab) })

	ui.Themed(theme).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill),
			style.Background(func() style.Color { return theme().Background }), style.Gap(8), style.Padding(10, 10)).Children(func() {
			s.drawHeader(st, theme, tab)
			ui.Show(func() bool { return tab.Get() == tabTags }, func() {
				s.drawTags(st, theme)
			}, func() {
				s.drawFeeds(st, theme)
			})
		})
	})
}

// DrawOverlay draws the collapsed sidebar's hover zone and floating panel.
// The 0.11 overlay ran a hand-rolled frame state machine (showing,
// visible, hiding, with next-frame requests); here the panel mounts from
// the shown signal and its Enter and Exit poses slide it in and out, so
// both are writes to one signal.
func (s *Sidebar) DrawOverlay(st *ui.Store[app.Snapshot]) {
	c := ui.Current()
	s.ctx.Store(c)
	appearance := st.Select(func(snap *app.Snapshot) guitheme.Appearance {
		return guitheme.Appearance{Theme: snap.Theme, FontSize: snap.FontSize, FontFamily: snap.UIFontFamily}
	})
	theme := func() *ui.Theme {
		a := appearance.Get()
		return Theme(a.Theme, a.FontSize, a.FontFamily)
	}
	fontSize := st.Select(func(snap *app.Snapshot) string { return snap.FontSize })
	bottomInset := func() float32 { return guitheme.StatusBarHeight(fontSize.Get()) }

	hot := ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0),
		style.Bottom(bottomInset), style.Width(hotZoneWidth), style.Background(style.Transparent))
	hotIn := ui.NewSignal(false)
	hot.OnHover(func(in bool) {
		hotIn.Set(in)
		s.beginShow(in)
	})
	panelIn := ui.NewSignal(false)

	ui.Show(func() bool { return s.shown.Get() }, func() {
		anim := ui.Snappy
		// Either the user's reduce-motion preference or the desktop's
		// asks for the pose to land at once. Read once per mount on
		// purpose — the preference rarely changes, and the next mount
		// picks it up — so Untrack keeps the reads out of the Show's
		// body, where a window value's read is a violation.
		if st.Peek().ReduceMotion || ui.Untrack(func() bool { return c.Preferences().ReduceMotion }) {
			anim = poseSnap
		}
		panel := ui.Column().Key("floating-sidebar").
			Style(style.Position(style.Absolute), style.Top(floatingInset),
				style.Bottom(func() float32 { return bottomInset() + floatingInset }),
				style.Left(floatingInset), style.Width(floatingWidth), style.Radius(12),
				style.Background(func() style.Color { return theme().Background }),
				style.BorderWidth(1),
				style.BorderColor(func() style.Color { return theme().Border }),
				style.Overflow(style.Clip),
				style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: style.RGBA(0, 0, 0, 0.18)}),
				// Off-screen Enter and Exit poses: the panel slides in when
				// the shown signal mounts it and slides out when the watch
				// below unmounts it. A leaving element takes no input, as
				// the 0.11 hiding state's IgnoreInput did.
				style.Enter(style.Pose(style.Transform{XPercent: -104})),
				style.Exit(style.Pose(style.Transform{XPercent: -104})),
				ui.Animate(&ui.Transition{Animation: anim, Pose: true}),
			).
			Children(func() {
				s.View(st)
			})
		panel.OnHover(func(in bool) { panelIn.Set(in) })
	})

	// The panel showing with both hover zones cold: slide it away.
	ui.Watch(func() struct{} {
		s.shown.Get()
		hotIn.Get()
		panelIn.Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		if s.shown.Peek() && !hotIn.Peek() && !panelIn.Peek() {
			s.shown.Set(false)
		}
	})
}

// beginShow mounts the floating panel when the pointer enters the hot
// zone. Hovering back while the Exit pose plays remounts the panel, which
// the 0.11 state machine never did once it had begun to hide — a fast
// return now wins, as it does in every other surface.
func (s *Sidebar) beginShow(hovered bool) {
	if hovered && !s.shown.Peek() {
		s.shown.Set(true)
	}
}

func (s *Sidebar) drawHeader(st *ui.Store[app.Snapshot], theme func() *ui.Theme, tab *ui.Memo[sidebarTab]) {
	collapsed := st.Select(func(snap *app.Snapshot) bool { return snap.SidebarCollapsed })
	refreshing := st.Select(func(snap *app.Snapshot) bool {
		return snap.Task != nil && snap.Task.Key == app.SyncTaskKey
	})

	ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
		ui.Row().Style(style.Grow(1), style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Show(func() bool { return collapsed.Get() }, func() {
				s.iconButton(theme, appicon.ChevronRight, "恢复三栏布局", func() {
					s.runAsync(func() { s.callbacks.SetCollapsed(false) })
				})
			}, func() {
				s.iconButton(theme, appicon.ChevronLeft, "浮动显示订阅源", func() {
					s.runAsync(func() { s.callbacks.SetCollapsed(true) })
				})
			})

			// The search popover is shared by both panes; the anchor
			// follows the tab the same way the pane does.
			ui.Show(func() bool { return tab.Get() == tabTags }, func() {
				search := s.iconButton(theme, appicon.Search, "搜索标签", func() {
					s.searchOpen.Set(!s.searchOpen.Peek())
				})
				ui.Popover(search, s.searchOpen, func(_ ui.Element) {
					ui.TextInput(s.search).Placeholder("按名称或地址过滤").Style(style.Height(32), style.Width(256))
				})
				s.iconButton(theme, appicon.Plus, "创建标签", func() {
					s.runAsync(func() { s.callbacks.OpenAddTag(s.window) })
				})
			}, func() {
				search := s.iconButton(theme, appicon.Search, "搜索订阅源", func() {
					s.searchOpen.Set(!s.searchOpen.Peek())
				})
				ui.Popover(search, s.searchOpen, func(_ ui.Element) {
					ui.TextInput(s.search).Placeholder("按名称或地址过滤").Style(style.Height(32), style.Width(256))
				})
				s.iconButton(theme, appicon.Plus, "添加订阅源", func() {
					s.runAsync(func() { s.callbacks.OpenAddFeed(s.window) })
				})
			})

			refresh := s.iconButton(theme, appicon.Refresh, "刷新全部", func() {
				s.runAsync(s.callbacks.RefreshAll)
			})
			refresh.Disabled(func() bool { return refreshing.Get() })
			s.iconButton(theme, appicon.Settings, "设置", func() {
				s.runAsync(func() { s.callbacks.OpenSettings(s.window) })
			})
		})
	})
	s.drawTabSwitcher(st)
}

// drawTabSwitcher draws the control that switches the sidebar between the
// subscription list and the tag list. It is the framework's Segmented, the
// same control the settings window uses, so its track, hover, and selected
// looks follow the theme exactly. The segments flip at once: the former
// sliding thumb is gone, a trade the style consistency buys. The watch
// mirrors the model's tab into the segment signal — the == compare of
// NewSignal keeps the echo of the preference save from waking anything.
func (s *Sidebar) drawTabSwitcher(st *ui.Store[app.Snapshot]) {
	tab := st.Select(func(snap *app.Snapshot) int { return int(paneOf(snap.SidebarTab)) })
	selected := ui.NewSignal(tab.Peek())
	ui.Watch(tab.Get, func(v, _ int) {
		selected.Set(v)
	})
	ui.Segmented(selected, "订阅源", "标签").
		FillEqually().
		Label("侧栏视图").
		OnChange(func() {
			desired := sidebarTab(selected.Peek())
			// The mirror updates at once so the pane follows the click; the
			// preference save catches up through the prefs.changed broadcast.
			s.model.SetSidebarTab(keywordOf(desired))
			s.setSearch("")
			s.runAsync(func() { s.callbacks.SetTab(keywordOf(desired)) })
		})
}

func (s *Sidebar) iconButton(
	theme func() *ui.Theme,
	icon *ui.SVG,
	label string,
	action func(),
) ui.Element {
	return widget.IconButton(widget.ThemeIconButtonColors(theme()), widget.IconButtonOptions{
		Icon:     icon,
		Label:    label,
		Size:     28,
		IconSize: 16,
		Radius:   6,
		Enabled:  true,
		Action:   action,
	})
}

// drawFeeds builds the subscription pane: the rows of every visible feed,
// each with its icon, title, error dot and unread badge, plus the drop
// zones that reorder the list while no filter narrows it.
func (s *Sidebar) drawFeeds(st *ui.Store[app.Snapshot], theme func() *ui.Theme) {
	rows := st.SelectFunc(func(snap *app.Snapshot) []feedRow {
		// An icon load landing bumps iconVersion: reading it here is what
		// wakes this memo to rebuild the rows the icon state moved.
		s.iconVersion.Get()
		filter := s.search.Get()
		var out []feedRow
		for _, feed := range visibleSidebarFeeds(snap.Feeds, filter) {
			icon, ok := s.cachedIcon(feed)
			out = append(out, feedRow{feed: feed, iconed: ok && !icon.missing})
		}
		return out
	}, slices.Equal)
	hasFeeds := st.Select(func(snap *app.Snapshot) bool { return len(snap.Feeds) == 0 })

	ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
		ui.Show(func() bool { return hasFeeds.Get() }, func() {
			ui.Text("还没有订阅源").Style(style.TextColor(func() style.Color { return theme().TextMuted }))
			ui.Text("点击上方的 + 添加一个 RSS、Atom 或 JSON Feed 地址。").Style(style.TextColor(func() style.Color { return theme().TextMuted }))
		}, func() {
			ui.Text("没有匹配的订阅源").Style(style.TextColor(func() style.Color { return theme().TextMuted }))
		})
	}, func() {
		selection := s.bindSelection(st)
		// The sidebar's OnChange carries the choices the framework writes:
		// keyboard moves and assistive technology (a feed row's click is
		// handled by the row itself, which replaces the framework's
		// handler). The framework only writes an id it does not hold, so
		// every change here is a move the model has not made yet.
		sidebar := ui.Sidebar(selection, func() {
			ui.For(rows, func(r feedRow) feedRowKey {
				return feedRowKey{id: r.feed.ID, iconed: r.iconed, reorderable: reorderingFeeds(s.search.Get())}
			}, func(r feedRow) {
				s.sidebarFeedRow(st, theme, selection, r)
			})
		}).Style(style.Background(func() style.Color { return theme().Background }), style.Grow(1)) // framework sidebar paints t.Surface; match the window background
		sidebar.OnChange(func() { s.forwardSelection(selection.Peek()) })
	})
}

// drawTags draws the tag pane: the all-posts row, then every tag in creation
// order, each with its color dot, name and unread badge. Clicking a row
// switches the reader to that tag's view; clicking a chosen tag row keeps
// the view, since unselecting a tag happens through its deletion or the
// all-posts row. With no tag at all the pane collapses to the empty-state
// hint alone — no all-posts row, since there is nothing to switch back to.
// A filter that merely hides every tag keeps the all-posts row.
func (s *Sidebar) drawTags(st *ui.Store[app.Snapshot], theme func() *ui.Theme) {
	tags := st.SelectFunc(func(snap *app.Snapshot) []tagRow {
		var out []tagRow
		for _, tag := range visibleSidebarTags(snap.Tags, s.search.Get()) {
			out = append(out, tagRow{id: tag.ID, name: tag.Name, color: tag.Color, unread: snap.TagUnreads[tag.ID]})
		}
		return out
	}, slices.Equal)
	hasTags := st.Select(func(snap *app.Snapshot) bool { return len(snap.Tags) == 0 })

	ui.Show(func() bool { return hasTags.Get() }, func() {
		ui.Text("还没有标签").Style(style.TextColor(func() style.Color { return theme().TextMuted }))
		ui.Text("选中文章文字或点击上方的 + 创建一个标签。").Style(style.TextColor(func() style.Color { return theme().TextMuted }))
	}, func() {
		selection := s.bindSelection(st)
		unread := st.Select(func(snap *app.Snapshot) int { return snap.Unread })
		sidebar := ui.Sidebar(selection, func() {
			s.sidebarAllPostsRow(unread)
			ui.For(tags, func(r tagRow) int64 { return r.id }, func(r tagRow) {
				s.sidebarTagRow(theme, r)
			})
		}).Style(style.Background(func() style.Color { return theme().Background }), style.Grow(1)) // framework sidebar paints t.Surface; match the window background
		sidebar.OnChange(func() { s.forwardSelection(selection.Peek()) })
		// A filter that hides every tag keeps the all-posts row, beside a
		// hint that the filter matched nothing.
		ui.Show(func() bool { return len(tags.Get()) == 0 }, func() {
			ui.Text("没有匹配的标签").Style(style.TextColor(func() style.Color { return theme().TextMuted }))
		})
	})
}

// bindSelection starts the sidebar's selection state: a signal seeded from
// the snapshot's choice and mirrored back from it — clicks and key moves
// write it (and their OnChange forwards the choice to the application),
// while a selection the model made on its own arrives through the watch,
// whose write the framework's == compare keeps from echoing.
func (s *Sidebar) bindSelection(st *ui.Store[app.Snapshot]) *ui.Signal[string] {
	modelSelection := st.Select(func(snap *app.Snapshot) string { return selectionID(*snap) })
	selection := ui.NewSignal(modelSelection.Peek())
	ui.Watch(modelSelection.Get, func(v, _ string) {
		selection.Set(v)
	})
	return selection
}

// forwardSelection hands a choice made in the sidebar (a click the
// framework wrote, a keyboard move, or a re-click of the chosen feed row)
// to the application; the next snapshot follows, and the selection watch
// lands the model's answer back into the signal.
func (s *Sidebar) forwardSelection(choice string) {
	switch {
	case choice == selectionAll:
		s.runAsync(func() { s.callbacks.SelectTag(aggregateFeedID) })
	case strings.HasPrefix(choice, feedPrefix):
		if id, err := strconv.ParseInt(strings.TrimPrefix(choice, feedPrefix), 10, 64); err == nil {
			s.runAsync(func() { s.callbacks.Select(id) })
		}
	case strings.HasPrefix(choice, tagPrefix):
		if id, err := strconv.ParseInt(strings.TrimPrefix(choice, tagPrefix), 10, 64); err == nil {
			s.runAsync(func() { s.callbacks.SelectTag(id) })
		}
	}
}

// sidebarAllPostsRow builds the all-posts row that switches back to the
// aggregate view. Its badge follows the total unread count.
func (s *Sidebar) sidebarAllPostsRow(unread *ui.Memo[int]) {
	item := ui.SidebarItem(selectionAll, appicon.File, "全部文章")
	item.Children(func() {
		ui.Show(func() bool { return unread.Get() > 0 }, func() {
			ui.Box().Style(style.PaddingStart(8)).Children(func() {
				ui.Badge(func() string { return unreadText(unread.Get()) })
			})
		})
	})
}

// sidebarTagRow builds one tag row with its color dot, name and unread
// badge. The framework's own click handler stays on the item: a re-click
// of the chosen tag writes nothing, which keeps its view, as before.
func (s *Sidebar) sidebarTagRow(theme func() *ui.Theme, r tagRow) {
	item := ui.SidebarItem(tagPrefix+formatFeedID(r.id), placeholderIcon, r.name)
	item.Children(func() {
		s.drawTagDot(theme, r.color)
		if r.unread > 0 {
			ui.Box().Style(style.PaddingStart(8)).Children(func() {
				ui.Badge(unreadText(r.unread))
			})
		}
	})
	item.ContextMenu(func(menu *ui.Menu) {
		menu.Submenu("颜色", func(m *ui.Menu) {
			for _, keyword := range app.TagPalette {
				label := guitheme.TagColorLabels[keyword]
				if label == "" {
					label = keyword
				}
				if keyword == r.color {
					label = "● " + label
				}
				m.Item(label).OnClick(func() {
					color := keyword
					s.runAsync(func() { s.callbacks.SetTagColor(r.id, color) })
				})
			}
		})
		menu.Item("删除标签").OnClick(func() {
			s.removeTag(r.id)
		})
	})
}

// removeTag asks the application to confirm deleting the tag.
func (s *Sidebar) removeTag(tagID int64) {
	s.mu.Lock()
	window := s.window
	callbacks := s.callbacks
	s.mu.Unlock()
	s.runAsync(func() { callbacks.RemoveTag(window, tagID) })
}

// sidebarFeedRow builds one subscription row: its favicon or fallback
// icon, title, error dot and unread badge, with the drag handle and drop
// zones that reorder the list while no filter narrows it. The row's own
// click handler replaces the framework's (the last OnClick wins) so a
// re-click of the chosen feed row can return the reader to the aggregate
// view: the framework swallows a click on the chosen id, but the row's
// own click still lands here.
func (s *Sidebar) sidebarFeedRow(
	st *ui.Store[app.Snapshot],
	theme func() *ui.Theme,
	selection *ui.Signal[string],
	r feedRow,
) {
	feed := r.feed
	id := feedPrefix + formatFeedID(feed.ID)
	icon := appicon.RSS
	if r.iconed {
		icon = placeholderIcon
	}
	item := ui.SidebarItem(id, icon, feed.Title)
	// Peek reads the filter once on purpose: the row is keyed on
	// reorderable (see the For above), so a filter flip rebuilds it and
	// this read is fresh per build.
	reorderable := reorderingFeeds(s.search.Peek())
	if reorderable {
		item = item.Drag(feed.ID)
	}
	item.Children(func() {
		s.drawDropZones(st, theme, feed, reorderable)
		s.drawFeedIconOverlay(theme, feed, r.iconed)
		if feed.LastError != "" {
			ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4),
				style.Background(func() style.Color { return theme().Danger })).
				Description(feed.LastError)
		}
		if feed.Unread > 0 {
			ui.Box().Style(style.PaddingStart(8)).Children(func() {
				ui.Badge(unreadText(feed.Unread))
			})
		}
	})
	item.ContextMenu(func(menu *ui.Menu) {
		menu.Item("打开").OnClick(func() {
			s.runAsync(func() { s.callbacks.Select(feed.ID) })
		})
		menu.Item("编辑").OnClick(func() {
			s.editFeed(feed.ID)
		})
		menu.Item("刷新").OnClick(func() {
			s.runAsync(func() { s.callbacks.RefreshFeed(feed.ID) })
		})
		menu.Item("标记全部已读").OnClick(func() {
			s.markAllRead(feed.ID)
		})
		menu.Item("取消订阅").OnClick(func() {
			s.removeFeed(feed.ID)
		})
	})
	item.OnClick(func() {
		if selection.Peek() == id {
			s.runAsync(func() { s.callbacks.Select(aggregateFeedID) })
			return
		}
		selection.Set(id)
		s.forwardSelection(id)
	})
}

// drawDropZones lays two transparent drop targets over a subscription row:
// dragging onto its top half inserts before the row, onto its bottom half
// after it. While a drag hovers, the matching edge shows an insertion line.
func (s *Sidebar) drawDropZones(st *ui.Store[app.Snapshot], theme func() *ui.Theme, feed app.Feed, reorderable bool) {
	if !reorderable {
		return
	}
	s.drawDropZone(st, theme, feed, true)
	s.drawDropZone(st, theme, feed, false)
}

func (s *Sidebar) drawDropZone(st *ui.Store[app.Snapshot], theme func() *ui.Theme, feed app.Feed, before bool) {
	label := "移动到「" + feed.Title + "」之后"
	if before {
		label = "移动到「" + feed.Title + "」之前"
	}
	zone := ui.Box().
		Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Height(iconSlot)).
		Label(label)
	if before {
		zone = zone.Style(style.Top(0))
	} else {
		zone = zone.Style(style.Top(iconSlot))
	}
	over := ui.NewSignal(false)
	zone.OnDragOver(func(_ int64, hovering bool) {
		over.Set(hovering)
	})
	zone.Children(func() {
		ui.Show(func() bool { return over.Get() }, func() {
			attrs := []style.Attr{
				style.Position(style.Absolute), style.Left(6), style.Right(6),
				style.Height(2), style.Radius(1),
				style.Background(func() style.Color { return theme().Accent }),
			}
			if before {
				attrs = append(attrs, style.Top(0))
			} else {
				attrs = append(attrs, style.Bottom(0))
			}
			ui.Box().Style(attrs...)
		})
	})
	zone.OnDrop(func(dragged int64, _ ui.Point) {
		if dragged == feed.ID {
			return
		}
		if index, valid := dropIndex(st.Peek().Feeds, dragged, feed.ID, before); valid {
			s.runAsync(func() { s.callbacks.Move(dragged, index) })
		}
	})
}

// dropIndex maps a drop of draggedID onto the targetID row to the index the
// dragged subscription takes in the resulting list, accounting for the
// removal of its own row when the target sits below it.
func dropIndex(feeds []app.Feed, draggedID, targetID int64, before bool) (int, bool) {
	from := slices.IndexFunc(feeds, func(f app.Feed) bool { return f.ID == draggedID })
	to := slices.IndexFunc(feeds, func(f app.Feed) bool { return f.ID == targetID })
	if from < 0 || to < 0 {
		return 0, false
	}
	index := to
	if !before {
		index = to + 1
	}
	if from < index {
		index--
	}
	return index, true
}

// drawFeedIconOverlay draws the decoded favicon over the row's icon slot,
// which the framework can only fill with a vector icon. The row only
// mounts this when its icon is ready (the row key carries the state) and
// the empty placeholder passed as the item's icon holds the slot open;
// this overlay draws the image on top of it.
func (s *Sidebar) drawFeedIconOverlay(theme func() *ui.Theme, feed app.Feed, iconed bool) {
	if !iconed {
		// The fallback RSS glyph is the item's icon until the load lands;
		// ask for the icon so the landing can rebuild the row.
		s.loadIcon(feed)
		return
	}
	icon, ok := s.cachedIcon(feed)
	if !ok {
		return
	}
	ui.Box().Style(style.Position(style.Absolute), style.Left(func() float32 { return theme().Space(2) }),
		style.Top(0), style.Bottom(0), style.Width(iconSlot), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Image(func() ui.ImageSource { return icon.source }).Style(style.Width(16), style.Height(16))
	})
}

// drawTagDot draws a tag row's color dot over its icon slot.
func (s *Sidebar) drawTagDot(theme func() *ui.Theme, color string) {
	swatch, known := guitheme.TagSwatch(color)
	dot := func() style.Color {
		if !known {
			// An unknown palette keyword draws in the muted text color,
			// as the 0.11 dot did.
			return theme().TextMuted
		}
		return swatch
	}
	ui.Box().Style(style.Position(style.Absolute), style.Left(func() float32 { return theme().Space(2) }),
		style.Top(0), style.Bottom(0), style.Width(iconSlot), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Box().Style(style.Width(tagDotSize), style.Height(tagDotSize), style.Radius(tagDotSize/2), style.Background(dot))
	})
}

// iconMaxSide caps the decoded side of a feed icon. The sidebar draws it
// in a 16 DIP square, so 64 leaves retina room; feeds sometimes serve
// their full-size logo as the "favicon", and an uncapped decode of one
// costs megabytes that outlive the row by days (iconTTL).
const iconMaxSide = 64

// decodeIcon decodes a feed icon to a bitmap no longer on either side
// than iconMaxSide. Icons without pixel data to shrink (SVG) fall back
// to DecodeImage.
func decodeIcon(data []byte) (ui.ImageSource, error) {
	bitmap, err := ui.DecodeBitmapScaled(data, iconMaxSide)
	if err == nil {
		return bitmap, nil
	}
	return ui.DecodeImage(data)
}

// loadIcon starts the async load of a subscription's favicon. The result
// lands on the UI thread through the window context's Post — the 0.11
// loader invalidated the window from the goroutine — and the iconVersion
// bump wakes the row memos, whose row key carries the icon state.
func (s *Sidebar) loadIcon(feed app.Feed) {
	s.mu.Lock()
	if s.loadingIcons[feed.ID] {
		s.mu.Unlock()
		return
	}
	s.loadingIcons[feed.ID] = true
	ctx := s.ctx.Load()
	callbacks := s.callbacks
	s.mu.Unlock()
	if ctx == nil {
		// No window context to land the result on; the row asks again on
		// its next rebuild, so drop the attempt without latching the
		// loading flag.
		s.mu.Lock()
		delete(s.loadingIcons, feed.ID)
		s.mu.Unlock()
		return
	}

	go func() {
		icon, err := callbacks.Icon(context.Background(), feed.ID)
		decoded := sidebarIcon{feedURL: feed.IconURL, missing: err != nil || len(icon.Data) == 0}
		if err == nil && len(icon.Data) > 0 {
			if source, decodeErr := decodeIcon(icon.Data); decodeErr == nil {
				decoded = sidebarIcon{source: source, feedURL: feed.IconURL, fetched: time.Now()}
			}
		}
		ctx.Post(func() {
			s.mu.Lock()
			// A feed removed mid-flight deleted its loading flag; its
			// icon is not wanted any more, so the landing discards itself
			// instead of writing the entry back.
			if s.loadingIcons[feed.ID] {
				s.icons[feed.ID] = decoded
				delete(s.loadingIcons, feed.ID)
			}
			s.mu.Unlock()
			s.iconVersion.Set(s.iconVersion.Peek() + 1)
		})
	}()
}

func (s *Sidebar) cachedIcon(feed app.Feed) (sidebarIcon, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	icon, ok := s.icons[feed.ID]
	if !ok || icon.feedURL != feed.IconURL {
		return sidebarIcon{}, false
	}
	if icon.missing {
		return icon, true
	}
	return icon, time.Since(icon.fetched) < iconTTL
}

func (s *Sidebar) removeFeed(feedID int64) {
	s.mu.Lock()
	window := s.window
	callbacks := s.callbacks
	// A removed feed's icon is not wanted any more: drop its entry and
	// any in-flight load, whose landing then discards itself.
	delete(s.icons, feedID)
	delete(s.loadingIcons, feedID)
	s.mu.Unlock()
	s.runAsync(func() { callbacks.Remove(window, feedID) })
}

// markAllRead asks the application to confirm marking every unread post of
// feedID read.
func (s *Sidebar) markAllRead(feedID int64) {
	s.mu.Lock()
	window := s.window
	callbacks := s.callbacks
	s.mu.Unlock()
	s.runAsync(func() { callbacks.MarkAllRead(window, feedID) })
}

// editFeed asks the application to open the subscription editor for feedID.
func (s *Sidebar) editFeed(feedID int64) {
	s.mu.Lock()
	window := s.window
	callbacks := s.callbacks
	s.mu.Unlock()
	s.runAsync(func() { callbacks.Edit(window, feedID) })
}

// setSearch resets the shared filter when the pane changes, so a feeds
// filter never silently narrows the tag list or the other way around.
func (s *Sidebar) setSearch(value string) {
	s.search.Set(value)
}

func (s *Sidebar) runAsync(operation func()) {
	if operation == nil {
		return
	}
	go operation()
}

func visibleSidebarFeeds(feeds []app.Feed, filter string) []app.Feed {
	needle := strings.ToLower(strings.TrimSpace(filter))
	if needle == "" {
		return feeds
	}
	return slices.Clone(slices.DeleteFunc(feeds, func(feed app.Feed) bool {
		return !strings.Contains(strings.ToLower(feed.Title), needle) &&
			!strings.Contains(strings.ToLower(feed.URL), needle)
	}))
}

// visibleSidebarTags filters the tag rows by name, in creation order.
func visibleSidebarTags(tags []app.Tag, filter string) []app.Tag {
	needle := strings.ToLower(strings.TrimSpace(filter))
	if needle == "" {
		return tags
	}
	return slices.Clone(slices.DeleteFunc(tags, func(tag app.Tag) bool {
		return !strings.Contains(strings.ToLower(tag.Name), needle)
	}))
}

// reorderingFeeds reports whether the subscription list can be reordered:
// a search filter shows a subset of the rows, whose relative order does not
// map onto the full list.
func reorderingFeeds(filter string) bool {
	return strings.TrimSpace(filter) == ""
}

func unreadText(unread int) string {
	if unread > 99 {
		return "99+"
	}
	return formatInt(unread)
}

func formatFeedID(id int64) string {
	return strconv.FormatInt(id, 10)
}

func formatInt(value int) string {
	return strconv.Itoa(value)
}
