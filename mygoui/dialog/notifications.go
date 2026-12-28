// Package dialog renders reusable native confirmations and notifications.
package dialog

import (
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	guitheme "github.com/sdttttt/ressu/mygoui/theme"
)

const maxPendingNotifications = 32

// toastFade is how long a toast fades out once its time runs out.
const toastFade = 150 * time.Millisecond

// Notification is a native toast requested outside the main view frame.
type Notification struct {
	Type        string
	Title       string
	Description string
}

// Notifications queues native toasts until the main window can show them.
//
// The 0.11 host painted the queue inside its view; in 1.0 toasts are added
// imperatively with Context.AddToast and the view only declares the
// viewport that places them, so Show hands each queued toast to the
// window's context through Window.Update, and Draw's first run flushes
// whatever piled up before the view mounted.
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

// Attach connects the queue to the window that draws native toasts, and
// flushes whatever piled up before the window existed.
func (n *Notifications) Attach(window *mygo.Window) {
	n.mu.Lock()
	n.window = window
	pending := len(n.pending) > 0
	n.mu.Unlock()
	if pending {
		n.post(n.drain)
	}
}

// Show queues a notification and hands it to the main window's context.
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
	n.mu.Unlock()
	n.post(n.drain)
}

// post runs fn through the attached window's context, dropping it once the
// window has gone away: a toast addressed to a dead window has nowhere to
// show, and newer ones keep the queue.
func (n *Notifications) post(fn func()) {
	n.mu.Lock()
	window := n.window
	n.mu.Unlock()
	if window == nil || window.IsDestroyed() {
		return
	}
	window.Update(fn)
}

// drain hands the queued toasts to the window's toast viewport. Runs on
// the UI thread (Window.Update callbacks, and Draw's first run).
func (n *Notifications) drain() {
	n.mu.Lock()
	pending := n.pending
	n.pending = nil
	n.mu.Unlock()
	if len(pending) == 0 {
		return
	}
	if c := ui.Current(); c != nil {
		for _, notification := range pending {
			c.AddToast(ui.Toast{
				Type:        notification.Type,
				Title:       notification.Title,
				Description: notification.Description,
			})
		}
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

// Draw declares the window's toast viewport inside the view, flushing any
// toasts queued before the view mounted first. Runs once per mount; toasts
// themselves arrive through AddToast and time out on their own (the 0.11
// viewport repainted a polled fade every frame instead).
func (n *Notifications) Draw() {
	n.drain()

	appearance := n.appearance
	if appearance == nil {
		appearance = func() guitheme.Appearance { return guitheme.Appearance{} }
	}
	theme := func() *ui.Theme { return guitheme.New(appearance()) }

	ui.ToastViewportBase(
		func(viewport ui.Element) {
			viewport.Style(
				s.Bottom(func() float32 { return guitheme.StatusBarHeight(appearance().FontSize) }),
				s.Padding(func() float32 { return theme().Space(4) }),
				s.Align(s.End),
				s.Gap(func() float32 { return theme().Space(2) }))
		},
		func(part ui.ToastParts) {
			drawNotification(theme, part)
		},
	)
}

func drawNotification(theme func() *ui.Theme, part ui.ToastParts) {
	toast := part.Toast
	root := part.Root
	root.Style(s.Align(s.Stretch),
		s.Gap(func() float32 { return theme().Space(2.5) }),
		s.PaddingY(func() float32 { return theme().Space(2.5) }),
		s.PaddingX(func() float32 { return theme().Space(3.5) }),
		s.Radius(func() float32 { return theme().Space(2) }),
		s.Background(func() s.Color { return theme().Surface }),
		s.BorderWidth(1),
		s.BorderColor(func() s.Color { return theme().Border }),
		s.MaxWidth(420),
		s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.18)}),
		// A toast leaves with a short fade once its timeout closes it; the
		// element needs both an Exit pose and a transition to linger.
		s.Exit(s.Opacity(0)),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: toastFade, Ease: ui.EaseOut}}))

	root.Children(func() {
		ui.Box().Style(s.NoShrink(true), s.Width(func() float32 { return theme().Space(0.75) }),
			s.Radius(func() float32 { return theme().Space(0.5) }),
			s.Background(func() s.Color { return notificationColor(theme(), toast.Type) }))

		ui.Column().Style(s.Shrink(1), s.Gap(func() float32 { return theme().Space(0.75) })).Children(func() {
			ui.Text(toast.Title).Style(
				s.FontSize(func() float32 { return theme().FontSize }),
				s.FontWeight(600),
				s.TextColor(func() s.Color { return theme().Text }))
			if toast.Description != "" {
				ui.Text(toast.Description).Style(
					s.FontSize(func() float32 { return theme().FontSize * 0.82 }),
					s.TextColor(func() s.Color { return theme().TextMuted }))
			}
		})

		closeButton := part.CloseButton().Label("关闭通知")
		closeButton.Style(s.NoShrink(true),
			s.PaddingY(func() float32 { return theme().Space(0.5) }),
			s.PaddingX(func() float32 { return theme().Space(1) }),
			s.Radius(func() float32 { return theme().Space(1) }),
			s.Background(s.Transparent))
		closeButton.Children(func() {
			ui.Text("×").Style(
				s.FontSize(func() float32 { return theme().FontSize * 1.15 }),
				s.TextColor(func() s.Color { return theme().TextMuted }))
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
