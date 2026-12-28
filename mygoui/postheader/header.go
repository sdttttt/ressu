// Package postheader renders the selected article header.
package postheader

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	appformat "github.com/sdttttt/ressu/mygoui/format"
	appicon "github.com/sdttttt/ressu/mygoui/icon"
	guitheme "github.com/sdttttt/ressu/mygoui/theme"
)

const (
	textSize       = 13
	metaTextSize   = 10
	titleTextSize  = 18
	titleLineCount = 2
)

// Callbacks connects the native article header to application
// actions.
type Callbacks struct {
	ToggleStar      func(feedID int64, guid string) (app.PostSummary, error)
	MarkRead        func(feedID int64, guid string, read bool) error
	OpenLink        func(link string) error
	CopyLink        func(link string)
	ExtractFullText func(feedID int64, guid string) error
	RequestSnapshot func(parent *mygo.Window)
	Notify          func(level, message string)
	AttachTag       func(postRef app.PostRef, tagID int64) error
	OpenAddTag      func(parent *mygo.Window, postRef app.PostRef)
}

// Header renders metadata and actions for the selected article.
//
// The reactive state splits by thread: the extracting signal the view reads
// lives on the UI thread, and tagMenuOpen is an element-owned signal; the
// model stays the access for handler and goroutine code, whose
// app.Model.Snapshot reads are lock-guarded. View takes the snapshot store
// as a parameter (bridge.go) and never reads model.Snapshot() per frame, as
// 0.11 did: the header content rebuilds from the post and feed-title memos
// when either moves, while appearance changes flow through the themed
// function the style attributes read.
type Header struct {
	model     *app.Model
	callbacks Callbacks

	mu     sync.Mutex
	window *mygo.Window

	// extracting backs the full-text action's busy state: set on the UI
	// thread when an extraction starts, cleared from its goroutine through
	// the window (resetExtracting) in place of the 0.11 Invalidate; the
	// write is dropped once the window is gone, so tests without one reset
	// the signal themselves.
	extracting *ui.Signal[bool]

	// runs counts the in-flight handler goroutines (star/read toggles and
	// full-text extraction). Tests wait on it before touching the reactive
	// graph again: a goroutine that reaches the status model lands its store
	// write outside the UI thread when no window is attached, so waiting is
	// the only happens-before edge that keeps the reactive runtime's
	// single-threaded state race-free.
	runs sync.WaitGroup

	// tagMenuOpen backs the tag popover; the popover itself closes it on
	// Escape and an outside press.
	tagMenuOpen *ui.Signal[bool]
}

// New creates the native header above the reading pane.
func New(model *app.Model, callbacks Callbacks) *Header {
	return &Header{
		model:       model,
		callbacks:   callbacks,
		extracting:  ui.NewSignal(false),
		tagMenuOpen: ui.NewSignal(false),
	}
}

// Attach connects the header to the main window for child surfaces.
func (h *Header) Attach(window *mygo.Window) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.window = window
}

