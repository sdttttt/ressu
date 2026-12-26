// Package postheader renders the selected article header.
package postheader

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/egoist/mygo"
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
	DetachTag       func(postRef app.PostRef, tagID int64) error
	OpenAddTag      func(parent *mygo.Window, postRef app.PostRef)
}

// Header renders metadata and actions for the selected article.
type Header struct {
	model     *app.Model
	callbacks Callbacks

	mu          sync.Mutex
	window      *mygo.Window
	extracting  bool
	tagMenuOpen bool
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
func (h *Header) View(c *ui.Context) {
	snapshot := h.model.Snapshot()
	post := snapshot.SelectedPost
	if post.GUID == "" {
		return
	}

	theme := guitheme.PostTheme(c, snapshot.Theme, snapshot.FontSize, snapshot.UIFontFamily)
	palette := guitheme.NewPostPalette(*theme)
	ui.Themed(c, theme).FillWidth().Children(func() {
		ui.Column(c).FillWidth().
			Padding(h.scaled(theme, 12), h.scaled(theme, 18), h.scaled(theme, 12), h.scaled(theme, 18)).
			Background(palette.Background).Children(func() {
			h.drawTitle(c, theme, post)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(h.scaled(theme, 12)).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					h.drawMeta(c, theme, snapshot, post)
				})
				ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(h.scaled(theme, 2)).Children(func() {
					h.drawActions(c, theme, snapshot, post)
				})
			})
			h.drawTagChips(c, theme, post)
		})
	})
	ui.Box(c).FillWidth().Height(1).Background(palette.Border)
}

func (h *Header) drawTitle(c *ui.Context, theme *ui.Theme, post app.PostSummary) {
	palette := guitheme.NewPostPalette(*theme)
	title := post.Title
	if title == "" {
		title = "无标题"
	}
	lineHeight := h.scaled(theme, 22)
	ui.Text(c, title).
		FillWidth().
		MinHeight(lineHeight).
		MaxHeight(lineHeight * titleLineCount).
		FontSize(h.scaled(theme, titleTextSize)).
		FixedLineHeight(lineHeight).
		FontWeight(600).
		MaxLines(titleLineCount).
		Wrap().
		Ellipsis("…").
		TextColor(palette.Foreground)
}

func (h *Header) drawMeta(
	c *ui.Context,
	theme *ui.Theme,
	snapshot app.Snapshot,
	post app.PostSummary,
) {
	palette := guitheme.NewPostPalette(*theme)
	first := true
	separator := func() {
		if !first {
			ui.Text(c, "·").
				Shrink(0).
				FontSize(h.scaled(theme, metaTextSize)).
				TextColor(palette.TextMuted.Alpha(0.6))
		}
		first = false
	}
	meta := func(value string) {
		if value == "" {
			return
		}
		separator()
		ui.Text(c, value).
			Shrink(1).
			FontSize(h.scaled(theme, metaTextSize)).
			SingleLine().
			Ellipsis("…").
			TextColor(palette.TextMuted)
	}

	ui.Row(c).Padding(24, 0, 8, 0).FillWidth().Height(h.scaled(theme, 16)).AlignItems(ui.Center).
		Gap(h.scaled(theme, 6)).Children(func() {
		meta(appformat.DateTime(post.PublishedAt))
		meta(post.Author)
		if post.WordCount > 0 {
			meta(appformat.ReadingMinutes(post.WordCount) + " · " + appformat.WordCount(post.WordCount))
		}
		if feedTitle := selectedFeedTitle(snapshot, post.FeedID); feedTitle != "" {
			separator()
			ui.Row(c).Shrink(1).MaxWidth(h.scaled(theme, 160)).Height(h.scaled(theme, 16)).
				AlignItems(ui.Center).Padding(0, h.scaled(theme, 6)).
				Radius(h.scaled(theme, 8)).Background(palette.Secondary).Children(func() {
				ui.Text(c, feedTitle).
					FontSize(h.scaled(theme, 10)).
					SingleLine().
					Ellipsis("…").
					TextColor(palette.SecondaryForeground)
			})
		}
	})
}

