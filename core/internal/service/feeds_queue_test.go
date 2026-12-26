package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appevent "github.com/sdttttt/ressu/core/internal/event"
	"github.com/sdttttt/ressu/core/internal/store"
	"github.com/sdttttt/ressu/core/internal/task"
)

// queueTimeout bounds every wait in the queued-refresh tests so a stuck
// task fails the test instead of hanging it.
const queueTimeout = 5 * time.Second

// newQueuedFeeds serves st through a started task queue and records every
// broadcast the hub publishes.
func newQueuedFeeds(t *testing.T, st *store.Store) (*Feeds, *eventCollector) {
	t.Helper()
	collector := &eventCollector{}
	hub := appevent.NewHub(nil, collector.record)
	queue := task.NewQueue(hub)
	feeds := NewFeedsWithHub(st, hub, queue)
	queue.Run()
	t.Cleanup(queue.Close)
	return feeds, collector
}

// waitForFinishedTask returns the finished event of the task with the key,
// waiting until the collector records it.
func waitForFinishedTask(t *testing.T, collector *eventCollector, key string) appevent.Event {
	t.Helper()
	deadline := time.After(queueTimeout)
	for {
		for _, e := range collector.of(appevent.EventTaskFinished) {
			if e.Task != nil && e.Task.Key == key {
				return e
			}
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for the finished event of %q", key)
		case <-time.After(time.Millisecond):
		}
	}
}

// eventsOf waits until the collector recorded at least want events with the
// given id and returns all of them.
func eventsOf(t *testing.T, collector *eventCollector, eid appevent.EventID, want int) []appevent.Event {
	t.Helper()
	deadline := time.After(queueTimeout)
	for {
		events := collector.of(eid)
		if len(events) >= want {
			return events
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %d %q events; got %d", want, eid, len(events))
		case <-time.After(time.Millisecond):
		}
	}
}