// View draws the selected article header, or nothing when no article is
// selected.
func (h *Header) View(st *ui.Store[app.Snapshot]) {
	appearance := st.Select(func(snap *app.Snapshot) guitheme.Appearance {
		return guitheme.Appearance{Theme: snap.Theme, FontSize: snap.FontSize, FontFamily: snap.UIFontFamily}
	})
	theme := func() *ui.Theme {
		a := appearance.Get()
		return guitheme.PostTheme(a.Theme, a.FontSize, a.FontFamily)
	}
	palette := func() guitheme.PostPalette { return guitheme.NewPostPalette(*theme()) }
	// The post and the tag list carry slices, so Select's == is out: their
	// memos compare by fields, the way the post list compares its rows
	// (postlist.postsEqual), so an unchanged echo wakes nothing.
	post := st.SelectFunc(func(snap *app.Snapshot) app.PostSummary { return snap.SelectedPost }, postSummaryEqual)
	feedTitle := st.Select(func(snap *app.Snapshot) string {
		return selectedFeedTitle(*snap, snap.SelectedPost.FeedID)
	})
	tags := st.SelectFunc(func(snap *app.Snapshot) []app.Tag { return snap.Tags }, tagsEqual)

	open := func() bool { return post.Get().GUID != "" }
	ui.Show(open, func() {
		// The 0.11 header drew inside a Themed column padded 12/18 over the
		// post palette background; Themed follows the theme function, so an
		// appearance change re-themes the subtree without a rebuild. The
		// Dynamic inside rebuilds the block when the post or the feed title
		// moves — what the 0.11 per-frame redraw did for it. The attributes
		// that follow the appearance read theme through functions, so they
		// move without the rebuild.
		ui.Themed(theme).Style(s.Width(s.Fill), s.Padding(scaledEdges(theme, 12, 18, 12, 18)),
			s.Background(func() s.Color { return palette().Background })).Children(func() {
			ui.Dynamic(func() {
				p := post.Get()
				// Read here, in the Dynamic's own body: the reads inside the
				// Children bodies below count to the row's build, not to this
				// Dynamic, so a moved feed title or tag list has to wake it
				// from the top.
				title := feedTitle.Get()
				tagList := tags.Get()
				h.drawTitle(theme, p)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(scaledBind(theme, 12))).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						h.drawMeta(theme, p, title)
					})
					ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(scaledBind(theme, 2))).Children(func() {
						h.drawActions(theme, p, tagList)
					})
				})
				h.drawTagChips(theme, p)
			})
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(1),
			s.Background(func() s.Color { return palette().Border }))
	})
}

func (h *Header) drawTitle(theme func() *ui.Theme, post app.PostSummary) {
	palette := func() guitheme.PostPalette { return guitheme.NewPostPalette(*theme()) }
	title := post.Title
	if title == "" {
		title = "无标题"
	}
	lineHeight := scaledBind(theme, 22)
	ui.Text(title).
		Style(s.Width(s.Fill), s.MinHeight(lineHeight), s.MaxHeight(composedMaxHeight(lineHeight)),
			s.FontSize(scaledBind(theme, titleTextSize)), s.FixedLineHeight(lineHeight), s.FontWeight(600),
			s.MaxLines(titleLineCount), s.Wrap(true), s.Ellipsis("…"),
			s.TextColor(func() s.Color { return palette().Foreground }))
}

// composedMaxHeight binds the title block's height cap to the bound line
// height: style has no arithmetic over bound attributes, so the product of
// the two functions is folded by hand.
func composedMaxHeight(lineHeight func() float32) func() float32 {
	return func() float32 { return lineHeight() * titleLineCount }
}

func (h *Header) drawMeta(theme func() *ui.Theme, post app.PostSummary, feedTitle string) {
	palette := func() guitheme.PostPalette { return guitheme.NewPostPalette(*theme()) }
	first := true
	separator := func() {
		if !first {
			ui.Text("·").
				Style(s.NoShrink(true), s.FontSize(scaledBind(theme, metaTextSize)),
					s.TextColor(func() s.Color { return palette().TextMuted.Alpha(0.6) }))
		}
		first = false
	}
	meta := func(value string) {
		if value == "" {
			return
		}
		separator()
		ui.Text(value).
			Style(s.Shrink(1), s.FontSize(scaledBind(theme, metaTextSize)), s.SingleLine(true),
				s.Ellipsis("…"),
				s.TextColor(func() s.Color { return palette().TextMuted }))
	}

	ui.Row().Style(s.Padding(24, 0, 8, 0), s.Width(s.Fill), s.Height(scaledBind(theme, 16)),
		s.Align(s.Center), s.Gap(scaledBind(theme, 6))).Children(func() {
		meta(appformat.DateTime(post.PublishedAt))
		meta(post.Author)
		if post.WordCount > 0 {
			meta(appformat.ReadingMinutes(post.WordCount) + " · " + appformat.WordCount(post.WordCount))
		}
		if feedTitle != "" {
			separator()
			ui.Row().Style(s.Shrink(1), s.MaxWidth(scaledBind(theme, 160)), s.Height(scaledBind(theme, 16)),
				s.Align(s.Center), s.Padding(scaledEdges(theme, 0, 6, 0, 6)), s.Radius(scaledBind(theme, 8)),
				s.Background(func() s.Color { return palette().Secondary })).Children(func() {
				ui.Text(feedTitle).
					Style(s.FontSize(scaledBind(theme, 10)), s.SingleLine(true), s.Ellipsis("…"),
						s.TextColor(func() s.Color { return palette().SecondaryForeground }))
			})
		}
	})
}

