package task

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	appevent "github.com/sdttttt/ressu/core/internal/event"
)

// eventTimeout bounds every wait on the broadcast channel so a stuck
// consumer fails the test instead of hanging it.
const eventTimeout = 5 * time.Second

// newTestQueue creates a queue wired to a recording hub, starts it, and
// registers Close as cleanup.
func newTestQueue(t *testing.T) (*Queue, <-chan appevent.Event) {
	t.Helper()
	events := make(chan appevent.Event, 256)
	hub := appevent.NewHub(nil, func(e appevent.Event) error {
		events <- e
		return nil
	})
	q := NewQueue(hub)
	q.Run()
	t.Cleanup(q.Close)
	return q, events
}

// waitFor returns the next event with the given id, dropping the ones in
// between.
func waitFor(t *testing.T, events <-chan appevent.Event, eid appevent.EventID) appevent.Event {
	t.Helper()
	deadline := time.After(eventTimeout)
	for {
		select {
		case e := <-events:
			if e.EID == eid {
				return e
			}
		case <-deadline:
			t.Fatalf("timed out waiting for a %q event", eid)
		}
	}
}

// collectUntil collects every event up to and including the first one with
// the given id, keeping the broadcast order.
func collectUntil(t *testing.T, events <-chan appevent.Event, eid appevent.EventID) []appevent.Event {
	t.Helper()
	deadline := time.After(eventTimeout)
	var seen []appevent.Event
	for {
		select {
		case e := <-events:
			seen = append(seen, e)
			if e.EID == eid {
				return seen
			}
		case <-deadline:
			t.Fatalf("timed out waiting for a %q event", eid)
		}
	}
}

// drain collects the events still buffered in the channel, in order.
func drain(events <-chan appevent.Event) []appevent.Event {
	var seen []appevent.Event
	for {
		select {
		case e := <-events:
			seen = append(seen, e)
		default:
			return seen
		}
	}
}

// recorder collects the execution order of task bodies.
type recorder struct {
	mu  sync.Mutex
	ran []string
}

func (r *recorder) record(key string, follow func()) {
	r.mu.Lock()
	r.ran = append(r.ran, key)
	r.mu.Unlock()
	if follow != nil {
		follow()
	}
}

func (r *recorder) sequence() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.ran...)
}

func TestQueueRunsTasksInSubmissionOrder(t *testing.T) {
	q, events := newTestQueue(t)

	var rec recorder
	keys := []string{"first", "second", "third"}
	allDone := make(chan struct{})
	for i, key := range keys {
		last := i == len(keys)-1
		q.Submit(Task{Key: key, Label: key, Run: func(context.Context, func(int)) error {
			rec.record(key, func() {
				if last {
					close(allDone)
				}
			})
			return nil
		}})
	}
	<-allDone
	waitFor(t, events, appevent.EventTaskFinished)

	if got := rec.sequence(); !slices.Equal(got, keys) {
		t.Fatalf("execution order = %v; want %v", got, keys)
	}
}

func TestQueueInteractiveTaskOvertakesBackground(t *testing.T) {
	q, events := newTestQueue(t)

	var rec recorder
	firstStarted := make(chan struct{})
	release := make(chan struct{})
	allDone := make(chan struct{})

	q.Submit(Task{Key: "long", Label: "long", Run: func(context.Context, func(int)) error {
		close(firstStarted)
		<-release
		rec.record("long", nil)
		return nil
	}})
	<-firstStarted

	q.Submit(Task{Key: "later", Label: "later", Run: func(context.Context, func(int)) error {
		rec.record("later", func() { close(allDone) })
		return nil
	}})
	q.SubmitInteractive(Task{Key: "urgent", Label: "urgent", Run: func(context.Context, func(int)) error {
		rec.record("urgent", nil)
		return nil
	}})

	close(release)
	<-allDone
	waitFor(t, events, appevent.EventTaskFinished)

	want := []string{"long", "urgent", "later"}
	if got := rec.sequence(); !slices.Equal(got, want) {
		t.Fatalf("execution order = %v; want %v", got, want)
	}
}

