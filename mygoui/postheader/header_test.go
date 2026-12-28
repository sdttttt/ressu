package postheader

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
)

// snapshotStore mirrors the production bridge (mygoui/bridge.go): the
// header reads its snapshot through the store, so every model change the
// tests make lands in it the way the window's view would.
func snapshotStore(model *app.Model) *ui.Store[app.Snapshot] {
	state := ui.NewStore(model.Snapshot())
	model.SetChanged(func() { state.Set(model.Snapshot()) })
	return state
}

func TestHeaderShowsSelectedArticleAndTogglesStar(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetAppearance(app.ThemeSystem, app.FontSizeSmall, "")
	model.SetFeeds(app.StatusFeedsSnapshot{Feeds: []app.Feed{{ID: 1, Title: "A"}}, Unread: 1})
	published := time.Date(2026, time.November, 9, 12, 0, 0, 0, time.UTC)
	model.SetCurrentPost(
		app.PostSelection{FeedID: 1, GUID: "first"},
		app.PostSummary{
			FeedID:      1,
			GUID:        "first",
			Title:       "First article",
			URL:         "https://example.com/first",
			Author:      "Author",
			WordCount:   3,
			PublishedAt: published,
			Starred:     true,
		},
	)
	starred := make(chan bool, 1)
	updatedPost := make(chan app.PostSummary, 1)
	snapshotRequested := make(chan bool, 1)
	linkCopied := make(chan string, 1)
	header := New(model, Callbacks{
		ToggleStar: func(int64, string) (app.PostSummary, error) {
			updated := app.PostSummary{
				FeedID: 1, GUID: "first", Title: "First article",
				URL: "https://example.com/first", Starred: false,
			}
			starred <- false
			updatedPost <- updated
			return updated, nil
		},
		RequestSnapshot: func(*mygo.Window) {
			snapshotRequested <- true
		},
		CopyLink: func(link string) {
			linkCopied <- link
		},
	})

	tester := ui.NewTester(func() { header.View(snapshotStore(model)) }, 680, 120)
	tester.Frame()
	for _, text := range []string{
		"First article",
		"Author",
		"约 1 分钟 · 3 字",
		"A",
	} {
		if !tester.HasText(text) {
			t.Errorf("article header is missing %q", text)
		}
	}

	if err := tester.Click("取消星标"); err != nil {
		t.Fatalf("click starred action: %v", err)
	}
	select {
	case starredValue := <-starred:
		if starredValue {
			t.Fatal("star action did not toggle the article")
		}
	case <-time.After(time.Second):
		t.Fatal("clicking the starred action did not toggle the star")
	}
	// The toggle ran on its own goroutine (goAsync), so the model update the
	// production hub would post back to the window happens on the test
	// thread instead, after the goroutine has fully finished: the reactive
	// graph is single-threaded and its state must not race the UI thread
	// (bridge.go).
	header.runs.Wait()
	model.SetPostUpdated(<-updatedPost)
	tester.Frame()
	if !tester.HasText("加星标") {
		t.Error("article header did not refresh its star action")
	}

	if err := tester.Click("生成快照"); err != nil {
		t.Fatalf("click snapshot action: %v", err)
	}
	select {
	case <-snapshotRequested:
	case <-time.After(time.Second):
		t.Fatal("clicking the snapshot action did not request a snapshot")
	}

	if err := tester.Click("复制链接"); err != nil {
		t.Fatalf("click copy-link action: %v", err)
	}
	select {
	case link := <-linkCopied:
		if link != "https://example.com/first" {
			t.Errorf("copied link = %q; want the article URL", link)
		}
	case <-time.After(time.Second):
		t.Fatal("clicking the copy-link action did not copy the link")
	}
}

