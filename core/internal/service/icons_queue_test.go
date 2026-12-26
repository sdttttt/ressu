package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appevent "github.com/sdttttt/ressu/core/internal/event"
	"github.com/sdttttt/ressu/core/internal/icon"
	"github.com/sdttttt/ressu/core/internal/store"
	"github.com/sdttttt/ressu/core/internal/task"
)

// stubIconClient swaps the icon download client for the test. The production
// client refuses private-network addresses, so the icon tests point it at the
// local httptest servers the same way the refresh tests reach theirs.
func stubIconClient(t *testing.T, client *http.Client) {
	t.Helper()
	original := icon.Client
	icon.Client = client
	t.Cleanup(func() { icon.Client = original })
}

// iconServer serves the feed document and its icon bitmap, counting the icon
// requests; a non-nil release parks the first icon request until it closes.
func iconServer(t *testing.T, hits *atomic.Int32, iconPath string, release chan struct{}) *httptest.Server {
	t.Helper()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == iconPath {
			hits.Add(1)
			if release != nil {
				<-release
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(iconPNG)
			return
		}
		_, _ = io.WriteString(w, iconFeedXML(server.URL+iconPath))
	}))
	t.Cleanup(server.Close)
	return server
}

func freshIcon(sourceURL string) store.Icon {
	return store.Icon{
		Meta: store.IconMeta{
			SourceURL:   sourceURL,
			ContentType: "image/png",
			FetchedAt:   time.Now(),
		},
		Data: []byte("cached"),
	}
}

func TestQueuedIconFetchesOnTheQueue(t *testing.T) {
	var hits atomic.Int32
	server := iconServer(t, &hits, "/icon.png", nil)
	stubIconClient(t, server.Client())

	st := openStore(t)
	feeds, collector := newQueuedFeeds(t, st)
	feed, err := feeds.Add(context.Background(), "", server.URL, "", 0)
	if err != nil {
		t.Fatal(err)
	}

	icon, err := feeds.Icon(context.Background(), feed.ID)
	if err != nil {
		t.Fatalf("the queued icon fetch failed: %v", err)
	}
	if string(icon.Data) != string(iconPNG) || icon.Meta.SourceURL != feed.IconURL {
		t.Fatalf("icon = %+v; want the fetched bitmap", icon)
	}

	key := iconTaskKey(feed.ID)
	fin := waitForFinishedTask(t, collector, key)
	if fin.Task.Err != "" {
		t.Fatalf("finished = %+v; want a clean fetch", fin.Task)
	}
	started := waitForStartedTaskByKey(t, collector, key)
	if started.Task.Label != "抓取图标：图标源" {
		t.Fatalf("icon label = %q; want the feed title in the label", started.Task.Label)
	}
}

func TestQueuedIconSkipsFreshCache(t *testing.T) {
	var hits atomic.Int32
	server := iconServer(t, &hits, "/icon.png", nil)
	stubIconClient(t, server.Client())

	st := openStore(t)
	feeds, collector := newQueuedFeeds(t, st)
	feed, err := feeds.Add(context.Background(), "", server.URL, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = feeds.store.PutIcon(feed.ID, freshIcon(feed.IconURL)); err != nil {
		t.Fatal(err)
	}

	cached, err := feeds.Icon(context.Background(), feed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(cached.Data) != "cached" {
		t.Fatalf("icon = %+v; want the cached bitmap", cached)
	}
	// Feeds.Add seeds a tag backfill task of its own; only the icon fetch
	// must stay off the queue.
	for _, e := range collector.of(appevent.EventTaskStarted) {
		if e.Task != nil && e.Task.Key == iconTaskKey(feed.ID) {
			t.Fatalf("the icon fetch started despite the fresh cache: %+v", e.Task)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("icon requests = %d; want the cache to answer", hits.Load())
	}
}

func TestQueuedIconMergesConcurrentFetches(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	server := iconServer(t, &hits, "/blocked.png", release)
	stubIconClient(t, server.Client())
	go func() {
		time.Sleep(20 * time.Millisecond)
		close(release)
	}()

	st := openStore(t)
	feeds, _ := newQueuedFeeds(t, st)
	feed, err := feeds.Add(context.Background(), "", server.URL, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	feed.IconURL = server.URL + "/blocked.png"
	feed.SiteURL = "not a url"
	if err = feeds.store.UpdateFeed(feed); err != nil {
		t.Fatal(err)
	}

	const calls = 2
	icons := make([]store.Icon, calls)
	errs := make([]error, calls)
	var wg sync.WaitGroup
	for i := range calls {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			icons[i], errs[i] = feeds.Icon(context.Background(), feed.ID)
		}(i)
	}
	wg.Wait()

	for i := range calls {
		if errs[i] != nil {
			t.Fatalf("call %d error = %v", i, errs[i])
		}
		if string(icons[i].Data) != string(iconPNG) {
			t.Fatalf("call %d icon = %+v", i, icons[i])
		}
	}
	if hits.Load() != 1 {
		t.Errorf("icon requests = %d; want the concurrent calls to share one fetch", hits.Load())
	}
}

func TestInlineIconFailureAfterQueueCloseRetries(t *testing.T) {
	var hits atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone.png" {
			hits.Add(1)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, iconFeedXML(server.URL+"/gone.png"))
	}))
	t.Cleanup(server.Close)
	stubIconClient(t, server.Client())

	st := openStore(t)
	collector := &eventCollector{}
	hub := appevent.NewHub(nil, collector.record)
	queue := task.NewQueue(hub)
	feeds := NewFeedsWithHub(st, hub, queue)
	queue.Run()
	queue.Close()

	feed, err := feeds.Add(context.Background(), "", server.URL, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	feed.IconURL = server.URL + "/gone.png"
	feed.SiteURL = "not a url"
	if err = feeds.store.UpdateFeed(feed); err != nil {
		t.Fatal(err)
	}

	// The closed queue refuses the submit, so both calls resolve inline and
	// fail; the second must retry afresh instead of joining the finished
	// failed request of the first.
	for i := range 2 {
		if _, err = feeds.Icon(context.Background(), feed.ID); err == nil {
			t.Fatalf("call %d reported success without an icon", i+1)
		}
	}
	if hits.Load() != 2 {
		t.Errorf("icon requests = %d; want the second call to retry after the inline failure", hits.Load())
	}
}
