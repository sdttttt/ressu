// Package settings renders the native application preferences window.
package settings

import (
	"fmt"
	"math"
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
	// settingsWidth is the initial content width of the settings window.
	settingsWidth = 580

	// settingsHeight is the initial content height of the settings window.
	settingsHeight = 720
)

var settingsWindow struct {
	sync.Mutex
	window *mygo.Window
}

// Callbacks are the operations a native settings surface may invoke.
type Callbacks struct {
	Load         func() app.Prefs
	Save         func(app.Prefs) (app.Prefs, error)
	DataDir      func() string
	StorageUsage func() app.StorageInfo
	ExportOPML   func(parent *mygo.Window) (string, error)
	OpenDataDir  func() error
}

// Open opens the single native settings window.
func Open(parent *mygo.Window, callbacks Callbacks) {
	settingsWindow.Lock()
	if window := settingsWindow.window; window != nil && !window.IsDestroyed() {
		settingsWindow.Unlock()
		window.Show()
		window.Focus()
		return
	}
	settingsWindow.Unlock()

	view := &settingsView{callbacks: callbacks, prefs: callbacks.Load()}
	view.uiFontDraft = fontFamilyLabel(view.prefs.UIFontFamily)
	view.articleFontDraft = fontFamilyLabel(view.prefs.ArticleFontFamily)
	options := mygo.WindowOptions{
		Title:           "设置",
		Width:           settingsWidth,
		Height:          settingsHeight,
		UseContentSize:  true,
		MinWidth:        480,
		MinHeight:       560,
		Parent:          parent,
		StateKey:        "settings",
		BackgroundColor: "light-dark(#ffffff, #101012)",
		Content:         ui.View(func() { view.draw() }),
	}
	window := appwindow.New(parent, options)
	view.window = window

	settingsWindow.Lock()
	settingsWindow.window = window
	settingsWindow.Unlock()
	window.OnClosed(func() {
		settingsWindow.Lock()
		if settingsWindow.window == window {
			settingsWindow.window = nil
		}
		settingsWindow.Unlock()
	})
}

// settingsView keeps the editable preferences and the last save result.
type settingsView struct {
	callbacks Callbacks
	prefs     app.Prefs
	window    *mygo.Window
	err       string
	notice    string
	noticeAt  time.Time

	uiFontDraft      string
	articleFontDraft string

	storage   app.StorageInfo
	storageAt time.Time
}

