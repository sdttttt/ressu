// Package sidebar renders the native subscription list and floating overlay.
package sidebar

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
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
	hideDelay     = 200 * time.Millisecond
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

// sidebarOverlay tracks the floating sidebar's slide state.
type sidebarOverlay int

const (
	sidebarHidden sidebarOverlay = iota
	sidebarShowing
	sidebarVisible
	sidebarHiding
)

// Sidebar renders subscriptions and their actions natively.
type Sidebar struct {
	mu         sync.Mutex
	model      *app.Model
	callbacks  Callbacks
	invalidate func()
	window     *mygo.Window

	panePercent   float32
	paneSaveTimer *time.Timer

	search       string
	searchOpen   bool
	icons        map[int64]sidebarIcon
	loadingIcons map[int64]bool

	collapsed bool
	overlay   sidebarOverlay
	entered   bool
	hideTimer *time.Timer
}

// New creates the native subscription sidebar.
func New(model *app.Model, callbacks Callbacks) *Sidebar {
	snapshot := model.Snapshot()
	return &Sidebar{
		model:        model,
		callbacks:    callbacks,
		panePercent:  snapshot.SidebarPercent,
		icons:        make(map[int64]sidebarIcon),
		loadingIcons: make(map[int64]bool),
		collapsed:    snapshot.SidebarCollapsed,
	}
}

// Attach connects the sidebar to the main window for child surfaces.
func (s *Sidebar) Attach(window *mygo.Window) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.window = window
}

// SetInvalidate installs the callback used after asynchronous updates.
func (s *Sidebar) SetInvalidate(invalidate func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidate = invalidate
}

// Theme returns the theme used by the sidebar and its splitter.
func (s *Sidebar) Theme(c *ui.Context) *ui.Theme {
	snapshot := s.model.Snapshot()
	return Theme(c, snapshot.Theme, snapshot.FontSize, snapshot.UIFontFamily)
}

// Theme sizes the native sidebar text like the webview's list titles.
func Theme(c *ui.Context, appearance, fontSize, uiFontFamily string) *ui.Theme {
	theme := guitheme.New(c, guitheme.Appearance{Theme: appearance, FontSize: fontSize, FontFamily: uiFontFamily})
	if nativeTextSize > 0 {
		theme.FontSize *= textSize / nativeTextSize
	}
	return theme
}

// SyncLayout copies the mirrored sidebar layout into the splitter.
func (s *Sidebar) SyncLayout() {
	snapshot := s.model.Snapshot()
	s.mu.Lock()
	s.panePercent = snapshot.SidebarPercent
	s.collapsed = snapshot.SidebarCollapsed
	invalidate := s.invalidate
	s.mu.Unlock()
	if invalidate != nil {
		invalidate()
	}
}

// SplitPercent exposes the docked sidebar's splitter position.
func (s *Sidebar) SplitPercent() *float32 {
	return &s.panePercent
}

// IsCollapsed reports whether the reader currently uses the floating sidebar.
func (s *Sidebar) IsCollapsed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.collapsed
}

