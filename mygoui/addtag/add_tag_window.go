// Package addtag renders the native tag creation window, opened from the
// reader page's selection context menu or the sidebar.
package addtag

import (
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	guitheme "github.com/sdttttt/ressu/mygoui/theme"
	appwindow "github.com/sdttttt/ressu/mygoui/window"
)

const (
	// addTagWidth is the initial content width of the add-tag window.
	addTagWidth = 440

	// addTagHeight is the initial content height of the add-tag window.
	addTagHeight = 340

	// addTagMinHeight is the minimum content height of the add-tag window.
	addTagMinHeight = 300

	// swatchSize is the side of one palette swatch, and swatchRadius its
	// circle radius.
	swatchSize   = float32(22)
	swatchRadius = swatchSize / 2

	// swatchCoreSize is the side of the background-colored core that marks
	// the selected swatch.
	swatchCoreSize   = float32(12)
	swatchCoreRadius = swatchCoreSize / 2
)

var addTagWindow struct {
	sync.Mutex
	window *mygo.Window
	view   *addTagView
}

// Callbacks are the operations a native tag creation surface may invoke.
type Callbacks struct {
	Appearance      func() app.Prefs
	Create          func(name string, keywords []string, color string) (app.Tag, error)
	CreateAndAttach func(name string, keywords []string, color string, postRef app.PostRef) (app.Tag, error)
}

// Open opens the blank native tag creation window.
func Open(parent *mygo.Window, callbacks Callbacks) {
	open(parent, "", "", app.PostRef{}, false, callbacks)
}

// OpenPrefilled opens the native tag creation window pre-filled with the
// selected text, in the selection-based creation flow. When postRef holds a
// post, confirming creates the tag and attaches it to that post; otherwise
// it only creates the tag.
func OpenPrefilled(parent *mygo.Window, selection string, postRef app.PostRef, callbacks Callbacks) {
	open(parent, selection, selection, postRef, true, callbacks)
}

// OpenAttached opens the blank native tag creation window whose confirmation
// attaches the new tag to postRef, for the article header's new-tag entry.
func OpenAttached(parent *mygo.Window, postRef app.PostRef, callbacks Callbacks) {
	open(parent, "", "", postRef, true, callbacks)
}

// open opens the single native tag creation window, optionally pre-filled.
func open(
	parent *mygo.Window,
	name string,
	keywords string,
	postRef app.PostRef,
	attached bool,
	callbacks Callbacks,
) {
	addTagWindow.Lock()
	if window := addTagWindow.window; window != nil && !window.IsDestroyed() {
		view := addTagWindow.view
		addTagWindow.Unlock()
		if view != nil {
			window.Update(func() { view.applyDraft(name, keywords, postRef, attached) })
		}
		window.Show()
		window.Focus()
		return
	}
	addTagWindow.Unlock()

	prefs := callbacks.Appearance()
	view := newAddTagView(callbacks, prefs)
	view.attached = attached
	view.postRef = postRef
	view.applyDraft(name, keywords, postRef, attached)
	options := mygo.WindowOptions{
		Title:           "创建标签",
		Width:           addTagWidth,
		Height:          addTagHeight,
		UseContentSize:  true,
		MinWidth:        380,
		MinHeight:       addTagMinHeight,
		Parent:          parent,
		StateKey:        "add-tag",
		BackgroundColor: "light-dark(#ffffff, #101012)",
		Content:         ui.View(func() { view.draw() }),
	}
	window := appwindow.New(parent, options)
	view.window = window

	addTagWindow.Lock()
	addTagWindow.window = window
	addTagWindow.view = view
	addTagWindow.Unlock()
	window.OnClosed(func() {
		addTagWindow.Lock()
		if addTagWindow.window == window {
			addTagWindow.window = nil
			addTagWindow.view = nil
		}
		addTagWindow.Unlock()
	})
}

// addTagView keeps the tag draft and the operation state. Everything the
// view shows lives in signals, since 1.0 runs the view once: the draft
// fields the text inputs own, the palette pick, the creation-in-flight
// flag, and the status line. postRef, attached, prefs and the window are
// fixed once the window opens; applyDraft rewrites them only on the UI
// thread while no creation runs.
type addTagView struct {
	callbacks    Callbacks
	prefs        app.Prefs
	window       *mygo.Window
	name         *ui.Signal[string]
	keywords     *ui.Signal[string] // comma separated draft
	color        *ui.Signal[string] // palette keyword chosen by hand, "" while unchosen
	colorTouched *ui.Signal[bool]   // whether a palette swatch was picked by hand
	postRef      app.PostRef
	attached     bool
	pending      *ui.Signal[bool]
	err          *ui.Signal[string]
}

// newAddTagView makes a view with its signals ready, for the window open()
// and the rendering tests alike.
func newAddTagView(callbacks Callbacks, prefs app.Prefs) *addTagView {
	return &addTagView{
		callbacks:    callbacks,
		prefs:        prefs,
		name:         ui.NewSignal(""),
		keywords:     ui.NewSignal(""),
		color:        ui.NewSignal(""),
		colorTouched: ui.NewSignal(false),
		pending:      ui.NewSignal(false),
		err:          ui.NewSignal(""),
	}
}