// draw renders one frame of the settings form.
func (s *settingsView) draw() {
	theme := guitheme.New(guitheme.Appearance{Theme: s.prefs.Theme, FontSize: s.prefs.FontSize, FontFamily: s.prefs.UIFontFamily})
	changed := false
	s.refreshStorage()

	ui.Themed(theme).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Padding(20, 24)).Children(func() {
			ui.Form(func() {
				ui.Fieldset("外观", func() {
					ui.Field("主题", func() {
						themes := []string{
							app.ThemeSystem,
							app.ThemeLight,
							app.ThemeDark,
							app.ThemeSepia,
						}
						selected := ui.NewSignal(indexOf(themes, s.prefs.Theme))
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						ui.Segmented(selected, "跟随系统", "浅色", "深色", "护眼").
							Label("主题").OnChange(func() {
							s.prefs.Theme = themes[selected.Get()]
							changed = true
						})
					})
					ui.Field("界面字号", func() {
						fontSizes := []string{
							app.FontSizeSmall,
							app.FontSizeMedium,
							app.FontSizeLarge,
						}
						selected := ui.NewSignal(indexOf(fontSizes, s.prefs.FontSize))
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						ui.Segmented(selected, "小", "中", "大").
							Label("界面字号").OnChange(func() {
							s.prefs.FontSize = fontSizes[selected.Get()]
							changed = true
						})
					})
					if s.fontFamilyField(theme, "界面字体", &s.uiFontDraft, &s.prefs.UIFontFamily) {
						changed = true
					}
					ui.Field("减少动效", func() {
						reduceMotion := ui.NewSignal(s.prefs.ReduceMotion)
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						ui.Switch(reduceMotion, "").OnChange(func() {
							s.prefs.ReduceMotion = reduceMotion.Get()
							changed = true
						})
					})
				})

				ui.Fieldset("阅读", func() {
					if s.fontFamilyField(theme, "文章字体", &s.articleFontDraft, &s.prefs.ArticleFontFamily) {
						changed = true
					}
					ui.Field("文章字号（像素）", func() {
						value := ui.NewSignal(float64(s.prefs.ArticleFontSize))
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						ui.NumberInput(value, 0, app.MaxArticleFontSize, 1).
							Label("文章字号").OnChange(func() {
							size := int(math.Round(value.Get()))
							if size == 0 || (size >= app.MinArticleFontSize && size <= app.MaxArticleFontSize) {
								s.prefs.ArticleFontSize = size
								changed = true
							}
						})
					}).Description("0 表示跟随界面字号；自定义范围 12–28。")
					ui.Field("文章行高", func() {
						value := ui.NewSignal(s.prefs.ArticleLineHeight)
						ui.NumberInput(value, app.MinArticleLineHeight, app.MaxArticleLineHeight, 0.05).
							Label("文章行高").OnChange(func() {
							s.prefs.ArticleLineHeight = math.Round(value.Get()*100) / 100
							changed = true
						})
					}).Description("默认 1.78；范围 1.2–2.4。")
					ui.Field("文章排序依据", func() {
						sortFields := []string{
							app.PostSortPublished,
							app.PostSortFetched,
						}
						selected := ui.NewSignal(indexOf(sortFields, s.prefs.PostSort))
						ui.Segmented(selected, "发布时间", "抓取时间").
							Label("文章排序依据").OnChange(func() {
							s.prefs.PostSort = sortFields[selected.Get()]
							changed = true
						})
					}).Description("升序/降序按钮仍然可用，决定最新还是最旧在前。")
					ui.Field("打开文章时标记为已读", func() {
						markRead := ui.NewSignal(s.prefs.MarkReadOnOpen)
						ui.Switch(markRead, "").OnChange(func() {
							s.prefs.MarkReadOnOpen = markRead.Get()
							changed = true
						})
					})
					ui.Field("剥离链接跟踪参数", func() {
						strip := ui.NewSignal(s.prefs.StripTrackers)
						ui.Switch(strip, "").OnChange(func() {
							s.prefs.StripTrackers = strip.Get()
							changed = true
						})
					}).Description("移除链接中的 utm_source、fbclid 等已知跟踪参数；个别依赖参数的站点可关闭。")
					ui.Field("启动时自动刷新", func() {
						refresh := ui.NewSignal(s.prefs.RefreshOnStart)
						ui.Switch(refresh, "").OnChange(func() {
							s.prefs.RefreshOnStart = refresh.Get()
							changed = true
						})
					})
					ui.Field("每个订阅源保留文章数", func() {
						value := ui.NewSignal(float64(s.prefs.PostsPerFeed))
						ui.NumberInput(value, 50, 2000, 50).OnChange(func() {
							s.prefs.PostsPerFeed = int(math.Round(value.Get()))
							changed = true
						})
					}).Description("范围 50–2000。")
				})

				ui.Fieldset("远程资源", func() {
					ui.Field("正文图片", func() {
						remote := ui.NewSignal(s.prefs.RemoteResources)
						ui.RadioGroup(func() {
							ui.Radio(remote,
								app.ResourceAccessGoProxy, "由 Ressu 代理并缓存").OnChange(func() {
								s.prefs.RemoteResources = remote.Get()
								changed = true
							})
							ui.Radio(remote,
								app.ResourceAccessWebview, "由 WebView 直接加载").OnChange(func() {
								s.prefs.RemoteResources = remote.Get()
								changed = true
							})
						})
					}).Description("Ressu代理: 客户端主动抓取资源，可能因为请求指纹等问题被限制").Description("WebView: 直接访问源地址，可能会因CORS等策略被拦截").Description("(总之这个功能槽点很多，默认使用WebView模式)")
					ui.Field("图片缓存上限（MB）", func() {
						value := ui.NewSignal(float64(s.prefs.ImageCacheLimit))
						ui.NumberInput(value, 32, 512, 16).OnChange(func() {
							s.prefs.ImageCacheLimit = int(math.Round(value.Get()))
							changed = true
						})
					}).Description(cacheUsageDescription(s.storage))
				})

				ui.Fieldset("链接", func() {
					ui.Field("打开文章链接", func() {
						openLinks := ui.NewSignal(s.prefs.OpenLinks)
						ui.RadioGroup(func() {
							ui.Radio(openLinks,
								app.OpenLinksBrowser, "系统浏览器").OnChange(func() {
								s.prefs.OpenLinks = openLinks.Get()
								changed = true
							})
							ui.Radio(openLinks,
								app.OpenLinksWindow, "应用内窗口").OnChange(func() {
								s.prefs.OpenLinks = openLinks.Get()
								changed = true
							})
						})
					})
				})

				ui.Fieldset("数据", func() {
					ui.Column().Style(style.Gap(8)).Children(func() {
						// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("数据目录").Style(style.TextColor(theme.TextMuted))
						ui.Text(s.callbacks.DataDir()).Selectable().Style(style.Font("monospace"))
						// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(dbSizeDescription(s.storage)).Style(style.TextColor(theme.TextMuted))
						ui.Row().Style(style.Gap(8)).Children(func() {
							ui.Button("打开数据目录").OnClick(func() {
								if err := s.callbacks.OpenDataDir(); err != nil {
									s.fail(err)
								}
							})
							ui.Button("导出 OPML…").OnClick(func() {
								path, err := s.callbacks.ExportOPML(s.window)
								if err != nil {
									s.fail(err)
								} else if path != "" {
									s.succeed("已导出订阅列表")
								}
							})
						})
					})
				})
			})
		})

		// TODO(mygo 1.0): .Background(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(theme.Border))
		ui.Row().Style(style.NoShrink(true), style.Padding(12, 20), style.Gap(12), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case s.err != "":
				// TODO(mygo 1.0): .TextColor(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(s.err).Style(style.TextColor(theme.Danger), style.Grow(1))
			case s.notice != "" && time.Now().Before(s.noticeAt):
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(s.notice).Style(style.TextColor(theme.TextMuted), style.Grow(1))
			default:
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("更改会自动保存").Style(style.TextColor(theme.TextMuted), style.Grow(1))
				s.notice = ""
			}
			ui.Button("关闭").OnClick(func() {
				if s.window != nil {
					s.window.Close()
				}
			})
		})
	})

	if changed {
		s.save()
	}
}

