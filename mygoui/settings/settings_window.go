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

	// storageRefreshInterval is how often the open window reloads the
	// disk usage figures.
	storageRefreshInterval = 5 * time.Second

	// noticeDuration is how long a footer confirmation stays visible.
	noticeDuration = 2 * time.Second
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

	prefs := callbacks.Load()
	storage := app.StorageInfo{}
	if callbacks.StorageUsage != nil {
		storage = callbacks.StorageUsage()
	}
	view := &settingsView{
		callbacks:        callbacks,
		prefs:            prefs,
		appearance:       ui.NewSignal(appearanceOf(prefs)),
		err:              ui.NewSignal(""),
		notice:           ui.NewSignal(""),
		storage:          ui.NewSignal(storage),
		uiFontDraft:      ui.NewSignal(fontFamilyLabel(prefs.UIFontFamily)),
		articleFontDraft: ui.NewSignal(fontFamilyLabel(prefs.ArticleFontFamily)),
	}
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

// appearanceOf reads the appearance fields that shape the window's theme
// preview.
func appearanceOf(prefs app.Prefs) guitheme.Appearance {
	return guitheme.Appearance{Theme: prefs.Theme, FontSize: prefs.FontSize, FontFamily: prefs.UIFontFamily}
}

// settingsView keeps the editable preferences and the footer state.
type settingsView struct {
	callbacks Callbacks
	prefs     app.Prefs // the draft; only touched on the UI thread
	window    *mygo.Window

	// appearance is what the theme preview follows: the appearance
	// controls reach it through save, whose normalized result re-seeds
	// it, and the Themed and the color attributes read it — a theme,
	// font-size or font change repaints the made-once form.
	appearance *ui.Signal[guitheme.Appearance]

	// The footer shows one of three states, in this order: an error
	// keeps until the next save, a notice clears itself after
	// noticeDuration, and otherwise the static hint stands.
	err          *ui.Signal[string]
	notice       *ui.Signal[string]
	noticeCancel func()

	// storage refreshes every storageRefreshInterval while the window
	// is open; Open seeds it so the first frame has the figures.
	storage *ui.Signal[app.StorageInfo]

	uiFontDraft      *ui.Signal[string]
	articleFontDraft *ui.Signal[string]

	// ctx is the window context the first draw captured; the timers
	// (the notice expiry and the storage refresh) schedule through it,
	// so succeed and refreshStorage work outside a frame, as tests do.
	ctx *ui.Context
}

