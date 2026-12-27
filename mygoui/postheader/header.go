// Package postheader renders the selected article header.
package postheader

import (
	"context"
	"errors"
	"strconv"
	"sync"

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
type Header struct {
	model     *app.Model
	callbacks Callbacks

	mu          sync.Mutex
	window      *mygo.Window
	extracting  bool
	tagMenuOpen ui.Signal[bool]
}

// New creates the native header above the reading pane.
func New(model *app.Model, callbacks Callbacks) *Header {
	return &Header{model: model, callbacks: callbacks}
}

// Attach connects the header to the main window for child surfaces.
func (h *Header) Attach(window *mygo.Window) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.window = window
}

// View draws the selected article header, or nothing when no article is
// selected.
func (h *Header) View() {
	snapshot := h.model.Snapshot()
	post := snapshot.SelectedPost
	if post.GUID == "" {
		return
	}

	theme := guitheme.PostTheme(snapshot.Theme, snapshot.FontSize, snapshot.UIFontFamily)
	palette := guitheme.NewPostPalette(*theme)
	ui.Themed(theme).Style(s.Width(s.Fill)).Children(func() {
		// TODO(mygo 1.0): .Padding(h.scaled(theme, 12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(palette.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.Padding(h.scaled(theme, 12), h.scaled(theme, 18), h.scaled(theme, 12), h.scaled(theme, 18)), s.Background(palette.Background)).Children(func() {
			h.drawTitle(theme, post)
			// TODO(mygo 1.0): .Gap(h.scaled(theme, 12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(h.scaled(theme, 12))).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					h.drawMeta(theme, snapshot, post)
				})
				// TODO(mygo 1.0): .Gap(h.scaled(theme, 2)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(h.scaled(theme, 2))).Children(func() {
					h.drawActions(theme, snapshot, post)
				})
			})
			h.drawTagChips(theme, post)
		})
	})
	// TODO(mygo 1.0): .Background(palette.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(palette.Border))
}

func (h *Header) drawTitle(theme *ui.Theme, post app.PostSummary) {
	palette := guitheme.NewPostPalette(*theme)
	title := post.Title
	if title == "" {
		title = "无标题"
	}
	lineHeight := h.scaled(theme, 22)
	// TODO(mygo 1.0): .MinHeight(lineHeight) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .MaxHeight(lineHeight * titleLineCount) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .FontSize(h.scaled(theme, titleTextSize)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .FixedLineHeight(lineHeight) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FixedLineHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(palette.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(title).
		Style(s.Width(s.Fill), s.MinHeight(lineHeight), s.MaxHeight(lineHeight*titleLineCount), s.FontSize(h.scaled(theme, titleTextSize)), s.FixedLineHeight(lineHeight), s.FontWeight(600), s.MaxLines(titleLineCount), s.Ellipsis("…"), s.TextColor(palette.Foreground))
}

func (h *Header) drawMeta(

	theme *ui.Theme,
	snapshot app.Snapshot,
	post app.PostSummary,
) {
	palette := guitheme.NewPostPalette(*theme)
	first := true
	separator := func() {
		if !first {
			// TODO(mygo 1.0): .FontSize(h.scaled(theme, metaTextSize)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(palette.TextMuted.Alpha(0.6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("·").
				Style(s.NoShrink(true), s.FontSize(h.scaled(theme, metaTextSize)), s.TextColor(palette.TextMuted.Alpha(0.6)))
		}
		first = false
	}
	meta := func(value string) {
		if value == "" {
			return
		}
		separator()
		// TODO(mygo 1.0): .FontSize(h.scaled(theme, metaTextSize)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(palette.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(value).
			Style(s.Shrink(1), s.FontSize(h.scaled(theme, metaTextSize)), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(palette.TextMuted))
	}

	// TODO(mygo 1.0): .Height(h.scaled(theme, 16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Gap(h.scaled(theme, 6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Padding(24, 0, 8, 0), s.Width(s.Fill), s.Height(h.scaled(theme, 16)), s.Align(s.Center), s.Gap(h.scaled(theme, 6))).Children(func() {
		meta(appformat.DateTime(post.PublishedAt))
		meta(post.Author)
		if post.WordCount > 0 {
			meta(appformat.ReadingMinutes(post.WordCount) + " · " + appformat.WordCount(post.WordCount))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if feedTitle := selectedFeedTitle(snapshot, post.FeedID); feedTitle != "" {
			separator()
			// TODO(mygo 1.0): .MaxWidth(h.scaled(theme, 160)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Height(h.scaled(theme, 16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Padding(h.scaled(theme, 6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Radius(h.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(palette.Secondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Shrink(1), s.MaxWidth(h.scaled(theme, 160)), s.Height(h.scaled(theme, 16)), s.Align(s.Center), s.Padding(0, h.scaled(theme, 6)), s.Radius(h.scaled(theme, 8)), s.Background(palette.Secondary)).Children(func() {
				// TODO(mygo 1.0): .FontSize(h.scaled(theme, 10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(palette.SecondaryForeground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(feedTitle).
					Style(s.FontSize(h.scaled(theme, 10)), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(palette.SecondaryForeground))
			})
		}
	})
}

