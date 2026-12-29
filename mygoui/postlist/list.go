// Package postlist renders the native article list and its paging controls.
package postlist

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	appformat "github.com/sdttttt/ressu/mygoui/format"
	appicon "github.com/sdttttt/ressu/mygoui/icon"
	guitheme "github.com/sdttttt/ressu/mygoui/theme"
	"github.com/sdttttt/ressu/mygoui/widget"
)

const (
	paneSaveDelay  = 500 * time.Millisecond
	textSize       = 13
	searchDelay    = 300 * time.Millisecond
	pageSize       = 20
	reloadDebounce = 300 * time.Millisecond
	// minThumbSide skips thumbnails on cards too short to show them.
	minThumbSide = 24
	// thumbRatio sizes the thumbnail below the card's full content height.
	thumbRatio = 0.75
	// maxThumbs bounds the decoded thumbnail cache. At the cap the cache
	// evicts its single oldest entry, so bounds stay a memory bound rather
	// than a reload trigger; visible rows keep their thumbnails.
	maxThumbs = 256
)

// Callbacks connects the native article list to application actions.
type Callbacks struct {
	List           func(app.PostQuery) (app.PostPage, error)
	Select         func(post app.PostSummary, direction int)
	ToggleRead     func(feedID int64, guid string) (app.PostSummary, error)
	ToggleStar     func(feedID int64, guid string) (app.PostSummary, error)
	MarkAllRead    func(parent *mygo.Window, feedID int64)
	OpenLink       func(link string) error
	CopyLink       func(link string)
	Image          func(ctx context.Context, source string) ([]byte, error)
	SetPanePercent func(percent float32)
	Notify         func(level, message string)
}

// postThumb is one decoded article thumbnail, or the note that its image
// cannot be shown.
type postThumb struct {
	source  ui.ImageSource
	missing bool
}

// postRowHandle is what the per-frame geometry pass knows about one row:
// its element, for the scroll reveal and the reload anchor, and the
// thumbnail square's edge, sized from the laid-out row height.
type postRowHandle struct {
	el   ui.Element
	side *ui.Signal[float32]
}

// feedTagSel is the selection slice of the snapshot the query mirrors: the
// feed and tag views the list loads.
type feedTagSel struct {
	feed int64
	tag  int64
}

// List renders articles with the WebView list's visual contract.
//
// The reactive state splits by thread: the signals the views and bindings
// read (the query, the loaded posts, the loading flag, the search draft and
// the thumbnail version) live on the UI thread, whose writes belong in
// handlers, watch applies and the functions Context.Post lands. mu guards
// only the wiring fields set once at startup, which Attach and the splitter
// callbacks touch alongside the UI thread. Handlers and goroutines read the
// model (app.Model.Snapshot is lock-guarded); views take the snapshot store
// as a parameter (bridge.go) and never read model.Snapshot() per frame.
//
// The 0.11 version protocol is gone. PostsVersion and PostVersion were the
// frame-start bookkeeping that decided full reloads and patched rows
// (syncState diffing loadedVersion and appliedPostVersion every frame); the
// watches below consume the same snapshot fields as plain reactive inputs —
// a debounced reload trigger and a single-post patch — with no stored
// counters and no per-frame diffing. What remains in the snapshot is the
// model's change marker, which the core (untouched by this migration)
// still publishes; there is no other channel carrying post-data changes.
type List struct {
	mu        sync.Mutex
	model     *app.Model
	callbacks Callbacks
	window    *mygo.Window
	ctx       atomic.Pointer[ui.Context]

	panePercent   float32
	paneSaveTimer *time.Timer

	// The query is the user's intent (view, filters, sort, search); the
	// posts, total and loading signals are the loaded answer. The feed/tag
	// and sort slices of the query mirror the model's selection through
	// watches; the rest the user's controls write.
	query   *ui.Signal[app.PostQuery]
	posts   *ui.Signal[[]app.PostSummary]
	total   *ui.Signal[int]
	loading *ui.Signal[bool]

	// Load bookkeeping, UI thread only. loadGeneration drops completions a
	// newer load superseded; loadedKey is the intent the loaded posts
	// answer, so unchanged queries wake nothing; reloadQueued defers a
	// query change that landed mid-load. revisionArmed and
	// seenPostsRevision only tell the reload watch's first sight (a list
	// remount must not reload) from a genuine data change.
	loadGeneration    int
	loadedKey         app.PostQuery
	forceReload       bool
	reloadQueued      bool
	reloadArmed       bool
	reloadCancel      func()
	seenPostsRevision uint64

	// The search draft, panel and scope; the debounced draft lands through
	// Context.After (searchCancel).
	search       *ui.Signal[string]
	searchOpen   *ui.Signal[bool]
	searchScope  *ui.Signal[int]
	searchCancel func()

	// Scroll and restore state, UI thread only. pendingScroll reveals a
	// row the next frame laid out; anchorKey is the topmost visible row
	// the frame pass keeps for data-change reloads.
	pendingScroll     string
	anchorKey         string
	preserveScroll    bool
	pendingRestoreKey string
	pendingRestoreY   float32
	reloadLimit       int
	scroll            *ui.ScrollState
	viewport          ui.Element
	rows              map[string]*postRowHandle

	// Thumbnail cache; thumbVersion wakes the row conditions a landing
	// concerns. thumbsOn mirrors the list-thumbnail preference: with it
	// off the rows draw no image slot at all, and the epoch invalidates
	// the loads in flight a switch landing abandons.
	thumbs       *thumbCache
	loadingThumb map[string]bool
	thumbVersion *ui.Signal[int]
	thumbsOn     *ui.Signal[bool]
	thumbEpoch   atomic.Uint64
}

// New creates the native article list.
func New(model *app.Model, callbacks Callbacks) *List {
	snapshot := model.Snapshot()
	query := app.PostQuery{
		FeedID:     snapshot.CurrentFeedID,
		TagID:      snapshot.CurrentTagID,
		UnreadOnly: true,
		Limit:      pageSize,
		SortOrder:  app.SortOrderDescending,
		SortBy:     app.SortField(snapshot.PostSort),
	}
	return &List{
		model:        model,
		callbacks:    callbacks,
		panePercent:  snapshot.ListPercent,
		query:        ui.NewSignal(query),
		posts:        ui.NewSignalFunc([]app.PostSummary(nil), postsSummariesEqual),
		total:        ui.NewSignal(0),
		loading:      ui.NewSignal(false),
		search:       ui.NewSignal(""),
		searchOpen:   ui.NewSignal(false),
		searchScope:  ui.NewSignal(0),
		scroll:       ui.NewScrollState(),
		thumbVersion: ui.NewSignal(0),
		thumbsOn:     ui.NewSignal(true),
		rows:         make(map[string]*postRowHandle),
		thumbs:       newThumbCache(),
		loadingThumb: make(map[string]bool),
	}
}

// Attach connects the list to the main window.
func (l *List) Attach(window *mygo.Window) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.window = window
}

// Theme returns the theme used by the article list and splitter.
func (l *List) Theme() *ui.Theme {
	snapshot := l.model.Snapshot()
	return guitheme.PostTheme(snapshot.Theme, snapshot.FontSize, snapshot.UIFontFamily)
}

// SyncLayout copies the mirrored list layout into its splitter. The percent
// field is the bridge's mirror — bindSplitter compares against it so a
// model-driven change cannot loop back as a preference save — and the
// docked pane itself reads the listPct signal, so nothing else needs
// invalidating here.
func (l *List) SyncLayout() {
	snapshot := l.model.Snapshot()
	l.mu.Lock()
	l.panePercent = snapshot.ListPercent
	l.mu.Unlock()
}