// SavePanePercent schedules a pane-width preference update after dragging.
func (s *Sidebar) SavePanePercent() {
	s.mu.Lock()
	percent := s.panePercent
	if s.paneSaveTimer != nil {
		s.paneSaveTimer.Stop()
	}
	callbacks := s.callbacks
	invalidate := s.invalidate
	s.paneSaveTimer = time.AfterFunc(paneSaveDelay, func() {
		s.mu.Lock()
		s.paneSaveTimer = nil
		s.mu.Unlock()
		callbacks.SetPanePercent(percent)
	})
	s.mu.Unlock()
	if invalidate != nil {
		invalidate()
	}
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
	tags := visibleSidebarTags(snapshot.Tags, s.search)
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
func (s *Sidebar) View(c *ui.Context) {
	snapshot := s.model.Snapshot()
	theme := Theme(c, snapshot.Theme, snapshot.FontSize, snapshot.UIFontFamily)
	ui.Themed(c, theme).Fill().Children(func() {
		ui.Column(c).Fill().Background(theme.Background).Gap(8).Padding(10, 10).Children(func() {
			s.drawHeader(c, theme, snapshot)
			if paneOf(snapshot.SidebarTab) == tabTags {
				s.drawTags(c, theme, snapshot)
			} else {
				s.drawFeeds(c, theme, snapshot)
			}
		})
	})
}

// DrawOverlay draws the collapsed sidebar's hover zone and floating panel.
func (s *Sidebar) DrawOverlay(c *ui.Context) {
	snapshot := s.model.Snapshot()
	theme := Theme(c, snapshot.Theme, snapshot.FontSize, snapshot.UIFontFamily)

	hot := ui.Box(c).Absolute().Top(0).Left(0).
		Bottom(guitheme.StatusBarHeight(snapshot.FontSize)).
		Width(hotZoneWidth).Background(ui.Transparent)
	hotHovered := hot.Hovered()
	s.beginShow(hotHovered)

	if s.overlayState() == sidebarHidden {
		return
	}

	panel := ui.Column(c).Key("floating-sidebar").
		Absolute().
		Top(floatingInset).
		Bottom(guitheme.StatusBarHeight(snapshot.FontSize)+floatingInset).
		Left(floatingInset).
		Width(floatingWidth).
		Radius(12).
		Background(theme.Background).
		Border(1, theme.Border).
		Clip().
		Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.18)).
		Children(func() {
			s.View(c)
		})
	panelHovered := panel.Hovered()
	panel.IgnoreInput(s.overlayState() == sidebarHiding)

	nextFrame := false
	pose := ui.Pose{}
	switch s.overlayState() {
	case sidebarShowing:
		if !s.entered {
			pose = ui.Pose{XPercent: -104, Fade: 1}
			s.setEntered(true)
			nextFrame = true
		} else {
			s.setOverlayState(sidebarVisible)
		}
	case sidebarVisible:
		if !hotHovered && !panelHovered {
			s.setOverlayState(sidebarHiding)
			s.scheduleHide()
		}
	case sidebarHiding:
		if s.entered {
			s.setEntered(false)
			nextFrame = true
		} else {
			pose = ui.Pose{XPercent: -104, Fade: 1}
		}
	default:
		pose = ui.Pose{XPercent: -104, Fade: 1}
	}
	anim := ui.Snappy
	// Either the user's reduce-motion preference or the desktop's asks
	// for the pose to land at once.
	if snapshot.ReduceMotion || c.Preferences().ReduceMotion {
		anim = poseSnap
	}
	panel.AnimatePose(pose, anim)
	if nextFrame && s.invalidate != nil {
		s.invalidate()
	}
}

func (s *Sidebar) drawHeader(c *ui.Context, theme *ui.Theme, snapshot app.Snapshot) {
	tab := paneOf(snapshot.SidebarTab)

	ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Grow(1).AlignItems(ui.Center).Gap(6).Children(func() {
			var collapseIcon *ui.SVG
			collapseLabel := "恢复三栏布局"
			collapseAction := func() { s.runAsync(func() { s.callbacks.SetCollapsed(false) }) }
			if snapshot.SidebarCollapsed {
				collapseIcon = appicon.ChevronRight
			} else {
				collapseIcon = appicon.ChevronLeft
				collapseLabel = "浮动显示订阅源"
				collapseAction = func() { s.runAsync(func() { s.callbacks.SetCollapsed(true) }) }
			}
			s.iconButton(c, theme, collapseIcon, collapseLabel, true, collapseAction)

			searchLabel := "搜索订阅源"
			if tab == tabTags {
				searchLabel = "搜索标签"
			}
			search := s.iconButton(c, theme, appicon.Search, searchLabel, true, func() {
				s.searchOpen = !s.searchOpen
			})
			ui.Popover(c, search, &s.searchOpen, func() {
				ui.TextInput(c, &s.search).Placeholder("按名称或地址过滤").Height(32).Width(256)
			})

			addLabel := "添加订阅源"
			addAction := func() { s.runAsync(func() { s.callbacks.OpenAddFeed(s.window) }) }
			if tab == tabTags {
				addLabel = "创建标签"
				addAction = func() { s.runAsync(func() { s.callbacks.OpenAddTag(s.window) }) }
			}
			s.iconButton(c, theme, appicon.Plus, addLabel, true, addAction)
			s.iconButton(c, theme, appicon.Refresh, "刷新全部",
				snapshot.Task == nil || snapshot.Task.Key != app.SyncTaskKey, func() {
					s.runAsync(s.callbacks.RefreshAll)
				})
			s.iconButton(c, theme, appicon.Settings, "设置", true, func() {
				s.runAsync(func() { s.callbacks.OpenSettings(s.window) })
			})
		})
	})
	s.drawTabSwitcher(c, tab)
}