func (h *Header) drawActions(theme *ui.Theme, snapshot app.Snapshot, post app.PostSummary) {
	starIcon := appicon.Star
	starLabel := "加星标"
	if post.Starred {
		starIcon = appicon.StarFilled
		starLabel = "取消星标"
	}
	h.iconButton(theme, starIcon, starLabel, post.Starred, true, func() {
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
	h.iconButton(theme, readIcon, readLabel, false, true, func() {
		h.markRead(post, read)
	})
	h.iconButton(theme, appicon.ExternalLink, "打开原文", false, post.URL != "", func() {
		h.openOriginal(post)
	})
	h.iconButton(theme, appicon.Copy, "复制链接", false, post.URL != "", func() {
		h.copyLink(post)
	})
	h.iconButton(theme, appicon.BookOpen, "提取全文", false, post.URL != "" && !h.isExtracting(), func() {
		h.extractFullText(post)
	})
	h.iconButton(theme, appicon.Camera, "生成快照", false, h.callbacks.RequestSnapshot != nil, func() {
		h.mu.Lock()
		window := h.window
		h.mu.Unlock()
		h.callbacks.RequestSnapshot(window)
	})

	// The tag button opens the popover listing every stored tag; the
	// callback that toggles the popover state keeps the button's own
	// pressed affordance, like the sidebar's search button.
	addTags := h.iconButton(theme, appicon.Plus, "添加标签", false, h.callbacks.AttachTag != nil, func() {
		h.mu.Lock()
		open := !h.tagMenuOpen.Get()
		h.mu.Unlock()
		h.tagMenuOpen.Set(open)
	})
	ui.Popover(addTags, &h.tagMenuOpen, func(ui.Element) {
		h.drawTagPicker(theme, snapshot, post)
	})
}

// drawTagPicker draws the tag popover: every stored tag, with the tags the
// article already carries checked and inert, then the entry that opens the
// tag creation window and attaches the result to the article.
func (h *Header) drawTagPicker(theme *ui.Theme, snapshot app.Snapshot, post app.PostSummary) {
	carried := make(map[int64]bool, len(post.Tags))
	for _, tag := range post.Tags {
		carried[tag.ID] = true
	}
	postRef := app.PostRef{FeedID: post.FeedID, GUID: post.GUID}

	// TODO(mygo 1.0): .Padding(h.scaled(theme, 6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Gap(h.scaled(theme, 2)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(216), s.Padding(h.scaled(theme, 6)), s.Gap(h.scaled(theme, 2))).Children(func() {
		if len(snapshot.Tags) == 0 {
			// TODO(mygo 1.0): .FontSize(h.scaled(theme, 12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Padding(h.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("还没有标签").
				Style(s.FontSize(h.scaled(theme, 12)), s.Padding(h.scaled(theme, 8), h.scaled(theme, 8), h.scaled(theme, 4), h.scaled(theme, 8)), s.TextColor(theme.TextMuted))
		}
		for _, tag := range snapshot.Tags {
			attached := carried[tag.ID]
			// TODO(mygo 1.0): .Height(h.scaled(theme, 28)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Padding(h.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Radius(h.scaled(theme, 6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			row := ui.ButtonBase().
				Key("header-tag-"+strconv.FormatInt(tag.ID, 10)).
				Style(s.Width(s.Fill), s.Height(h.scaled(theme, 28)), s.Padding(h.scaled(theme, 8), h.scaled(theme, 8)), s.Radius(h.scaled(theme, 6))).
				Disabled(attached).
				Label(tag.Name)
			row.Children(func() {
				dot := theme.TextMuted
				if color, ok := guitheme.TagSwatch(tag.Color); ok {
					dot = color
				}
				// TODO(mygo 1.0): .Size(h.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Radius(h.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(dot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.NoShrink(true), s.Width(h.scaled(theme, 8)), s.Height(h.scaled(theme, 8)), s.Radius(h.scaled(theme, 4)), s.Background(dot))
				// TODO(mygo 1.0): .PaddingStart(h.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.PaddingStart(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .FontSize(h.scaled(theme, 12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(tag.Name).Style(s.Grow(1), s.MinWidth(0), s.PaddingStart(h.scaled(theme, 8)), s.FontSize(h.scaled(theme, 12)), s.SingleLine(true), s.Ellipsis("…"))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if attached {
					// TODO(mygo 1.0): .Size(h.scaled(theme, 12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(theme.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(appicon.Check).Style(s.NoShrink(true), s.Width(h.scaled(theme, 12)), s.Height(h.scaled(theme, 12)), s.TextColor(theme.AccentText))
				}
			})
			// TODO(mygo 1.0): this handler changes h.tagMenuOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			row.OnClick(func() {
				h.mu.Lock()
				h.tagMenuOpen.Set(false)
				h.mu.Unlock()
				h.attachTag(postRef, tag.ID)
			})
		}

		if len(snapshot.Tags) > 0 {
			// TODO(mygo 1.0): .Margin(h.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Margin(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(h.scaled(theme, 4), 0, 0, 0), s.Background(theme.Border))
		}
		// TODO(mygo 1.0): .Height(h.scaled(theme, 28)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Padding(h.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Radius(h.scaled(theme, 6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		create := ui.ButtonBase().
			Style(s.Width(s.Fill), s.Height(h.scaled(theme, 28)), s.Padding(h.scaled(theme, 8), h.scaled(theme, 8)), s.Radius(h.scaled(theme, 6))).
			Label("新建标签…")
		create.Children(func() {
			// TODO(mygo 1.0): .Size(h.scaled(theme, 12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(appicon.Plus).Style(s.NoShrink(true), s.Width(h.scaled(theme, 12)), s.Height(h.scaled(theme, 12)), s.TextColor(theme.TextMuted))
			// TODO(mygo 1.0): .PaddingStart(h.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.PaddingStart(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .FontSize(h.scaled(theme, 12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("新建标签…").Style(s.Grow(1), s.MinWidth(0), s.PaddingStart(h.scaled(theme, 8)), s.FontSize(h.scaled(theme, 12)), s.SingleLine(true), s.Ellipsis("…"))
		})
		create.OnClick(func() {
			if h.callbacks.OpenAddTag == nil {
				return
			}
			h.mu.Lock()
			window := h.window
			open := h.callbacks.OpenAddTag
			h.mu.Unlock()
			h.mu.Lock()
			h.tagMenuOpen.Set(false)
			h.mu.Unlock()
			open(window, postRef)
		})
	})
}

