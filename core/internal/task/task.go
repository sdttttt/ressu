// Package task runs a single background task queue with interactive
// priority, per-key merging, cancellation and panic isolation. Task
// lifecycle changes broadcast through the event hub.
package task

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	appevent "github.com/sdttttt/ressu/core/internal/event"
)

// queueCapacity bounds how many tasks each channel may hold before a
// submit is refused. The consumer is single, so the bound only guards
// against unbounded growth while the running task stalls.
const queueCapacity = 256

// cancelText is the finished error text of a cancelled task.
const cancelText = "cancelled"

// Task is one unit of background work. Key identifies the work: submits
// whose key is already running or pending merge into that one, and Cancel
// addresses the task by it. Label is the display name carried by task
// events, and Total is the progress ceiling, zero meaning indeterminate.
// Run does the work: it reports progress through the callback it receives
// and returns context.Canceled when it observed the cancellation. Done is
// an optional channel closed once the task leaves the queue for any
// reason, so a submitter waiting outside the queue is released even when
// the task is cancelled or dropped before it ever ran; nil skips the
// signal.
type Task struct {
	Key   string
	Label string
	Total int
	Run   func(ctx context.Context, progress func(done int)) error
	Done  chan struct{}
}

// signalDone closes the done channel of a task that carries one.
func signalDone(t Task) {
	if t.Done != nil {
		close(t.Done)
	}
}

// Queue runs submitted tasks one at a time on a single consumer goroutine.
// Submissions take two channels: background tasks queue in FIFO order and
// interactive ones jump ahead of them. Tasks sharing a key merge into the
// running or pending one, and every task runs on its own context. A task
// cannot take the consumer down: panics turn into failed finished events.
type Queue struct {
	hub         *appevent.Hub
	background  chan Task
	interactive chan Task
	done        chan struct{}
	wg          sync.WaitGroup
	startOnce   sync.Once
	closeOnce   sync.Once

	mu            sync.Mutex
	runningKey    string
	runningCancel context.CancelFunc
	pending       map[string]Task
	cancelled     map[string]bool
}

// NewQueue creates a queue publishing task events through hub. A nil hub
// keeps execution without broadcasting. Call Run to start the consumer.
func NewQueue(hub *appevent.Hub) *Queue {
	return &Queue{
		hub:         hub,
		background:  make(chan Task, queueCapacity),
		interactive: make(chan Task, queueCapacity),
		done:        make(chan struct{}),
		pending:     make(map[string]Task),
		cancelled:   make(map[string]bool),
	}
}

// Run starts the single consumer goroutine. Later calls are no-ops.
func (q *Queue) Run() {
	q.startOnce.Do(func() {
		q.wg.Add(1)
		go q.consume()
	})
}

// Submit queues t for execution in submission order and reports whether it
// was enqueued. A task without a key or a Run is invalid, a task whose key
// is already running or pending merges into that one, and a full or closed
// queue refuses the task; each of those reports false.
func (q *Queue) Submit(t Task) bool {
	return q.enqueue(t, q.background)
}

// SubmitInteractive queues t ahead of every background task: the consumer
// drains the interactive channel before it takes the next background task.
// The merge and refusal rules of Submit apply unchanged.
func (q *Queue) SubmitInteractive(t Task) bool {
	return q.enqueue(t, q.interactive)
}

// Cancel stops the task with the key. A running task gets its context
// cancelled and reports the cancellation through its own finished event; a
// pending task is removed and finishes cancelled right away, without
// running. Cancel reports whether the key matched a running or pending
// task; the key is free again for fresh submits either way.
func (q *Queue) Cancel(key string) bool {
	q.mu.Lock()
	if key == q.runningKey {
		q.runningCancel()
		q.mu.Unlock()
		return true
	}
	if t, ok := q.pending[key]; ok {
		delete(q.pending, key)
		q.cancelled[key] = true
		q.mu.Unlock()
		signalDone(t)
		q.hub.TaskFinished(appevent.TaskState{
			Key:   key,
			Label: t.Label,
			Total: t.Total,
			Err:   cancelText,
		})
		return true
	}
	q.mu.Unlock()
	return false
}