func TestQueueMergesTaskWhilePending(t *testing.T) {
	q, events := newTestQueue(t)

	firstStarted := make(chan struct{})
	release := make(chan struct{})
	dupDone := make(chan struct{})
	runs := make(chan string, 4)

	q.Submit(Task{Key: "long", Label: "long", Run: func(context.Context, func(int)) error {
		close(firstStarted)
		<-release
		return nil
	}})
	<-firstStarted

	dup := Task{Key: "dup", Label: "dup", Run: func(context.Context, func(int)) error {
		runs <- "dup"
		close(dupDone)
		return nil
	}}
	if !q.Submit(dup) {
		t.Fatal("the first submit of \"dup\" was refused")
	}
	if q.Submit(dup) {
		t.Fatal("a pending duplicate was accepted")
	}
	if q.SubmitInteractive(dup) {
		t.Fatal("a pending duplicate was accepted by the interactive channel")
	}

	close(release)
	<-dupDone
	waitFor(t, events, appevent.EventTaskFinished)

	select {
	case <-runs:
	default:
		t.Fatal("the merged task never ran")
	}
	select {
	case <-runs:
		t.Fatal("the merged task ran twice")
	default:
	}

	started, finished := 0, 0
	for _, e := range drain(events) {
		if e.Task == nil || e.Task.Key != "dup" {
			continue
		}
		switch e.EID {
		case appevent.EventTaskStarted:
			started++
		case appevent.EventTaskFinished:
			finished++
			if e.Task.Err != "" {
				t.Fatalf("merged task finished with %q", e.Task.Err)
			}
		}
	}
	if started != 1 || finished != 1 {
		t.Fatalf("merged task lifecycle: started=%d finished=%d; want one each", started, finished)
	}
}

func TestQueueMergesTaskWhileRunning(t *testing.T) {
	q, events := newTestQueue(t)

	started := make(chan struct{})
	release := make(chan struct{})
	dup := Task{Key: "dup", Label: "dup", Run: func(context.Context, func(int)) error {
		close(started)
		<-release
		return nil
	}}
	if !q.Submit(dup) {
		t.Fatal("the first submit of \"dup\" was refused")
	}
	<-started

	if q.Submit(dup) {
		t.Fatal("a running duplicate was accepted")
	}
	if q.SubmitInteractive(dup) {
		t.Fatal("a running duplicate was accepted by the interactive channel")
	}

	close(release)
	fin := waitFor(t, events, appevent.EventTaskFinished)
	if fin.Task == nil || fin.Task.Key != "dup" || fin.Task.Err != "" {
		t.Fatalf("finished = %+v; want a clean \"dup\" run", fin.Task)
	}

	// The key is free again once the task finished, so a fresh submit with
	// the same key is accepted and runs.
	finishedAgain := make(chan struct{})
	if !q.Submit(Task{Key: "dup", Label: "dup", Run: func(context.Context, func(int)) error {
		close(finishedAgain)
		return nil
	}}) {
		t.Fatal("the submit after the run finished was refused")
	}
	<-finishedAgain
}

func TestQueueCancelsRunningTask(t *testing.T) {
	q, events := newTestQueue(t)

	started := make(chan struct{})
	q.Submit(Task{Key: "job", Label: "Job", Total: 10, Run: func(ctx context.Context, progress func(int)) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}})
	<-started
	if ev := waitFor(t, events, appevent.EventTaskStarted); ev.Task == nil || ev.Task.Key != "job" {
		t.Fatalf("started = %+v; want \"job\"", ev.Task)
	}

	if !q.Cancel("job") {
		t.Fatal("Cancel(\"job\") = false while the task ran")
	}
	fin := waitFor(t, events, appevent.EventTaskFinished)
	if fin.Task == nil || fin.Task.Key != "job" || fin.Task.Err != "cancelled" {
		t.Fatalf("finished = %+v; want a cancelled \"job\"", fin.Task)
	}

	if q.Cancel("job") {
		t.Fatal("Cancel of a finished task reported a match")
	}
}

