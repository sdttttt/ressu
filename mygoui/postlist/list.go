// Package postlist renders the native article list and its paging controls.
package postlist

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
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
	timeRefresh    = 30 * time.Second
	reloadDebounce = 300 * time.Millisecond
	// minThumbSide skips thumbnails on cards too short to show them.
	minThumbSide = 24
	// thumbRatio sizes the thumbnail below the card's full content height.
	thumbRatio = 0.75
	// maxThumbs bounds the decoded thumbnail cache; reaching it drops the
	// whole cache, and visible rows reload their images on demand.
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

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
// List renders articles with the WebView list's visual contract.
//
// All state below is owned by the main UI thread: View, shortcuts, and draw
// callbacks run there, and asynchronous completions arrive through submit,
// which marshals them onto the main thread. mu guards only the wiring fields
// set once at startup, which events from service goroutines may read before
// Attach runs.
type List struct {
	mu         sync.Mutex
	model      *app.Model
	callbacks  Callbacks
	invalidate func()
	window     *mygo.Window
	pending    []func()

	panePercent   float32
	paneSaveTimer *time.Timer

	posts         []app.PostSummary
	total         int
	loading       bool
	loadedVersion uint64
	loadedFeed    int64
	loadedTag     int64
	loadedQuery   app.PostQuery
	loadVersion   int
	forceReload   bool

	thumbs       map[string]postThumb
	loadingThumb map[string]bool

	appliedPostVersion uint64
	query              app.PostQuery
	search             *ui.Signal[string]
	searchOpen         bool
	searchTimer        *time.Timer
	searchScope        *ui.Signal[int]
	reloadTimer        *time.Timer
	pendingScroll      string
	scroll             *ui.ScrollState

	anchorKey         string
	preserveScroll    bool
	pendingRestoreKey string
	pendingRestoreY   float32
	reloadLimit       int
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
		query:        query,
		search:       ui.NewSignal(""),
		searchScope:  ui.NewSignal(0),
		scroll:       ui.NewScrollState(),
		thumbs:       make(map[string]postThumb),
		loadingThumb: make(map[string]bool),
	}
}

// Attach connects the list to the main window.
func (l *List) Attach(window *mygo.Window) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.window = window
}

// SetInvalidate installs the callback used after asynchronous updates.
func (l *List) SetInvalidate(invalidate func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.invalidate = invalidate
}

// Theme returns the theme used by the article list and splitter.
func (l *List) Theme() *ui.Theme {
	snapshot := l.model.Snapshot()
	return guitheme.PostTheme(snapshot.Theme, snapshot.FontSize, snapshot.UIFontFamily)
}

// SyncLayout copies the mirrored list layout into its splitter.
func (l *List) SyncLayout() {
	snapshot := l.model.Snapshot()
	l.submit(func() {
		l.panePercent = snapshot.ListPercent
		l.redraw()
	})
}

func (l *List) SplitPercent() *float32 {
	return &l.panePercent
}

// SavePanePercent stores the splitter position once the drag settles.
func (l *List) SavePanePercent() {
	percent := l.panePercent
	if l.paneSaveTimer != nil {
		l.paneSaveTimer.Stop()
	}
	callbacks := l.callbacks
	l.paneSaveTimer = time.AfterFunc(paneSaveDelay, func() {
		l.submit(func() {
			l.paneSaveTimer = nil
			callbacks.SetPanePercent(percent)
		})
	})
	l.redraw()
}

// View builds the article list content.
func (l *List) View() {
	l.flushPending()
	snapshot := l.model.Snapshot()
	theme := guitheme.PostTheme(snapshot.Theme, snapshot.FontSize, snapshot.UIFontFamily)
	l.syncState(snapshot)
	l.installShortcuts()

	ui.Themed(theme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// TODO(mygo 1.0): .Background(guitheme.NewPostPalette(*theme).Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(guitheme.NewPostPalette(*theme).Background)).Children(func() {
			l.drawHeader(theme, snapshot)
			l.drawPosts(theme, snapshot)
		})
	})
}

