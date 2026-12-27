package mygoui

import (
	"sync/atomic"
	"testing"
	"time"
)

// newTestLifecycle builds a lifecycle with counting stand-ins for the
// platform hooks so tests can drive the state machine without a window.
// The counters are atomics: the suspend and resume callbacks run on the
// timer goroutine while assertions read them from the test goroutine.
func newTestLifecycle() (*pageLifecycle, *atomic.Int64, *atomic.Int64) {
	suspends := &atomic.Int64{}
	resumes := &atomic.Int64{}
	l := &pageLifecycle{
		delay:   time.Millisecond,
		suspend: func() { suspends.Add(1) },
		resume:  func() { resumes.Add(1) },
		runOnMain: func(fn func()) {
			fn()
		},
	}
	return l, suspends, resumes
}

func TestLifecycleSuspendsAfterMinimizeDelay(t *testing.T) {
	l, suspends, resumes := newTestLifecycle()

	l.minimized()
	time.Sleep(10 * time.Millisecond) // let the timer fire

	if suspends.Load() != 1 {
		t.Errorf("suspends = %d, want 1", suspends.Load())
	}
	if resumes.Load() != 0 {
		t.Errorf("resumes = %d", resumes.Load())
	}
}

func TestLifecycleRestoreCancelsPendingSuspend(t *testing.T) {
	l, suspends, _ := newTestLifecycle()

	l.minimized()
	l.restored()
	time.Sleep(10 * time.Millisecond)

	if suspends.Load() != 0 {
		t.Errorf("suspends after restore = %d", suspends.Load())
	}
}

func TestLifecycleRestoreRecreatesSuspendedPage(t *testing.T) {
	l, suspends, resumes := newTestLifecycle()

	l.minimized()
	time.Sleep(10 * time.Millisecond)
	l.restored()

	if suspends.Load() != 1 {
		t.Errorf("suspends = %d, want 1", suspends.Load())
	}
	if resumes.Load() != 1 {
		t.Errorf("resumes = %d, want 1", resumes.Load())
	}
}

func TestLifecycleRestoreWithoutSuspendIsNoop(t *testing.T) {
	l, suspends, resumes := newTestLifecycle()

	l.restored()

	if suspends.Load() != 0 || resumes.Load() != 0 {
		t.Errorf("suspends = %d, resumes = %d", suspends.Load(), resumes.Load())
	}
}

func TestLifecycleRepeatedMinimizeWhilePending(t *testing.T) {
	l, suspends, _ := newTestLifecycle()

	l.minimized()
	l.minimized()
	time.Sleep(10 * time.Millisecond)

	if suspends.Load() != 1 {
		t.Errorf("suspends = %d, want 1", suspends.Load())
	}
}