// draw renders the settings form. It runs once: the structure is made
// then, and everything the user can change goes through signals — the
// appearance memo repaints the themed tree, the footer signals swap its
// three states, and each control's OnChange writes the draft and saves.
func (s *settingsView) draw() {
	c := ui.Current()
	s.ctx = c
	// The preview theme is a memo of the appearance signal; the color
	// tokens are functions reading it, so the themed subtree and the
	// attributes taking them re-resolve when an appearance control
	// saves a new value.
	theme := ui.NewMemo(func() *ui.Theme { return guitheme.New(s.appearance.Get()) })
	muted := func() style.Color { return theme.Get().TextMuted }
	border := func() style.Color { return theme.Get().Border }
	danger := func() style.Color { return theme.Get().Danger }

	if s.callbacks.StorageUsage != nil {
		c.After(storageRefreshInterval+10*time.Millisecond, s.refreshStorage)
	}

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
						ui.Segmented(selected, "跟随系统", "浅色", "深色", "护眼").
							Label("主题").OnChange(func() {
							s.prefs.Theme = themes[selected.Get()]
							s.save()
						})
					})
					ui.Field("界面字号", func() {
						fontSizes := []string{
							app.FontSizeSmall,
							app.FontSizeMedium,
							app.FontSizeLarge,
						}
						selected := ui.NewSignal(indexOf(fontSizes, s.prefs.FontSize))
						ui.Segmented(selected, "小", "中", "大").
							Label("界面字号").OnChange(func() {
							s.prefs.FontSize = fontSizes[selected.Get()]
							s.save()
						})
					})
					s.fontFamilyField(theme, "界面字体", s.uiFontDraft,
						func() string { return s.prefs.UIFontFamily },
						func(value string) { s.prefs.UIFontFamily = value })
					ui.Field("减少动效", func() {
						reduceMotion := ui.NewSignal(s.prefs.ReduceMotion)
						ui.Switch(reduceMotion, "").OnChange(func() {
							s.prefs.ReduceMotion = reduceMotion.Get()
							s.save()
						})
					})
				})

				ui.Fieldset("阅读", func() {
					s.fontFamilyField(theme, "文章字体", s.articleFontDraft,
						func() string { return s.prefs.ArticleFontFamily },
						func(value string) { s.prefs.ArticleFontFamily = value })
					ui.Field("文章字号（像素）", func() {
						value := ui.NewSignal(float64(s.prefs.ArticleFontSize))
						ui.NumberInput(value, 0, app.MaxArticleFontSize, 1).
							Label("文章字号").OnChange(func() {
							size := int(math.Round(value.Get()))
							if size == 0 || (size >= app.MinArticleFontSize && size <= app.MaxArticleFontSize) {
								s.prefs.ArticleFontSize = size
								s.save()
							}
						})
					}).Description("0 表示跟随界面字号；自定义范围 12–28。")
					ui.Field("文章行高", func() {
						value := ui.NewSignal(s.prefs.ArticleLineHeight)
						ui.NumberInput(value, app.MinArticleLineHeight, app.MaxArticleLineHeight, 0.05).
							Label("文章行高").OnChange(func() {
							s.prefs.ArticleLineHeight = math.Round(value.Get()*100) / 100
							s.save()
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
							s.save()
						})
					}).Description("升序/降序按钮仍然可用，决定最新还是最旧在前。")
					ui.Field("文章列表预览图", func() {
						listThumbs := ui.NewSignal(s.prefs.ShowListThumbnails())
						ui.Switch(listThumbs, "").OnChange(func() {
							on := listThumbs.Get()
							s.prefs.ListThumbnails = &on
							s.save()
						})
					}).Description("关闭后文章列表卡片不再加载和显示预览缩略图，预计节省约 35 MB 常驻内存。")
					ui.Field("打开文章时标记为已读", func() {
						markRead := ui.NewSignal(s.prefs.MarkReadOnOpen)
						ui.Switch(markRead, "").OnChange(func() {
							s.prefs.MarkReadOnOpen = markRead.Get()
							s.save()
						})
					})
					ui.Field("剥离链接跟踪参数", func() {
						strip := ui.NewSignal(s.prefs.StripTrackers)
						ui.Switch(strip, "").OnChange(func() {
							s.prefs.StripTrackers = strip.Get()
							s.save()
						})
					}).Description("移除链接中的 utm_source、fbclid 等已知跟踪参数；个别依赖参数的站点可关闭。")
					ui.Field("启动时自动刷新", func() {
						refresh := ui.NewSignal(s.prefs.RefreshOnStart)
						ui.Switch(refresh, "").OnChange(func() {
							s.prefs.RefreshOnStart = refresh.Get()
							s.save()
						})
					})
					ui.Field("每个订阅源保留文章数", func() {
						value := ui.NewSignal(float64(s.prefs.PostsPerFeed))
						ui.NumberInput(value, 50, 2000, 50).OnChange(func() {
							s.prefs.PostsPerFeed = int(math.Round(value.Get()))
							s.save()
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
								s.save()
							})
							ui.Radio(remote,
								app.ResourceAccessWebview, "由 WebView 直接加载").OnChange(func() {
								s.prefs.RemoteResources = remote.Get()
								s.save()
							})
						})
					}).Description("Ressu代理: 客户端主动抓取资源，可能因为请求指纹等问题被限制").Description("WebView: 直接访问源地址，可能会因CORS等策略被拦截").Description("(总之这个功能槽点很多，默认使用WebView模式)")
					ui.Field("图片缓存上限（MB）", func() {
						value := ui.NewSignal(float64(s.prefs.ImageCacheLimit))
						ui.NumberInput(value, 32, 512, 16).OnChange(func() {
							s.prefs.ImageCacheLimit = int(math.Round(value.Get()))
							s.save()
						})
					}).Description(func() string { return cacheUsageDescription(s.storage.Get()) })
				})

				ui.Fieldset("链接", func() {
					ui.Field("打开文章链接", func() {
						openLinks := ui.NewSignal(s.prefs.OpenLinks)
						ui.RadioGroup(func() {
							ui.Radio(openLinks,
								app.OpenLinksBrowser, "系统浏览器").OnChange(func() {
								s.prefs.OpenLinks = openLinks.Get()
								s.save()
							})
							ui.Radio(openLinks,
								app.OpenLinksWindow, "应用内窗口").OnChange(func() {
								s.prefs.OpenLinks = openLinks.Get()
								s.save()
							})
						})
					})
				})

				ui.Fieldset("数据", func() {
					ui.Column().Style(style.Gap(8)).Children(func() {
						ui.Text("数据目录").Style(style.TextColor(muted))
						ui.Text(s.callbacks.DataDir()).Selectable().Style(style.Font("monospace"))
						ui.Text(func() string { return dbSizeDescription(s.storage.Get()) }).Style(style.TextColor(muted))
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

		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(border))
		ui.Row().Style(style.NoShrink(true), style.Padding(12, 20), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Show(func() bool { return s.err.Get() != "" }, func() {
				ui.Text(s.err).Style(style.TextColor(danger), style.Grow(1))
			}, func() {
				ui.Show(func() bool { return s.notice.Get() != "" }, func() {
					ui.Text(s.notice).Style(style.TextColor(muted), style.Grow(1))
				}, func() {
					ui.Textf("更改会自动保存").Style(style.TextColor(muted), style.Grow(1))
				})
			})
			ui.Button("关闭").OnClick(func() {
				if s.window != nil {
					s.window.Close()
				}
			})
		})
	})
}