func (h *Header) drawActions(theme func() *ui.Theme, post app.PostSummary, tags []app.Tag) {
	starIcon := appicon.Star
	starLabel := "加星标"
	if post.Starred {
		starIcon = appicon.StarFilled
		starLabel = "取消星标"
	}
	h.iconButton(theme, starIcon, starLabel, post.Starred, always, func() {
		h.toggleStar(post)
	})

	readIcon := appicon.Mail
	readLabel := "标记为已读"
	read := true
	if post.Read {
		readIcon = appicon.MailOpen
		readLabel = "标记为未读"
		read = false
	}
	h.iconButton(theme, readIcon, readLabel, false, always, func() {
		h.markRead(post, read)
	})
	h.iconButton(theme, appicon.ExternalLink, "打开原文", false, static(post.URL != ""), func() {
		h.openOriginal(post)
	})
	h.iconButton(theme, appicon.Copy, "复制链接", false, static(post.URL != ""), func() {
		h.copyLink(post)
	})
	// The busy signal rides the enabled predicate: while an extraction
	// runs the action stays dimmed and clicks land nowhere, which the
	// handler's guard then confirms.
	h.iconButton(theme, appicon.BookOpen, "提取全文", false, func() bool {
		return post.URL != "" && !h.extracting.Get()
	}, func() {
		h.extractFullText(post)
	})
	h.iconButton(theme, appicon.Camera, "生成快照", false, static(h.callbacks.RequestSnapshot != nil), func() {
		h.mu.Lock()
		window := h.window
		h.mu.Unlock()
		h.callbacks.RequestSnapshot(window)
	})

	// The tag button opens the popover listing every stored tag; the
	// popover closes itself through the same signal, so no pressed-state
	// bookkeeping is kept beyond the signal the framework toggles.
	addTags := h.iconButton(theme, appicon.Plus, "添加标签", false, static(h.callbacks.AttachTag != nil), func() {
		h.tagMenuOpen.Set(!h.tagMenuOpen.Peek())
	})
	ui.Popover(addTags, h.tagMenuOpen, func(ui.Element) {
		h.drawTagPicker(theme, tags, post)
	})
}

