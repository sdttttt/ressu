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
	view := &addTagView{
		callbacks: callbacks,
		prefs:     prefs,
		attached:  attached,
		postRef:   postRef,
	}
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

// addTagView keeps the tag draft and the operation state.
type addTagView struct {
	callbacks    Callbacks
	prefs        app.Prefs
	window       *mygo.Window
	name         ui.Signal[string]
	keywords     ui.Signal[string] // comma separated draft
	color        string            // palette keyword chosen by hand, "" while unchosen
	colorTouched bool              // whether a palette swatch was picked by hand
	postRef      app.PostRef
	attached     bool
	pending      bool
	err          string
}

// applyDraft fills the form, resetting any state left over from a previous
// draft.
func (s *addTagView) applyDraft(name string, keywords string, postRef app.PostRef, attached bool) {
	s.name.Set(name)
	s.keywords.Set(keywords)
	s.postRef = postRef
	s.attached = attached
	s.color = ""
	s.colorTouched = false
	s.pending = false
	s.clearError()
}

// draw renders one frame of the tag form.
func (s *addTagView) draw() {
	theme := guitheme.New(guitheme.Appearance{Theme: s.prefs.Theme, FontSize: s.prefs.FontSize, FontFamily: s.prefs.UIFontFamily})

	ui.Themed(theme).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Padding(20, 24)).Children(func() {
			ui.Form(func() {
				ui.Field("标签名称", func() {
					ui.TextInput(&s.name).Placeholder("例如：机器学习")
				})
				ui.Field("关键词", func() {
					ui.TextInput(&s.keywords).Placeholder("例如：AI, 大模型, LLM")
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
				if s.pending {
					label = "正在创建…"
				}
				ui.Button(label).Disabled(s.pending || strings.TrimSpace(s.name.Get()) == "").OnClick(func() {
					s.startCreate()
				})
			})
		})

		// TODO(mygo 1.0): .Background(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(theme.Border))
		ui.Row().Style(style.NoShrink(true), style.Padding(6, 10), style.Gap(6), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if s.err != "" {
				// TODO(mygo 1.0): .TextColor(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(s.err).Style(style.TextColor(theme.Danger), style.Grow(1))
			} else {
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("关键词命中的文章会在刷新时自动打标").Style(style.TextColor(theme.TextMuted), style.Grow(1))
			}
		})
	})
}

// drawPalette renders the color swatches of the tag palette.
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
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if keyword == s.shownColor() {
				swatch.Children(func() {
					// TODO(mygo 1.0): .Background(theme.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(style.Width(swatchCoreSize), style.Height(swatchCoreSize), style.Radius(swatchCoreRadius), style.Background(theme.Background))
				})
			}
			// TODO(mygo 1.0): this handler changes s.color, s.colorTouched, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			swatch.OnClick(func() {
				s.color = keyword
				s.colorTouched = true
			})
		}
	})
}

// shownColor returns the palette keyword the swatches highlight: the one
// picked by hand, or the one the tag name hashes to.
func (s *addTagView) shownColor() string {
	if s.colorTouched {
		return s.color
	}
	return app.PaletteColorFor(strings.TrimSpace(s.name.Get()))
}

// startCreate stores the draft as a tag, attaching it to the draft's post
// when the window opened from a selection over one.
func (s *addTagView) startCreate() {
	name := strings.TrimSpace(s.name.Get())
	if name == "" || s.pending {
		return
	}
	keywords := splitKeywords(s.keywords.Get())
	color := ""
	if s.colorTouched {
		color = s.color
	}
	s.pending = true
	s.clearError()
	s.invalidate()

	go func() {
		var err error
		if s.attached {
			_, err = s.callbacks.CreateAndAttach(name, keywords, color, s.postRef)
		} else {
			_, err = s.callbacks.Create(name, keywords, color)
		}
		window := s.window
		s.complete(func() {
			s.pending = false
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
	s.err = ""
}

// fail records an error message for the next frame.
func (s *addTagView) fail(err error) {
	s.err = "创建失败：" + err.Error()
}

// invalidate requests a redraw when the window still exists.
func (s *addTagView) invalidate() {
	if window := s.window; window != nil && !window.IsDestroyed() {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		window.Invalidate()
	}
}