// refreshStorage reloads the disk usage figures and schedules itself
// again, so the window stays current while it is open. Runs on the UI
// thread (Context.After applies with the window's context).
func (s *settingsView) refreshStorage() {
	if s.callbacks.StorageUsage == nil {
		return
	}
	s.storage.Set(s.callbacks.StorageUsage())
	s.ctx.After(storageRefreshInterval+10*time.Millisecond, s.refreshStorage)
}

// save persists the current draft and re-seeds the preview from the
// normalized result; the appearance signal compares by ==, so a value
// the store kept as-is wakes nothing. On failure it shows the error
// inline and keeps the draft editable.
func (s *settingsView) save() {
	stored, err := s.callbacks.Save(s.prefs)
	if err != nil {
		s.fail(err)
		return
	}
	s.prefs = stored
	s.err.Set("")
	s.appearance.Set(appearanceOf(stored))
	s.succeed("已保存")
}

// succeed shows a short confirmation in the footer, clearing itself
// after noticeDuration. The pending expiry cancels, so a second action
// keeps its own notice up for the full duration instead of inheriting
// the first one's remainder. The timer schedules through the captured
// window context: save may run outside a frame (the tests do).
func (s *settingsView) succeed(message string) {
	s.err.Set("")
	s.notice.Set(message)
	if s.noticeCancel != nil {
		s.noticeCancel()
	}
	if s.ctx == nil {
		return
	}
	s.noticeCancel = s.ctx.After(noticeDuration+10*time.Millisecond, func() {
		s.notice.Set("")
	})
}

// fail shows an inline error and keeps the current draft editable; the
// error stands until the next save clears it.
func (s *settingsView) fail(err error) {
	s.notice.Set("")
	s.err.Set(fmt.Sprintf("操作失败：%v", err))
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
// stacks are picked from the popup and a custom CSS font-family list can
// be typed. The draft commits when an option is highlighted or the input
// loses focus, so typing does not save on every keystroke. family reads
// and apply writes the stored value through the view, so a save's
// normalized copy cannot strand the field on a stale struct.
func (s *settingsView) fontFamilyField(theme *ui.Memo[*ui.Theme], label string, draft *ui.Signal[string], family func() string, apply func(string)) {
	ui.Field(label, func() {
		cb := ui.ComboboxBase(draft)
		cb.Input.Placeholder("系统默认").AutoComplete(ui.AutoCompleteList).Label(label)
		cb.Popup(func(panel ui.Element) {
			panel.Style(style.Padding(4),
				style.Background(func() style.Color { return theme.Get().Surface }),
				style.BorderWidth(1),
				style.BorderColor(func() style.Color { return theme.Get().Border }))
			for _, option := range fontFamilyOptions {
				// A Checked state takes constant colors — a dynamic attr in a
				// state panics as it builds — and the popup re-makes its items
				// while they show, so each open picks up the theme of the
				// moment; Untrack reads the memo once on purpose.
				accent := ui.Untrack(func() style.Color { return theme.Get().Accent })
				accentText := ui.Untrack(func() style.Color { return theme.Get().AccentText })
				item := cb.Item(option.value).Style(style.Padding(6, 10), style.Checked(
					style.Background(accent),
					style.TextColor(accentText)))
				item.Children(func() { ui.Text(option.label) })
			}
		})
		commit := func(text string) {
			if value := fontFamilyValue(text); value != family() {
				apply(value)
				draft.Set(fontFamilyLabel(value))
				s.save()
			}
		}
		// An option highlighted in the popup commits at once.
		ui.Watch(func() string {
			chosen, ok := cb.Highlighted()
			if !ok {
				return ""
			}
			return chosen
		}, func(chosen, _ string) {
			if chosen != "" {
				commit(chosen)
			}
		})
		// Losing focus commits the typed draft; the initial apply sees
		// the draft equal to the stored label and skips.
		ui.Watch(func() bool { return !cb.Input.Focused() }, func(blurred, _ bool) {
			if blurred {
				commit(draft.Get())
			}
		})
	}).Description("选择预设字体，或输入字体名称（多个字体用英文逗号分隔）。")
}