// drawTagPicker draws the tag popover: every stored tag, with the tags the
// article already carries checked and inert, then the entry that opens the
// tag creation window and attaches the result to the article. The popover
// builds its content when it opens, so the tag list is the one on show at
// that moment.
func (h *Header) drawTagPicker(theme func() *ui.Theme, tags []app.Tag, post app.PostSummary) {
	carried := make(map[int64]bool, len(post.Tags))
	for _, tag := range post.Tags {
		carried[tag.ID] = true
	}
	postRef := app.PostRef{FeedID: post.FeedID, GUID: post.GUID}

	ui.Column().Style(s.Width(216), s.Padding(scaledBind(theme, 6)),
		s.Gap(scaledBind(theme, 2))).Children(func() {
		if len(tags) == 0 {
			ui.Text("还没有标签").
				Style(s.FontSize(scaledBind(theme, 12)),
					s.Padding(scaledEdges(theme, 8, 8, 4, 8)),
					s.TextColor(func() s.Color { return theme().TextMuted }))
		}
		for _, tag := range tags {
			attached := carried[tag.ID]
			row := ui.ButtonBase().
				Key("header-tag-"+strconv.FormatInt(tag.ID, 10)).
				Style(s.Width(s.Fill), s.Height(scaledBind(theme, 28)),
					s.Padding(scaledEdges(theme, 8, 8, 8, 8)), s.Radius(scaledBind(theme, 6))).
				Disabled(attached).
				Label(tag.Name)
			row.Children(func() {
				dot := func() s.Color {
					if color, ok := guitheme.TagSwatch(tag.Color); ok {
						return color
					}
					return theme().TextMuted
				}
				ui.Box().Style(s.NoShrink(true), s.Width(scaledBind(theme, 8)), s.Height(scaledBind(theme, 8)),
					s.Radius(scaledBind(theme, 4)), s.Background(dot))
				ui.Text(tag.Name).Style(s.Grow(1), s.MinWidth(0), s.PaddingStart(scaledBind(theme, 8)),
					s.FontSize(scaledBind(theme, 12)), s.SingleLine(true), s.Ellipsis("…"))
				if attached {
					ui.Icon(appicon.Check).Style(s.NoShrink(true), s.Width(scaledBind(theme, 12)),
						s.Height(scaledBind(theme, 12)),
						s.TextColor(func() s.Color { return theme().AccentText }))
				}
			})
			row.OnClick(func() {
				h.tagMenuOpen.Set(false)
				h.attachTag(postRef, tag.ID)
			})
		}

		if len(tags) > 0 {
			ui.Box().Style(s.Width(s.Fill), s.Height(1),
				s.Margin(scaledEdges(theme, 4, 0, 0, 0)),
				s.Background(func() s.Color { return theme().Border }))
		}
		create := ui.ButtonBase().
			Style(s.Width(s.Fill), s.Height(scaledBind(theme, 28)),
				s.Padding(scaledEdges(theme, 8, 8, 8, 8)), s.Radius(scaledBind(theme, 6))).
			Label("新建标签…")
		create.Children(func() {
			ui.Icon(appicon.Plus).Style(s.NoShrink(true), s.Width(scaledBind(theme, 12)),
				s.Height(scaledBind(theme, 12)),
				s.TextColor(func() s.Color { return theme().TextMuted }))
			ui.Text("新建标签…").Style(s.Grow(1), s.MinWidth(0), s.PaddingStart(scaledBind(theme, 8)),
				s.FontSize(scaledBind(theme, 12)), s.SingleLine(true), s.Ellipsis("…"))
		})
		create.OnClick(func() {
			if h.callbacks.OpenAddTag == nil {
				return
			}
			h.mu.Lock()
			window := h.window
			h.mu.Unlock()
			h.tagMenuOpen.Set(false)
			h.callbacks.OpenAddTag(window, postRef)
		})
	})
}

// drawTagChips draws the chips of the tags the article carries, under the
// meta line. Chips are display-only: post tags grow but never shrink, so
// there is no detach affordance here.
func (h *Header) drawTagChips(theme func() *ui.Theme, post app.PostSummary) {
	if len(post.Tags) == 0 {
		return
	}
	ui.Row().Style(s.Width(s.Fill), s.Margin(scaledEdges(theme, 8, 0, 0, 0)), s.Wrap(true),
		s.GapX(scaledBind(theme, 4)), s.GapY(scaledBind(theme, 4)), s.Align(s.Center)).Children(func() {
		for _, tag := range post.Tags {
			h.drawTagChip(theme, tag)
		}
	})
}

