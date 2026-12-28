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
	view := newAddFeedView(callbacks, prefs)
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

// newAddFeedView makes a view with its signals ready, for the window open()
// and the rendering tests alike.
func newAddFeedView(callbacks Callbacks, prefs app.Prefs) *addFeedView {
	return &addFeedView{
		callbacks:       callbacks,
		prefs:           prefs,
		edit:            ui.NewSignal[*app.Feed](nil),
		url:             ui.NewSignal(""),
		title:           ui.NewSignal(""),
		remoteResources: ui.NewSignal(""),
		keepCount:       ui.NewSignal(""),
		testedURL:       ui.NewSignal(""),
		titleTouched:    ui.NewSignal(false),
		testing:         ui.NewSignal(false),
		pending:         ui.NewSignal(false),
		importing:       ui.NewSignal(false),
		err:             ui.NewSignal(""),
		preview:         ui.NewSignal[*Preview](nil),
	}
}

// applyEdit switches the form to editing an existing feed, resetting any
// state left over from a previous add or edit draft.
func (s *addFeedView) applyEdit(feed app.Feed) {
	f := feed
	s.edit.Set(&f)
	s.openedAt = time.Now()
	s.url.Set(feed.URL)
	s.testedURL.Set(feed.URL)
	if feed.RemoteResources != "" {
		s.remoteResources.Set(feed.RemoteResources)
	}
	s.title.Set("")
	s.titleTouched.Set(false)
	if feed.CustomTitle {
		s.title.Set(feed.Title)
		s.titleTouched.Set(true)
	}
	s.preview.Set(nil)
	s.testing.Set(false)
	s.pending.Set(false)
	if feed.KeepCount > 0 {
		s.keepCount.Set(strconv.Itoa(feed.KeepCount))
	} else {
		s.keepCount.Set("")
	}
	s.clearError()
}

// addFeedView keeps the subscription draft, preview, and operation state.
// Everything the view shows lives in signals, since 1.0 runs the view once;
// openedAt and previewDelta are plain fields the UI thread alone touches.
// The window takes its appearance snapshot when it opens, so the theme reads
// stay plain values.
type addFeedView struct {
	callbacks       Callbacks
	prefs           app.Prefs
	edit            *ui.Signal[*app.Feed]
	openedAt        time.Time // reference time for relative health timestamps
	window          *mygo.Window
	url             *ui.Signal[string]
	title           *ui.Signal[string]
	remoteResources *ui.Signal[string]
	keepCount       *ui.Signal[string]
	testedURL       *ui.Signal[string]
	titleTouched    *ui.Signal[bool]
	testing         *ui.Signal[bool]
	pending         *ui.Signal[bool]
	importing       *ui.Signal[bool]
	err             *ui.Signal[string]
	preview         *ui.Signal[*Preview]
	previewDelta    int
}

