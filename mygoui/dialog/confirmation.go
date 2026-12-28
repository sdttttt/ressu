package dialog

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	guitheme "github.com/sdttttt/ressu/mygoui/theme"
)

// ErrNoConfirmationSurface reports that no window can render confirmations.
var ErrNoConfirmationSurface = errors.New("no confirmation surface")

// ErrInvalidConfirmation reports an empty confirmation prompt.
var ErrInvalidConfirmation = errors.New("confirmation prompt is empty")

// ConfirmationRequest describes one destructive-action prompt.
type ConfirmationRequest struct {
	Title        string `json:"title"`
	Description  string `json:"description"`
	ConfirmLabel string `json:"confirmLabel"`
	CancelLabel  string `json:"cancelLabel"`
	Destructive  bool   `json:"destructive"`
}

// confirmationResult carries the answer to a queued request.
type confirmationResult struct {
	accepted bool
	err      error
}

// queuedConfirmation is one pending confirmation and its completion signal.
// It is pure data: whether its panel is open follows the host's active
// signal, and the answer lands by closing done.
type queuedConfirmation struct {
	ConfirmationRequest
	completed bool
	done      chan struct{}
	result    confirmationResult
}

// Confirmations renders GPU-native prompts inside the main window.
//
// The queue is plain data under mu, touched from any goroutine; the active
// signal is its projection onto the view. Draw declares one DialogFor on
// that signal, so promoting the next queued request (or clearing the last
// one) opens and closes panels declaratively, and Escape or a press
// outside clears the signal through the overlay itself — the watch Draw
// installs turns that into completing the request as cancelled, which is
// what the 0.11 Dismissed callback did.
type Confirmations struct {
	mu         sync.Mutex
	window     *mygo.Window
	appearance func() guitheme.Appearance
	queued     []*queuedConfirmation
	current    *queuedConfirmation
	active     *ui.Signal[*queuedConfirmation]

	// shown mirrors what the active signal holds; UI thread only, written
	// by the watch so a dismissal can tell the closed panel's request
	// apart from one answered by a button.
	shown *queuedConfirmation
}

// NewConfirmations creates the in-app confirmation host.
func NewConfirmations(appearance func() guitheme.Appearance) *Confirmations {
	return &Confirmations{
		appearance: appearance,
		active:     ui.NewSignal[*queuedConfirmation](nil),
	}
}

// Attach connects confirmation rendering to the main window.
func (c *Confirmations) Attach(window *mygo.Window) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.window = window
}

// Confirm shows a prompt and reports whether the user accepted it.
func (c *Confirmations) Confirm(
	ctx context.Context,
	parent *mygo.Window,
	request ConfirmationRequest,
) (bool, error) {
	request.Title = strings.TrimSpace(request.Title)
	request.Description = strings.TrimSpace(request.Description)
	if request.Title == "" || request.Description == "" {
		return false, ErrInvalidConfirmation
	}
	if request.ConfirmLabel == "" {
		request.ConfirmLabel = "确认"
	}
	if request.CancelLabel == "" {
		request.CancelLabel = "取消"
	}

	c.mu.Lock()
	surface := c.window
	c.mu.Unlock()
	if surface == nil || surface.IsDestroyed() {
		return false, ErrNoConfirmationSurface
	}

	confirmation := &queuedConfirmation{ConfirmationRequest: request, done: make(chan struct{})}
	c.enqueue(confirmation)
	off := surface.OnClosed(func() {
		c.cancel(confirmation, context.Canceled)
	})
	// The queue change projects onto the signal on the UI thread; the view
	// may not have mounted yet, in which case Draw's first run projects the
	// queue itself before declaring the dialog.
	c.dispatch(c.syncActive)

	select {
	case <-ctx.Done():
		if c.cancel(confirmation, ctx.Err()) {
			off()
		}
		return false, ctx.Err()
	case <-confirmation.done:
		off()
		return confirmation.result.accepted, confirmation.result.err
	}
}

// enqueue adds one prompt, promoting it to the active request when none is.
func (c *Confirmations) enqueue(confirmation *queuedConfirmation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current == nil {
		c.current = confirmation
		return
	}
	c.queued = append(c.queued, confirmation)
}

// cancel removes a prompt before the user answers it and wakes the waiting
// caller with err. It reports whether the prompt was still pending.
func (c *Confirmations) cancel(confirmation *queuedConfirmation, err error) bool {
	c.mu.Lock()
	if confirmation.completed {
		c.mu.Unlock()
		return false
	}
	c.removeLocked(confirmation)
	c.completeLocked(confirmation, false, err)
	c.mu.Unlock()
	c.dispatch(c.syncActive)
	return true
}