// drawTagChip draws one display-only tag chip.
func (h *Header) drawTagChip(theme func() *ui.Theme, tag app.TagRef) {
	colors := func() guitheme.TagColors { return guitheme.TagChipColors(*theme(), tag.Color) }
	ui.Row().Style(s.Align(s.Center), s.Gap(scaledBind(theme, 4)),
		s.Padding(scaledEdges(theme, 2, 6, 2, 6)), s.Radius(scaledBind(theme, 7)),
		s.Background(func() s.Color { return colors().Background })).Children(func() {
		ui.Text(tag.Name).
			Style(s.FontSize(scaledBind(theme, 10)), s.SingleLine(true), s.MaxWidth(scaledBind(theme, 120)),
				s.Ellipsis("…"), s.TextColor(func() s.Color { return colors().Foreground }))
	})
}

func (h *Header) attachTag(postRef app.PostRef, tagID int64) {
	if h.callbacks.AttachTag == nil {
		return
	}
	go func() {
		if err := h.callbacks.AttachTag(postRef, tagID); err != nil {
			h.notify("挂载标签失败")
		}
	}()
}

// iconButton draws one header action. The widget.IconButton colors carry
// hover and pressed looks, which mygo cannot bind and the Dynamic rebuild
// around the actions re-lands when the appearance moves; the busy-driven
// actions need an enabled predicate that follows signals, which the
// framework Disabled accepts, so the header carries its own construction.
func (h *Header) iconButton(
	theme func() *ui.Theme,
	icon *ui.SVG,
	label string,
	accent bool,
	enabled func() bool,
	action func(),
) ui.Element {
	palette := func() guitheme.PostPalette { return guitheme.NewPostPalette(*theme()) }
	colors := guitheme.PostIconButtonColors(palette())
	colors.Rest = palette().TextMuted
	iconColor := colors.Rest
	if accent {
		iconColor = colors.Accent
	}
	size := scaledBind(theme, 28)
	iconSize := scaledBind(theme, 14)
	button := ui.ButtonBase().
		Style(s.Width(size), s.Height(size), s.Radius(scaledBind(theme, 6)), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent),
			s.Hover(s.Background(colors.HoverBackground)),
			s.Pressed(s.Background(colors.PressedBackground))).
		Label(label).
		Tooltip(label).
		Disabled(func() bool { return !enabled() })

	button.Children(func() {
		ui.Icon(icon).Style(s.Width(iconSize), s.Height(iconSize),
			s.TextColor(func() s.Color { return iconColor }),
			s.Hover(s.TextColor(colors.Hover)), s.Pressed(s.TextColor(colors.Hover)))
	})
	// The 0.11 disabled icon button dimmed through LiveOpacity; opacity is
	// a style attribute now, following the predicate like Disabled does.
	button.Style(s.Opacity(func() float32 {
		if enabled() {
			return 1
		}
		return colors.DisabledOpacity
	}))
	button.OnClick(func() {
		if enabled() {
			action()
		}
	})
	return button
}

func (h *Header) toggleStar(post app.PostSummary) {
	if h.callbacks.ToggleStar == nil {
		return
	}
	h.goAsync(func() {
		if _, err := h.callbacks.ToggleStar(post.FeedID, post.GUID); err != nil {
			h.notify("更新星标失败")
		}
	})
}

// goAsync runs fn on its own goroutine and counts it in runs, so tests can
// wait for every in-flight handler before touching the reactive graph
// again.
func (h *Header) goAsync(fn func()) {
	h.runs.Add(1)
	go func() {
		defer h.runs.Done()
		fn()
	}()
}

func (h *Header) markRead(post app.PostSummary, read bool) {
	if h.callbacks.MarkRead == nil {
		return
	}
	h.goAsync(func() {
		if err := h.callbacks.MarkRead(post.FeedID, post.GUID, read); err != nil {
			h.notify("更新阅读状态失败")
		}
	})
}