// draw declares the subscription form. The reactive parts are the health and
// keep-count fields (which only an edit draft has), the button labels and
// enabled states, the preview, and the status line.
func (s *addFeedView) draw() {
	theme := guitheme.New(guitheme.Appearance{Theme: s.prefs.Theme, FontSize: s.prefs.FontSize, FontFamily: s.prefs.UIFontFamily})

	ui.Themed(theme).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Padding(20, 24)).Children(func() {
			ui.Form(func() {
				ui.Show(func() bool { return s.edit.Get() != nil }, func() {
					s.drawHealth(theme)
				})
				ui.Field("订阅地址", func() {
					ui.TextInput(s.url).
						Placeholder("https://example.com/feed.xml").OnChange(func() {
						s.invalidateTest()
					})
				})
				ui.Field("订阅名称", func() {
					ui.TextInput(s.title).
						Placeholder(func() string {
							if s.titleTouched.Get() {
								return s.previewTitle()
							}
							return "自动使用订阅源名称"
						}).
						OnChange(func() {
							if s.title.Get() != "" {
								s.titleTouched.Set(true)
							}
						})
				}).Description("留空时使用订阅源名称。")
				ui.Field("远程资源访问方式", func() {
					ui.RadioGroup(func() {
						ui.Radio(s.remoteResources,
							app.ResourceAccessGoProxy, "由 Ressu 代理并缓存")
						ui.Radio(s.remoteResources,
							app.ResourceAccessWebview, "由 WebView 直接加载")
					})
				}).Description("只影响这个订阅源的正文图片加载。")
				ui.Show(func() bool { return s.edit.Get() != nil }, func() {
					ui.Field("文章保留数", func() {
						ui.TextInput(s.keepCount).Placeholder("跟随全局设置")
					}).Description(fmt.Sprintf("只影响这个订阅源，范围 %d–%d；留空时跟随全局设置。",
						app.MinPostsPerFeed, app.MaxPostsPerFeed))
				})
			})

			ui.Column().Style(style.Padding(16, 0), style.Gap(8)).Children(func() {
				ui.Button(func() string {
					if s.testing.Get() {
						return "正在测试…"
					}
					return "测试地址"
				}).Disabled(func() bool {
					return s.testing.Get() || s.pending.Get() || s.importing.Get()
				}).OnClick(func() {
					s.startTest()
				})
				ui.Button(func() string {
					if s.pending.Get() {
						if s.edit.Get() != nil {
							return "正在保存…"
						}
						return "正在添加…"
					}
					if s.edit.Get() != nil {
						return "保存修改"
					}
					return "添加订阅"
				}).Disabled(func() bool {
					feedURL := strings.TrimSpace(s.url.Get())
					disabled := s.pending.Get() || s.testing.Get() || s.importing.Get() || feedURL == ""
					if feedURL != s.testedURL.Get() && (s.edit.Get() == nil || feedURL != s.edit.Get().URL) {
						disabled = true
					}
					return disabled
				}).OnClick(func() {
					s.startAdd()
				})
			})

			ui.Column().Style(style.Gap(8)).Children(func() {
				ui.Show(func() bool { return s.preview.Get() != nil }, func() {
					// A re-test swaps the preview in place (nil is never
					// passed through), so the Show alone would leave the old
					// block standing; the Dynamic re-makes it as the preview
					// signal moves.
					ui.Dynamic(func() {
						s.drawPreview(theme)
					})
				})
				ui.Show(func() bool { return s.err.Get() != "" }, func() {
					ui.Text(s.err).Style(style.TextColor(theme.Danger))
				})
			})
		})

		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(theme.Border))
		ui.Row().Style(style.NoShrink(true), style.Padding(6, 10), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Show(func() bool { return s.err.Get() != "" },
				func() {
					ui.Text(s.err).Style(style.TextColor(theme.Danger), style.Grow(1))
				},
				func() {
					ui.Show(func() bool { return s.importing.Get() },
						func() {
							ui.Spinner()
							ui.Text("正在导入订阅列表…").Style(style.TextColor(theme.TextMuted), style.Grow(1))
						},
						func() {
							ui.Text("支持 RSS、Atom 和 JSON Feed").
								Style(style.TextColor(theme.TextMuted), style.Grow(1))
						})
				})
			ui.Show(func() bool { return s.edit.Get() == nil }, func() {
				ui.Button(func() string {
					if s.importing.Get() {
						return "正在导入…"
					}
					return "导入 OPML…"
				}).Disabled(func() bool {
					return s.pending.Get() || s.testing.Get() || s.importing.Get()
				}).OnClick(func() {
					s.startImport()
				})
			})
		})
	})
}

// drawHealth renders the read-only refresh state of the edited feed. The
// window is a snapshot taken when the edit started, so the relative stamp
// does not tick while the window stays open; Peek reads the draft once on
// purpose, as the Show above it remounts this view per edit draft.
func (s *addFeedView) drawHealth(theme *ui.Theme) {
	edit := s.edit.Peek()
	if edit == nil {
		return
	}
	status, color := "尚未刷新", theme.TextMuted
	switch {
	case edit.LastFetchedAt == nil:
	case edit.LastError != "":
		status, color = "上次刷新失败", theme.Danger
	default:
		status, color = "正常", theme.Text
	}
	ui.Field("状态", func() {
		ui.Text(status).Style(style.TextColor(color))
	})
	if edit.LastFetchedAt != nil {
		fetched := *edit.LastFetchedAt
		ui.Field("上次刷新", func() {
			ui.Text(format.RelativeTime(fetched, s.openedAt)).
				Style(style.FontFeatures("tnum")).Tooltip(format.DateTime(fetched))
		})
	}
	if edit.LastError != "" {
		ui.Field("错误信息", func() {
			ui.Text(edit.LastError).Style(style.TextColor(theme.Danger))
		})
	}
}