// TestHeaderTagChipsAreDisplayOnly locks the grow-only tag policy into the
// UI: the chips under the meta line render the carried tags and offer no
// detach affordance anywhere in the header.
func TestHeaderTagChipsAreDisplayOnly(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetAppearance(app.ThemeSystem, app.FontSizeSmall, "")
	model.SetCurrentPost(
		app.PostSelection{FeedID: 1, GUID: "first"},
		app.PostSummary{
			FeedID: 1,
			GUID:   "first",
			Title:  "First article",
			Tags: []app.TagRef{
				{ID: 1, Name: "News", Color: "blue"},
				{ID: 2, Name: "Rust", Color: "teal"},
			},
		},
	)
	header := New(model, Callbacks{})

	tester := ui.NewTester(func() { header.View(snapshotStore(model)) }, 680, 160)
	tester.Frame()
	for _, text := range []string{"News", "Rust"} {
		if !tester.HasText(text) {
			t.Errorf("tag chip is missing %q", text)
		}
	}
	if tester.HasText("摘除") {
		t.Error("display-only tag chips still offer a detach affordance")
	}
	if err := tester.Click("摘除标签「News」"); err == nil {
		t.Error("clicking a tag chip detached it instead of being display-only")
	}
}

func TestHeaderExtractFullText(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetAppearance(app.ThemeSystem, app.FontSizeSmall, "")
	model.SetFeeds(app.StatusFeedsSnapshot{Feeds: []app.Feed{{ID: 1, Title: "A"}}, Unread: 1})
	model.SetCurrentPost(
		app.PostSelection{FeedID: 1, GUID: "first"},
		app.PostSummary{
			FeedID:      1,
			GUID:        "first",
			Title:       "First article",
			URL:         "https://example.com/first",
			PublishedAt: time.Date(2026, time.November, 9, 12, 0, 0, 0, time.UTC),
		},
	)
	extracted := make(chan [2]string, 1)
	header := New(model, Callbacks{
		ExtractFullText: func(feedID int64, guid string) error {
			extracted <- [2]string{strconv.FormatInt(feedID, 10), guid}
			return nil
		},
	})

	tester := ui.NewTester(func() { header.View(snapshotStore(model)) }, 680, 120)
	tester.Frame()
	if err := tester.Click("提取全文"); err != nil {
		t.Fatalf("click extract-full-text action: %v", err)
	}
	select {
	case target := <-extracted:
		if target != [2]string{"1", "first"} {
			t.Errorf("extraction target = %v; want the selected article", target)
		}
	case <-time.After(time.Second):
		t.Fatal("clicking the extract-full-text action did not extract the article")
	}
	// The extraction goroutine writes the busy signal on its own thread in
	// tests (no attached window); let it finish so a later test's reactive
	// work cannot overlap that write.
	header.runs.Wait()
}

// TestHeaderExtractFullTextToleratesCancellation keeps the toast for real
// failures only: a cancelled run means the reader moved to another article
// and the queue stopped it, which is not a failure to report.
func TestHeaderExtractFullTextToleratesCancellation(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetAppearance(app.ThemeSystem, app.FontSizeSmall, "")
	model.SetCurrentPost(
		app.PostSelection{FeedID: 1, GUID: "first"},
		app.PostSummary{
			FeedID:      1,
			GUID:        "first",
			Title:       "First article",
			URL:         "https://example.com/first",
			PublishedAt: time.Date(2026, time.November, 9, 12, 0, 0, 0, time.UTC),
		},
	)
	notified := make(chan string, 1)
	header := New(model, Callbacks{
		ExtractFullText: func(int64, string) error {
			return context.Canceled
		},
		Notify: func(_ string, message string) {
			notified <- message
		},
	})

	tester := ui.NewTester(func() { header.View(snapshotStore(model)) }, 680, 120)
	tester.Frame()
	if err := tester.Click("提取全文"); err != nil {
		t.Fatalf("click extract-full-text action: %v", err)
	}
	select {
	case message := <-notified:
		t.Fatalf("a cancelled extraction notified %q", message)
	case <-time.After(200 * time.Millisecond):
	}

	// A real failure still toasts. The first extraction's goroutine must be
	// fully done first: it reads the callbacks and notifies from its own
	// thread, and with no attached window its busy-signal reset was dropped,
	// so the test clears the signal the way the window would have.
	header.runs.Wait()
	header.extracting.Set(false)
	header.callbacks.ExtractFullText = func(int64, string) error {
		return errors.New("boom")
	}
	if err := tester.Click("提取全文"); err != nil {
		t.Fatalf("click extract-full-text action: %v", err)
	}
	select {
	case <-notified:
	case <-time.After(time.Second):
		t.Fatal("a failed extraction never notified")
	}
}