func (l *List) SplitPercent() *float32 {
	return &l.panePercent
}

// SavePanePercent stores the splitter position once the drag settles. The
// docked pane follows the splitter signal itself, so a settled drag needs
// no invalidation — the 0.11 code asked for one here.
func (l *List) SavePanePercent() {
	l.mu.Lock()
	percent := l.panePercent
	if l.paneSaveTimer != nil {
		l.paneSaveTimer.Stop()
	}
	callbacks := l.callbacks
	l.paneSaveTimer = time.AfterFunc(paneSaveDelay, func() {
		l.mu.Lock()
		l.paneSaveTimer = nil
		l.mu.Unlock()
		callbacks.SetPanePercent(percent)
	})
	l.mu.Unlock()
}

// View binds the article list to the snapshot store. The watches mirror the
// model's selection and sort into the query, turn post-data changes into a
// debounced reload and single-post patches, and keep the viewport's bottom
// fed; the loads they trigger land through Context.Post. Every displayed
// value derives from a Select or from the list's own signals.
func (l *List) View(st *ui.Store[app.Snapshot]) {
	c := ui.Current()
	l.ctx.Store(c)
	appearance := st.Select(func(snap *app.Snapshot) guitheme.Appearance {
		return guitheme.Appearance{Theme: snap.Theme, FontSize: snap.FontSize, FontFamily: snap.UIFontFamily}
	})
	theme := func() *ui.Theme {
		a := appearance.Get()
		return guitheme.PostTheme(a.Theme, a.FontSize, a.FontFamily)
	}
	selection := st.Select(func(snap *app.Snapshot) app.PostSelection { return snap.CurrentPost })

	// The query's view and sort slices mirror the model's selection, the
	// way the sidebar mirrors its selection into the framework's signal:
	// the == compare keeps a model echo of an already-applied change from
	// waking the load watch below.
	feedTag := st.Select(func(snap *app.Snapshot) feedTagSel {
		return feedTagSel{feed: snap.CurrentFeedID, tag: snap.CurrentTagID}
	})
	ui.Watch(feedTag.Get, func(v, _ feedTagSel) {
		l.query.Update(func(q app.PostQuery) app.PostQuery {
			q.FeedID, q.TagID = v.feed, v.tag
			return q
		})
	})
	sortBy := st.Select(func(snap *app.Snapshot) string { return snap.PostSort })
	ui.Watch(sortBy.Get, func(v, _ string) {
		if v == "" {
			return
		}
		l.query.Update(func(q app.PostQuery) app.PostQuery {
			q.SortBy = app.SortField(v)
			return q
		})
	})

	// The thumbnail toggle lands as the preference save broadcasts: off
	// drops the decoded pool, abandons the loads in flight, and lets the
	// rows' Show conditions re-run without an image slot; on leaves the
	// empty pool to the rows, which ask their images again.
	listThumbs := st.Select(func(snap *app.Snapshot) bool { return snap.ListThumbnails })
	ui.Watch(listThumbs.Get, func(on, _ bool) {
		l.thumbsOn.Set(on)
		if !on {
			l.discardThumbs()
		}
	})

	// A posts-data change (a finished refresh) reloads with the scroll
	// anchored, debounced so one burst of per-feed completions loads once.
	// The first sight only arms the baseline: a list remounting onto a
	// snapshot its rows already answer must not reload.
	postsRevision := st.Select(func(snap *app.Snapshot) uint64 { return snap.PostsVersion })
	ui.Watch(postsRevision.Get, func(v, _ uint64) {
		if !l.reloadArmed || v == l.seenPostsRevision {
			l.reloadArmed = true
			l.seenPostsRevision = v
			return
		}
		l.seenPostsRevision = v
		l.scheduleReload()
	})

	// One article's read/starred flip patches the loaded rows in place,
	// keeping the load-more counter honest under the unread/starred
	// filters without refetching. The version is the change marker; the
	// post itself reads untracked in the apply.
	postVersion := st.Select(func(snap *app.Snapshot) uint64 { return snap.PostVersion })
	ui.Watch(postVersion.Get, func(_, _ uint64) { l.applyPostUpdate(st.Peek().Post) })

	// The query drives the loads; its first apply here is the initial page.
	ui.Watch(l.query.Get, func(_, _ app.PostQuery) { l.syncLoad() })

	// The rows' relative times follow a clock stepped at every whole
	// minute (the 0.11 list asked for a repaint every 30 seconds instead).
	nowAt := ui.NewSignal(c.Now())
	var stopClock func()
	scheduleClock(c, nowAt, &stopClock)
	ui.OnCleanup(func() {
		if stopClock != nil {
			stopClock()
		}
	})

	// Auto-load the next page once the viewport nears the loaded content's
	// end; the watch applies on every scroll place the frame reports.
	ui.WatchFunc(func() struct{} {
		l.scroll.Y()
		l.scroll.MaxY()
		return struct{}{}
	}, func(_, _ struct{}) { l.autoLoadMore(theme) }, nil)

	// The per-frame geometry pass: reveal the row a selection asked for,
	// keep the topmost visible row as the reload anchor, and size the
	// thumbnails from the laid-out row heights.
	ui.AfterFrame(func() { l.syncFrameGeometry(theme) })

	l.installShortcuts()

	ui.Themed(theme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill),
			s.Background(func() s.Color { return guitheme.NewPostPalette(*theme()).Background })).Children(func() {
			l.drawHeader(st, theme)
			l.drawPosts(st, theme, selection, nowAt)
		})
	})
}

// scheduleClock steps the list's clock forward at every whole minute, which
// re-runs the row bindings that derive the relative article times even
// while no event republishes the snapshot. The cancel of the timer
// currently scheduled lands in cancelSlot, so the caller can stop the chain
// when the list's mount goes away.
func scheduleClock(c *ui.Context, nowAt *ui.Signal[time.Time], cancelSlot *func()) {
	now := c.Now()
	next := now.Truncate(time.Minute).Add(time.Minute)
	// The 10ms spare keeps the tick just past the boundary the truncation
	// rounds to, as the status bar's scheduling does.
	*cancelSlot = c.After(next.Sub(now)+10*time.Millisecond, func() {
		nowAt.Set(c.Now())
		scheduleClock(c, nowAt, cancelSlot)
	})
}

