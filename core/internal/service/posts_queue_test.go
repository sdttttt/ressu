package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appevent "github.com/sdttttt/ressu/core/internal/event"
	appstatus "github.com/sdttttt/ressu/core/internal/status"
	"github.com/sdttttt/ressu/core/internal/store"
	"github.com/sdttttt/ressu/core/internal/task"
)

// newQueuedPosts serves st through a started task queue, records every
// broadcast the hub publishes, and returns the posts service.
func newQueuedPosts(t *testing.T, st *store.Store) (*Posts, *eventCollector, *task.Queue) {
	t.Helper()
	collector := &eventCollector{}
	hub := appevent.NewHub(appstatus.New("test"), collector.record)
	queue := task.NewQueue(hub)
	posts := NewPostsWithMediaAndHub(st, nil, hub, queue)
	queue.Run()
	t.Cleanup(queue.Close)
	return posts, collector, queue
}

// articleServer serves one extractable article page, counts requests, and
// parks inside the handler for as long as hold is set; release unblocks the
// parked handlers and must be closed even when an assertion fails the test
// early, so the deferred server close never waits on them.
func articleServer(t *testing.T, hold *atomic.Bool, release <-chan struct{}, requests *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		if hold.Load() {
			<-release
		}
		_, _ = w.Write([]byte(`<html><head><title>a</title></head><body>` +
			`<article><p>The full readable body of the article keeps going ` +
			`with enough text for the extractor to prefer this node.</p>` +
			`<script>alert("x")</script></article></body></html>`))
	}))
	t.Cleanup(server.Close)
	return server
}

// storeExtractablePost stores one feed holding a post that points at the
// article server.
func storeExtractablePost(t *testing.T, st *store.Store, serverURL string) store.Feed {
	t.Helper()
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed", Title: "源"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.MergePosts(feed.ID, []store.Post{{
		GUID:        "a",
		Title:       "第一篇",
		URL:         serverURL,
		Content:     "摘要",
		PublishedAt: time.Date(2024, 10, 1, 12, 0, 0, 0, time.UTC),
	}}); err != nil {
		t.Fatal(err)
	}
	return feed
}

// waitForFinishedTaskByKey polls the collector for the finished event of the
// given key.
func waitForFinishedTaskByKey(t *testing.T, collector *eventCollector, key string) appevent.Event {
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

// waitForServerRequests polls until the article server counted want
// requests.
func waitForServerRequests(t *testing.T, requests *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.After(queueTimeout)
	for requests.Load() < want {
		select {
		case <-deadline:
			t.Fatalf("the server served %d requests; want %d", requests.Load(), want)
		case <-time.After(time.Millisecond):
		}
	}
}

func TestQueuedExtractionOvertakesAndBroadcasts(t *testing.T) {
	st := openStore(t)
	posts, collector, queue := newQueuedPosts(t, st)

	// A held background task occupies the consumer, and a second background
	// task is already waiting, so the extraction has something to overtake.
	holderStarted := make(chan struct{})
	release := make(chan struct{})
	queue.Submit(task.Task{Key: "long", Label: "long", Run: func(context.Context, func(int)) error {
		close(holderStarted)
		<-release
		return nil
	}})
	<-holderStarted
	queue.Submit(task.Task{Key: "background", Label: "background", Run: func(context.Context, func(int)) error {
		return nil
	}})

	var requests atomic.Int32
	server := articleServer(t, &atomic.Bool{}, nil, &requests)
	feed := storeExtractablePost(t, st, server.URL)

	errc := make(chan error, 1)
	go func() {
		errc <- posts.ExtractFullText(context.Background(), feed.ID, "a")
	}()
	// The submit itself has no observable signal; the pause is several
	// orders of magnitude above the lock-and-channel work it waits for.
	time.Sleep(50 * time.Millisecond)

	// The extraction is queued ahead of the background task; releasing the
	// holder lets the consumer drain the interactive channel first.
	close(release)
	fin := waitForFinishedTaskByKey(t, collector, extractTaskKey(feed.ID, "a"))
	if err := <-errc; err != nil {
		t.Fatalf("the queued extraction failed: %v", err)
	}
	if fin.Task.Err != "" {
		t.Fatalf("finished = %+v; want a clean extraction", fin.Task)
	}

	// The interactive extraction landed between the holder and the queued
	// background task, and the label carries the article title.
	var keys []string
	var label string
	for _, e := range collector.of(appevent.EventTaskStarted) {
		keys = append(keys, e.Task.Key)
		if e.Task.Key == extractTaskKey(feed.ID, "a") {
			label = e.Task.Label
		}
	}
	want := []string{"long", extractTaskKey(feed.ID, "a"), "background"}
	if !slices.Equal(keys, want) {
		t.Fatalf("task keys = %v; want %v", keys, want)
	}
	if label != "提取全文：第一篇" {
		t.Fatalf("extraction label = %q; want the article title in the label", label)
	}

	fullTexts := collector.of(appevent.EventPostFullText)
	if len(fullTexts) != 1 || fullTexts[0].FullText == nil ||
		fullTexts[0].FullText.FeedID != feed.ID || fullTexts[0].FullText.GUID != "a" {
		t.Fatalf("post.fulltext events = %+v; want the extracted article", fullTexts)
	}
	if !strings.Contains(fullTexts[0].FullText.Content, "full readable body") {
		t.Errorf("full-text content = %q; want the extracted body", fullTexts[0].FullText.Content)
	}
	if strings.Contains(fullTexts[0].FullText.Content, "alert(") {
		t.Errorf("full-text content keeps a script: %q", fullTexts[0].FullText.Content)
	}
}

func TestQueuedExtractionCancelsWhenSelectionMoves(t *testing.T) {
	var hold atomic.Bool
	release := make(chan struct{})
	defer close(release)
	st := openStore(t)
	posts, collector, _ := newQueuedPosts(t, st)
	var requests atomic.Int32
	server := articleServer(t, &hold, release, &requests)
	feed := storeExtractablePost(t, st, server.URL)

	hold.Store(true)
	errc := make(chan error, 1)
	go func() {
		errc <- posts.ExtractFullText(context.Background(), feed.ID, "a")
	}()
	waitForServerRequests(t, &requests, 1)

	// The reader selected another article: the app cancels the run they
	// left, and the waiting caller learns about it through the context.
	posts.CancelExtractExcept(feed.ID+1, "b")
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("the abandoned extraction returned %v; want context.Canceled", err)
	}
	fin := waitForFinishedTaskByKey(t, collector, extractTaskKey(feed.ID, "a"))
	if fin.Task.Err != "cancelled" {
		t.Fatalf("finished = %+v; want a cancelled extraction", fin.Task)
	}
	if fullTexts := collector.of(appevent.EventPostFullText); len(fullTexts) != 0 {
		t.Fatalf("post.fulltext events = %+v; want none for a cancelled run", fullTexts)
	}

	// The slot is free again: the same article extracts cleanly.
	hold.Store(false)
	if err := posts.ExtractFullText(context.Background(), feed.ID, "a"); err != nil {
		t.Fatalf("the retry extraction failed: %v", err)
	}
	if len(collector.of(appevent.EventPostFullText)) != 1 {
		t.Fatal("the retry never broadcast the full text")
	}
}

