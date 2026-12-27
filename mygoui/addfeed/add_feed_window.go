// Package addfeed renders the native subscription discovery, editing, and
// OPML import window.
package addfeed

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	"github.com/sdttttt/ressu/mygoui/format"
	guitheme "github.com/sdttttt/ressu/mygoui/theme"
	appwindow "github.com/sdttttt/ressu/mygoui/window"
)

const (
	// addFeedWidth is the initial content width of the add-feed window.
	addFeedWidth = 460

	// addFeedHeight is the initial content height of the add-feed window.
	addFeedHeight = 480

	// addFeedMinHeight is the minimum content height of the add-feed window.
	addFeedMinHeight = 300

	// addFeedPreviewExtraHeight is added when a feed preview is shown.
	addFeedPreviewExtraHeight = 100
)

var addFeedWindow struct {
	sync.Mutex
	window *mygo.Window
	view   *addFeedView
}

// Preview is the native subscription preview.
type Preview struct {
	Title       string `json:"title"`
	SiteURL     string `json:"siteUrl"`
	Description string `json:"description"`
	IconURL     string `json:"iconUrl"`
	Language    string `json:"language"`
}

// Summary reports the result of importing a subscription list.
type Summary struct {
	Imported int      `json:"imported"`
	Skipped  int      `json:"skipped"`
	Failed   int      `json:"failed"`
	Errors   []string `json:"errors"`
}

// Callbacks are the operations a native add-feed surface may invoke.
type Callbacks struct {
	Appearance func() app.Prefs
	Test       func(context.Context, string, int64) (Preview, error)
	Add        func(context.Context, string, string, string, int) (app.Feed, error)
	Save       func(context.Context, int64, string, string, string, int) (app.Feed, error)
	ImportOPML func(parent *mygo.Window) (Summary, error)
}

// Open opens the single native subscription window for adding a feed.
func Open(parent *mygo.Window, callbacks Callbacks) {
	open(parent, nil, callbacks)
}

// OpenEdit opens the same window pre-filled for editing an existing feed.
func OpenEdit(parent *mygo.Window, feed app.Feed, callbacks Callbacks) {
	open(parent, &feed, callbacks)
}

// open opens the single native subscription window, optionally in edit mode.
func open(parent *mygo.Window, edit *app.Feed, callbacks Callbacks) {
	addFeedWindow.Lock()
	if window := addFeedWindow.window; window != nil && !window.IsDestroyed() {
		view := addFeedWindow.view
		addFeedWindow.Unlock()
		if edit != nil && view != nil {
			window.Update(func() { view.applyEdit(*edit) })
		}
		window.Show()
		window.Focus()
		return
	}
	addFeedWindow.Unlock()

	prefs := callbacks.Appearance()
	view := &addFeedView{
		callbacks: callbacks,
		prefs:     prefs,
	}
	view.remoteResources.Set(prefs.RemoteResources)
	if edit != nil {
		view.applyEdit(*edit)
	}
	title := "添加订阅源"
	if edit != nil {
		title = "编辑订阅源"
	}
	options := mygo.WindowOptions{
		Title:           title,
		Width:           addFeedWidth,
		Height:          addFeedHeight,
		UseContentSize:  true,
		MinWidth:        400,
		MinHeight:       addFeedMinHeight,
		Parent:          parent,
		StateKey:        "add-feed",
		BackgroundColor: "light-dark(#ffffff, #101012)",
		Content:         ui.View(func() { view.draw() }),
	}
	window := appwindow.New(parent, options)
	view.window = window

	addFeedWindow.Lock()
	addFeedWindow.window = window
	addFeedWindow.view = view
	addFeedWindow.Unlock()
	window.OnClosed(func() {
		addFeedWindow.Lock()
		if addFeedWindow.window == window {
			addFeedWindow.window = nil
			addFeedWindow.view = nil
		}
		addFeedWindow.Unlock()
	})
}

// applyEdit switches the form to editing an existing feed, resetting any
// state left over from a previous add or edit draft.
func (s *addFeedView) applyEdit(feed app.Feed) {
	s.edit = &feed
	s.openedAt = time.Now()
	s.url.Set(feed.URL)
	s.testedURL = feed.URL
	if feed.RemoteResources != "" {
		s.remoteResources.Set(feed.RemoteResources)
	}
	s.title.Set("")
	s.lastTitle = ""
	s.titleTouched = false
	if feed.CustomTitle {
		s.title.Set(feed.Title)
		s.titleTouched = true
	}
	s.preview = nil
	s.testing = false
	s.pending = false
	if feed.KeepCount > 0 {
		s.keepCount.Set(strconv.Itoa(feed.KeepCount))
	} else {
		s.keepCount.Set("")
	}
	s.clearError()
}