// drawTabSwitcher draws the control that switches the sidebar between the
// subscription list and the tag list. It is the framework's Segmented, the
// same control the settings window uses, so its track, hover, and selected
// looks follow the theme exactly. The segments flip at once: the former
// sliding thumb is gone, a trade the style consistency buys.
func (s *Sidebar) drawTabSwitcher(c *ui.Context, tab sidebarTab) {
	selected := int(tab)
	if ui.Segmented(c, &selected, "订阅源", "标签").
		FillEqually().
		Label("侧栏视图").
		Changed() {
		desired := sidebarTab(selected)
		// The mirror updates at once so the pane follows the click; the
		// preference save catches up through the prefs.changed broadcast.
		s.model.SetSidebarTab(keywordOf(desired))
		s.setSearch("")
		s.runAsync(func() { s.callbacks.SetTab(keywordOf(desired)) })
	}
}

func (s *Sidebar) iconButton(
	c *ui.Context,
	theme *ui.Theme,
	icon *ui.SVG,
	label string,
	enabled bool,
	action func(),
) ui.Element {
	return widget.IconButton(c, widget.ThemeIconButtonColors(theme), widget.IconButtonOptions{
		Icon:     icon,
		Label:    label,
		Size:     28,
		IconSize: 16,
		Radius:   6,
		Enabled:  enabled,
		Action:   action,
	})
}

// sidebarRowKind says which view a sidebar row switches the reader to.
type sidebarRowKind int

const (
	// rowAll is the all-posts row of the tag pane.
	rowAll sidebarRowKind = iota
	// rowFeed is one subscription row.
	rowFeed
	// rowTag is one tag row.
	rowTag
)

// sidebarRow is one item of the framework sidebar, kept beside its
// selection id and kind so the clicks the framework does not consume —
// re-clicking the chosen feed row — can still act on it.
type sidebarRow struct {
	id   string
	kind sidebarRowKind
	row  ui.Element
}

func (s *Sidebar) drawFeeds(c *ui.Context, theme *ui.Theme, snapshot app.Snapshot) {
	feeds := visibleSidebarFeeds(snapshot.Feeds, s.search)
	if len(feeds) == 0 {
		ui.Column(c).Grow(1).Center().Children(func() {
			if len(snapshot.Feeds) == 0 {
				ui.Text(c, "还没有订阅源").TextColor(theme.TextMuted)
				ui.Text(c, "点击上方的 + 添加一个 RSS、Atom 或 JSON Feed 地址。").TextColor(theme.TextMuted)
			} else {
				ui.Text(c, "没有匹配的订阅源").TextColor(theme.TextMuted)
			}
		})
		return
	}

	modelSelection := selectionID(snapshot)
	selection := modelSelection
	var rows []sidebarRow
	sidebar := ui.Sidebar(c, &selection, func() {
		for _, feed := range feeds {
			rows = append(rows, s.sidebarFeedRow(c, theme, snapshot, feed))
		}
	}).Background(theme.Background).Grow(1) // framework sidebar paints t.Surface; match the window background
	s.applySidebarInput(modelSelection, selection, rows, sidebar)
}