func (h *Header) drawActions(c *ui.Context, theme *ui.Theme, snapshot app.Snapshot, post app.PostSummary) {
	starIcon := appicon.Star
	starLabel := "加星标"
	if post.Starred {
		starIcon = appicon.StarFilled
		starLabel = "取消星标"
	}
	h.iconButton(c, theme, starIcon, starLabel, post.Starred, true, func() {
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
	h.iconButton(c, theme, readIcon, readLabel, false, true, func() {
		h.markRead(post, read)
	})
	h.iconButton(c, theme, appicon.ExternalLink, "打开原文", false, post.URL != "", func() {
		h.openOriginal(post)
	})
	h.iconButton(c, theme, appicon.Copy, "复制链接", false, post.URL != "", func() {
		h.copyLink(post)
	})
	h.iconButton(c, theme, appicon.BookOpen, "提取全文", false, post.URL != "" && !h.isExtracting(), func() {
		h.extractFullText(post)
	})
	h.iconButton(c, theme, appicon.Camera, "生成快照", false, h.callbacks.RequestSnapshot != nil, func() {
		h.mu.Lock()
		window := h.window
		h.mu.Unlock()
		h.callbacks.RequestSnapshot(window)
	})

	// The tag button opens the popover listing every stored tag; the
	// callback that toggles the popover state keeps the button's own
	// pressed affordance, like the sidebar's search button.
	addTags := h.iconButton(c, theme, appicon.Plus, "添加标签", false, h.callbacks.AttachTag != nil, func() {
		h.mu.Lock()
		h.tagMenuOpen = !h.tagMenuOpen
		h.mu.Unlock()
	})
	ui.Popover(c, addTags, &h.tagMenuOpen, func() {
		h.drawTagPicker(c, theme, snapshot, post)
	})
}

// drawTagPicker draws the tag popover: every stored tag, with the tags the
// article already carries checked and inert, then the entry that opens the
// tag creation window and attaches the result to the article.
func (h *Header) drawTagPicker(c *ui.Context, theme *ui.Theme, snapshot app.Snapshot, post app.PostSummary) {
	carried := make(map[int64]bool, len(post.Tags))
	for _, tag := range post.Tags {
		carried[tag.ID] = true
	}
	postRef := app.PostRef{FeedID: post.FeedID, GUID: post.GUID}

	ui.Column(c).Width(216).Padding(h.scaled(theme, 6)).Gap(h.scaled(theme, 2)).Children(func() {
		if len(snapshot.Tags) == 0 {
			ui.Text(c, "还没有标签").
				FontSize(h.scaled(theme, 12)).
				Padding(h.scaled(theme, 8), h.scaled(theme, 8), h.scaled(theme, 4), h.scaled(theme, 8)).
				TextColor(theme.TextMuted)
		}
		for _, tag := range snapshot.Tags {
			attached := carried[tag.ID]
			row := ui.ButtonBase(c).
				Key("header-tag-"+strconv.FormatInt(tag.ID, 10)).
				FillWidth().
				Height(h.scaled(theme, 28)).
				Padding(h.scaled(theme, 8), h.scaled(theme, 8)).
				Radius(h.scaled(theme, 6)).
				Disabled(attached).
				Label(tag.Name)
			row.Children(func() {
				dot := theme.TextMuted
				if color, ok := guitheme.TagSwatch(tag.Color); ok {
					dot = color
				}
				ui.Box(c).Shrink(0).Size(h.scaled(theme, 8), h.scaled(theme, 8)).
					Radius(h.scaled(theme, 4)).Background(dot)
				ui.Text(c, tag.Name).Grow(1).MinWidth(0).PaddingStart(h.scaled(theme, 8)).
					FontSize(h.scaled(theme, 12)).SingleLine().Ellipsis("…")
				if attached {
					ui.Icon(c, appicon.Check).Shrink(0).Size(h.scaled(theme, 12), h.scaled(theme, 12)).
						TextColor(theme.AccentText)
				}
			})
			if row.Clicked() {
				h.mu.Lock()
				h.tagMenuOpen = false
				h.mu.Unlock()
				h.attachTag(postRef, tag.ID)
			}
		}

		if len(snapshot.Tags) > 0 {
			ui.Box(c).FillWidth().Height(1).Margin(h.scaled(theme, 4), 0, 0, 0).Background(theme.Border)
		}
		create := ui.ButtonBase(c).
			FillWidth().
			Height(h.scaled(theme, 28)).
			Padding(h.scaled(theme, 8), h.scaled(theme, 8)).
			Radius(h.scaled(theme, 6)).
			Label("新建标签…")
		create.Children(func() {
			ui.Icon(c, appicon.Plus).Shrink(0).Size(h.scaled(theme, 12), h.scaled(theme, 12)).
				TextColor(theme.TextMuted)
			ui.Text(c, "新建标签…").Grow(1).MinWidth(0).PaddingStart(h.scaled(theme, 8)).
				FontSize(h.scaled(theme, 12)).SingleLine().Ellipsis("…")
		})
		if create.Clicked() && h.callbacks.OpenAddTag != nil {
			h.mu.Lock()
			window := h.window
			open := h.callbacks.OpenAddTag
			h.mu.Unlock()
			h.mu.Lock()
			h.tagMenuOpen = false
			h.mu.Unlock()
			open(window, postRef)
		}
	})
}

// drawTagChips draws the chips of the tags the article carries, under the
// meta line. Hovering a chip reveals the cross that detaches it.
func (h *Header) drawTagChips(c *ui.Context, theme *ui.Theme, post app.PostSummary) {
	if len(post.Tags) == 0 {
		return
	}
	ui.Row(c).FillWidth().Margin(h.scaled(theme, 8), 0, 0, 0).Wrap().
		GapX(h.scaled(theme, 4)).GapY(h.scaled(theme, 4)).AlignItems(ui.Center).Children(func() {
		for _, tag := range post.Tags {
			h.drawTagChip(c, theme, post, tag)
		}
	})
}

// drawTagChip draws one tag chip with its detach cross. The cross stays
// laid out but transparent until the chip is hovered, so appearing does not
// shift the row.
func (h *Header) drawTagChip(c *ui.Context, theme *ui.Theme, post app.PostSummary, tag app.TagRef) {
	colors := guitheme.TagChipColors(*theme, tag.Color)
	postRef := app.PostRef{FeedID: post.FeedID, GUID: post.GUID}

	var cross ui.Element
	chip := ui.Row(c).AlignItems(ui.Center).Gap(h.scaled(theme, 4)).
		Padding(h.scaled(theme, 2), h.scaled(theme, 6)).
		Radius(h.scaled(theme, 7)).
		Background(colors.Background).Children(func() {
		ui.Text(c, tag.Name).
			FontSize(h.scaled(theme, 10)).
			SingleLine().
			MaxWidth(h.scaled(theme, 120)).
			Ellipsis("…").
			TextColor(colors.Foreground)
		cross = ui.ButtonBase(c).
			Size(h.scaled(theme, 14), h.scaled(theme, 14)).
			Radius(h.scaled(theme, 7)).
			Cursor(ui.CursorPointer).
			Label("摘除标签「" + tag.Name + "」").
			Children(func() {
				ui.Icon(c, appicon.X).Size(h.scaled(theme, 8), h.scaled(theme, 8)).
					TextColor(colors.Foreground)
			})
	})
	hovered := chip.Hovered()
	if hovered {
		cross.Opacity(1)
	} else {
		cross.Opacity(0)
	}
	if cross.Clicked() && h.callbacks.DetachTag != nil {
		h.detachTag(postRef, tag.ID)
	}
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

func (h *Header) detachTag(postRef app.PostRef, tagID int64) {
	if h.callbacks.DetachTag == nil {
		return
	}
	go func() {
		if err := h.callbacks.DetachTag(postRef, tagID); err != nil {
			h.notify("摘除标签失败")
		}
	}()
}

func (h *Header) iconButton(
	c *ui.Context,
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
	return widget.IconButton(c, colors, widget.IconButtonOptions{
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