// addFeedView keeps the subscription draft, preview, and operation state.
type addFeedView struct {
	callbacks       Callbacks
	prefs           app.Prefs
	edit            *app.Feed
	openedAt        time.Time // reference time for relative health timestamps
	window          *mygo.Window
	url             ui.Signal[string]
	title           ui.Signal[string]
	remoteResources ui.Signal[string]
	keepCount       ui.Signal[string]
	testedURL       string
	titleTouched    bool
	lastTitle       string
	testing         bool
	pending         bool
	importing       bool
	err             string
	preview         *Preview
	previewDelta    int
}

// draw renders one frame of the subscription form.
func (s *addFeedView) draw() {
	theme := guitheme.New(guitheme.Appearance{Theme: s.prefs.Theme, FontSize: s.prefs.FontSize, FontFamily: s.prefs.UIFontFamily})

	ui.Themed(theme).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Padding(20, 24)).Children(func() {
			ui.Form(func() {
				if s.edit != nil {
					s.drawHealth(theme)
				}
				ui.Field("订阅地址", func() {
					ui.TextInput(&s.url).
						Placeholder("https://example.com/feed.xml").OnChange(func() {
						s.invalidateTest()
					})
				})
				ui.Field("订阅名称", func() {
					input := ui.TextInput(&s.title)
					if s.titleTouched {
						input.Placeholder(s.previewTitle())
					} else {
						input.Placeholder("自动使用订阅源名称")
					}
					if s.title.Get() != "" && s.title.Get() != s.lastTitle {
						s.titleTouched = true
					}
					s.lastTitle = s.title.Get()
				}).Description("留空时使用订阅源名称。")
				ui.Field("远程资源访问方式", func() {
					ui.RadioGroup(func() {
						ui.Radio(&s.remoteResources,
							app.ResourceAccessGoProxy, "由 Ressu 代理并缓存")
						ui.Radio(&s.remoteResources,
							app.ResourceAccessWebview, "由 WebView 直接加载")
					})
				}).Description("只影响这个订阅源的正文图片加载。")
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if s.edit != nil {
					ui.Field("文章保留数", func() {
						ui.TextInput(&s.keepCount).Placeholder("跟随全局设置")
					}).Description(fmt.Sprintf("只影响这个订阅源，范围 %d–%d；留空时跟随全局设置。",
						app.MinPostsPerFeed, app.MaxPostsPerFeed))
				}
			})

			ui.Column().Style(style.Padding(16, 0), style.Gap(8)).Children(func() {
				testLabel := "测试地址"
				if s.testing {
					testLabel = "正在测试…"
				}
				ui.Button(testLabel).Disabled(s.testing || s.pending || s.importing).OnClick(func() {
					s.startTest()
				})
				addLabel := "添加订阅"
				if s.edit != nil {
					addLabel = "保存修改"
				}
				if s.pending {
					if s.edit != nil {
						addLabel = "正在保存…"
					} else {
						addLabel = "正在添加…"
					}
				}
				feedURL := strings.TrimSpace(s.url.Get())
				addDisabled := s.pending || s.testing || s.importing || feedURL == ""
				if feedURL != s.testedURL && (s.edit == nil || feedURL != s.edit.URL) {
					addDisabled = true
				}
				ui.Button(addLabel).Disabled(addDisabled).OnClick(func() {
					s.startAdd()
				})
			})

			ui.Column().Style(style.Gap(8)).Children(func() {
				if s.preview != nil {
					s.drawPreview(theme)
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if s.err != "" {
					// TODO(mygo 1.0): .TextColor(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(s.err).Style(style.TextColor(theme.Danger))
				}
			})
		})

		// TODO(mygo 1.0): .Background(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(theme.Border))
		ui.Row().Style(style.NoShrink(true), style.Padding(6, 10), style.Gap(6), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case s.err != "":
				// TODO(mygo 1.0): .TextColor(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(s.err).Style(style.TextColor(theme.Danger), style.Grow(1))
			case s.importing:
				ui.Spinner()
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("正在导入订阅列表…").Style(style.TextColor(theme.TextMuted), style.Grow(1))
			default:
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("支持 RSS、Atom 和 JSON Feed").Style(style.TextColor(theme.TextMuted), style.Grow(1))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if s.edit == nil {
				importLabel := "导入 OPML…"
				if s.importing {
					importLabel = "正在导入…"
				}
				ui.Button(importLabel).Disabled(s.pending || s.testing || s.importing).OnClick(func() {
					s.startImport()
				})
			}
		})
	})
}