// holdServer opens a feed server whose requests count into requests and
// park inside the handler for as long as hold is set. releaseCh unblocks
// them; close it even when an assertion fails the test early, so the
// deferred server close never waits on a parked handler.
func holdServer(t *testing.T, hold *atomic.Bool, releaseCh <-chan struct{}, requests *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if hold.Load() {
			<-releaseCh
		}
		_, _ = io.WriteString(w, feedXML(itemXML("a", "第一篇")))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestQueuedRefreshMergesSubmissions(t *testing.T) {
	var hold atomic.Bool
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()
	var requests atomic.Int32

	st := openStore(t)
	feeds, collector := newQueuedFeeds(t, st)
	ctx := context.Background()
	servers := []*httptest.Server{
		holdServer(t, &hold, releaseCh, &requests),
		holdServer(t, &hold, releaseCh, &requests),
	}
	for _, server := range servers {
		if _, err := feeds.Add(ctx, "", server.URL, "", 0); err != nil {
			t.Fatal(err)
		}
	}

	hold.Store(true)
	requests.Store(0)
	type result struct {
		summary SyncSummary
		err     error
	}
	batch := make(chan result, 1)
	go func() {
		summary, err := feeds.RefreshAll(ctx)
		batch <- result{summary, err}
	}()

	// The batch starts and parks inside a handler.
	deadline := time.After(queueTimeout)
	for requests.Load() == 0 {
		select {
		case <-deadline:
			t.Fatal("the queued refresh never started")
		case <-time.After(time.Millisecond):
		}
	}

	// A refresh-all while the batch runs merges into it and is dropped.
	if _, err := feeds.RefreshAll(ctx); !errors.Is(err, ErrRefreshing) {
		t.Fatalf("a refresh-all during a refresh = %v; want ErrRefreshing", err)
	}

	// A stale refresh shares the key, so the batch absorbs it too.
	due := st.Feeds()[0]
	old := time.Now().Add(-autoRefreshInterval - time.Minute)
	due.LastFetchedAt = &old
	if err := st.UpdateFeed(due); err != nil {
		t.Fatal(err)
	}
	if _, err := feeds.RefreshStale(ctx); !errors.Is(err, ErrRefreshing) {
		t.Fatalf("a stale refresh during a refresh = %v; want ErrRefreshing", err)
	}

	release()
	got := <-batch
	if got.err != nil {
		t.Fatalf("the running refresh failed: %v", got.err)
	}
	if got.summary.Updated != 2 || got.summary.Failed != 0 {
		t.Fatalf("summary = %+v; want two updated feeds", got.summary)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d; want one fetch per feed", requests.Load())
	}

	fin := waitForFinishedTask(t, collector, syncTaskKey)
	if fin.Task.Err != "" || fin.Task.Done != 2 || fin.Task.Total != 2 {
		t.Fatalf("finished = %+v; want the batch completed without error", fin.Task)
	}
}

func TestQueuedRefreshBroadcastsSyncAndTaskEvents(t *testing.T) {
	open := func(item string) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, feedXML(itemXML(item, item+" 的文章")))
		}))
		t.Cleanup(server.Close)
		return server.URL
	}

	st := openStore(t)
	feeds, collector := newQueuedFeeds(t, st)
	ctx := context.Background()
	for _, item := range []string{"a", "b", "c"} {
		if _, err := feeds.Add(ctx, "", open(item), "", 0); err != nil {
			t.Fatal(err)
		}
	}

	summary, err := feeds.RefreshAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Updated != 3 || summary.Failed != 0 {
		t.Fatalf("summary = %+v; want three updated feeds", summary)
	}

	fin := waitForFinishedTask(t, collector, syncTaskKey)
	if fin.Task.Err != "" || fin.Task.Done != 3 || fin.Task.Total != 3 {
		t.Fatalf("task finished = %+v; want 3/3 without error", fin.Task)
	}

	// Every finished refresh queues the tag backfill behind the batch, so
	// the sync task's own events are picked out by key.
	taskEventsOf := func(eid appevent.EventID) []appevent.Event {
		var found []appevent.Event
		for _, e := range collector.of(eid) {
			if e.Task != nil && e.Task.Key == syncTaskKey {
				found = append(found, e)
			}
		}
		return found
	}
	started := taskEventsOf(appevent.EventTaskStarted)
	if len(started) != 1 ||
		started[0].Task.Label != syncTaskLabel || started[0].Task.Total != 3 {
		t.Fatalf("task started = %+v; want %q at 3", started, syncTaskKey)
	}
	var taskDone []int
	for _, e := range taskEventsOf(appevent.EventTaskProgress) {
		taskDone = append(taskDone, e.Task.Done)
	}
	slices.Sort(taskDone)
	if !slices.Equal(taskDone, []int{1, 2, 3}) {
		t.Fatalf("task progress = %v; want one report per feed", taskDone)
	}
	taskFinished := taskEventsOf(appevent.EventTaskFinished)
	if len(taskFinished) != 1 {
		t.Fatalf("task finished = %+v; want the sync task only", taskFinished)
	}

	// The sync events keep their original shape: webview consumers must
	// not notice the queue.
	syncStarted := eventsOf(t, collector, appevent.EventSyncStarted, 1)
	if len(syncStarted) != 1 || syncStarted[0].Sync == nil ||
		syncStarted[0].Sync.Total != 3 || !syncStarted[0].Sync.Active {
		t.Fatalf("sync started = %+v; want one batch at 3", syncStarted)
	}
	var syncDone []int
	for _, e := range eventsOf(t, collector, appevent.EventSyncProgress, 3) {
		if e.Sync == nil || e.Sync.Feed == "" || !e.Sync.Active {
			t.Fatalf("sync progress = %+v; want a per-feed update", e.Sync)
		}
		syncDone = append(syncDone, e.Sync.Done)
	}
	slices.Sort(syncDone)
	if !slices.Equal(syncDone, []int{1, 2, 3}) {
		t.Fatalf("sync progress = %v; want one update per feed", syncDone)
	}
	syncFinished := eventsOf(t, collector, appevent.EventSyncFinished, 1)
	if len(syncFinished) != 1 || syncFinished[0].Sync == nil ||
		syncFinished[0].Sync.Done != 3 || syncFinished[0].Sync.Total != 3 {
		t.Fatalf("sync finished = %+v; want the batch completed at 3", syncFinished)
	}

	// started, then one update per feed, then finished, on both channels.
	order := func(eid appevent.EventID) []int {
		var positions []int
		collector.mu.Lock()
		defer collector.mu.Unlock()
		for i, e := range collector.events {
			if e.EID == eid {
				positions = append(positions, i)
			}
		}
		return positions
	}
	for _, eid := range []appevent.EventID{
		appevent.EventSyncStarted, appevent.EventSyncProgress, appevent.EventSyncFinished,
		appevent.EventTaskStarted, appevent.EventTaskProgress, appevent.EventTaskFinished,
	} {
		if got := order(eid); !slices.IsSorted(got) {
			t.Fatalf("%q events out of order: %v", eid, got)
		}
	}
	if order(appevent.EventSyncStarted)[0] >= order(appevent.EventSyncFinished)[0] {
		t.Fatal("sync.started must precede sync.finished")
	}
	if order(appevent.EventTaskStarted)[0] >= order(appevent.EventTaskFinished)[0] {
		t.Fatal("task.started must precede task.finished")
	}
}