func (h *Header) openOriginal(post app.PostSummary) {
	if h.callbacks.OpenLink == nil || post.URL == "" {
		return
	}
	go func() {
		if err := h.callbacks.OpenLink(post.URL); err != nil {
			h.notify("打开原文失败")
		}
	}()
}

func (h *Header) copyLink(post app.PostSummary) {
	if h.callbacks.CopyLink == nil || post.URL == "" {
		return
	}
	h.callbacks.CopyLink(post.URL)
}

// extractFullText pulls the readable body of the article page and
// broadcasts it to the reading pane. A second click while one extraction
// runs is ignored: the busy signal both dims the action and guards here.
func (h *Header) extractFullText(post app.PostSummary) {
	extract := h.callbacks.ExtractFullText
	if extract == nil || post.URL == "" {
		return
	}
	if h.extracting.Get() {
		return
	}
	h.extracting.Set(true)
	h.goAsync(func() {
		err := extract(post.FeedID, post.GUID)
		h.resetExtracting()
		// A cancelled run means the reader moved to another article; the
		// queue stopped it and no failure toast is due.
		if err != nil && !errors.Is(err, context.Canceled) {
			h.notify("提取全文失败")
		}
	})
}

// resetExtracting clears the busy signal from the extraction goroutine,
// queuing the write through the attached window. Without a window there is
// no view left to un-dim, so the write is dropped: unlike running the
// closure inline, this never writes a signal on the calling goroutine,
// where it would race the reactive runtime's single-threaded state (the
// same reason Context.Post drops its payload once a window is destroyed).
func (h *Header) resetExtracting() {
	h.mu.Lock()
	window := h.window
	h.mu.Unlock()
	if window == nil || window.IsDestroyed() {
		return
	}
	window.Update(func() { h.extracting.Set(false) })
}

func (h *Header) notify(message string) {
	if h.callbacks.Notify != nil {
		h.callbacks.Notify("error", message)
	}
}

// scaledBind binds a scaled size to the appearance the theme function
// reads, the way the post list scales its geometry.
func scaledBind(theme func() *ui.Theme, size float32) func() float32 {
	return func() float32 { return size * theme().FontSize / textSize }
}

// scaledEdges binds a four-edge padding or margin to the appearance the
// theme function reads: the shorthand's extra sides take plain floats, so
// a fully scaled set folds into one Edges the framework follows.
func scaledEdges(theme func() *ui.Theme, top, right, bottom, left float32) func() s.Edges {
	return func() s.Edges {
		scale := theme().FontSize / textSize
		return s.Pad(top*scale, right*scale, bottom*scale, left*scale)
	}
}

func always() bool { return true }

func static(value bool) func() bool { return func() bool { return value } }

// postSummaryEqual compares post memos by field: SelectedPost carries a tag
// slice, so the framework's == cannot read it.
func postSummaryEqual(a, b app.PostSummary) bool {
	return a.FeedID == b.FeedID && a.GUID == b.GUID && a.Title == b.Title && a.URL == b.URL &&
		a.Author == b.Author && a.Summary == b.Summary && a.Image == b.Image &&
		a.WordCount == b.WordCount && a.PublishedAt.Equal(b.PublishedAt) && a.FetchedAt.Equal(b.FetchedAt) &&
		a.Read == b.Read && a.Starred == b.Starred && slices.Equal(a.Tags, b.Tags)
}

// tagsEqual compares stored-tag memos by field: Tag carries keywords.
func tagsEqual(a, b []app.Tag) bool {
	return slices.EqualFunc(a, b, func(x, y app.Tag) bool {
		return x.ID == y.ID && x.Name == y.Name && x.Color == y.Color &&
			slices.Equal(x.Keywords, y.Keywords) && x.CreatedAt.Equal(y.CreatedAt)
	})
}

func selectedFeedTitle(snapshot app.Snapshot, feedID int64) string {
	for _, feed := range snapshot.Feeds {
		if feed.ID == feedID {
			return feed.Title
		}
	}
	return ""
}