// drawHealth renders the read-only refresh state of the edited feed. The
// window is a snapshot taken when the edit started, so the relative stamp
// does not tick while the window stays open.
func (s *addFeedView) drawHealth(theme *ui.Theme) {
	status, color := "尚未刷新", theme.TextMuted
	switch {
	case s.edit.LastFetchedAt == nil:
	case s.edit.LastError != "":
		status, color = "上次刷新失败", theme.Danger
	default:
		status, color = "正常", theme.Text
	}
	ui.Field("状态", func() {
		// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(status).Style(style.TextColor(color))
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if s.edit.LastFetchedAt != nil {
		fetched := *s.edit.LastFetchedAt
		ui.Field("上次刷新", func() {
			ui.Text(format.RelativeTime(fetched, s.openedAt)).
				Style(style.FontFeatures("tnum")).Tooltip(format.DateTime(fetched))
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if s.edit.LastError != "" {
		ui.Field("错误信息", func() {
			// TODO(mygo 1.0): .TextColor(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(s.edit.LastError).Style(style.TextColor(theme.Danger))
		})
	}
}

// drawPreview renders the validated subscription metadata.
func (s *addFeedView) drawPreview(theme *ui.Theme) {
	ui.Column().Style(style.Gap(8)).Children(func() {
		// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("订阅预览").Style(style.TextColor(theme.TextMuted), style.FontSize(12))
		ui.Text(s.previewTitle())
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if s.preview.SiteURL != "" {
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(s.preview.SiteURL).Style(style.TextColor(theme.TextMuted))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if s.preview.Description != "" {
			ui.Text(s.preview.Description)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if s.preview.Language != "" {
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("语言：%s", s.preview.Language).
				Style(style.TextColor(theme.TextMuted))
		}
	})
}

// previewTitle chooses the user title, preview title, or URL.
func (s *addFeedView) previewTitle() string {
	if s.title.Get() != "" {
		return s.title.Get()
	}
	if s.preview != nil && s.preview.Title != "" {
		return s.preview.Title
	}
	return strings.TrimSpace(s.url.Get())
}

// startTest validates the address without creating a subscription.
func (s *addFeedView) startTest() {
	feedURL := strings.TrimSpace(s.url.Get())
	if feedURL == "" || !s.beginBusy(&s.testing, "测试中不能同时执行其他操作") {
		return
	}
	s.clearError()
	s.invalidate()

	go func() {
		var excludeID int64
		if s.edit != nil {
			excludeID = s.edit.ID
		}
		preview, err := s.callbacks.Test(context.Background(), feedURL, excludeID)
		s.complete(func() {
			s.testing = false
			if err != nil {
				s.fail(err)
				return
			}
			s.testedURL = feedURL
			s.preview = &preview
			if !s.titleTouched {
				s.title.Set("")
			}
			s.resizeForPreview(true)
		})
	}()
}

// startAdd creates the subscription, or saves the edited one, and closes the
// window on success.
func (s *addFeedView) startAdd() {
	feedURL := strings.TrimSpace(s.url.Get())
	title := strings.TrimSpace(s.title.Get())
	tested := feedURL != "" && (feedURL == s.testedURL || (s.edit != nil && feedURL == s.edit.URL))
	if !tested {
		s.err = "请先测试订阅地址"
		if s.edit != nil {
			s.err = "地址已更改，请先测试订阅地址"
		}
		s.invalidate()
		return
	}
	keepCount, err := parseKeepCount(s.keepCount.Get())
	if err != nil {
		s.err = err.Error()
		s.invalidate()
		return
	}
	if !s.beginBusy(&s.pending, "处理中不能同时执行其他操作") {
		return
	}
	s.clearError()
	s.invalidate()

	go func() {
		var err error
		if s.edit != nil {
			_, err = s.callbacks.Save(context.Background(), s.edit.ID, title, feedURL, s.remoteResources.Get(), keepCount)
		} else {
			_, err = s.callbacks.Add(context.Background(), title, feedURL, s.remoteResources.Get(), keepCount)
		}
		window := s.window
		s.complete(func() {
			s.pending = false
			if err != nil {
				s.fail(err)
				return
			}
			if s.edit == nil {
				s.reset()
			}
		})
		if err == nil && window != nil && !window.IsDestroyed() {
			window.Close()
		}
	}()
}

// startImport opens the OPML picker and imports the selected file.
func (s *addFeedView) startImport() {
	if !s.beginBusy(&s.importing, "导入中不能同时执行其他操作") {
		return
	}
	s.clearError()
	s.invalidate()
	window := s.window

	go func() {
		summary, err := s.callbacks.ImportOPML(window)
		s.complete(func() {
			s.importing = false
			if err != nil {
				s.fail(err)
				return
			}
			switch {
			case summary.Imported == 0 && summary.Skipped == 0 && summary.Failed == 0:
				return
			case summary.Failed > 0:
				message := fmt.Sprintf("导入 %d 个，跳过 %d 个，失败 %d 个",
					summary.Imported, summary.Skipped, summary.Failed)
				if len(summary.Errors) > 0 {
					message += "：" + summary.Errors[0]
				}
				s.fail(errors.New(message))
			case summary.Skipped > 0:
				s.notice(fmt.Sprintf("导入 %d 个，跳过 %d 个",
					summary.Imported, summary.Skipped))
			default:
				s.notice(fmt.Sprintf("已导入 %d 个订阅源", summary.Imported))
			}
		})
	}()
}

// beginBusy guards against overlapping native operations.
func (s *addFeedView) beginBusy(field *bool, message string) bool {
	if *field || s.testing || s.pending || s.importing {
		s.err = message
		s.invalidate()
		return false
	}
	*field = true
	return true
}

// complete applies an async result on the UI thread.
func (s *addFeedView) complete(update func()) {
	window := s.window
	if window == nil || window.IsDestroyed() {
		return
	}
	window.Update(func() {
		if s.window == window && !window.IsDestroyed() {
			update()
		}
	})
}

// reset clears the completed subscription draft.
func (s *addFeedView) reset() {
	s.url.Set("")
	s.title.Set("")
	s.lastTitle = ""
	s.testedURL = ""
	s.titleTouched = false
	s.preview = nil
	s.keepCount.Set("")
	s.clearError()
}

// parseKeepCount converts the per-feed posts-kept draft: empty follows the
// global preference, anything else must be a positive integer.
func parseKeepCount(draft string) (int, error) {
	draft = strings.TrimSpace(draft)
	if draft == "" {
		return 0, nil
	}
	keepCount, err := strconv.Atoi(draft)
	if err != nil || keepCount <= 0 {
		return 0, errors.New("文章保留数需为正整数，或留空跟随全局设置")
	}
	return keepCount, nil
}

// clearError removes the previous operation result.
func (s *addFeedView) clearError() {
	s.err = ""
}

// invalidateTest drops the preview when the tested address changes.
func (s *addFeedView) invalidateTest() {
	if s.testedURL != "" && strings.TrimSpace(s.url.Get()) != s.testedURL {
		s.testedURL = ""
		s.preview = nil
		s.resizeForPreview(false)
	}
	s.clearError()
}

// resizeForPreview adjusts the content height once per preview state change.
func (s *addFeedView) resizeForPreview(visible bool) {
	window := s.window
	if window == nil || window.IsDestroyed() {
		return
	}

	var delta int
	if visible {
		if s.previewDelta != 0 {
			return
		}
		delta = addFeedPreviewExtraHeight
	} else {
		if s.previewDelta == 0 {
			return
		}
		delta = -s.previewDelta
	}

	width, height := window.ContentSize()
	s.previewDelta += delta
	window.SetContentSize(width, max(height+delta, addFeedMinHeight))
}

// notice shows a short import confirmation.
func (s *addFeedView) notice(message string) {
	s.err = message
}

// fail records an error message for the next frame.
func (s *addFeedView) fail(err error) {
	s.err = "操作失败：" + err.Error()
}

// invalidate requests a redraw when the window still exists.
func (s *addFeedView) invalidate() {
	if window := s.window; window != nil && !window.IsDestroyed() {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		window.Invalidate()
	}
}