func (l *List) drawHeader(theme *ui.Theme, snapshot app.Snapshot) {
	title := "聚合源"
	tagged := snapshot.CurrentTagID != 0
	if tagged {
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
	palette := guitheme.NewPostPalette(*theme)

	// TODO(mygo 1.0): .Padding(l.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Padding(l.scaled(theme, 8), l.scaled(theme, 12))).Children(func() {
		// TODO(mygo 1.0): .FontSize(l.scaled(theme, 14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .FixedLineHeight(l.scaled(theme, 20)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FixedLineHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(title).
			Style(s.FontSize(l.scaled(theme, 14)), s.FixedLineHeight(l.scaled(theme, 20)), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"))
		// TODO(mygo 1.0): .Margin(l.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Margin(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .GapX(l.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.GapX(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .GapY(l.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.GapY(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Margin(l.scaled(theme, 4), 0, 0, 0), s.Wrap(true), s.GapX(l.scaled(theme, 4)), s.GapY(l.scaled(theme, 4)), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .Gap(l.scaled(theme, 6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Grow(1), s.Align(s.Center), s.Gap(l.scaled(theme, 6))).Children(func() {
				// TODO(mygo 1.0): .FontSize(l.scaled(theme, 11)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .FixedLineHeight(l.scaled(theme, 15)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FixedLineHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(palette.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(strconv.Itoa(l.total)+" 篇").
					Style(s.FontSize(l.scaled(theme, 11)), s.FixedLineHeight(l.scaled(theme, 15)), s.FontFeatures("tnum"), s.TextColor(palette.TextMuted))
				// TODO(mygo 1.0): .Height(l.scaled(theme, 12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(palette.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Width(1), s.Height(l.scaled(theme, 12)), s.Background(palette.Border))
				l.badge(theme, strconv.Itoa(currentUnread(snapshot))+" 未读", palette.Secondary, palette.SecondaryForeground)
			})

			searchLabel := "搜索文章"
			if l.searchOpen {
				searchLabel = "关闭搜索"
			}
			l.iconButton(theme, appicon.Search, searchLabel, l.searchOpen, func() {
				l.setSearchOpen(!l.searchOpen)
			})
			sortIcon := appicon.SortDescending
			sortLabel := "按时间升序排列"
			if l.query.SortOrder == app.SortOrderAscending {
				sortIcon = appicon.SortAscending
				sortLabel = "按时间降序排列"
			}
			l.iconButton(theme, sortIcon, sortLabel, false, func() {
				l.setSortOrder()
			})
			// TODO(mygo 1.0): .Gap(l.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Align(s.Center), s.Gap(l.scaled(theme, 4))).Children(func() {
				unreadLabel := "只看未读"
				if !l.query.UnreadOnly {
					unreadLabel = "显示全部"
				}
				l.iconButton(theme, appicon.Mail, unreadLabel, !l.query.UnreadOnly, func() {
					l.setUnreadOnly(!l.query.UnreadOnly)
				})
				l.iconButton(theme, appicon.Star, "只看星标", l.query.StarredOnly, func() {
					l.setStarredOnly(!l.query.StarredOnly)
				})
			})
			// The mark-all action is scoped to a feed or the aggregate view;
			// the core has no tag-scoped variant, so the tag view leaves the
			// button out rather than clearing every feed's unread.
			if !tagged {
				l.iconButton(theme, appicon.CheckAll, "全部标记为已读", false, func() {
					l.markAllRead(snapshot.CurrentFeedID)
				})
			}
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if l.searchOpen {
			// The post theme makes the control surfaces transparent for
			// the list; the segmented control needs the standard surfaces
			// to read as a control, as in the settings window.
			base := guitheme.New(guitheme.Appearance{Theme: snapshot.Theme, FontSize: snapshot.FontSize, FontFamily: snapshot.UIFontFamily})
			base.FontSize = theme.FontSize
			ui.Themed(base).Children(func() {
				// TODO(mygo1.0 S2): the signal only follows the user's flips; S2 mirrors the model's scope back into it
				scope := ui.Segmented(l.searchScope, "标题", "全文").
					Label("搜索范围").
					Style(s.Margin(l.scaled(theme, 6), 0, 0, 0))
				scope.OnChange(func() { l.setSearchScope(l.searchScope.Peek()) })
			})
			inputLabel := "搜索文章标题"
			placeholder := "搜索标题"
			if l.searchScope.Peek() == 1 {
				inputLabel = "搜索文章全文"
				placeholder = "搜索全文"
			}
			// TODO(mygo1.0 S2): draft stays one-shot here; S2 moves the search draft onto the reactive query
			ui.TextInput(l.search).
				Placeholder(placeholder).
				OnChange(func() { l.setSearch(l.search.Peek()) }).Style(s.Margin(l.scaled(theme, 6), 0, 0, 0), s.Height(l.scaled(theme, 28)), s.Radius(l.scaled(theme, 6)), s.Padding(l.scaled(theme, 2), l.scaled(theme, 8)), s.FontSize(l.scaled(theme, 12)), s.FixedLineHeight(l.scaled(theme, 16)), s.PlaceholderColor(palette.TextMuted)).Label(inputLabel).
				AutoFocus()

		}
	})
	// TODO(mygo 1.0): .Background(palette.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(palette.Border))
}