func TestQueueCancelsPendingTask(t *testing.T) {
	q, events := newTestQueue(t)

	firstStarted := make(chan struct{})
	release := make(chan struct{})
	runs := make(chan string, 4)

	q.Submit(Task{Key: "long", Label: "long", Run: func(context.Context, func(int)) error {
		close(firstStarted)
		<-release
		return nil
	}})
	<-firstStarted

	q.Submit(Task{Key: "pending", Label: "Pending", Total: 4, Run: func(context.Context, func(int)) error {
		runs <- "pending"
		return nil
	}})
	if !q.Cancel("pending") {
		t.Fatal("Cancel(\"pending\") = false while the task was queued")
	}

	// The removed task finishes cancelled without running.
	fin := waitFor(t, events, appevent.EventTaskFinished)
	if fin.Task == nil || fin.Task.Key != "pending" || fin.Task.Err != "cancelled" || fin.Task.Total != 4 {
		t.Fatalf("finished = %+v; want a cancelled \"pending\" with its total", fin.Task)
	}

	// The key is free again: a fresh submit with it is accepted and runs.
	if !q.Submit(Task{Key: "pending", Label: "Pending", Run: func(context.Context, func(int)) error {
		runs <- "pending again"
		return nil
	}}) {
		t.Fatal("the resubmit after the cancel was refused")
	}
	close(release)
	waitFor(t, events, appevent.EventTaskFinished)

	select {
	case got := <-runs:
		if got != "pending again" {
			t.Fatalf("reran %q; want \"pending again\"", got)
		}
	case <-time.After(eventTimeout):
		t.Fatal("timed out waiting for the resubmitted task")
	}
	select {
	case got := <-runs:
		t.Fatalf("the cancelled task ran anyway as %q", got)
	default:
	}
}

func TestQueueForwardsProgress(t *testing.T) {
	q, events := newTestQueue(t)

	done := make(chan struct{})
	q.Submit(Task{Key: "count", Label: "Count", Total: 3, Run: func(_ context.Context, progress func(int)) error {
		progress(1)
		progress(2)
		progress(3)
		close(done)
		return nil
	}})
	<-done
	collected := collectUntil(t, events, appevent.EventTaskFinished)

	var startedSeen, finishedSeen bool
	var progressDone []int
	for _, e := range collected {
		if e.Task == nil || e.Task.Key != "count" {
			continue
		}
		switch e.EID {
		case appevent.EventTaskStarted:
			startedSeen = true
		case appevent.EventTaskProgress:
			progressDone = append(progressDone, e.Task.Done)
		case appevent.EventTaskFinished:
			finishedSeen = true
			if e.Task.Err != "" || e.Task.Done != 3 {
				t.Fatalf("finished = %+v; want done 3 without error", e.Task)
			}
		}
	}
	if !startedSeen || !finishedSeen {
		t.Fatalf("lifecycle events incomplete: started=%t finished=%t", startedSeen, finishedSeen)
	}
	if !slices.Equal(progressDone, []int{1, 2, 3}) {
		t.Fatalf("progress = %v; want [1 2 3]", progressDone)
	}

	// A task that never reports progress still finishes complete.
	silentDone := make(chan struct{})
	q.Submit(Task{Key: "silent", Label: "Silent", Total: 5, Run: func(context.Context, func(int)) error {
		close(silentDone)
		return nil
	}})
	<-silentDone
	fin := waitFor(t, events, appevent.EventTaskFinished)
	if fin.Task == nil || fin.Task.Key != "silent" || fin.Task.Err != "" || fin.Task.Done != 5 {
		t.Fatalf("finished = %+v; want \"silent\" completed to 5", fin.Task)
	}
}