// drawTags draws the tag pane: the all-posts row, then every tag in creation
// order, each with its color dot, name and unread badge. Clicking a row
// switches the reader to that tag's view; clicking a chosen tag row keeps
// the view, since unselecting a tag happens through its deletion or the
// all-posts row. With no tag at all the pane collapses to the empty-state
// hint alone — no all-posts row, since there is nothing to switch back to.
// A filter that merely hides every tag keeps the all-posts row.
func (s *Sidebar) drawTags(c *ui.Context, theme *ui.Theme, snapshot app.Snapshot) {
	tags := visibleSidebarTags(snapshot.Tags, s.search)

	if len(snapshot.Tags) == 0 {
		ui.Column(c).Grow(1).Center().Gap(4).Children(func() {
			ui.Text(c, "还没有标签").TextColor(theme.TextMuted)
			ui.Text(c, "选中文章文字或点击上方的 + 创建一个标签。").TextColor(theme.TextMuted)
		})
		return
	}

	modelSelection := selectionID(snapshot)
	selection := modelSelection
	var rows []sidebarRow
	sidebar := ui.Sidebar(c, &selection, func() {
		rows = append(rows, s.sidebarAllPostsRow(c, snapshot))
		for _, tag := range tags {
			rows = append(rows, s.sidebarTagRow(c, theme, snapshot, tag))
		}
	}).Background(theme.Background).Grow(1) // framework sidebar paints t.Surface; match the window background
	if len(tags) == 0 {
		ui.Text(c, "没有匹配的标签").TextColor(theme.TextMuted)
	}
	s.applySidebarInput(modelSelection, selection, rows, sidebar)
}

// applySidebarInput reconciles the framework sidebar's choice with the
// model. The selection pointer starts the frame at the snapshot's choice;
// a click on another row or a keyboard move writes the new id into it
// during the build, and Changed reports it, so this forwards the choice to
// the application and the next frame's snapshot follows. The framework
// swallows a click on the already chosen id — it writes nothing — but the
// row's own Clicked state still fires; re-clicking the chosen feed row
// returns the reader to the aggregate view, as the self-drawn rows did. A
// chosen tag row or the all-posts row keeps their view, as before.
func (s *Sidebar) applySidebarInput(
	modelSelection, selection string,
	rows []sidebarRow,
	sidebar ui.Element,
) {
	if sidebar.Changed() && selection != modelSelection {
		switch {
		case selection == selectionAll:
			s.runAsync(func() { s.callbacks.SelectTag(aggregateFeedID) })
		case strings.HasPrefix(selection, feedPrefix):
			if id, err := strconv.ParseInt(strings.TrimPrefix(selection, feedPrefix), 10, 64); err == nil {
				s.runAsync(func() { s.callbacks.Select(id) })
			}
		case strings.HasPrefix(selection, tagPrefix):
			if id, err := strconv.ParseInt(strings.TrimPrefix(selection, tagPrefix), 10, 64); err == nil {
				s.runAsync(func() { s.callbacks.SelectTag(id) })
			}
		}
	}
	for _, row := range rows {
		if row.kind != rowFeed || row.id != modelSelection {
			continue
		}
		if row.row.Clicked() {
			s.runAsync(func() { s.callbacks.Select(aggregateFeedID) })
		}
	}
}

// sidebarAllPostsRow builds the all-posts row that switches back to the
// aggregate view.
func (s *Sidebar) sidebarAllPostsRow(c *ui.Context, snapshot app.Snapshot) sidebarRow {
	item := ui.SidebarItem(c, selectionAll, appicon.File, "全部文章")
	item.Children(func() {
		if snapshot.Unread > 0 {
			ui.Box(c).PaddingStart(8).Children(func() {
				ui.Badge(c, unreadText(snapshot.Unread))
			})
		}
	})
	return sidebarRow{id: selectionAll, kind: rowAll, row: item}
}