func (l *List) drawPosts(theme *ui.Theme, snapshot app.Snapshot) {
	// TODO(mygo 1.0): .Padding(l.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	scrollEl := ui.ScrollView().Style(s.Grow(1), s.Padding(l.scaled(theme, 8), l.scaled(theme, 8))).TrackScroll(l.scroll)
	viewport := scrollEl.Bounds()
	anchorKey := ""
	scrollEl.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if l.loading && len(l.posts) == 0 {
			// TODO(mygo 1.0): .Gap(l.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(s.Width(s.Fill), s.Gap(l.scaled(theme, 8))).Children(func() {
				for range 5 {
					l.drawSkeletonRow(theme)
				}
			})
			return
		}

		if len(l.posts) == 0 {
			l.drawEmpty(theme)
			return
		}

		// TODO(mygo 1.0): .Gap(l.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.Gap(l.scaled(theme, 4))).Children(func() {
			for _, post := range l.posts {
				l.drawPost(theme, snapshot, post, viewport, &anchorKey)
			}
			if l.matchCount() < l.total {
				l.drawLoadMore(theme)
			}
		})
	})
	if anchorKey != "" {
		l.anchorKey = anchorKey
	}
	l.autoLoadMore(theme)
}

// autoLoadMore starts the next page once the user scrolls close to the
// bottom of the loaded list, so paging no longer depends on clicking the
// load-more button. The button stays as the fallback for viewports the
// content does not overflow, where no scroll event can reach the bottom.
func (l *List) autoLoadMore(theme *ui.Theme) {
	loading := l.loading
	hasMore := l.matchCount() < l.total
	threshold := l.scaled(theme, 72)
	nearBottom := l.scroll.MaxY() > 0 && l.scroll.Y() >= l.scroll.MaxY()-threshold
	if !loading && hasMore && nearBottom {
		l.loadMore()
	}
}