func TestQueueRecoversFromPanickingTask(t *testing.T) {
	q, events := newTestQueue(t)

	afterDone := make(chan struct{})
	q.Submit(Task{Key: "boom", Label: "Boom", Run: func(context.Context, func(int)) error {
		panic("exploded")
	}})
	q.Submit(Task{Key: "after", Label: "After", Run: func(context.Context, func(int)) error {
		close(afterDone)
		return nil
	}})
	<-afterDone

	fin := waitFor(t, events, appevent.EventTaskFinished)
	if fin.Task == nil || fin.Task.Key != "boom" || !strings.Contains(fin.Task.Err, "exploded") {
		t.Fatalf("finished = %+v; want the panic text on \"boom\"", fin.Task)
	}
	fin = waitFor(t, events, appevent.EventTaskFinished)
	if fin.Task == nil || fin.Task.Key != "after" || fin.Task.Err != "" {
		t.Fatalf("finished = %+v; want a clean run after the panic", fin.Task)
	}
}

func TestQueueCloseDropsPendingTasks(t *testing.T) {
	events := make(chan appevent.Event, 64)
	hub := appevent.NewHub(nil, func(e appevent.Event) error {
		events <- e
		return nil
	})
	q := NewQueue(hub)
	q.Run()

	started := make(chan struct{})
	release := make(chan struct{})
	q.Submit(Task{Key: "long", Label: "long", Run: func(context.Context, func(int)) error {
		close(started)
		<-release
		return nil
	}})
	<-started

	pendingRan := make(chan string, 1)
	q.Submit(Task{Key: "pending", Label: "pending", Run: func(context.Context, func(int)) error {
		pendingRan <- "pending"
		return nil
	}})

	close(release)
	q.Close() // waits for "long"; drops "pending" without events

	finished := 0
	for _, e := range drain(events) {
		if e.EID != appevent.EventTaskFinished {
			continue
		}
		finished++
		if e.Task == nil || e.Task.Key != "long" {
			t.Fatalf("finished = %+v; want only \"long\"", e.Task)
		}
	}
	if finished != 1 {
		t.Fatalf("%d finished events; want 1", finished)
	}
	select {
	case key := <-pendingRan:
		t.Fatalf("the dropped task %q ran", key)
	default:
	}
}

func TestQueueCloseCancelsTheRunningTask(t *testing.T) {
	events := make(chan appevent.Event, 64)
	hub := appevent.NewHub(nil, func(e appevent.Event) error {
		events <- e
		return nil
	})
	q := NewQueue(hub)
	q.Run()

	started := make(chan struct{})
	cancelled := make(chan struct{})
	q.Submit(Task{Key: "long", Label: "long", Total: 4, Run: func(ctx context.Context, progress func(int)) error {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	}})
	<-started

	// Close cancels the running task and waits for it to finish.
	q.Close()

	select {
	case <-cancelled:
	default:
		t.Fatal("Close did not cancel the running task")
	}
	fin := waitFor(t, events, appevent.EventTaskFinished)
	if fin.Task == nil || fin.Task.Key != "long" || fin.Task.Err != "cancelled" {
		t.Fatalf("finished = %+v; want a cancelled \"long\"", fin.Task)
	}
}

func TestQueueRefusesSubmitsAfterClose(t *testing.T) {
	q := NewQueue(nil)
	q.Run()

	done := make(chan struct{})
	q.Submit(Task{Key: "job", Label: "job", Run: func(context.Context, func(int)) error {
		close(done)
		return nil
	}})
	<-done
	q.Close()
	q.Close() // idempotent

	if q.Submit(Task{Key: "late", Label: "late", Run: func(context.Context, func(int)) error {
		return nil
	}}) {
		t.Fatal("submit after close was accepted")
	}
	if q.SubmitInteractive(Task{Key: "late", Label: "late", Run: func(context.Context, func(int)) error {
		return nil
	}}) {
		t.Fatal("interactive submit after close was accepted")
	}
}

func TestQueueRejectsInvalidTasks(t *testing.T) {
	q, _ := newTestQueue(t)

	if q.Submit(Task{Label: "no key"}) {
		t.Fatal("a task without a key was accepted")
	}
	if q.Submit(Task{Key: "no run"}) {
		t.Fatal("a task without Run was accepted")
	}
}