// answer records the button the user pressed and wakes the waiting caller.
// Runs on the UI thread (a dialog button's OnClick).
func (c *Confirmations) answer(confirmation *queuedConfirmation, accepted bool) {
	c.mu.Lock()
	if confirmation.completed {
		c.mu.Unlock()
		return
	}
	c.removeLocked(confirmation)
	c.completeLocked(confirmation, accepted, nil)
	c.mu.Unlock()
	c.syncActive()
}

// removeLocked takes an active or queued prompt out of the queue once,
// promoting the next queued one when the active request goes.
func (c *Confirmations) removeLocked(confirmation *queuedConfirmation) {
	if c.current == confirmation {
		c.promoteLocked()
		return
	}
	for i, item := range c.queued {
		if item == confirmation {
			c.queued = append(c.queued[:i], c.queued[i+1:]...)
			return
		}
	}
}

// promoteLocked moves the head of the queue into the active request.
func (c *Confirmations) promoteLocked() {
	if len(c.queued) == 0 {
		c.current = nil
		return
	}
	c.current = c.queued[0]
	c.queued = c.queued[1:]
}

// completeLocked publishes an answer and closes its completion signal.
func (c *Confirmations) completeLocked(confirmation *queuedConfirmation, accepted bool, err error) {
	confirmation.completed = true
	confirmation.result = confirmationResult{accepted: accepted, err: err}
	close(confirmation.done)
}

// syncActive projects the data-side queue onto the active signal. Runs on
// the UI thread (Draw, dialog handlers, and Window.Update callbacks); the
// signal compares by ==, so re-projecting an unchanged queue wakes nothing.
func (c *Confirmations) syncActive() {
	c.mu.Lock()
	current := c.current
	c.mu.Unlock()
	c.active.Set(current)
}

// dispatch runs fn on the UI thread: through the attached window when one
// exists, directly otherwise — tests, and callers arriving after the window
// went away, where a stale signal write is harmless.
func (c *Confirmations) dispatch(fn func()) {
	c.mu.Lock()
	window := c.window
	c.mu.Unlock()
	if window != nil && !window.IsDestroyed() {
		window.Update(fn)
		return
	}
	fn()
}

// Draw declares the active confirmation prompt inside the window's view.
// Runs once per mount: it projects the queue before declaring the
// DialogFor, so requests that arrived before the view mounted show up, and
// installs the watch that completes a request the overlay dismissed.
func (c *Confirmations) Draw() {
	// Escape and an outside press clear the signal through the overlay
	// itself. The watch turns that into completing the closed request as
	// cancelled — err nil, as the 0.11 Dismissed callback had it — and then
	// projects the promoted queue, opening the next prompt's panel.
	ui.Watch(func() *queuedConfirmation { return c.active.Get() }, func(now, _ *queuedConfirmation) {
		prev := c.shown
		if now == prev {
			return
		}
		c.shown = now
		if now != nil || prev == nil {
			return
		}
		c.mu.Lock()
		completed := prev.completed
		if !completed {
			c.removeLocked(prev)
			c.completeLocked(prev, false, nil)
		}
		c.mu.Unlock()
		if !completed {
			c.syncActive()
		}
	})
	c.syncActive()

	theme := func() *ui.Theme { return guitheme.New(c.appearance()) }
	ui.Themed(theme).Children(func() {
		ui.DialogFor(c.active, func(confirmation *queuedConfirmation, panel ui.Element) {
			panel.Role(ui.RoleAlertDialog).
				Label(confirmation.Title).
				Description(confirmation.Description)
			ui.Column().Style(s.MaxWidth(390), s.Gap(14)).Children(func() {
				ui.Column().Style(s.Gap(7)).Children(func() {
					ui.Text(confirmation.Title).
						Style(s.FontSize(17), s.FontWeight(s.Bold)).
						Role(ui.RoleHeading).
						Level(2)
					ui.Text(confirmation.Description).
						Style(s.TextColor(func() s.Color { return theme().TextMuted }))
				})
				ui.Row().Style(s.Gap(9), s.Justify(s.End)).Children(func() {
					ui.Button(confirmation.CancelLabel).OnClick(func() {
						c.answer(confirmation, false)
					})
					confirm := ui.PrimaryButton(confirmation.ConfirmLabel)
					if confirmation.Destructive {
						confirm.Style(s.Background(func() s.Color { return theme().Danger }),
							s.TextColor(s.RGBA(250, 250, 250, 0.98)))
					}
					confirm.OnClick(func() {
						c.answer(confirmation, true)
					})
				})
			})
		})
	})
}