func TestQueuedExtractionKeepsTheSelectedArticle(t *testing.T) {
	var hold atomic.Bool
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()
	st := openStore(t)
	posts, _, _ := newQueuedPosts(t, st)
	var requests atomic.Int32
	server := articleServer(t, &hold, releaseCh, &requests)
	feed := storeExtractablePost(t, st, server.URL)

	hold.Store(true)
	errc := make(chan error, 1)
	go func() {
		errc <- posts.ExtractFullText(context.Background(), feed.ID, "a")
	}()
	waitForServerRequests(t, &requests, 1)

	// Cancelling "everything except this article" must not touch the run
	// the reader is waiting on.
	posts.CancelExtractExcept(feed.ID, "a")
	select {
	case err := <-errc:
		t.Fatalf("the running extraction was cancelled: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	release()
	if err := <-errc; err != nil {
		t.Fatalf("the kept extraction failed: %v", err)
	}
}

func TestQueuedExtractionMergesSameArticle(t *testing.T) {
	st := openStore(t)
	posts, _, _ := newQueuedPosts(t, st)

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`<html><body><article><p>Enough body text for ` +
			`the extractor to settle on this article node as the content.</p>` +
			`</article></body></html>`))
	}))
	t.Cleanup(server.Close)
	feed := storeExtractablePost(t, st, server.URL)

	first := make(chan error, 1)
	second := make(chan error, 1)
	go func() { first <- posts.ExtractFullText(context.Background(), feed.ID, "a") }()
	go func() { second <- posts.ExtractFullText(context.Background(), feed.ID, "a") }()
	if err := <-first; err != nil {
		t.Fatalf("the first extraction failed: %v", err)
	}
	if err := <-second; err != nil {
		t.Fatalf("the joined extraction failed: %v", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("article requests = %d; want the second call to join the first", got)
	}
}

func TestQueuedExtractionRefusesInvalidRequestsBeforeQueueing(t *testing.T) {
	st := openStore(t)
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed", Title: "源"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.MergePosts(feed.ID, []store.Post{{
		GUID:        "a",
		Title:       "第一篇",
		PublishedAt: time.Date(2024, 10, 1, 12, 0, 0, 0, time.UTC),
	}}); err != nil {
		t.Fatal(err)
	}

	posts, collector, _ := newQueuedPosts(t, st)
	if err := posts.ExtractFullText(context.Background(), feed.ID, "a"); err == nil {
		t.Fatal("ExtractFullText succeeded without an original page; want an error")
	}
	if err := posts.ExtractFullText(context.Background(), feed.ID, "missing"); err == nil {
		t.Fatal("ExtractFullText succeeded for a missing post; want an error")
	}
	if tasks := collector.of(appevent.EventTaskStarted); len(tasks) != 0 {
		t.Fatalf("task started events = %+v; want a refused request to stay off the queue", tasks)
	}
}