func (l *List) drawHeader(st *ui.Store[app.Snapshot], theme func() *ui.Theme) {
	title := st.Select(headerTitle)
	tagged := st.Select(func(snap *app.Snapshot) bool { return snap.CurrentTagID != 0 })
	unread := st.Select(currentUnread)
	appearance := st.Select(func(snap *app.Snapshot) guitheme.Appearance {
		return guitheme.Appearance{Theme: snap.Theme, FontSize: snap.FontSize, FontFamily: snap.UIFontFamily}
	})

	// The filter buttons rebuild only when their own slice of the query
	// moves, so a debounced search landing does not remake them.
	sortAscending := ui.NewMemo(func() bool { return l.query.Get().SortOrder == app.SortOrderAscending })
	unreadOnly := ui.NewMemo(func() bool { return l.query.Get().UnreadOnly })
	starredOnly := ui.NewMemo(func() bool { return l.query.Get().StarredOnly })

	ui.Column().Style(s.Width(s.Fill), s.PaddingY(l.scaledBind(theme, 8)), s.PaddingX(l.scaledBind(theme, 12))).Children(func() {
		ui.Text(func() string { return title.Get() }).
			Style(s.FontSize(l.scaledBind(theme, 14)), s.FixedLineHeight(l.scaledBind(theme, 20)), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"))
		// The icon buttons' hover and active colors are constants (the
		// attributes of a state style are, mygo does not bind them), so the
		// row reads the appearance once and remakes whole when it moves: a
		// theme or text-size change rebuilds one row of buttons. The inner
		// dynamics keep their own rebuild keys, so a filter click still
		// remakes just its button.
		ui.Dynamic(func() {
			appearance.Get()
			ui.Row().Style(s.MarginTop(l.scaledBind(theme, 4)), s.Wrap(true), s.GapX(l.scaledBind(theme, 4)), s.GapY(l.scaledBind(theme, 4)), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Grow(1), s.Align(s.Center), s.Gap(l.scaledBind(theme, 6))).Children(func() {
					ui.Text(func() string { return strconv.Itoa(l.total.Get()) + " 篇" }).
						Style(s.FontSize(l.scaledBind(theme, 11)), s.FixedLineHeight(l.scaledBind(theme, 15)), s.FontFeatures("tnum"), s.TextColor(func() s.Color { return guitheme.NewPostPalette(*theme()).TextMuted }))
					ui.Box().Style(s.Width(1), s.Height(l.scaledBind(theme, 12)), s.Background(func() s.Color { return guitheme.NewPostPalette(*theme()).Border }))
					l.badge(theme, func() string { return strconv.Itoa(unread.Get()) + " 未读" })
				})

				ui.Dynamic(func() {
					label := "搜索文章"
					if l.searchOpen.Get() {
						label = "关闭搜索"
					}
					l.iconButton(theme, appicon.Search, label, l.searchOpen.Get(), func() {
						l.setSearchOpen(!l.searchOpen.Peek())
					})
				})
				ui.Dynamic(func() {
					sortIcon := appicon.SortDescending
					sortLabel := "按时间升序排列"
					if sortAscending.Get() {
						sortIcon = appicon.SortAscending
						sortLabel = "按时间降序排列"
					}
					l.iconButton(theme, sortIcon, sortLabel, false, func() {
						l.setSortOrder()
					})
				})
				ui.Row().Style(s.Align(s.Center), s.Gap(l.scaledBind(theme, 4))).Children(func() {
					ui.Dynamic(func() {
						label := "只看未读"
						if !unreadOnly.Get() {
							label = "显示全部"
						}
						l.iconButton(theme, appicon.Mail, label, !unreadOnly.Get(), func() {
							l.setUnreadOnly(!l.query.Peek().UnreadOnly)
						})
					})
					ui.Dynamic(func() {
						l.iconButton(theme, appicon.Star, "只看星标", starredOnly.Get(), func() {
							l.setStarredOnly(!l.query.Peek().StarredOnly)
						})
					})
				})
				// The mark-all action is scoped to a feed or the aggregate view;
				// the core has no tag-scoped variant, so the tag view leaves the
				// button out rather than clearing every feed's unread.
				ui.Show(func() bool { return !tagged.Get() }, func() {
					l.iconButton(theme, appicon.CheckAll, "全部标记为已读", false, func() {
						l.markAllRead(st.Peek().CurrentFeedID)
					})
				})
			})
		})

		ui.Show(func() bool { return l.searchOpen.Get() }, func() { l.drawSearchPanel(st, theme) })
	})
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(func() s.Color { return guitheme.NewPostPalette(*theme()).Border }))
}

// drawSearchPanel draws the open search controls: the scope switch and the
// debounced draft input. The post theme makes the control surfaces
// transparent for the list; the segmented control needs the standard
// surfaces to read as a control, as in the settings window.
func (l *List) drawSearchPanel(st *ui.Store[app.Snapshot], theme func() *ui.Theme) {
	appearance := ui.NewMemo(func() guitheme.Appearance {
		snap := st.Get()
		return guitheme.Appearance{Theme: snap.Theme, FontSize: snap.FontSize, FontFamily: snap.UIFontFamily}
	})
	base := func() *ui.Theme {
		b := guitheme.New(appearance.Get())
		b.FontSize = theme().FontSize
		return b
	}
	ui.Themed(base).Children(func() {
		scope := ui.Segmented(l.searchScope, "标题", "全文").
			Label("搜索范围").
			Style(s.MarginTop(l.scaledBind(theme, 6)))
		scope.OnChange(func() { l.setSearchScope(l.searchScope.Peek()) })
	})
	fulltext := ui.NewMemo(func() bool { return l.searchScope.Get() == 1 })
	ui.TextInput(l.search).
		Placeholder(func() string {
			if fulltext.Get() {
				return "搜索全文"
			}
			return "搜索标题"
		}).
		OnChange(func() { l.setSearch(l.search.Peek()) }).
		Style(s.MarginTop(l.scaledBind(theme, 6)), s.Height(l.scaledBind(theme, 28)), s.Radius(l.scaledBind(theme, 6)),
			s.PaddingY(l.scaledBind(theme, 2)), s.PaddingX(l.scaledBind(theme, 8)), s.FontSize(l.scaledBind(theme, 12)),
			s.FixedLineHeight(l.scaledBind(theme, 16)), s.PlaceholderColor(func() s.Color { return guitheme.NewPostPalette(*theme()).TextMuted })).
		Label(func() string {
			if fulltext.Get() {
				return "搜索文章全文"
			}
			return "搜索文章标题"
		}).
		AutoFocus()
}

func (l *List) drawPosts(st *ui.Store[app.Snapshot], theme func() *ui.Theme, selection *ui.Memo[app.PostSelection], nowAt *ui.Signal[time.Time]) {
	appearance := st.Select(func(snap *app.Snapshot) guitheme.Appearance {
		return guitheme.Appearance{Theme: snap.Theme, FontSize: snap.FontSize, FontFamily: snap.UIFontFamily}
	})
	scrollEl := ui.ScrollView().Style(s.Grow(1), s.PaddingY(l.scaledBind(theme, 8)), s.PaddingX(l.scaledBind(theme, 8))).TrackScroll(l.scroll)
	l.viewport = scrollEl
	scrollEl.Children(func() {
		ui.Show(func() bool { return l.loading.Get() && len(l.posts.Get()) == 0 }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(l.scaledBind(theme, 8))).Children(func() {
				for range 5 {
					l.drawSkeletonRow(theme)
				}
			})
		})
		ui.Show(func() bool { return !l.loading.Get() && len(l.posts.Get()) == 0 }, func() {
			l.drawEmpty(theme)
		})
		ui.Show(func() bool { return len(l.posts.Get()) > 0 }, func() {
			// The rows' hover color and the load-more button's are constants
			// (the attributes of a state style are, mygo does not bind
			// them), so the branch reads the appearance once and remakes
			// the loaded page when it moves — at most pageSize rows. The
			// For inside keeps its own rebuild keys, so a post-data change
			// still reconciles row by row.
			ui.Dynamic(func() {
				appearance.Get()
				ui.Column().Style(s.Width(s.Fill), s.Gap(l.scaledBind(theme, 4))).Children(func() {
					ui.For(l.posts, postRowKey, func(post app.PostSummary) {
						l.drawPost(st, theme, selection, nowAt, post)
					})
					ui.Show(func() bool {
						query := l.query.Get()
						return matchCount(query, l.posts.Get()) < l.total.Get()
					}, func() {
						l.drawLoadMore(theme)
					})
				})
			})
		})
	})
}