// applyDraft fills the form, resetting any state left over from a previous
// draft.
func (s *addTagView) applyDraft(name string, keywords string, postRef app.PostRef, attached bool) {
	s.name.Set(name)
	s.keywords.Set(keywords)
	s.postRef = postRef
	s.attached = attached
	s.color.Set("")
	s.colorTouched.Set(false)
	s.pending.Set(false)
	s.clearError()
}

// draw declares the tag form. The window takes its appearance snapshot when
// it opens, so the theme reads stay plain values; the reactive parts are the
// confirm button's label and enabled state, the palette highlight, and the
// status line.
func (s *addTagView) draw() {
	theme := guitheme.New(guitheme.Appearance{Theme: s.prefs.Theme, FontSize: s.prefs.FontSize, FontFamily: s.prefs.UIFontFamily})

	ui.Themed(theme).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Padding(20, 24)).Children(func() {
			ui.Form(func() {
				ui.Field("标签名称", func() {
					ui.TextInput(s.name).Placeholder("例如：机器学习")
				})
				ui.Field("关键词", func() {
					ui.TextInput(s.keywords).Placeholder("例如：AI, 大模型, LLM")
				}).Description("多个关键词用逗号分隔，命中即打标。")
				ui.Field("颜色", func() {
					s.drawPalette(theme)
				})
			})

			ui.Column().Style(style.Padding(16, 0), style.Gap(8)).Children(func() {
				label := "创建标签"
				if s.attached {
					label = "创建并归类"
				}
				ui.Button(func() string {
					if s.pending.Get() {
						return "正在创建…"
					}
					return label
				}).Disabled(func() bool { return s.pending.Get() || strings.TrimSpace(s.name.Get()) == "" }).
					OnClick(func() {
						s.startCreate()
					})
			})
		})

		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(theme.Border))
		ui.Row().Style(style.NoShrink(true), style.Padding(6, 10), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Show(func() bool { return s.err.Get() != "" },
				func() {
					ui.Text(s.err.Get()).Style(style.TextColor(theme.Danger), style.Grow(1))
				},
				func() {
					ui.Text("关键词命中的文章会在刷新时自动打标").
						Style(style.TextColor(theme.TextMuted), style.Grow(1))
				})
		})
	})
}

// drawPalette renders the color swatches of the tag palette. Each swatch's
// core follows the picked color through a Show, so clicking a swatch (or
// typing a name that hashes elsewhere) moves the highlight without a
// rebuild.
func (s *addTagView) drawPalette(theme *ui.Theme) {
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		for _, keyword := range app.TagPalette {
			color, ok := guitheme.TagSwatch(keyword)
			if !ok {
				color = theme.TextMuted
			}
			label := guitheme.TagColorLabels[keyword]
			if label == "" {
				label = keyword
			}
			swatch := ui.ButtonBase().
				Key("tag-color-"+keyword).
				Style(style.Width(swatchSize), style.Height(swatchSize), style.Radius(swatchRadius), style.Background(color)).
				Label("颜色：" + label).
				Tooltip(label)
			swatch.Children(func() {
				ui.Show(func() bool { return keyword == s.shownColor() }, func() {
					ui.Box().Style(style.Width(swatchCoreSize), style.Height(swatchCoreSize),
						style.Radius(swatchCoreRadius), style.Background(theme.Background))
				})
			})
			swatch.OnClick(func() {
				s.color.Set(keyword)
				s.colorTouched.Set(true)
			})
		}
	})
}

// shownColor returns the palette keyword the swatches highlight: the one
// picked by hand, or the one the tag name hashes to.
func (s *addTagView) shownColor() string {
	if s.colorTouched.Get() {
		return s.color.Get()
	}
	return app.PaletteColorFor(strings.TrimSpace(s.name.Get()))
}

// startCreate stores the draft as a tag, attaching it to the draft's post
// when the window opened from a selection over one. The busy signal both
// dims the confirm button and guards here; the reads it pairs with happen
// on the UI thread, before the goroutine starts.
func (s *addTagView) startCreate() {
	name := strings.TrimSpace(s.name.Get())
	if name == "" || s.pending.Get() {
		return
	}
	keywords := splitKeywords(s.keywords.Get())
	color := ""
	if s.colorTouched.Get() {
		color = s.color.Get()
	}
	s.pending.Set(true)
	s.clearError()

	go func() {
		var err error
		if s.attached {
			_, err = s.callbacks.CreateAndAttach(name, keywords, color, s.postRef)
		} else {
			_, err = s.callbacks.Create(name, keywords, color)
		}
		window := s.window
		s.complete(func() {
			s.pending.Set(false)
			if err != nil {
				s.fail(err)
				return
			}
		})
		if err == nil && window != nil && !window.IsDestroyed() {
			window.Close()
		}
	}()
}

// splitKeywords splits the comma separated draft; the service trims the
// entries and drops the blank and repeated ones.
func splitKeywords(draft string) []string {
	return strings.Split(draft, ",")
}

// complete applies an async result on the UI thread.
func (s *addTagView) complete(update func()) {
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

// clearError removes the previous operation result.
func (s *addTagView) clearError() {
	s.err.Set("")
}

// fail records an error message for the status line.
func (s *addTagView) fail(err error) {
	s.err.Set("创建失败：" + err.Error())
}
