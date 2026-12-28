package dialog

import (
	"sync"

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

// Help renders the native keyboard shortcut modal. The open signal drives
// ui.Dialog: Show sets it from any goroutine through the attached window,
// and Escape or a press outside clears it through the overlay itself, so
// no extra visibility mirror is kept.
type Help struct {
	mu         sync.Mutex
	window     *mygo.Window
	open       ui.Signal[bool]
	appearance func() guitheme.Appearance
}

// NewHelp creates the in-app keyboard shortcut host.
func NewHelp(appearance func() guitheme.Appearance) *Help {
	return &Help{appearance: appearance}
}

// Attach connects the modal to the window that renders it.
func (h *Help) Attach(window *mygo.Window) {
	if h != nil {
		h.mu.Lock()
		h.window = window
		h.mu.Unlock()
	}
}

// Show opens the keyboard shortcut modal.
func (h *Help) Show() {
	if h == nil {
		return
	}
	h.dispatch(func() { h.open.Set(true) })
}

// dispatch runs fn on the UI thread: through the attached window when one
// exists, directly otherwise — tests, and callers arriving after the window
// went away, where a stale signal write is harmless.
func (h *Help) dispatch(fn func()) {
	if h == nil {
		return
	}
	h.mu.Lock()
	window := h.window
	h.mu.Unlock()
	if window != nil && !window.IsDestroyed() {
		window.Update(fn)
		return
	}
	fn()
}

// Visible reports whether the keyboard shortcut modal is open.
func (h *Help) Visible() bool {
	return h != nil && h.open.Peek()
}

// Draw declares the keyboard shortcut modal inside the window's view. The
// Dialog mounts and unmounts its content as the open signal moves, and the
// overlay closes it on Escape or a press outside.
func (h *Help) Draw() {
	if h == nil {
		return
	}
	theme := func() *ui.Theme { return guitheme.New(h.appearance()) }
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
	})
}

// drawHelpShortcut renders one keyboard action row.
func drawHelpShortcut(theme func() *ui.Theme, shortcut helpShortcut) {
	ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.MinWidth(54), s.Padding(4, 8), s.Radius(6), s.Align(s.Center),
			s.Background(func() s.Color { return theme().SurfaceHover }),
			s.BorderWidth(1), s.BorderColor(func() s.Color { return theme().Border })).
			Children(func() {
				ui.Text(shortcut.key).Style(s.SingleLine(true))
			})
		ui.Text(shortcut.description).
			Style(s.Grow(1), s.TextColor(func() s.Color { return theme().TextMuted }))
	})
}
