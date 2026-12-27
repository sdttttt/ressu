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
type queuedConfirmation struct {
	ConfirmationRequest
	// open backs ui.Dialog in 1.0; the overlay closes itself by setting it
	// to false on Escape or an outside press.
	open      ui.Signal[bool]
	completed bool
	done      chan struct{}
	result    confirmationResult
}

// Confirmations renders GPU-native prompts inside the main window.
type Confirmations struct {
	mu         sync.Mutex
	window     *mygo.Window
	appearance func() guitheme.Appearance
	queued     []*queuedConfirmation
	active     *queuedConfirmation
}

// NewConfirmations creates the in-app confirmation host.
func NewConfirmations(appearance func() guitheme.Appearance) *Confirmations {
	return &Confirmations{appearance: appearance}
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
		c.complete(confirmation, false, context.Canceled)
	})
	c.invalidate()

	select {
	case <-ctx.Done():
		if c.cancel(confirmation) {
			off()
			c.invalidate()
		}
		return false, ctx.Err()
	case <-confirmation.done:
		off()
		return confirmation.result.accepted, confirmation.result.err
	}
}

// enqueue adds one prompt without moving it to the UI thread.
func (c *Confirmations) enqueue(confirmation *queuedConfirmation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active == nil && len(c.queued) == 0 {
		c.active = confirmation
		c.active.open.Set(true)
		return
	}
	c.queued = append(c.queued, confirmation)
}

// cancel removes a prompt before the user answers it.
func (c *Confirmations) cancel(confirmation *queuedConfirmation) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if confirmation.completed {
		return false
	}
	if c.active == confirmation {
		c.activateNextLocked()
	} else {
		for i, item := range c.queued {
			if item == confirmation {
				c.queued = append(c.queued[:i], c.queued[i+1:]...)
				break
			}
		}
	}
	c.completeLocked(confirmation, false, context.Canceled)
	return true
}

// complete records an answer and wakes the waiting caller.
func (c *Confirmations) complete(confirmation *queuedConfirmation, accepted bool, err error) {
	c.mu.Lock()
	if !c.removeLocked(confirmation) {
		c.mu.Unlock()
		return
	}
	c.completeLocked(confirmation, accepted, err)
	c.mu.Unlock()
	c.invalidate()
}

// removeLocked removes an active or queued prompt once.
func (c *Confirmations) removeLocked(confirmation *queuedConfirmation) bool {
	if confirmation.completed {
		return false
	}
	if c.active == confirmation {
		c.activateNextLocked()
	} else {
		found := false
		for i, item := range c.queued {
			if item == confirmation {
				c.queued = append(c.queued[:i], c.queued[i+1:]...)
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// completeLocked publishes an answer and closes its completion signal.
func (c *Confirmations) completeLocked(confirmation *queuedConfirmation, accepted bool, err error) {
	confirmation.completed = true
	confirmation.open.Set(false)
	confirmation.result = confirmationResult{accepted: accepted, err: err}
	close(confirmation.done)
}

// activateNextLocked promotes the next queued prompt outside the UI frame.
func (c *Confirmations) activateNextLocked() {
	if len(c.queued) == 0 {
		c.active = nil
		return
	}
	c.active = c.queued[0]
	c.queued = c.queued[1:]
	c.active.open.Set(true)
}

// invalidate schedules the next confirmation frame.
func (c *Confirmations) invalidate() {
	c.mu.Lock()
	window := c.window
	c.mu.Unlock()
	if window != nil && !window.IsDestroyed() {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		window.Invalidate()
	}
}

// Draw renders the active confirmation prompt.
func (c *Confirmations) Draw() {
	c.mu.Lock()
	confirmation := c.active
	c.mu.Unlock()
	if confirmation == nil {
		return
	}
	c.drawConfirmation(confirmation)
}

// drawConfirmation renders one modal and completes its pending request.
func (c *Confirmations) drawConfirmation(confirmation *queuedConfirmation) {
	theme := guitheme.New(c.appearance())

	ui.Themed(theme).Children(func() {
		ui.Dialog(&confirmation.open, func(panel ui.Element) {
			panel.Role(ui.RoleAlertDialog).
				Label(confirmation.Title).
				Description(confirmation.Description)
			ui.Column().Style(s.Gap(14), s.MaxWidth(390)).Children(func() {
				ui.Column().Style(s.Gap(7)).Children(func() {
					ui.Text(confirmation.Title).
						Style(s.FontSize(17), s.FontWeight(s.Bold)).
						Role(ui.RoleHeading).
						Level(2)
					// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(confirmation.Description).Style(s.TextColor(theme.TextMuted))
				})
				ui.Row().Style(s.Gap(9), s.Justify(s.End)).Children(func() {
					ui.Button(confirmation.CancelLabel).OnClick(func() {
						c.complete(confirmation, false, nil)
					})
					button := ui.PrimaryButton(confirmation.ConfirmLabel)
					if confirmation.Destructive {
						button.Style(s.Background(theme.Danger), s.TextColor(s.RGBA(250, 250, 250, 0.98)))
					}
					button.OnClick(func() {
						c.complete(confirmation, true, nil)
					})
				})
			})
		})
		// TODO(mygo 1.0 S2): Dismissed() is gone; Escape/an outside press now only clears
		// confirmation.open, so the request is not completed as cancelled here.
	})
}
