// Package dialog renders reusable native confirmations and notifications.
package dialog

import (
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	guitheme "github.com/sdttttt/ressu/mygoui/theme"
)

const maxPendingNotifications = 32

// Notification is a native toast requested outside the main view frame.
type Notification struct {
	Type        string
	Title       string
	Description string
}

// Notifications queues native toasts until the main window can show them.
type Notifications struct {
	mu         sync.Mutex
	window     *mygo.Window
	appearance func() guitheme.Appearance
	pending    []Notification
}

// NewNotifications creates a notification queue.
func NewNotifications(appearance func() guitheme.Appearance) *Notifications {
	return &Notifications{appearance: appearance}
}

// Attach connects the queue to the window that draws native toasts.
func (n *Notifications) Attach(window *mygo.Window) {
	n.mu.Lock()
	n.window = window
	pending := len(n.pending) > 0
	n.mu.Unlock()
	if pending {
		n.invalidate(window)
	}
}

// Show queues a notification and asks the main window to draw it.
func (n *Notifications) Show(notification Notification) {
	notification = normalizeNotification(notification)
	if notification.Title == "" {
		return
	}

	n.mu.Lock()
	if len(n.pending) >= maxPendingNotifications {
		n.pending = append(n.pending[:0], n.pending[1:]...)
	}
	n.pending = append(n.pending, notification)
	window := n.window
	n.mu.Unlock()
	n.invalidate(window)
}

func (n *Notifications) invalidate(window *mygo.Window) {
	if window != nil && !window.IsDestroyed() {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		window.Invalidate()
	}
}

func normalizeNotification(notification Notification) Notification {
	notification.Type = strings.ToLower(strings.TrimSpace(notification.Type))
	switch notification.Type {
	case "error", "warning", "info", "success":
	default:
		notification.Type = "info"
	}
	notification.Title = strings.TrimSpace(notification.Title)
	notification.Description = strings.TrimSpace(notification.Description)
	return notification
}

func (n *Notifications) Draw() {
	c := ui.Current()
	n.mu.Lock()
	pending := n.pending
	n.pending = nil
	n.mu.Unlock()

	for _, notification := range pending {
		c.AddToast(ui.Toast{
			Type:        notification.Type,
			Title:       notification.Title,
			Description: notification.Description,
		})
	}

	appearance := n.appearance
	if appearance == nil {
		appearance = func() guitheme.Appearance { return guitheme.Appearance{} }
	}
	state := appearance()
	theme := guitheme.New(state)

	ui.ToastViewportBase(
		func(viewport ui.Element) {
			viewport.Style(s.Bottom(guitheme.StatusBarHeight(state.FontSize)), s.Padding(theme.Space(4)),
				s.Align(s.End), s.Gap(theme.Space(2)))
		},
		func(part ui.ToastParts) {
			drawNotification(theme, part)
		},
	)
}

func drawNotification(theme *ui.Theme, part ui.ToastParts) {
	toast := part.Toast
	root := part.Root
	// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
	// TODO(mygo 1.0): .MaxWidth is an attribute now: put s.MaxWidth(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Row is an attribute now: put s.Direction(s.Horizontal) in the element's Style, given a signal or a function of the state
	root.Style(s.Align(s.Stretch), s.Gap(theme.Space(2.5)),
		s.Padding(theme.Space(2.5), theme.Space(3.5)), s.Radius(theme.Space(2)),
		s.Background(theme.Surface), s.BorderWidth(1), s.BorderColor(theme.Border), s.MaxWidth(420),
		s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.18)}))

	// TODO(mygo 1.0 S2): the timed fade-out was driven by ToastParts.Left() polling,
	// which is gone; redo it with s.Exit(…)/Timeout semantics.

	root.Children(func() {
		// TODO(mygo 1.0): .Width(theme.Space(0.75)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Radius(theme.Space(0.5)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Background(notificationColor(theme, toast.Type)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(theme.Space(0.75)), s.NoShrink(true), s.Radius(theme.Space(0.5)), s.Background(notificationColor(theme, toast.Type)))

		// TODO(mygo 1.0): .Gap(theme.Space(0.75)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Shrink(1), s.Gap(theme.Space(0.75))).Children(func() {
			// TODO(mygo 1.0): .FontSize(theme.FontSize) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(theme.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(toast.Title).Style(s.FontSize(theme.FontSize), s.FontWeight(600), s.TextColor(theme.Text))
			if toast.Description != "" {
				// TODO(mygo 1.0): .FontSize(theme.FontSize * 0.82) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(toast.Description).Style(s.FontSize(theme.FontSize*0.82), s.TextColor(theme.TextMuted))
			}
		})

		closeButton := part.CloseButton().Label("关闭通知")
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		closeButton.Style(s.NoShrink(true), s.Padding(theme.Space(0.5), theme.Space(1)), s.Radius(theme.Space(1)),
			s.Background(s.Transparent))
		closeButton.Children(func() {
			// TODO(mygo 1.0): .FontSize(theme.FontSize * 1.15) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.FontSize(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("×").Style(s.FontSize(theme.FontSize*1.15), s.TextColor(theme.TextMuted))
		})
	})
}

func notificationColor(theme *ui.Theme, kind string) s.Color {
	switch kind {
	case "error":
		return theme.Danger
	case "warning":
		return theme.Warning
	case "success":
		return theme.Success
	default:
		return theme.Accent
	}
}