// Close stops the queue. It cancels the context of the task that is
// running so an in-flight task stops early, lets it finish, drops every
// pending task without events, and refuses later submits. Close is
// idempotent and waits for the consumer to exit.
func (q *Queue) Close() {
	q.closeOnce.Do(func() {
		q.mu.Lock()
		if q.runningCancel != nil {
			q.runningCancel()
		}
		// Closing done under the lock keeps the race against a task the
		// consumer just dequeued deterministic: run either registered the
		// task first and sees the cancellation, or finds the queue closed
		// and drops the task instead of starting it.
		close(q.done)
		for _, t := range q.pending {
			signalDone(t)
		}
		q.mu.Unlock()
		q.wg.Wait()
	})
}

// enqueue runs the shared submit checks and offers t to ch without
// blocking. The pending registry changes under the lock, so merges and
// cancellations observe a consistent queue.
func (q *Queue) enqueue(t Task, ch chan Task) bool {
	if t.Key == "" || t.Run == nil {
		return false
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	select {
	case <-q.done:
		return false
	default:
	}
	if t.Key == q.runningKey {
		return false
	}
	if _, merged := q.pending[t.Key]; merged {
		return false
	}
	select {
	case ch <- t:
		q.pending[t.Key] = t
		return true
	default:
		return false
	}
}

// consume takes tasks until the queue closes. Every round first drains the
// interactive channel so an interactive submit overtakes the queued
// background work, then blocks on the first channel to offer a task.
func (q *Queue) consume() {
	defer q.wg.Done()
	for {
		select {
		case <-q.done:
			return
		case t := <-q.interactive:
			q.run(t)
			continue
		default:
		}
		select {
		case <-q.done:
			return
		case t := <-q.interactive:
			q.run(t)
		case t := <-q.background:
			q.run(t)
		}
	}
}

// run executes one task on its own context. It broadcasts started, forwards
// progress, and always broadcasts finished, turning cancellation, errors
// and panics into the finished error text so the consumer survives any
// task. The running slot is released before the finish event, so the key
// is free again once the finish is out.
func (q *Queue) run(t Task) {
	ctx, cancel := context.WithCancel(context.Background())
	var reported atomic.Int64

	q.mu.Lock()
	delete(q.pending, t.Key)
	if q.cancelled[t.Key] {
		// Cancel already removed the task, broadcast its finish, and closed
		// its done channel; closing it again would panic.
		delete(q.cancelled, t.Key)
		q.mu.Unlock()
		cancel()
		return
	}
	select {
	case <-q.done:
		// Close landed between the dequeue and this check: Close already
		// closed the done channel of every pending task, so drop the task
		// without closing it again.
		q.mu.Unlock()
		cancel()
		return
	default:
	}
	q.runningKey = t.Key
	q.runningCancel = cancel
	q.mu.Unlock()

	q.hub.TaskStarted(appevent.TaskState{Key: t.Key, Label: t.Label, Total: t.Total})

	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("task panicked: %v", r)
			}
		}()
		return t.Run(ctx, func(done int) {
			reported.Store(int64(done))
			q.hub.TaskProgress(appevent.TaskState{
				Key:   t.Key,
				Label: t.Label,
				Done:  done,
				Total: t.Total,
			})
		})
	}()

	state := appevent.TaskState{
		Key:   t.Key,
		Label: t.Label,
		Done:  int(reported.Load()),
		Total: t.Total,
	}
	switch {
	case errors.Is(err, context.Canceled):
		state.Err = cancelText
	case err != nil:
		state.Err = err.Error()
	default:
		state.Done = t.Total
	}

	q.mu.Lock()
	if q.runningKey == t.Key {
		q.runningKey = ""
		q.runningCancel = nil
	}
	q.mu.Unlock()
	cancel()
	// The Run body has returned, so results written before it are visible
	// to anyone the Done signal releases.
	signalDone(t)
	q.hub.TaskFinished(state)
}