func (l *List) drawPost(theme *ui.Theme, snapshot app.Snapshot, post app.PostSummary, viewport ui.Rect, frameAnchor *string) {
	palette := guitheme.NewPostPalette(*theme)
	rowKey := postRowKey(post)
	selected := snapshot.CurrentPost.FeedID == post.FeedID && snapshot.CurrentPost.GUID == post.GUID

	// TODO(mygo 1.0): .Padding(l.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Radius(l.scaled(theme, 6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(postRowBackground(palette, selected)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	row := ui.ButtonBase().Key(rowKey).
		Style(s.Width(s.Fill), s.Padding(l.scaled(theme, 8), l.scaled(theme, 10)), s.Radius(l.scaled(theme, 6)), s.Background(postRowBackground(palette, selected)),
			s.Hover(s.Background(palette.Accent.Alpha(0.6))), s.Pressed(s.Scale(0.98)),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 100 * time.Millisecond, Ease: ui.EaseOut}, Colors: true})).
		Label(post.Title)
	bounds := row.Bounds()
	if *frameAnchor == "" {
		if viewport.H > 0 && bounds.H > 0 && bounds.Y+bounds.H > viewport.Y {
			*frameAnchor = rowKey
		}
	}
	side := (bounds.H - 2*l.scaled(theme, 8)) * thumbRatio
	thumb, showThumb := l.thumbFor(post, side)
	row.Children(func() {
		// TODO(mygo 1.0): .Gap(l.scaled(theme, 10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Width(s.Fill), s.Gap(l.scaled(theme, 10))).Children(func() {
			ui.Column().Style(s.Grow(1)).Children(func() {
				titleStyle := []s.Attr{s.FontSize(l.scaled(theme, 13)), s.LineHeight(1.375), s.MaxLines(2), s.Ellipsis("…")}
				if post.Read {
					titleStyle = append(titleStyle, s.TextColor(palette.TextMuted))
				} else {
					titleStyle = append(titleStyle, s.FontWeight(600))
				}
				ui.Text(post.Title).Style(titleStyle...)

				if post.Summary != "" {
					// TODO(mygo 1.0): .Margin(l.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Margin(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .FontSize(l.scaled(theme, 11)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(palette.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(post.Summary).
						Style(s.Margin(l.scaled(theme, 4), 0, 0, 0), s.FontSize(l.scaled(theme, 11)), s.LineHeight(1.625), s.MaxLines(2), s.Ellipsis("…"), s.TextColor(palette.TextMuted))
				}

				// TODO(mygo 1.0): .Margin(l.scaled(theme, 6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Margin(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Gap(l.scaled(theme, 3)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Style(s.Margin(l.scaled(theme, 6), 0, 0, 0), s.Align(s.Center), s.Gap(l.scaled(theme, 3))).Children(func() {
					if !post.Read {
						// TODO(mygo 1.0): .Size(l.scaled(theme, 6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .Radius(l.scaled(theme, 3)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .Background(palette.Primary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(s.NoShrink(true), s.Width(l.scaled(theme, 6)), s.Height(l.scaled(theme, 6)), s.Radius(l.scaled(theme, 3)), s.Background(palette.Primary))
					}
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for index, item := range postMetaItems(snapshot, post) {
						if index > 0 {
							// TODO(mygo 1.0): .FontSize(l.scaled(theme, 10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): .TextColor(palette.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("·").
								Style(s.FontSize(l.scaled(theme, 10)), s.SingleLine(true), s.TextColor(palette.TextMuted))
						}
						metaStyle := []s.Attr{s.SingleLine(true)}
						if item.maxWidth > 0 {
							metaStyle = append(metaStyle, s.MaxWidth(l.scaled(theme, item.maxWidth)))
						}
						if item.shrink {
							metaStyle = append(metaStyle, s.Shrink(1))
						}
						metaStyle = append(metaStyle, s.Ellipsis("…"))
						l.metaText(theme, item.value).Style(metaStyle...)
					}
				})
				if len(post.Tags) > 0 {
					l.drawTagChips(theme, post.Tags)
				}
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if showThumb {
				// TODO(mygo 1.0): .Size(side) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Radius(l.scaled(theme, 6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Image(func() ui.ImageSource { return thumb.source }).
					Fit(ui.Cover).Style(s.Width(side), s.Height(side), s.Radius(l.scaled(theme, 6)), s.AlignSelf(s.Center), s.NoShrink(true))
			}
		})
	})
	row.OnClick(func() {
		selected := post
		l.runAsync(func() {
			snapshot := l.model.Snapshot()
			l.callbacks.Select(selected, l.directionFor(snapshot.CurrentPost, selected))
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
	l.scrollPending(rowKey, row)
}

func (l *List) metaText(theme *ui.Theme, value string) ui.Element {
	// TODO(mygo 1.0): .FontSize(l.scaled(theme, 10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(guitheme.NewPostPalette(*theme).TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Text(value).
		Style(s.FontSize(l.scaled(theme, 10)), s.SingleLine(true), s.TextColor(guitheme.NewPostPalette(*theme).TextMuted), s.FontFeatures("tnum"))
}

// maxTagChips bounds the chips a list row shows; the rest collapse into a
// "+N" counter so a heavily tagged article keeps its row height stable.
const maxTagChips = 3

// drawTagChips draws the row's tag chips as low-saturation capsules under
// the meta line. A post without tags draws no chips line at all.
func (l *List) drawTagChips(theme *ui.Theme, tags []app.TagRef) {
	// TODO(mygo 1.0): .Margin(l.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Margin(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Gap(l.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Margin(l.scaled(theme, 4), 0, 0, 0), s.Align(s.Center), s.Gap(l.scaled(theme, 4))).Children(func() {
		for index, tag := range tags {
			if index >= maxTagChips {
				// TODO(mygo 1.0): .FontSize(l.scaled(theme, 10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(guitheme.NewPostPalette(*theme).TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("+"+strconv.Itoa(len(tags)-maxTagChips)).
					Style(s.FontSize(l.scaled(theme, 10)), s.SingleLine(true), s.FontFeatures("tnum"), s.TextColor(guitheme.NewPostPalette(*theme).TextMuted))
				break
			}
			colors := guitheme.TagChipColors(*theme, tag.Color)
			// TODO(mygo 1.0): .Padding(l.scaled(theme, 2)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Radius(l.scaled(theme, 7)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(colors.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Align(s.Center), s.Padding(l.scaled(theme, 2), l.scaled(theme, 6)), s.Radius(l.scaled(theme, 7)), s.Background(colors.Background)).Children(func() {
				// TODO(mygo 1.0): .FontSize(l.scaled(theme, 10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(colors.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tag.Name).
					Style(s.FontSize(l.scaled(theme, 10)), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(colors.Foreground))
			})
		}
	})
}