// sidebarTagRow builds one tag row with its color dot, name and unread
// badge.
func (s *Sidebar) sidebarTagRow(
	c *ui.Context,
	theme *ui.Theme,
	snapshot app.Snapshot,
	tag app.Tag,
) sidebarRow {
	id := tagPrefix + formatFeedID(tag.ID)
	item := ui.SidebarItem(c, id, placeholderIcon, tag.Name)
	item.Children(func() {
		s.drawTagDot(c, theme, tag)
		if unread, ok := snapshot.TagUnreads[tag.ID]; ok && unread > 0 {
			ui.Box(c).PaddingStart(8).Children(func() {
				ui.Badge(c, unreadText(unread))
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
				if keyword == tag.Color {
					label = "● " + label
				}
				if m.Item(label).Chosen() {
					color := keyword
					s.runAsync(func() { s.callbacks.SetTagColor(tag.ID, color) })
				}
			}
		})
		if menu.Item("删除标签").Chosen() {
			s.removeTag(tag.ID)
		}
	})
	return sidebarRow{id: id, kind: rowTag, row: item}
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
// zones that reorder the list while no filter narrows it.
func (s *Sidebar) sidebarFeedRow(
	c *ui.Context,
	theme *ui.Theme,
	snapshot app.Snapshot,
	feed app.Feed,
) sidebarRow {
	id := feedPrefix + formatFeedID(feed.ID)
	item := ui.SidebarItem(c, id, feedRowIcon(s.cachedIcon(feed)), feed.Title)
	if reorderingFeeds(s.search) {
		item = item.Drag(feed.ID)
	}
	item.Children(func() {
		s.drawDropZones(c, theme, snapshot, feed)
		s.drawFeedIconOverlay(c, theme, feed)
		if feed.LastError != "" {
			ui.Box(c).Size(8, 8).Radius(4).Background(theme.Danger).
				Description(feed.LastError)
		}
		if feed.Unread > 0 {
			ui.Box(c).PaddingStart(8).Children(func() {
				ui.Badge(c, unreadText(feed.Unread))
			})
		}
	})
	item.ContextMenu(func(menu *ui.Menu) {
		if menu.Item("打开").Chosen() {
			s.runAsync(func() { s.callbacks.Select(feed.ID) })
		}
		if menu.Item("编辑").Chosen() {
			s.editFeed(feed.ID)
		}
		if menu.Item("刷新").Chosen() {
			s.runAsync(func() { s.callbacks.RefreshFeed(feed.ID) })
		}
		if menu.Item("标记全部已读").Chosen() {
			s.markAllRead(feed.ID)
		}
		if menu.Item("取消订阅").Chosen() {
			s.removeFeed(feed.ID)
		}
	})
	return sidebarRow{id: id, kind: rowFeed, row: item}
}

// reorderingFeeds reports whether the subscription list can be reordered:
// a search filter shows a subset of the rows, whose relative order does not
// map onto the full list.
func reorderingFeeds(filter string) bool {
	return strings.TrimSpace(filter) == ""
}

// drawDropZones lays two transparent drop targets over a subscription row:
// dragging onto its top half inserts before the row, onto its bottom half
// after it. While a drag hovers, the matching edge shows an insertion line.
func (s *Sidebar) drawDropZones(c *ui.Context, theme *ui.Theme, snapshot app.Snapshot, feed app.Feed) {
	if !reorderingFeeds(s.search) {
		return
	}
	s.drawDropZone(c, theme, snapshot, feed, true)
	s.drawDropZone(c, theme, snapshot, feed, false)
}

func (s *Sidebar) drawDropZone(c *ui.Context, theme *ui.Theme, snapshot app.Snapshot, feed app.Feed, before bool) {
	label := "移动到「" + feed.Title + "」之后"
	if before {
		label = "移动到「" + feed.Title + "」之前"
	}
	zone := ui.Box(c).
		Absolute().
		Left(0).
		Right(0).
		Height(iconSlot).
		Label(label)
	if before {
		zone = zone.Top(0)
	} else {
		zone = zone.Top(iconSlot)
	}
	_, over := ui.DragOver[int64](zone)
	zone.Children(func() {
		if !over {
			return
		}
		line := ui.Box(c).Absolute().Left(6).Right(6).Height(2).Radius(1).Background(theme.Accent)
		if before {
			line.Top(0)
		} else {
			line.Bottom(0)
		}
	})
	if dragged, ok := ui.Drop[int64](zone); ok && dragged != feed.ID {
		if index, valid := dropIndex(snapshot.Feeds, dragged, feed.ID, before); valid {
			s.runAsync(func() { s.callbacks.Move(dragged, index) })
		}
	}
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

// feedRowIcon picks the vector icon of a subscription row: the fallback RSS
// glyph while the favicon is missing, loading or expired, an empty
// placeholder once the favicon is decoded — the placeholder keeps the
// framework label clear of the slot the favicon image draws over.
func feedRowIcon(icon sidebarIcon, ok bool) *ui.SVG {
	if ok && !icon.missing {
		return placeholderIcon
	}
	return appicon.RSS
}

// drawFeedIconOverlay draws the decoded favicon over the row's icon slot,
// which the framework can only fill with a vector icon. The empty
// placeholder passed as the item's icon holds the slot open; this overlay
// draws the image on top of it.
func (s *Sidebar) drawFeedIconOverlay(c *ui.Context, theme *ui.Theme, feed app.Feed) {
	icon, ok := s.cachedIcon(feed)
	if !ok || icon.missing {
		if !ok {
			s.loadIcon(feed.ID)
		}
		return
	}
	ui.Box(c).Absolute().Left(theme.Space(2)).Top(0).Bottom(0).
		Width(iconSlot).Center().Children(func() {
		ui.Image(c, icon.source).Size(16, 16)
	})
}

// drawTagDot draws a tag row's color dot over its icon slot.
func (s *Sidebar) drawTagDot(c *ui.Context, theme *ui.Theme, tag app.Tag) {
	dot, ok := guitheme.TagSwatch(tag.Color)
	if !ok {
		dot = theme.TextMuted
	}
	ui.Box(c).Absolute().Left(theme.Space(2)).Top(0).Bottom(0).
		Width(iconSlot).Center().Children(func() {
		ui.Box(c).Size(tagDotSize, tagDotSize).Radius(tagDotSize / 2).Background(dot)
	})
}

func (s *Sidebar) loadIcon(feedID int64) {
	feed, ok := s.feedByID(feedID)
	if !ok {
		return
	}
	s.mu.Lock()
	if s.loadingIcons[feedID] {
		s.mu.Unlock()
		return
	}
	s.loadingIcons[feedID] = true
	callbacks := s.callbacks
	invalidate := s.invalidate
	s.mu.Unlock()

	go func() {
		icon, err := callbacks.Icon(context.Background(), feedID)
		decoded := sidebarIcon{feedURL: feed.IconURL, missing: err != nil || len(icon.Data) == 0}
		if err == nil && len(icon.Data) > 0 {
			if source, decodeErr := ui.DecodeImage(icon.Data); decodeErr == nil {
				decoded = sidebarIcon{source: source, feedURL: feed.IconURL, fetched: time.Now()}
			}
		}
		s.mu.Lock()
		s.icons[feedID] = decoded
		delete(s.loadingIcons, feedID)
		s.mu.Unlock()
		if invalidate != nil {
			invalidate()
		}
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

func (s *Sidebar) feedByID(feedID int64) (app.Feed, bool) {
	for _, feed := range s.model.Snapshot().Feeds {
		if feed.ID == feedID {
			return feed, true
		}
	}
	return app.Feed{}, false
}

func (s *Sidebar) removeFeed(feedID int64) {
	s.mu.Lock()
	window := s.window
	callbacks := s.callbacks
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
	s.search = value
}

func (s *Sidebar) runAsync(operation func()) {
	if operation == nil {
		return
	}
	go operation()
}

func (s *Sidebar) beginShow(hovered bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.collapsed {
		s.overlay = sidebarHidden
		s.entered = false
		return
	}
	if hovered && s.overlay == sidebarHidden {
		s.overlay = sidebarShowing
		s.entered = false
		if s.invalidate != nil {
			s.invalidate()
		}
	}
}

func (s *Sidebar) overlayState() sidebarOverlay {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.overlay
}

func (s *Sidebar) setOverlayState(state sidebarOverlay) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.overlay = state
}

func (s *Sidebar) setEntered(entered bool) {
	s.mu.Lock()
	s.entered = entered
	s.mu.Unlock()
}

func (s *Sidebar) scheduleHide() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hideTimer != nil {
		s.hideTimer.Stop()
	}
	s.hideTimer = time.AfterFunc(hideDelay, func() {
		s.mu.Lock()
		s.overlay = sidebarHidden
		s.entered = false
		s.hideTimer = nil
		invalidate := s.invalidate
		s.mu.Unlock()
		if invalidate != nil {
			invalidate()
		}
	})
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