// autoLoadMore starts the next page once the user scrolls close to the
// bottom of the loaded list, so paging no longer depends on clicking the
// load-more button. The button stays as the fallback for viewports the
// content does not overflow, where no scroll event can reach the bottom.
func (l *List) autoLoadMore(theme func() *ui.Theme) {
	loading := l.loading.Peek()
	hasMore := matchCount(l.query.Peek(), l.posts.Peek()) < l.total.Peek()
	threshold := l.scaled(theme(), 72)
	nearBottom := l.scroll.MaxY() > 0 && l.scroll.Y() >= l.scroll.MaxY()-threshold
	if !loading && hasMore && nearBottom {
		l.loadMore()
	}
}

// syncFrameGeometry runs after each frame lays out: it reveals the row a
// selection or a scroll restore asked for, keeps the topmost visible row as
// the data-change reload's anchor, and sizes each row's thumbnail square
// from the laid-out card height. It sets signals only to values they lack,
// so a window at rest asks for no frames.
func (l *List) syncFrameGeometry(theme func() *ui.Theme) {
	if l.pendingScroll != "" {
		if handle, ok := l.rows[l.pendingScroll]; ok {
			l.pendingScroll = ""
			handle.el.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	}
	viewport := l.viewport.Bounds()
	if viewport.H <= 0 {
		return
	}
	pad := ui.Untrack(func() float32 { return l.scaled(theme(), 8) })
	bestY := float32(1 << 30)
	anchor := ""
	for key, handle := range l.rows {
		bounds := handle.el.Bounds()
		if bounds.H <= 0 {
			continue
		}
		side := (bounds.H - 2*pad) * thumbRatio
		if side != handle.side.Peek() {
			handle.side.Set(side)
		}
		if bounds.Y+bounds.H > viewport.Y && bounds.Y < bestY {
			bestY, anchor = bounds.Y, key
		}
	}
	if anchor != "" {
		l.anchorKey = anchor
	}
}

func (l *List) drawPost(
	st *ui.Store[app.Snapshot],
	theme func() *ui.Theme,
	selection *ui.Memo[app.PostSelection],
	nowAt *ui.Signal[time.Time],
	post app.PostSummary,
) {
	palette := func() guitheme.PostPalette { return guitheme.NewPostPalette(*theme()) }
	rowKey := postRowKey(post)
	selected := func() bool {
		current := selection.Get()
		return current.FeedID == post.FeedID && current.GUID == post.GUID
	}

	// The thumbnail square's edge follows the laid-out card height; the
	// frame pass writes it, and the version signal wakes this row's
	// condition when a load lands.
	side := ui.NewSignal(float32(0))
	handle := &postRowHandle{side: side}
	l.rows[rowKey] = handle
	ui.OnCleanup(func() { delete(l.rows, rowKey) })

	row := ui.ButtonBase().
		Style(s.Width(s.Fill), s.PaddingY(l.scaledBind(theme, 8)), s.PaddingX(l.scaledBind(theme, 10)), s.Radius(l.scaledBind(theme, 6)),
			s.Background(func() s.Color { return postRowBackground(palette(), selected()) }),
			// The hover color is a constant of the state style — mygo does
			// not bind state attributes — read once as the row is made; the
			// appearance Dynamic above remakes the page when the theme
			// moves, so the constant follows it.
			s.Hover(s.Background(palette().Accent.Alpha(0.6))), s.Pressed(s.Scale(0.98)),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 100 * time.Millisecond, Ease: ui.EaseOut}, Colors: true})).
		Label(post.Title)
	handle.el = row

	// The row body re-runs only when this post's data moves (the For row is
	// made anew), so everything derived from the post is read once here; a
	// read/starred flip remakes just this row, as the 0.11 frame redraw did
	// for every row at once.
	sideOf := func() float32 { return side.Get() }
	row.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(l.scaledBind(theme, 10))).Children(func() {
			ui.Column().Style(s.Grow(1)).Children(func() {
				titleStyle := []s.Attr{s.FontSize(l.scaledBind(theme, 13)), s.LineHeight(1.375), s.MaxLines(2), s.Ellipsis("…")}
				if post.Read {
					titleStyle = append(titleStyle, s.TextColor(func() s.Color { return palette().TextMuted }))
				} else {
					titleStyle = append(titleStyle, s.FontWeight(600))
				}
				ui.Text(post.Title).Style(titleStyle...)

				if post.Summary != "" {
					ui.Text(post.Summary).
						Style(s.MarginTop(l.scaledBind(theme, 4)), s.FontSize(l.scaledBind(theme, 11)), s.LineHeight(1.625), s.MaxLines(2), s.Ellipsis("…"), s.TextColor(func() s.Color { return palette().TextMuted }))
				}

				ui.Row().Style(s.MarginTop(l.scaledBind(theme, 6)), s.Align(s.Center), s.Gap(l.scaledBind(theme, 3))).Children(func() {
					if !post.Read {
						ui.Box().Style(s.NoShrink(true), s.Width(l.scaledBind(theme, 6)), s.Height(l.scaledBind(theme, 6)), s.Radius(l.scaledBind(theme, 3)), s.Background(func() s.Color { return palette().Primary }))
					}
					for index, item := range l.postMetaItems(st, post, nowAt) {
						if index > 0 {
							ui.Text("·").
								Style(s.FontSize(l.scaledBind(theme, 10)), s.SingleLine(true), s.TextColor(func() s.Color { return palette().TextMuted }))
						}
						metaStyle := []s.Attr{s.SingleLine(true)}
						if item.maxWidth > 0 {
							metaStyle = append(metaStyle, s.MaxWidth(l.scaledBind(theme, item.maxWidth)))
						}
						if item.shrink {
							metaStyle = append(metaStyle, s.Shrink(1))
						}
						metaStyle = append(metaStyle, s.Ellipsis("…"))
						l.metaText(theme, item.text).Style(metaStyle...)
					}
				})
				if len(post.Tags) > 0 {
					l.drawTagChips(theme, post.Tags)
				}
			})
			ui.Show(func() bool { return l.showThumb(post, sideOf) }, func() {
				ui.Image(func() ui.ImageSource {
					l.thumbVersion.Get()
					thumb, _ := l.thumbs.get(post.Image)
					return thumb.source
				}).
					Fit(ui.Cover).Label(post.Title).Style(s.Width(sideOf), s.Height(sideOf), s.Radius(l.scaledBind(theme, 6)), s.AlignSelf(s.Center), s.NoShrink(true))
			})
		})
	})
	row.OnClick(func() {
		// The direction reads the list and the selection here, on the UI
		// thread; the callback goroutine only reports the choice, whose
		// cancel-extraction semantics live in the application.
		direction := l.directionFor(l.model.Snapshot().CurrentPost, post)
		selected := post
		l.runAsync(func() {
			l.callbacks.Select(selected, direction)
		})
	})
	row.ContextMenu(func(menu *ui.Menu) {
		readLabel := "标记为已读"
		if post.Read {
			readLabel = "标记为未读"
		}
		menu.Item(readLabel).OnClick(func() {
			l.toggleRead(post)
		})
		starLabel := "加星标"
		if post.Starred {
			starLabel = "取消星标"
		}
		menu.Item(starLabel).OnClick(func() {
			l.toggleStar(post)
		})
		menu.Separator()
		menu.Item("复制链接").Disabled(post.URL == "").OnClick(func() {
			l.copyLink(post)
		})
		menu.Item("浏览器打开").Disabled(post.URL == "").OnClick(func() {
			l.openOriginal(post)
		})
	})
}