// drawPreview renders the validated subscription metadata.
func (s *addFeedView) drawPreview(theme *ui.Theme) {
	preview := s.preview.Get()
	if preview == nil {
		return
	}
	ui.Column().Style(style.Gap(8)).Children(func() {
		ui.Text("订阅预览").Style(style.TextColor(theme.TextMuted), style.FontSize(12))
		ui.Text(s.previewTitle())
		if preview.SiteURL != "" {
			ui.Text(preview.SiteURL).Style(style.TextColor(theme.TextMuted))
		}
		if preview.Description != "" {
			ui.Text(preview.Description)
		}
		if preview.Language != "" {
			ui.Textf("语言：%s", preview.Language).
				Style(style.TextColor(theme.TextMuted))
		}
	})
}

// previewTitle chooses the user title, preview title, or URL.
func (s *addFeedView) previewTitle() string {
	if t := s.title.Get(); t != "" {
		return t
	}
	if preview := s.preview.Get(); preview != nil && preview.Title != "" {
		return preview.Title
	}
	return strings.TrimSpace(s.url.Get())
}

// startTest validates the address without creating a subscription. The busy
// signal both dims the buttons and guards here; the draft reads it pairs
// with happen on the UI thread, before the goroutine starts.
func (s *addFeedView) startTest() {
	feedURL := strings.TrimSpace(s.url.Get())
	if feedURL == "" || !s.beginBusy(s.testing, "测试中不能同时执行其他操作") {
		return
	}
	s.clearError()

	var excludeID int64
	if edit := s.edit.Get(); edit != nil {
		excludeID = edit.ID
	}

	go func() {
		preview, err := s.callbacks.Test(context.Background(), feedURL, excludeID)
		s.complete(func() {
			s.testing.Set(false)
			if err != nil {
				s.fail(err)
				return
			}
			s.testedURL.Set(feedURL)
			s.preview.Set(&preview)
			if !s.titleTouched.Get() {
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
	edit := s.edit.Get()
	tested := feedURL != "" && (feedURL == s.testedURL.Get() || (edit != nil && feedURL == edit.URL))
	if !tested {
		if edit != nil {
			s.err.Set("地址已更改，请先测试订阅地址")
		} else {
			s.err.Set("请先测试订阅地址")
		}
		return
	}
	keepCount, err := parseKeepCount(s.keepCount.Get())
	if err != nil {
		s.err.Set(err.Error())
		return
	}
	if !s.beginBusy(s.pending, "处理中不能同时执行其他操作") {
		return
	}
	s.clearError()
	remote := s.remoteResources.Get()

	go func() {
		var err error
		if edit != nil {
			_, err = s.callbacks.Save(context.Background(), edit.ID, title, feedURL, remote, keepCount)
		} else {
			_, err = s.callbacks.Add(context.Background(), title, feedURL, remote, keepCount)
		}
		window := s.window
		s.complete(func() {
			s.pending.Set(false)
			if err != nil {
				s.fail(err)
				return
			}
			if edit == nil {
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
	if !s.beginBusy(s.importing, "导入中不能同时执行其他操作") {
		return
	}
	s.clearError()
	window := s.window

	go func() {
		summary, err := s.callbacks.ImportOPML(window)
		s.complete(func() {
			s.importing.Set(false)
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
func (s *addFeedView) beginBusy(field *ui.Signal[bool], message string) bool {
	if field.Get() || s.testing.Get() || s.pending.Get() || s.importing.Get() {
		s.err.Set(message)
		return false
	}
	field.Set(true)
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
	s.titleTouched.Set(false)
	s.testedURL.Set("")
	s.preview.Set(nil)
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
	s.err.Set("")
}

// invalidateTest drops the preview when the tested address changes.
func (s *addFeedView) invalidateTest() {
	if s.testedURL.Get() != "" && strings.TrimSpace(s.url.Get()) != s.testedURL.Get() {
		s.testedURL.Set("")
		s.preview.Set(nil)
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
	s.err.Set(message)
}

// fail records an error message for the status line.
func (s *addFeedView) fail(err error) {
	s.err.Set("操作失败：" + err.Error())
}