// refreshStorage reloads the disk usage snapshot at most every five seconds
// so the window stays current while it is open.
func (s *settingsView) refreshStorage() {
	c := ui.Current()
	if s.callbacks.StorageUsage == nil {
		return
	}
	if !s.storageAt.IsZero() && time.Since(s.storageAt) < 5*time.Second {
		return
	}
	s.storage = s.callbacks.StorageUsage()
	s.storageAt = time.Now()
	// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
	c.After(5*time.Second+10*time.Millisecond, func() { s.refreshStorage() })
}

// save persists the current draft and refreshes the form with normalized
// values.
func (s *settingsView) save() {
	stored, err := s.callbacks.Save(s.prefs)
	if err != nil {
		s.fail(err)
		return
	}
	s.prefs = stored
	s.err = ""
	s.succeed("已保存")
}

// succeed shows a short confirmation in the footer.
func (s *settingsView) succeed(message string) {
	c := ui.Current()
	s.err = ""
	s.notice = message
	s.noticeAt = time.Now().Add(2 * time.Second)
	// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
	// TODO(mygo1.0 S2): clear the notice from a signal so the footer updates
	c.After(2*time.Second+10*time.Millisecond, func() {})
	// TODO(mygo1.0 S2): c.Invalidate is gone; drive the footer from a signal (S2)
}