// showThumb reports whether the row draws its thumbnail now: the
// preference is on, the image exists, decoded or known missing (the
// version signal tracks landings), and the card grew past the minimum
// square. With the preference off the row remakes without an image slot
// and asks for no load.
func (l *List) showThumb(post app.PostSummary, side func() float32) bool {
	if post.Image == "" || !l.thumbsOn.Get() {
		return false
	}
	l.thumbVersion.Get()
	thumb, ok := l.thumbs.get(post.Image)
	if !ok {
		l.loadThumb(post.Image)
		return false
	}
	if thumb.missing || side() < minThumbSide {
		return false
	}
	return true
}

// discardThumbs drops the decoded thumbnail pool and its loading marks,
// and invalidates the loads in flight: their landings compare the epoch
// and drop themselves. It runs on the UI thread, in the toggle watch's
// apply.
func (l *List) discardThumbs() {
	l.thumbs = newThumbCache()
	l.loadingThumb = make(map[string]bool)
	l.thumbEpoch.Add(1)
}

func (l *List) metaText(theme func() *ui.Theme, text func() string) ui.Element {
	return ui.Text(text).
		Style(s.FontSize(l.scaledBind(theme, 10)), s.SingleLine(true), s.TextColor(func() s.Color { return guitheme.NewPostPalette(*theme()).TextMuted }), s.FontFeatures("tnum"))
}

// maxTagChips bounds the chips a list row shows; the rest collapse into a
// "+N" counter so a heavily tagged article keeps its row height stable.
const maxTagChips = 3

// drawTagChips draws the row's tag chips as low-saturation capsules under
// the meta line. A post without tags draws no chips line at all.
func (l *List) drawTagChips(theme func() *ui.Theme, tags []app.TagRef) {
	palette := func() guitheme.PostPalette { return guitheme.NewPostPalette(*theme()) }
	ui.Row().Style(s.MarginTop(l.scaledBind(theme, 4)), s.Align(s.Center), s.Gap(l.scaledBind(theme, 4))).Children(func() {
		for index, tag := range tags {
			if index >= maxTagChips {
				ui.Text("+"+strconv.Itoa(len(tags)-maxTagChips)).
					Style(s.FontSize(l.scaledBind(theme, 10)), s.SingleLine(true), s.FontFeatures("tnum"), s.TextColor(func() s.Color { return palette().TextMuted }))
				break
			}
			colors := guitheme.TagChipColors(*theme(), tag.Color)
			ui.Row().Style(s.Align(s.Center), s.PaddingY(l.scaledBind(theme, 2)), s.PaddingX(l.scaledBind(theme, 6)), s.Radius(l.scaledBind(theme, 7)), s.Background(colors.Background)).Children(func() {
				foreground := colors.Foreground
				ui.Text(tag.Name).
					Style(s.FontSize(l.scaledBind(theme, 10)), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(foreground))
			})
		}
	})
}

// loadThumb fetches and decodes one article image off the main thread. The
// media cache behind the callback deduplicates downloads and remembers
// failures, so a missing thumbnail is not retried on every frame. The
// result lands on the UI thread through the window context's Post, and the
// thumbVersion bump wakes the row conditions the landing concerns — the
// 0.11 loader invalidated the window from the goroutine.
func (l *List) loadThumb(source string) {
	if l.callbacks.Image == nil || l.loadingThumb[source] || !l.thumbsOn.Peek() {
		return
	}
	ctx := l.ctx.Load()
	if ctx == nil {
		// No window context to land the result on; the row asks again on
		// its next rebuild, so drop the attempt without latching the
		// loading flag.
		return
	}
	l.loadingThumb[source] = true
	load := l.callbacks.Image
	epoch := l.thumbEpoch.Load()
	go func() {
		// A toggle landing invalidates the epoch: no list is drawing this
		// image, so neither the download wait nor the decode is worth
		// finishing.
		if l.thumbEpoch.Load() != epoch {
			return
		}
		data, err := load(context.Background(), source)
		if l.thumbEpoch.Load() != epoch {
			return
		}
		thumb := postThumb{missing: err != nil || len(data) == 0}
		if !thumb.missing {
			if decoded, decodeErr := decodeThumb(data); decodeErr != nil {
				thumb = postThumb{missing: true}
			} else {
				thumb = postThumb{source: decoded}
			}
		}
		ctx.Post(func() {
			delete(l.loadingThumb, source)
			if l.thumbEpoch.Load() != epoch {
				// The toggle turned the thumbnails off meanwhile; the
				// loading mark is already cleared for a switch back on.
				return
			}
			if bitmap, ok := thumb.source.(*ui.Bitmap); ok && !exifRotated(data) {
				// The renderer uploads the bitmap when it draws; its CPU
				// pixels can go until something needs them again, remade
				// from the media cache this load came from. A rotated
				// JPEG keeps its pixels: its restore would come back
				// sideways, and the renderer declines a restore whose
				// shape does not match the bitmap's.
				bitmap.ReleasePixelsWith(thumbRestorer(load, source))
			}
			l.thumbs.put(source, thumb)
			l.thumbVersion.Set(l.thumbVersion.Peek() + 1)
		})
	}()
}

// metaItem is one field of a row's meta line, with an optional width cap and
// a shrink flag for the field that yields space first when the row overflows.
type metaItem struct {
	text     func() string
	maxWidth float32 // zero means no cap
	shrink   bool
}

// postMetaItems collects a row's meta-line fields in display order: the feed
// name when the aggregate view mixes sources, then time and reading length.
// The caller renders them separated by middots. The snapshot read is a
// one-shot: the row is made anew whenever its post moves, and a selection
// change reloads the list, so nothing here needs to follow the store.
func (l *List) postMetaItems(st *ui.Store[app.Snapshot], post app.PostSummary, nowAt *ui.Signal[time.Time]) []metaItem {
	snapshot := st.Peek()
	items := make([]metaItem, 0, 3)
	if snapshot.CurrentFeedID == app.AggregateFeedID {
		if title := feedTitle(snapshot.Feeds, post.FeedID); title != "" {
			items = append(items, metaItem{text: func() string { return title }, maxWidth: 112})
		}
	}
	items = append(items, metaItem{
		text: func() string { return appformat.RelativeTime(post.PublishedAt, nowAt.Get()) },
	})
	if post.WordCount > 0 {
		value := appformat.ReadingMinutes(post.WordCount) + " · " + appformat.WordCount(post.WordCount)
		items = append(items, metaItem{
			text:   func() string { return value },
			shrink: true,
		})
	}
	return items
}

func (l *List) installShortcuts() {
	c := ui.Current()
	if c.FocusTakesText() {
		return
	}
	ui.Shortcut(0, ui.KeyJ, func() { l.SelectNeighbour(1, false) })
	ui.Shortcut(0, ui.KeyK, func() { l.SelectNeighbour(-1, false) })
	ui.Shortcut(0, ui.KeyN, func() { l.SelectNeighbour(1, true) })
	ui.Shortcut(0, ui.KeyP, func() { l.SelectNeighbour(-1, true) })
	ui.Shortcut(0, ui.KeyEnter, l.activateSelection)
	ui.Shortcut(0, ui.KeyS, l.toggleSelectedStar)
}