func TestQueueRunsWithoutHub(t *testing.T) {
	q := NewQueue(nil)
	q.Run()
	defer q.Close()

	done := make(chan struct{})
	q.Submit(Task{Key: "job", Label: "job", Total: 2, Run: func(_ context.Context, progress func(int)) error {
		progress(1)
		close(done)
		return nil
	}})
	<-done

	if q.Cancel("job") {
		t.Fatal("Cancel of a finished task reported a match")
	}
}

func TestQueueSignalsDoneOnCompletion(t *testing.T) {
	q, events := newTestQueue(t)

	left := make(chan struct{})
	q.Submit(Task{Key: "job", Label: "job", Run: func(context.Context, func(int)) error {
		return nil
	}, Done: left})
	select {
	case <-left:
	case <-time.After(eventTimeout):
		t.Fatal("a completed task never closed Done")
	}
	if fin := waitFor(t, events, appevent.EventTaskFinished); fin.Task == nil || fin.Task.Key != "job" {
		t.Fatalf("finished = %+v; want \"job\"", fin.Task)
	}

	// A task without a Done channel must not reach the signal helper.
	q.Submit(Task{Key: "quiet", Label: "quiet", Run: func(context.Context, func(int)) error {
		return nil
	}})
	fin := waitFor(t, events, appevent.EventTaskFinished)
	if fin.Task == nil || fin.Task.Key != "quiet" || fin.Task.Err != "" {
		t.Fatalf("finished = %+v; want a clean \"quiet\" run", fin.Task)
	}
}

func TestQueueSignalsDoneOnCancel(t *testing.T) {
	q, events := newTestQueue(t)

	// A running task: Cancel releases the waiter through the context.
	started := make(chan struct{})
	running := make(chan struct{})
	q.Submit(Task{Key: "running", Label: "running", Run: func(ctx context.Context, _ func(int)) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}, Done: running})
	<-started
	if !q.Cancel("running") {
		t.Fatal("Cancel of the running task reported no match")
	}
	select {
	case <-running:
	case <-time.After(eventTimeout):
		t.Fatal("a cancelled running task never closed Done")
	}
	fin := waitFor(t, events, appevent.EventTaskFinished)
	if fin.Task == nil || fin.Task.Key != "running" || fin.Task.Err != "cancelled" {
		t.Fatalf("finished = %+v; want a cancelled \"running\"", fin.Task)
	}

	// A pending task: Cancel removes it without a run, and Done is the
	// only way its submitter learns the task is gone.
	firstStarted := make(chan struct{})
	release := make(chan struct{})
	dropped := make(chan struct{})
	ran := make(chan string, 1)
	q.Submit(Task{Key: "long", Label: "long", Run: func(context.Context, func(int)) error {
		close(firstStarted)
		<-release
		return nil
	}})
	<-firstStarted
	q.Submit(Task{Key: "pending", Label: "pending", Run: func(context.Context, func(int)) error {
		ran <- "pending"
		return nil
	}, Done: dropped})
	if !q.Cancel("pending") {
		t.Fatal("Cancel of the pending task reported no match")
	}
	select {
	case <-dropped:
	case <-time.After(eventTimeout):
		t.Fatal("a cancelled pending task never closed Done")
	}
	close(release)
	select {
	case key := <-ran:
		t.Fatalf("the cancelled task %q ran anyway", key)
	default:
	}
}

func TestQueueCloseSignalsDoneOfDroppedTasks(t *testing.T) {
	hub := appevent.NewHub(nil, func(appevent.Event) error { return nil })
	q := NewQueue(hub)
	q.Run()

	started := make(chan struct{})
	release := make(chan struct{})
	q.Submit(Task{Key: "long", Label: "long", Run: func(context.Context, func(int)) error {
		close(started)
		<-release
		return nil
	}})
	<-started

	dropped := make(chan struct{})
	q.Submit(Task{Key: "pending", Label: "pending", Run: func(context.Context, func(int)) error {
		return nil
	}, Done: dropped})

	close(release)
	q.Close()

	select {
	case <-dropped:
	case <-time.After(eventTimeout):
		t.Fatal("a pending task dropped by Close never closed Done")
	}
}
