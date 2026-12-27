package dialog

import (
	"sync/atomic"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	guitheme "github.com/sdttttt/ressu/mygoui/theme"
)

// helpShortcut describes one application keyboard action.
type helpShortcut struct {
	key         string
	description string
}

var helpShortcuts = []helpShortcut{
	{key: "Space", description: "向下滚动正文，到底时读下一篇"},
	{key: "m", description: "切换已读 / 未读"},
	{key: "v", description: "在浏览器中打开原文"},
	{key: "h", description: "上一个订阅源"},
	{key: "l", description: "下一个订阅源"},
	{key: "?", description: "在阅读区显示快捷键帮助"},
	{key: "Cmd/Ctrl+/", description: "在任意位置显示快捷键帮助"},
}

// Help renders the native keyboard shortcut modal.
type Help struct {
	// open backs ui.Dialog in 1.0; the overlay closes itself by setting it
	// to false on Escape or an outside press. TODO(mygo 1.0 S2): keep the
	// requested/visible mirror in signals instead of atomics.
	open       ui.Signal[bool]
	requested  atomic.Bool
	visible    atomic.Bool
	window     *mygo.Window
	appearance func() guitheme.Appearance
}

// NewHelp creates the in-app keyboard shortcut host.
func NewHelp(appearance func() guitheme.Appearance) *Help {
	return &Help{appearance: appearance}
}

// Attach connects the modal to the window that renders it.
func (h *Help) Attach(window *mygo.Window) {
	if h != nil {
		h.window = window
	}
}

// Show opens the keyboard shortcut modal.
func (h *Help) Show() {
	if h != nil {
		h.requested.Store(true)
		h.visible.Store(true)
		h.invalidate()
	}
}

// Visible reports whether the keyboard shortcut modal is open.
func (h *Help) Visible() bool {
	return h != nil && h.visible.Load()
}

// Draw renders the help modal when it is open.
func (h *Help) Draw() {
	if h == nil {
		return
	}
	if h.requested.Swap(false) {
		h.open.Set(true)
		h.visible.Store(true)
	}
	if !h.open.Peek() {
		return
	}

	theme := guitheme.New(h.appearance())
	ui.Themed(theme).Children(func() {
		ui.Dialog(&h.open, func(panel ui.Element) {
			panel.Label("快捷键")
			ui.Column().Style(s.MaxWidth(390), s.Gap(12)).Children(func() {
				ui.Text("快捷键").Style(s.FontSize(17), s.FontWeight(s.Bold)).
					Role(ui.RoleHeading).Level(2)
				for _, shortcut := range helpShortcuts {
					drawHelpShortcut(theme, shortcut)
				}
			})
		})
		// TODO(mygo 1.0 S2): Dismissed() is gone; the overlay closes by its open
		// signal, so h.visible no longer follows Escape/outside presses here.
	})
}

func (h *Help) invalidate() {
	if h.window != nil && !h.window.IsDestroyed() {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		h.window.Invalidate()
	}
}

// drawHelpShortcut renders one keyboard action row.
func drawHelpShortcut(theme *ui.Theme, shortcut helpShortcut) {
	ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): .Background(theme.SurfaceHover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.MinWidth(54), s.Padding(4, 8), s.Radius(6), s.Background(theme.SurfaceHover), s.BorderWidth(1), s.BorderColor(theme.Border), s.Align(s.Center)).Children(func() {
			ui.Text(shortcut.key).Style(s.SingleLine(true))
		})
		// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(shortcut.description).
			Style(s.Grow(1), s.TextColor(theme.TextMuted))
	})
}