// directionFor reports where post sits relative to the current selection in
// the loaded list: 1 later, -1 earlier, 0 unknown. It runs on the main
// thread.
func (l *List) directionFor(current app.PostSelection, post app.PostSummary) int {
	return selectionDirection(l.posts.Peek(), current, post)
}

// selectionDirection compares the selected post against the current
// selection in the loaded list: 1 when the post sits later in the list, -1
// when earlier, and 0 when there is no current article to compare or either
// post is missing from the loaded page.
func selectionDirection(posts []app.PostSummary, current app.PostSelection, post app.PostSummary) int {
	if current.GUID == "" {
		return 0
	}
	currentIndex, postIndex := -1, -1
	for index, item := range posts {
		if item.FeedID == current.FeedID && item.GUID == current.GUID {
			currentIndex = index
		}
		if item.FeedID == post.FeedID && item.GUID == post.GUID {
			postIndex = index
		}
	}
	switch {
	case currentIndex < 0 || postIndex < 0:
		return 0
	case postIndex > currentIndex:
		return 1
	case postIndex < currentIndex:
		return -1
	default:
		return 0
	}
}

// SelectNeighbour selects and reveals the next loaded article without
// wrapping. It runs on the main thread; the reveal rides the frame the
// selection's snapshot publish lays out (the frame pass reveals
// pendingScroll), in place of the 0.11 forced redraw.
func (l *List) SelectNeighbour(delta int, onlyUnread bool) {
	snapshot := l.model.Snapshot()
	direction := 1
	if delta < 0 {
		direction = -1
	}

	posts := l.posts.Peek()
	if len(posts) == 0 {
		return
	}
	current := -1
	for index, post := range posts {
		if post.FeedID == snapshot.CurrentPost.FeedID && post.GUID == snapshot.CurrentPost.GUID {
			current = index
			break
		}
	}
	index := 0
	if current >= 0 {
		index = current + direction
	} else if direction < 0 {
		index = len(posts) - 1
	}
	for index >= 0 && index < len(posts) {
		if !onlyUnread || !posts[index].Read {
			break
		}
		index += direction
	}
	if index < 0 || index >= len(posts) {
		return
	}
	post := posts[index]
	l.pendingScroll = postRowKey(post)
	callbacks := l.callbacks

	if callbacks.Select != nil {
		selectDirection := 0
		if current >= 0 {
			if index > current {
				selectDirection = 1
			} else {
				selectDirection = -1
			}
		}
		callbacks.Select(post, selectDirection)
	}
}

func (l *List) activateSelection() {
	snapshot := l.model.Snapshot()
	posts := l.posts.Peek()
	if len(posts) == 0 {
		return
	}
	post := posts[0]
	for _, candidate := range posts {
		if candidate.FeedID == snapshot.CurrentPost.FeedID &&
			candidate.GUID == snapshot.CurrentPost.GUID {
			post = candidate
			break
		}
	}
	callbacks := l.callbacks
	if callbacks.Select != nil {
		callbacks.Select(post, 0)
	}
}

func (l *List) toggleSelectedStar() {
	snapshot := l.model.Snapshot()
	var post app.PostSummary
	found := false
	for _, candidate := range l.posts.Peek() {
		if candidate.FeedID == snapshot.CurrentPost.FeedID &&
			candidate.GUID == snapshot.CurrentPost.GUID {
			post = candidate
			found = true
			break
		}
	}
	if found {
		l.toggleStar(post)
	}
}

func (l *List) drawLoadMore(theme func() *ui.Theme) {
	palette := func() guitheme.PostPalette { return guitheme.NewPostPalette(*theme()) }
	label := func() string {
		if l.loading.Get() {
			return "加载中…"
		}
		query := l.query.Get()
		return fmt.Sprintf("加载更多（还有 %d 篇）", l.total.Get()-matchCount(query, l.posts.Get()))
	}
	button := ui.ButtonBase().Style(s.MarginTop(l.scaledBind(theme, 4)), s.Width(s.Fill), s.Height(l.scaledBind(theme, 36)), s.PaddingX(l.scaledBind(theme, 12)), s.Radius(l.scaledBind(theme, 6)),
		// The hover colors are constants of the state styles — mygo does
		// not bind state attributes — read once as the button is made; the
		// appearance Dynamic around the loaded page remakes it when the
		// theme moves, so they follow it.
		s.Hover(s.Background(palette().Accent), s.TextColor(palette().AccentForeground)),
		// The 0.11 button dimmed while loading (LiveOpacity); opacity is a
		// style attribute now.
		s.Opacity(func() float32 {
			if l.loading.Get() {
				return 0.5
			}
			return 1
		})).
		Label(label)
	button.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(l.scaledBind(theme, 8))).Children(func() {
			ui.Show(func() bool { return l.loading.Get() }, func() {
				ui.Spinner().
					Style(s.Width(l.scaledBind(theme, 14)), s.Height(l.scaledBind(theme, 14)), s.TextColor(func() s.Color { return palette().TextMuted }))
			})
			ui.Text(label).
				Style(s.FontSize(l.scaledBind(theme, 12)), s.FixedLineHeight(l.scaledBind(theme, 16)), s.FontWeight(500), s.TextColor(func() s.Color { return palette().TextMuted }))
		})
	})
	button.Disabled(func() bool { return l.loading.Get() })
	button.OnClick(func() {
		l.loadMore()
	})
}

func (l *List) drawEmpty(theme func() *ui.Theme) {
	palette := func() guitheme.PostPalette { return guitheme.NewPostPalette(*theme()) }
	query := l.query.Peek()
	filtered := query.UnreadOnly || query.StarredOnly
	title := "暂时没有文章"
	hint := "刷新订阅源后再来看看。"
	if filtered {
		title = "没有符合条件的文章"
		hint = "关掉筛选，或者刷新这个订阅源。"
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center),
		s.Gap(l.scaledBind(theme, 8)), s.PaddingY(l.scaledBind(theme, 40)), s.PaddingX(l.scaledBind(theme, 24))).Children(func() {
		ui.Icon(appicon.File).
			Style(s.Width(l.scaledBind(theme, 36)), s.Height(l.scaledBind(theme, 36)), s.TextColor(func() s.Color { return palette().TextMuted.Alpha(0.4) }))
		ui.Text(title).
			Style(s.FontSize(l.scaledBind(theme, 14)), s.FixedLineHeight(l.scaledBind(theme, 20)), s.TextColor(func() s.Color { return palette().TextMuted }))
		ui.Text(hint).
			Style(s.MaxWidth(l.scaledBind(theme, 224)), s.FontSize(l.scaledBind(theme, 12)), s.LineHeight(1.625), s.TextColor(func() s.Color { return palette().TextMuted.Alpha(0.7) }), s.TextAlign(s.Center))
	})
}

func (l *List) drawSkeletonRow(theme func() *ui.Theme) {
	palette := func() guitheme.PostPalette { return guitheme.NewPostPalette(*theme()) }
	ui.Column().Style(s.Width(s.Fill), s.Gap(l.scaledBind(theme, 8)), s.PaddingY(l.scaledBind(theme, 8)), s.PaddingX(l.scaledBind(theme, 10))).Children(func() {
		ui.Box().Style(s.Height(l.scaledBind(theme, 14)), s.Width(s.Percent(75.0)), s.Background(func() s.Color { return palette().Primary.Alpha(0.1) }))
		ui.Box().Style(s.Height(l.scaledBind(theme, 10)), s.Width(s.Fill), s.Background(func() s.Color { return palette().Primary.Alpha(0.1) }))
		ui.Box().Style(s.Height(l.scaledBind(theme, 10)), s.Width(s.Percent(83.0)), s.Background(func() s.Color { return palette().Primary.Alpha(0.1) }))
	})
}