// thumbFor returns the decoded thumbnail of post and whether the card draws
// it this frame. side is the square's edge: a share of the card's content
// height from the row's previous-frame bounds. The card height is
// text-driven and stable per post, so sizing the image to it never feeds
// back into the row height.
func (l *List) thumbFor(post app.PostSummary, side float32) (postThumb, bool) {
	if post.Image == "" {
		return postThumb{}, false
	}
	thumb, ok := l.thumbs[post.Image]
	if !ok {
		l.loadThumb(post.Image)
		return postThumb{}, false
	}
	if thumb.missing || side < minThumbSide {
		return postThumb{}, false
	}
	return thumb, true
}

// loadThumb fetches and decodes one article image off the main thread. The
// media cache behind the callback deduplicates downloads and remembers
// failures, so a missing thumbnail is not retried on every frame.
func (l *List) loadThumb(source string) {
	if l.callbacks.Image == nil || l.loadingThumb[source] {
		return
	}
	if len(l.thumbs) >= maxThumbs {
		l.thumbs = make(map[string]postThumb)
	}
	l.loadingThumb[source] = true
	load := l.callbacks.Image
	go func() {
		data, err := load(context.Background(), source)
		thumb := postThumb{missing: err != nil || len(data) == 0}
		if !thumb.missing {
			if decoded, decodeErr := ui.DecodeImage(data); decodeErr != nil {
				thumb = postThumb{missing: true}
			} else {
				thumb = postThumb{source: decoded}
			}
		}
		l.submit(func() {
			delete(l.loadingThumb, source)
			l.thumbs[source] = thumb
		})
	}()
}

// metaItem is one field of a row's meta line, with an optional width cap and
// a shrink flag for the field that yields space first when the row overflows.
type metaItem struct {
	value    string
	maxWidth float32 // zero means no cap
	shrink   bool
}

// postMetaItems collects a row's meta-line fields in display order: the feed
// name when the aggregate view mixes sources, then time and reading length.
// The caller renders them separated by middots.
func postMetaItems(snapshot app.Snapshot, post app.PostSummary) []metaItem {
	items := make([]metaItem, 0, 3)
	if snapshot.CurrentFeedID == app.AggregateFeedID {
		if title := feedTitle(snapshot.Feeds, post.FeedID); title != "" {
			items = append(items, metaItem{value: title, maxWidth: 112})
		}
	}
	items = append(items, metaItem{value: appformat.RelativeTime(post.PublishedAt, snapshot.RelativeStart)})
	if post.WordCount > 0 {
		items = append(items, metaItem{
			value:  appformat.ReadingMinutes(post.WordCount) + " · " + appformat.WordCount(post.WordCount),
			shrink: true,
		})
	}
	return items
}

func (l *List) scrollPending(rowKey string, row ui.Element) {
	pending := l.pendingScroll == rowKey
	if pending {
		l.pendingScroll = ""
	}
	if pending {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{})
	}
}

func (l *List) installShortcuts() {
	c := ui.Current()
	// TODO(mygo1.0 S2): the relative-time refresh needs a real timer channel; S2 re-wires it onto a signal-driven repaint
	c.After(timeRefresh, l.redraw)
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
	return selectionDirection(l.posts, current, post)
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
// wrapping. It runs on the main thread.
func (l *List) SelectNeighbour(delta int, onlyUnread bool) {
	snapshot := l.model.Snapshot()
	direction := 1
	if delta < 0 {
		direction = -1
	}

	if len(l.posts) == 0 {
		return
	}
	current := -1
	for index, post := range l.posts {
		if post.FeedID == snapshot.CurrentPost.FeedID && post.GUID == snapshot.CurrentPost.GUID {
			current = index
			break
		}
	}
	index := 0
	if current >= 0 {
		index = current + direction
	} else if direction < 0 {
		index = len(l.posts) - 1
	}
	for index >= 0 && index < len(l.posts) {
		if !onlyUnread || !l.posts[index].Read {
			break
		}
		index += direction
	}
	if index < 0 || index >= len(l.posts) {
		return
	}
	post := l.posts[index]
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
	l.redraw()
}

func (l *List) activateSelection() {
	snapshot := l.model.Snapshot()
	if len(l.posts) == 0 {
		return
	}
	post := l.posts[0]
	for _, candidate := range l.posts {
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
	for _, candidate := range l.posts {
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

func (l *List) drawLoadMore(theme *ui.Theme) {
	palette := guitheme.NewPostPalette(*theme)
	label := fmt.Sprintf("加载更多（还有 %d 篇）", l.total-l.matchCount())
	if l.loading {
		label = "加载中…"
	}
	// TODO(mygo 1.0): .Margin(l.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Margin(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Height(l.scaled(theme, 36)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Padding(l.scaled(theme, 12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Radius(l.scaled(theme, 6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	button := ui.ButtonBase().Style(s.Margin(l.scaled(theme, 4), 0, 0, 0), s.Width(s.Fill), s.Height(l.scaled(theme, 36)), s.Padding(0, l.scaled(theme, 12)), s.Radius(l.scaled(theme, 6)),
		s.Hover(s.Background(palette.Accent), s.TextColor(palette.AccentForeground))).
		Label(label)
	foreground := palette.TextMuted
	if l.loading {
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		button.Style(ui.LiveOpacity(0.5))
	}
	button.Children(func() {
		// TODO(mygo 1.0): .Gap(l.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(l.scaled(theme, 8))).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if l.loading {
				// TODO(mygo 1.0): .Size(l.scaled(theme, 14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Spinner().
					Style(s.Width(l.scaled(theme, 14)), s.Height(l.scaled(theme, 14)), s.TextColor(foreground))
			}
			// TODO(mygo 1.0): .FontSize(l.scaled(theme, 12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .FixedLineHeight(l.scaled(theme, 16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FixedLineHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).
				Style(s.FontSize(l.scaled(theme, 12)), s.FixedLineHeight(l.scaled(theme, 16)), s.FontWeight(500), s.TextColor(foreground))
		})
	})
	button.Disabled(l.loading)
	button.OnClick(func() {
		l.loadMore()
	})
}