func TestQueuedSingleFeedRefreshRunsItsOwnTask(t *testing.T) {
	var hold atomic.Bool
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()
	var requests atomic.Int32

	st := openStore(t)
	feeds, collector := newQueuedFeeds(t, st)
	ctx := context.Background()
	slow := holdServer(t, &hold, releaseCh, &requests)
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, feedXML(itemXML("b", "第二篇")))
	}))
	t.Cleanup(fast.Close)

	target, err := feeds.Add(ctx, "", slow.URL, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := feeds.Add(ctx, "", fast.URL, "", 0); err != nil {
		t.Fatal(err)
	}

	hold.Store(true)
	requests.Store(0)
	batch := make(chan error, 1)
	go func() {
		_, err := feeds.RefreshAll(ctx)
		batch <- err
	}()

	// The batch runs and parks on the slow feed.
	deadline := time.After(queueTimeout)
	for requests.Load() == 0 {
		select {
		case <-deadline:
			t.Fatal("the queued refresh never started")
		case <-time.After(time.Millisecond):
		}
	}

	// The single-feed refresh has its own key: it queues behind the batch
	// instead of being merged away.
	single := make(chan error, 1)
	go func() {
		_, err := feeds.Refresh(ctx, target.ID)
		single <- err
	}()

	release()
	if err := <-batch; err != nil {
		t.Fatalf("the running refresh failed: %v", err)
	}
	if err := <-single; err != nil {
		t.Fatalf("the queued single-feed refresh failed: %v", err)
	}

	// The batch fetched the target once, the queued task retried it.
	if requests.Load() != 2 {
		t.Fatalf("requests = %d; want the batch and the retry", requests.Load())
	}

	started := collector.of(appevent.EventTaskStarted)
	var keys []string
	for _, e := range started {
		keys = append(keys, e.Task.Key)
	}
	if !slices.Contains(keys, syncTaskKey) || !slices.Contains(keys, feedTaskKey(target.ID)) {
		t.Fatalf("task keys = %v; want both %q and %q", keys, syncTaskKey, feedTaskKey(target.ID))
	}
	fin := waitForFinishedTask(t, collector, feedTaskKey(target.ID))
	if fin.Task.Err != "" || fin.Task.Done != 1 || fin.Task.Total != 1 {
		t.Fatalf("finished = %+v; want the single feed completed", fin.Task)
	}
}

// TestQueuedRefreshQueuesTheTagBackfill pins the merge hook of the refresh:
// the finished feed hands the tagging to one whole-archive backfill task,
// and no caller waits for it.
func TestQueuedRefreshQueuesTheTagBackfill(t *testing.T) {
	st := openStore(t)
	feeds, collector := newQueuedFeeds(t, st)
	ctx := context.Background()

	// The keyword arrives through the store so the backfill under test is
	// the only scanner running.
	rust, err := st.AddTag(store.Tag{Name: "Rust", Color: "red", Keywords: []string{"rust"}})
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, feedXML(itemXML("a", "rust 1.0 发布")))
	}))
	t.Cleanup(server.Close)

	feed, err := feeds.Add(ctx, "", server.URL, "", 0)
	if err != nil {
		t.Fatal(err)
	}

	waitFor(t, "the stored post to gain the tag", func() bool {
		post, err := st.Post(feed.ID, "a")
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(post.TagIDs, rust.ID)
	})

	fin := waitForFinishedTask(t, collector, tagBackfillTaskKey)
	if fin.Task.Err != "" {
		t.Fatalf("finished = %+v; want a clean backfill", fin.Task)
	}
}