func (l *List) iconButton(
	theme func() *ui.Theme,
	icon *ui.SVG,
	label string,
	active bool,
	action func(),
) {
	widget.IconButton(guitheme.PostIconButtonColors(guitheme.NewPostPalette(*theme())), widget.IconButtonOptions{
		Icon:     icon,
		Label:    label,
		Size:     l.scaled(theme(), 28),
		IconSize: l.scaled(theme(), 14),
		Radius:   l.scaled(theme(), 6),
		Enabled:  true,
		Active:   active,
		Action:   action,
	})
}

func (l *List) badge(theme func() *ui.Theme, label func() string) {
	palette := func() guitheme.PostPalette { return guitheme.NewPostPalette(*theme()) }
	ui.Row().
		Style(s.Height(l.scaledBind(theme, 16)), s.PaddingY(0), s.PaddingX(l.scaledBind(theme, 6)), s.Radius(999), s.Background(func() s.Color { return palette().Secondary })).Children(func() {
		ui.Text(label).
			Style(s.FontSize(l.scaledBind(theme, 10)), s.FontWeight(500), s.FontFeatures("tnum"), s.SingleLine(true), s.TextColor(func() s.Color { return palette().SecondaryForeground }))
	})
}

// syncLoad starts the load the current state needs, if any: the query the
// loaded posts do not answer yet, or a forced reload. A query change during
// a load queues for the completion to run, which keeps the 0.11 frame loop's
// "check again once idle" behavior without frames.
func (l *List) syncLoad() {
	if l.loading.Peek() {
		l.reloadQueued = true
		return
	}
	query := l.query.Peek()
	if query == l.loadedKey && !l.forceReload {
		return
	}
	l.forceReload = false
	fetch := query
	fetch.Offset = 0
	fetch.Limit = pageSize
	if l.reloadLimit > pageSize {
		// A data-change reload fetches enough rows to cover what the user
		// had scrolled through, so the scroll anchor survives the reload.
		fetch.Limit = l.reloadLimit
		l.reloadLimit = 0
	}
	l.loadedKey = query
	l.loadGeneration++
	generation := l.loadGeneration
	l.loading.Set(true)
	l.fetchPage(generation, fetch, false)
}

// loadMore appends the next page once the viewport nears the loaded end
// (the scroll watch) or the load-more button asks.
func (l *List) loadMore() {
	if l.loading.Peek() {
		return
	}
	fetch := l.query.Peek()
	fetch.Offset = matchCount(l.query.Peek(), l.posts.Peek())
	fetch.Limit = pageSize
	l.loadGeneration++
	generation := l.loadGeneration
	l.loading.Set(true)
	l.fetchPage(generation, fetch, true)
}

// fetchPage runs one List query off the UI thread and lands the answer
// through Context.Post, whose platform guard drops it once the window
// closes — the 0.11 submit's window liveness check, minus the check.
func (l *List) fetchPage(generation int, fetch app.PostQuery, appendPage bool) {
	callbacks := l.callbacks
	ctx := l.ctx.Load()
	go func() {
		page, err := callbacks.List(fetch)
		if ctx == nil {
			return
		}
		ctx.Post(func() {
			l.applyPage(generation, page, err, appendPage)
		})
		if err != nil && callbacks.Notify != nil {
			callbacks.Notify("error", "无法读取文章："+err.Error())
		}
	}()
}

// applyPage lands a finished page. Runs on the UI thread through Post.
func (l *List) applyPage(generation int, page app.PostPage, err error, appendPage bool) {
	if generation != l.loadGeneration {
		return
	}
	if err == nil {
		if appendPage {
			l.posts.Set(append(slices.Clone(l.posts.Peek()), page.Posts...))
		} else {
			l.posts.Set(page.Posts)
			l.applyScrollRestore()
		}
		l.total.Set(page.Total)
	} else {
		l.preserveScroll = false
	}
	l.loading.Set(false)
	if l.reloadQueued {
		l.reloadQueued = false
		l.syncLoad()
	}
}

// applyPostUpdate patches one loaded row's read/starred state and keeps the
// matched total honest under the unread/starred filters, the reactive
// replacement of the 0.11 PostVersion frame patch. Runs on the UI thread
// (watch apply).
func (l *List) applyPostUpdate(post app.PostSummary) {
	if post.FeedID == 0 && post.GUID == "" {
		return
	}
	posts := l.posts.Peek()
	index := slices.IndexFunc(posts, func(item app.PostSummary) bool {
		return item.FeedID == post.FeedID && item.GUID == post.GUID
	})
	if index < 0 {
		return
	}
	before := posts[index]
	if before.Read == post.Read && before.Starred == post.Starred {
		return
	}
	adjusted := slices.Clone(posts)
	adjusted[index].Read = post.Read
	adjusted[index].Starred = post.Starred
	l.posts.Set(adjusted)
	l.total.Update(func(total int) int {
		return adjustTotal(l.query.Peek(), before, adjusted[index], total)
	})
}

// matchCount returns how many loaded posts still satisfy the active filters.
// Read or starred state can change in place while the rows stay listed, so
// len(posts) is not a valid page offset under an unread/starred filter.
func matchCount(query app.PostQuery, posts []app.PostSummary) int {
	count := 0
	for _, post := range posts {
		if matches(query, post) {
			count++
		}
	}
	return count
}

// matchCountOf is the handler-side read of the same count.
func (l *List) matchCount() int {
	return matchCount(l.query.Peek(), l.posts.Peek())
}

// matches reports whether one post satisfies the active unread/starred
// filters. Search is not part of it: a listed post's title never changes.
func matches(query app.PostQuery, post app.PostSummary) bool {
	if query.UnreadOnly && post.Read {
		return false
	}
	if query.StarredOnly && !post.Starred {
		return false
	}
	return true
}

// adjustTotal reconciles the matched total when one listed post flips
// in or out of the active filters, so the load-more counter stays accurate
// between page fetches.
func adjustTotal(query app.PostQuery, before, after app.PostSummary, total int) int {
	oldMatch := matches(query, before)
	newMatch := matches(query, after)
	switch {
	case oldMatch && !newMatch && total > 0:
		total--
	case !oldMatch && newMatch:
		total++
	}
	return total
}

func (l *List) toggleStar(post app.PostSummary) {
	l.runAsync(func() {
		if _, err := l.callbacks.ToggleStar(post.FeedID, post.GUID); err != nil && l.callbacks.Notify != nil {
			l.callbacks.Notify("error", "无法修改星标："+err.Error())
		}
	})
}

func (l *List) toggleRead(post app.PostSummary) {
	l.runAsync(func() {
		if _, err := l.callbacks.ToggleRead(post.FeedID, post.GUID); err != nil && l.callbacks.Notify != nil {
			l.callbacks.Notify("error", "无法修改已读状态："+err.Error())
		}
	})
}

func (l *List) copyLink(post app.PostSummary) {
	if l.callbacks.CopyLink == nil || post.URL == "" {
		return
	}
	l.callbacks.CopyLink(post.URL)
}

func (l *List) openOriginal(post app.PostSummary) {
	if l.callbacks.OpenLink == nil || post.URL == "" {
		return
	}
	l.runAsync(func() {
		if err := l.callbacks.OpenLink(post.URL); err != nil && l.callbacks.Notify != nil {
			l.callbacks.Notify("error", "无法打开链接："+err.Error())
		}
	})
}