func (l *List) drawEmpty(theme *ui.Theme) {
	palette := guitheme.NewPostPalette(*theme)
	filtered := l.query.UnreadOnly || l.query.StarredOnly
	title := "暂时没有文章"
	hint := "刷新订阅源后再来看看。"
	if filtered {
		title = "没有符合条件的文章"
		hint = "关掉筛选，或者刷新这个订阅源。"
	}
	// TODO(mygo 1.0): .Gap(l.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Padding(l.scaled(theme, 40)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(l.scaled(theme, 8)), s.Padding(l.scaled(theme, 40), l.scaled(theme, 24))).Children(func() {
		// TODO(mygo 1.0): .Size(l.scaled(theme, 36)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(palette.TextMuted.Alpha(0.4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(appicon.File).
			Style(s.Width(l.scaled(theme, 36)), s.Height(l.scaled(theme, 36)), s.TextColor(palette.TextMuted.Alpha(0.4)))
		// TODO(mygo 1.0): .FontSize(l.scaled(theme, 14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .FixedLineHeight(l.scaled(theme, 20)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FixedLineHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(palette.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(title).
			Style(s.FontSize(l.scaled(theme, 14)), s.FixedLineHeight(l.scaled(theme, 20)), s.TextColor(palette.TextMuted))
		// TODO(mygo 1.0): .MaxWidth(l.scaled(theme, 224)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .FontSize(l.scaled(theme, 12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(palette.TextMuted.Alpha(0.7)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(hint).
			Style(s.MaxWidth(l.scaled(theme, 224)), s.FontSize(l.scaled(theme, 12)), s.LineHeight(1.625), s.TextColor(palette.TextMuted.Alpha(0.7)), s.TextAlign(s.Center))
	})
}

func (l *List) drawSkeletonRow(theme *ui.Theme) {
	palette := guitheme.NewPostPalette(*theme)
	// TODO(mygo 1.0): .Gap(l.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Padding(l.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Gap(l.scaled(theme, 8)), s.Padding(l.scaled(theme, 8), l.scaled(theme, 10))).Children(func() {
		// TODO(mygo 1.0): .Height(l.scaled(theme, 14)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(palette.Primary.Alpha(0.1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Height(l.scaled(theme, 14)), s.Width(s.Percent(75.0)), s.Background(palette.Primary.Alpha(0.1)))
		// TODO(mygo 1.0): .Height(l.scaled(theme, 10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(palette.Primary.Alpha(0.1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Height(l.scaled(theme, 10)), s.Width(s.Fill), s.Background(palette.Primary.Alpha(0.1)))
		// TODO(mygo 1.0): .Height(l.scaled(theme, 10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(palette.Primary.Alpha(0.1)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Height(l.scaled(theme, 10)), s.Width(s.Percent(83.0)), s.Background(palette.Primary.Alpha(0.1)))
	})
}