// fail shows an inline error and keeps the current draft editable.
func (s *settingsView) fail(err error) {
	s.notice = ""
	s.err = fmt.Sprintf("操作失败：%v", err)
	// TODO(mygo1.0 S2): c.Invalidate is gone; drive the footer from a signal (S2)
}

// dbSizeDescription renders the database size line of the data fieldset.
func dbSizeDescription(info app.StorageInfo) string {
	if info.DBBytes <= 0 {
		return "数据库大小：—"
	}
	return "数据库大小：" + format.Bytes(info.DBBytes)
}

// cacheUsageDescription renders the image cache usage line under the cache
// limit field.
func cacheUsageDescription(info app.StorageInfo) string {
	if info.ImageCacheLimitBytes <= 0 {
		return ""
	}
	usage := "—"
	if info.ImageCacheBytes > 0 {
		usage = format.Bytes(info.ImageCacheBytes)
	}
	return "当前缓存占用：" + usage + " / 上限 " + format.Bytes(info.ImageCacheLimitBytes)
}

// indexOf returns the index of value, or zero when it is absent.
func indexOf(values []string, value string) int {
	for i, candidate := range values {
		if candidate == value {
			return i
		}
	}
	return 0
}

// fontFamilyOption is one preset font family of the settings comboboxes.
type fontFamilyOption struct {
	value string
	label string
}

// fontFamilyOptions are the preset font families offered by the settings
// comboboxes; any other text is kept as a custom CSS font-family list.
var fontFamilyOptions = []fontFamilyOption{
	{value: app.FontFamilySystem, label: "系统默认"},
	{value: app.FontFamilySerif, label: "衬线"},
	{value: app.FontFamilySans, label: "无衬线"},
	{value: app.FontFamilyMono, label: "等宽"},
}

// fontFamilyLabel renders a stored font family value: preset keywords show
// their option label and custom values show as typed.
func fontFamilyLabel(value string) string {
	for _, option := range fontFamilyOptions {
		if option.value == value {
			return option.label
		}
	}
	return value
}

// fontFamilyValue maps a combobox label back to its preset keyword; custom
// text is kept as the font-family list itself and empty input resets to the
// system default.
func fontFamilyValue(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return app.FontFamilySystem
	}
	for _, option := range fontFamilyOptions {
		if option.label == text || option.value == text {
			return option.value
		}
	}
	return text
}

// fontFamilyField renders one font family preference as a combobox: preset
// stacks are picked from the popup and a custom CSS font-family list can be
// typed. The draft commits when an option is chosen or the input loses
// focus, so typing does not save on every keystroke. It reports whether the
// stored value changed.
func (s *settingsView) fontFamilyField(theme *ui.Theme, label string, draft *string, current *string) bool {
	changed := false
	ui.Field(label, func() {
		// TODO(mygo1.0 S2): draft stays a plain *string here; the combobox gets a one-shot copy until the form moves onto signals
		cb := ui.ComboboxBase(ui.NewSignal(*draft))
		cb.Input.Placeholder("系统默认").AutoComplete(ui.AutoCompleteList).Label(label)
		cb.Popup(func(panel ui.Element) {
			// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
			panel.Style(style.Padding(4), style.Background(theme.Surface), style.BorderWidth(1), style.BorderColor(theme.Border))
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, option := range fontFamilyOptions {
				item := cb.Item(option.value).Style(style.Padding(6, 10), style.Checked(style.Background(theme.Accent), style.TextColor(theme.AccentText)))
				item.Children(func() { ui.Text(option.label) })
			}
		})
		commit := false
		if chosen, ok := cb.Highlighted(); ok {
			*draft = fontFamilyLabel(chosen)
			commit = true
		}
		if !commit && !cb.Input.Focused() && *draft != fontFamilyLabel(*current) {
			commit = true
		}
		if !commit {
			return
		}
		if value := fontFamilyValue(*draft); value != *current {
			*current = value
			*draft = fontFamilyLabel(value)
			changed = true
		}
	}).Description("选择预设字体，或输入字体名称（多个字体用英文逗号分隔）。")
	return changed
}