func (l *List) markAllRead(feedID int64) {
	l.mu.Lock()
	window := l.window
	callbacks := l.callbacks
	l.mu.Unlock()
	l.runAsync(func() {
		if callbacks.MarkAllRead != nil {
			callbacks.MarkAllRead(window, feedID)
		}
		if ctx := l.ctx.Load(); ctx != nil {
			ctx.Post(l.reload)
		}
	})
}

func (l *List) reload() {
	l.requestReload(false)
}

// reloadAfterDataChange reloads like reload and asks the load completion to
// restore the scroll position, so a background refresh that inserts articles
// above the viewport does not move what the user is reading.
func (l *List) reloadAfterDataChange() {
	l.requestReload(true)
}

func (l *List) requestReload(preserve bool) {
	if preserve {
		l.preserveScroll = true
		l.pendingRestoreKey = l.anchorKey
		l.pendingRestoreY = l.scroll.Y()
		if count := l.matchCount(); count > pageSize {
			l.reloadLimit = count
		}
	}
	l.forceReload = true
	l.syncLoad()
}

// applyScrollRestore re-anchors the viewport after a data-change
// reload. When the topmost visible post survived the reload, schedule a
// minimal scroll to it; otherwise restore the pre-reload pixel offset and
// let autoLoadMore backfill the deeper pages.
func (l *List) applyScrollRestore() {
	if !l.preserveScroll {
		return
	}
	l.preserveScroll = false
	key := l.pendingRestoreKey
	if key == "" {
		return
	}
	found := slices.ContainsFunc(l.posts.Peek(), func(post app.PostSummary) bool {
		return postRowKey(post) == key
	})
	if found {
		if l.pendingScroll == "" {
			l.pendingScroll = key
		}
		return
	}
	l.scroll.ScrollTo(l.scroll.X(), l.pendingRestoreY)
}

// scheduleReload arms the one-shot debounce that coalesces bursts of
// posts.changed events into a single reload. The timer rides the window's
// clock (Context.After), so it fires on the UI thread and needs no Post.
func (l *List) scheduleReload() {
	if l.reloadCancel != nil {
		return
	}
	l.reloadArmed = true
	l.reloadCancel = ui.Current().After(reloadDebounce, func() {
		l.reloadCancel = nil
		l.reloadAfterDataChange()
	})
}

func (l *List) setSortOrder() {
	l.query.Update(func(query app.PostQuery) app.PostQuery {
		if query.SortOrder == app.SortOrderAscending {
			query.SortOrder = app.SortOrderDescending
		} else {
			query.SortOrder = app.SortOrderAscending
		}
		return query
	})
}

func (l *List) setUnreadOnly(active bool) {
	l.query.Update(func(query app.PostQuery) app.PostQuery {
		query.UnreadOnly = active
		return query
	})
}

func (l *List) setStarredOnly(active bool) {
	l.query.Update(func(query app.PostQuery) app.PostQuery {
		query.StarredOnly = active
		return query
	})
}

func (l *List) setSearchOpen(open bool) {
	l.searchOpen.Set(open)
	if !open {
		if l.searchCancel != nil {
			l.searchCancel()
			l.searchCancel = nil
		}
		l.search.Set("")
		l.setQuerySearch("")
	}
}

func (l *List) setSearchScope(scope int) {
	l.searchScope.Set(scope)
	value := app.SearchScopeTitle
	if scope == 1 {
		value = app.SearchScopeFulltext
	}
	l.query.Update(func(query app.PostQuery) app.PostQuery {
		query.SearchScope = value
		return query
	})
}

// setSearch debounces the typed draft onto the reactive query: a cleared
// input applies at once, anything else lands after the delay through the
// window's clock.
func (l *List) setSearch(value string) {
	if l.searchCancel != nil {
		l.searchCancel()
		l.searchCancel = nil
	}
	query := strings.TrimSpace(value)
	if query == "" {
		l.search.Set(query)
		l.setQuerySearch(query)
		return
	}
	l.searchCancel = ui.Current().After(searchDelay, func() {
		l.searchCancel = nil
		l.search.Set(query)
		l.setQuerySearch(query)
	})
}

func (l *List) setQuerySearch(value string) {
	l.query.Update(func(query app.PostQuery) app.PostQuery {
		query.Search = value
		return query
	})
}

func (l *List) runAsync(operation func()) {
	if operation == nil {
		return
	}
	go operation()
}

// scaledBind keeps a 0.11-design size following the theme's text scale: the
// list's chrome scales with the interface font size, as the webview's did.
func (l *List) scaledBind(theme func() *ui.Theme, size float32) func() float32 {
	return func() float32 { return l.scaled(theme(), size) }
}

func (l *List) scaled(theme *ui.Theme, size float32) float32 {
	return size * theme.FontSize / textSize
}

func postRowBackground(palette guitheme.PostPalette, selected bool) s.Color {
	if selected {
		return palette.Accent
	}
	return palette.Background
}

func postRowKey(post app.PostSummary) string {
	return "post-" + formatPostID(post.FeedID) + "-" + post.GUID
}

// headerTitle names the list header after the tag or feed the reader
// selected.
func headerTitle(snapshot *app.Snapshot) string {
	title := "聚合源"
	if snapshot.CurrentTagID != 0 {
		title = "标签"
		for _, tag := range snapshot.Tags {
			if tag.ID == snapshot.CurrentTagID {
				title = tag.Name
				break
			}
		}
	} else {
		for _, feed := range snapshot.Feeds {
			if feed.ID == snapshot.CurrentFeedID {
				title = feed.Title
				break
			}
		}
	}
	return title
}

// currentUnread counts the selected view's unread articles for the header
// badge.
func currentUnread(snapshot *app.Snapshot) int {
	if snapshot.CurrentTagID != 0 {
		return snapshot.TagUnreads[snapshot.CurrentTagID]
	}
	if snapshot.CurrentFeedID == app.AggregateFeedID {
		return snapshot.Unread
	}
	for _, feed := range snapshot.Feeds {
		if feed.ID == snapshot.CurrentFeedID {
			return feed.Unread
		}
	}
	return 0
}

// feedTitle resolves the subscription title behind a post. Aggregate rows
// show it in the meta line so a mixed stream stays attributable; single-feed
// rows omit it because the header already names the source.
func feedTitle(feeds []app.Feed, id int64) string {
	for _, feed := range feeds {
		if feed.ID == id {
			return feed.Title
		}
	}
	return ""
}

// postsSummariesEqual compares loaded pages for the posts signal, so a
// patch or a reload that lands the same rows wakes nothing.
func postsSummariesEqual(a, b []app.PostSummary) bool {
	return slices.EqualFunc(a, b, postsEqual)
}

func postsEqual(a, b app.PostSummary) bool {
	return a.FeedID == b.FeedID && a.GUID == b.GUID && a.Title == b.Title && a.URL == b.URL &&
		a.Author == b.Author && a.Summary == b.Summary && a.Image == b.Image &&
		a.WordCount == b.WordCount && a.PublishedAt.Equal(b.PublishedAt) && a.FetchedAt.Equal(b.FetchedAt) &&
		a.Read == b.Read && a.Starred == b.Starred && slices.Equal(a.Tags, b.Tags)
}

func formatPostID(id int64) string {
	return strconv.FormatInt(id, 10)
}