func (l *List) iconButton(

	theme *ui.Theme,
	icon *ui.SVG,
	label string,
	active bool,
	action func(),
) {
	widget.IconButton(guitheme.PostIconButtonColors(guitheme.NewPostPalette(*theme)), widget.IconButtonOptions{
		Icon:     icon,
		Label:    label,
		Size:     l.scaled(theme, 28),
		IconSize: l.scaled(theme, 14),
		Radius:   l.scaled(theme, 6),
		Enabled:  true,
		Active:   active,
		Action:   action,
	})
}

func (l *List) badge(theme *ui.Theme, label string, background, foreground s.Color) {
	// TODO(mygo 1.0): .Height(l.scaled(theme, 16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Padding(l.scaled(theme, 6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().
		Style(s.Height(l.scaled(theme, 16)), s.Padding(0, l.scaled(theme, 6)), s.Radius(999), s.Background(background)).Children(func() {
		// TODO(mygo 1.0): .FontSize(l.scaled(theme, 10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).
			Style(s.FontSize(l.scaled(theme, 10)), s.FontWeight(500), s.FontFeatures("tnum"), s.SingleLine(true), s.TextColor(foreground))
	})
}

func (l *List) syncState(snapshot app.Snapshot) {
	if snapshot.PostSort != "" {
		l.query.SortBy = app.SortField(snapshot.PostSort)
	}
	if snapshot.PostVersion != l.appliedPostVersion {
		l.appliedPostVersion = snapshot.PostVersion
		for index, post := range l.posts {
			if post.FeedID == snapshot.Post.FeedID && post.GUID == snapshot.Post.GUID {
				l.adjustTotal(post, snapshot.Post)
				l.posts[index].Read = snapshot.Post.Read
				l.posts[index].Starred = snapshot.Post.Starred
				break
			}
		}
	}

	changedFeed := snapshot.CurrentFeedID != l.loadedFeed
	changedTag := snapshot.CurrentTagID != l.loadedTag
	changedQuery := l.query != l.loadedQuery
	changedPosts := snapshot.PostsVersion != l.loadedVersion
	needsLoad := l.forceReload || l.loadVersion == 0 || changedFeed || changedTag || changedQuery
	if !needsLoad {
		// A refresh bumps PostsVersion once per completed feed; coalesce
		// that burst into one debounced reload instead of one per feed.
		if changedPosts && !l.loading {
			l.scheduleReload()
		}
		return
	}
	if l.loading {
		return
	}
	l.forceReload = false
	l.loadedFeed = snapshot.CurrentFeedID
	l.loadedTag = snapshot.CurrentTagID
	l.loadedVersion = snapshot.PostsVersion
	l.query.FeedID = snapshot.CurrentFeedID
	l.query.TagID = snapshot.CurrentTagID
	query := l.query
	query.FeedID = snapshot.CurrentFeedID
	query.TagID = snapshot.CurrentTagID
	query.Offset = 0
	query.Limit = pageSize
	if l.reloadLimit > pageSize {
		// A data-change reload fetches enough rows to cover what the user
		// had scrolled through, so the scroll anchor survives the reload.
		query.Limit = l.reloadLimit
		l.reloadLimit = 0
	}
	l.loadedQuery = l.query
	l.loadVersion++
	generation := l.loadVersion
	l.loading = true
	callbacks := l.callbacks
	l.redraw()

	go func() {
		page, err := callbacks.List(query)
		l.submit(func() {
			if generation != l.loadVersion {
				return
			}
			if err == nil {
				l.posts = page.Posts
				l.total = page.Total
				l.applyScrollRestore()
			} else {
				l.preserveScroll = false
			}
			l.loading = false
		})
		if err != nil && callbacks.Notify != nil {
			callbacks.Notify("error", "无法读取文章："+err.Error())
		}
	}()
}

func (l *List) setSortOrder() {
	if l.query.SortOrder == app.SortOrderAscending {
		l.query.SortOrder = app.SortOrderDescending
	} else {
		l.query.SortOrder = app.SortOrderAscending
	}
	l.redraw()
}

func (l *List) setUnreadOnly(active bool) {
	l.query.UnreadOnly = active
	l.redraw()
}

func (l *List) setStarredOnly(active bool) {
	l.query.StarredOnly = active
	l.redraw()
}

func (l *List) setSearchOpen(open bool) {
	l.searchOpen = open
	if !open {
		l.search.Set("")
		l.query.Search = ""
		if l.searchTimer != nil {
			l.searchTimer.Stop()
			l.searchTimer = nil
		}
	}
	l.redraw()
}