// drawTagChips draws the chips of the tags the article carries, under the
// meta line. Chips are display-only: post tags grow but never shrink, so
// there is no detach affordance here.
func (h *Header) drawTagChips(theme *ui.Theme, post app.PostSummary) {
	if len(post.Tags) == 0 {
		return
	}
	// TODO(mygo 1.0): .Margin(h.scaled(theme, 8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Margin(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .GapX(h.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.GapX(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .GapY(h.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.GapY(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Width(s.Fill), s.Margin(h.scaled(theme, 8), 0, 0, 0), s.Wrap(true), s.GapX(h.scaled(theme, 4)), s.GapY(h.scaled(theme, 4)), s.Align(s.Center)).Children(func() {
		for _, tag := range post.Tags {
			h.drawTagChip(theme, tag)
		}
	})
}

// drawTagChip draws one display-only tag chip.
func (h *Header) drawTagChip(theme *ui.Theme, tag app.TagRef) {
	colors := guitheme.TagChipColors(*theme, tag.Color)
	// TODO(mygo 1.0): .Gap(h.scaled(theme, 4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Padding(h.scaled(theme, 2)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Radius(h.scaled(theme, 7)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(colors.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(s.Align(s.Center), s.Gap(h.scaled(theme, 4)), s.Padding(h.scaled(theme, 2), h.scaled(theme, 6)), s.Radius(h.scaled(theme, 7)), s.Background(colors.Background)).Children(func() {
		// TODO(mygo 1.0): .FontSize(h.scaled(theme, 10)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .MaxWidth(h.scaled(theme, 120)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(colors.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(tag.Name).
			Style(s.FontSize(h.scaled(theme, 10)), s.SingleLine(true), s.MaxWidth(h.scaled(theme, 120)), s.Ellipsis("…"), s.TextColor(colors.Foreground))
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

func (h *Header) iconButton(

	theme *ui.Theme,
	icon *ui.SVG,
	label string,
	accent bool,
	enabled bool,
	action func(),
) ui.Element {
	palette := guitheme.NewPostPalette(*theme)
	colors := guitheme.PostIconButtonColors(palette)
	colors.Rest = palette.TextMuted
	return widget.IconButton(colors, widget.IconButtonOptions{
		Icon:     icon,
		Label:    label,
		Size:     h.scaled(theme, 28),
		IconSize: h.scaled(theme, 14),
		Radius:   h.scaled(theme, 6),
		Enabled:  enabled,
		Accent:   accent,
		Action:   action,
	})
}

func (h *Header) toggleStar(post app.PostSummary) {
	if h.callbacks.ToggleStar == nil {
		return
	}
	go func() {
		if _, err := h.callbacks.ToggleStar(post.FeedID, post.GUID); err != nil {
			h.notify("更新星标失败")
		}
	}()
}

func (h *Header) markRead(post app.PostSummary, read bool) {
	if h.callbacks.MarkRead == nil {
		return
	}
	go func() {
		if err := h.callbacks.MarkRead(post.FeedID, post.GUID, read); err != nil {
			h.notify("更新阅读状态失败")
		}
	}()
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

// isExtracting reports whether a full-text extraction is in flight.
func (h *Header) isExtracting() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.extracting
}

// extractFullText pulls the readable body of the article page and
// broadcasts it to the reading pane. A second click while one extraction
// runs is ignored.
func (h *Header) extractFullText(post app.PostSummary) {
	extract := h.callbacks.ExtractFullText
	if extract == nil || post.URL == "" {
		return
	}
	h.mu.Lock()
	if h.extracting {
		h.mu.Unlock()
		return
	}
	h.extracting = true
	window := h.window
	h.mu.Unlock()
	if window != nil && !window.IsDestroyed() {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		window.Invalidate()
	}
	go func() {
		err := extract(post.FeedID, post.GUID)
		h.mu.Lock()
		h.extracting = false
		h.mu.Unlock()
		if window != nil && !window.IsDestroyed() {
			window.Invalidate()
		}
		// A cancelled run means the reader moved to another article; the
		// queue stopped it and no failure toast is due.
		if err != nil && !errors.Is(err, context.Canceled) {
			h.notify("提取全文失败")
		}
	}()
}

func (h *Header) notify(message string) {
	if h.callbacks.Notify != nil {
		h.callbacks.Notify("error", message)
	}
}

func (h *Header) scaled(theme *ui.Theme, size float32) float32 {
	return size * theme.FontSize / textSize
}

func selectedFeedTitle(snapshot app.Snapshot, feedID int64) string {
	for _, feed := range snapshot.Feeds {
		if feed.ID == feedID {
			return feed.Title
		}
	}
	return ""
}