func (l *List) setSearchScope(scope int) {
	l.searchScope.Set(scope)
	l.query.SearchScope = app.SearchScopeTitle
	if scope == 1 {
		l.query.SearchScope = app.SearchScopeFulltext
	}
	l.redraw()
}

func (l *List) setSearch(value string) {
	if l.searchTimer != nil {
		l.searchTimer.Stop()
	}
	query := strings.TrimSpace(value)
	if query == "" {
		l.search.Set(query)
		l.query.Search = query
		l.redraw()
		return
	}
	l.searchTimer = time.AfterFunc(searchDelay, func() {
		l.submit(func() {
			l.search.Set(query)
			l.query.Search = query
			l.searchTimer = nil
		})
	})
	l.redraw()
}

func (l *List) loadMore() {
	if l.loading {
		return
	}
	query := l.query
	query.Offset = l.matchCount()
	query.Limit = pageSize
	l.loadVersion++
	generation := l.loadVersion
	l.loading = true
	callbacks := l.callbacks
	l.redraw()

	go func() {
		page, err := callbacks.List(query)
		l.submit(func() {
			if generation != l.loadVersion {
				return
			}
			if err == nil {
				l.posts = append(l.posts, page.Posts...)
				l.total = page.Total
			}
			l.loading = false
		})
		if err != nil && callbacks.Notify != nil {
			callbacks.Notify("error", "无法读取文章："+err.Error())
		}
	}()
}

// matchCount returns how many loaded posts still satisfy the active filters.
// Read or starred state can change in place while the rows stay listed, so
// len(l.posts) is not a valid page offset under an unread/starred filter.
func (l *List) matchCount() int {
	count := 0
	for _, post := range l.posts {
		if l.matches(post) {
			count++
		}
	}
	return count
}

// matches reports whether one post satisfies the active unread/starred
// filters. Search is not part of it: a listed post's title never changes.
func (l *List) matches(post app.PostSummary) bool {
	if l.query.UnreadOnly && post.Read {
		return false
	}
	if l.query.StarredOnly && !post.Starred {
		return false
	}
	return true
}

// adjustTotal reconciles the matched total when one listed post flips
// in or out of the active filters, so the load-more counter stays accurate
// between page fetches.
func (l *List) adjustTotal(before, after app.PostSummary) {
	oldMatch := l.matches(before)
	newMatch := l.matches(after)
	switch {
	case oldMatch && !newMatch && l.total > 0:
		l.total--
	case !oldMatch && newMatch:
		l.total++
	}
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
		l.submit(l.reload)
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
	l.loadedVersion = 0
	l.redraw()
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
	found := false
	for _, post := range l.posts {
		if postRowKey(post) == key {
			found = true
			break
		}
	}
	if found {
		if l.pendingScroll == "" {
			l.pendingScroll = key
		}
		return
	}
	l.scroll.ScrollTo(l.scroll.X(), l.pendingRestoreY)
}

// scheduleReload arms the one-shot debounce that coalesces bursts of
// posts.changed events into a single reload.
func (l *List) scheduleReload() {
	if l.reloadTimer != nil {
		return
	}
	l.reloadTimer = time.AfterFunc(reloadDebounce, func() {
		l.submit(func() {
			l.reloadTimer = nil
			l.reloadAfterDataChange()
		})
	})
}

// submit runs fn on the main thread that owns the list state and redraws
// afterwards. With a window it marshals through window.Update; windowless
// tests queue the update for the next View instead, so state still changes
// only on the thread that builds frames. A destroyed window drops the update:
// the list is gone with it.
func (l *List) submit(fn func()) {
	l.mu.Lock()
	window := l.window
	if window == nil {
		l.pending = append(l.pending, fn)
		l.mu.Unlock()
		return
	}
	l.mu.Unlock()
	if window.IsDestroyed() {
		return
	}
	window.Update(fn)
}

// flushPending applies queued windowless updates at the start of a frame.
func (l *List) flushPending() {
	l.mu.Lock()
	pending := l.pending
	l.pending = nil
	l.mu.Unlock()
	for _, fn := range pending {
		fn()
	}
}

// redraw requests a frame rebuild when the window still exists.
func (l *List) redraw() {
	l.mu.Lock()
	invalidate := l.invalidate
	l.mu.Unlock()
	if invalidate != nil {
		invalidate()
	}
}

func (l *List) runAsync(operation func()) {
	if operation == nil {
		return
	}
	go operation()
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

func currentUnread(snapshot app.Snapshot) int {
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

func formatPostID(id int64) string {
	return strconv.FormatInt(id, 10)
}
