package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appevent "github.com/sdttttt/ressu/core/internal/event"
	"github.com/sdttttt/ressu/core/internal/service"
	appstatus "github.com/sdttttt/ressu/core/internal/status"
	"github.com/sdttttt/ressu/core/internal/store"
	"github.com/sdttttt/ressu/core/internal/task"
)

type fakeUI struct {
	openFiles             []string
	savePath              string
	fileSaveDefault       string
	openedPath            string
	externalLink          string
	windowTitle           string
	windowLink            string
	theme                 string
	snapshotData          []byte
	snapshotTitle         string
	snapshotParent        WindowHandle
	snapshotCallbacks     SnapshotViewerCallbacks
	snapshotCaptureParent WindowHandle
	snapshotCaptureClosed WindowHandle
	notifications         []Notification
	addFeedOpened         bool
	editFeed              store.Feed
	helpShown             bool
	feedDelta             int
	confirmation          *ConfirmationRequest
	confirmed             bool
	confirmCalled         bool
}

func (f *fakeUI) SelectOPMLImport(WindowHandle) ([]string, error) {
	return f.openFiles, nil
}

func (f *fakeUI) SelectOPMLExport(WindowHandle, string) (string, error) {
	return f.savePath, nil
}

func (f *fakeUI) SelectSnapshotSavePath(WindowHandle, string) (string, error) {
	return f.savePath, nil
}

func (f *fakeUI) SelectFileSavePath(_ WindowHandle, defaultPath string) (string, error) {
	f.fileSaveDefault = defaultPath
	return f.savePath, nil
}

func (f *fakeUI) OpenPath(path string) error {
	f.openedPath = path
	return nil
}

func (f *fakeUI) OpenExternal(link string) error {
	f.externalLink = link
	return nil
}

func (f *fakeUI) OpenLinkWindow(title, link string) {
	f.windowTitle = title
	f.windowLink = link
}

func (f *fakeUI) OpenImageViewer(WindowHandle, []byte, string, string) error {
	return nil
}

func (f *fakeUI) OpenSnapshotViewer(
	parent WindowHandle,
	data []byte,
	title string,
	callbacks SnapshotViewerCallbacks,
) error {
	f.snapshotData = data
	f.snapshotTitle = title
	f.snapshotCallbacks = callbacks
	f.snapshotParent = parent
	return nil
}

func (f *fakeUI) OpenSettings(WindowHandle, SettingsCallbacks) {}

func (f *fakeUI) OpenAddFeed(WindowHandle, AddFeedCallbacks) {
	f.addFeedOpened = true
}

func (f *fakeUI) OpenEditFeed(_ WindowHandle, feed store.Feed, _ AddFeedCallbacks) {
	f.editFeed = feed
}

func (f *fakeUI) OpenSnapshotCapture(parent WindowHandle) {
	f.snapshotCaptureParent = parent
}

func (f *fakeUI) CloseSnapshotCapture(window WindowHandle) {
	f.snapshotCaptureClosed = window
}

func (f *fakeUI) Confirm(
	_ context.Context,
	_ WindowHandle,
	request ConfirmationRequest,
) (bool, error) {
	f.confirmation = &request
	f.confirmCalled = true
	return f.confirmed, nil
}

func (f *fakeUI) CapturePage(context.Context) ([]byte, error) {
	return []byte("png"), nil
}

func (f *fakeUI) WriteImage([]byte) error {
	return nil
}

func (f *fakeUI) ApplyTheme(theme string) {
	f.theme = theme
}

func (f *fakeUI) ShowNotification(notification Notification) {
	f.notifications = append(f.notifications, notification)
}

func (f *fakeUI) SelectNeighbourPost(int, bool) {}

func (f *fakeUI) SelectNeighbourFeed(delta int) {
	f.feedDelta = delta
}

func (f *fakeUI) ShowHelp() {
	f.helpShown = true
}

func newTestActions(t *testing.T) (*App, *fakeUI) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	ui := &fakeUI{}
	settings := service.NewSettings(st)
	return New(nil, nil, nil, settings, nil, nil, ui), ui
}

func TestOpenLinkRejectsUnsafeURL(t *testing.T) {
	actions, ui := newTestActions(t)

	for _, link := range []string{
		"javascript:alert(1)",
		"file:///tmp/secret",
		"ftp://example.com/file",
		"example.com/post",
	} {
		err := actions.OpenLink(link)
		if !errors.Is(err, ErrInvalidLink) {
			t.Errorf("OpenLink(%q) = %v; want ErrInvalidLink", link, err)
		}
	}
	if ui.externalLink != "" || ui.windowLink != "" {
		t.Fatalf("unsafe links reached the UI: external=%q window=%q", ui.externalLink, ui.windowLink)
	}
}

func TestOpenAddFeedUsesNativeUI(t *testing.T) {
	actions, ui := newTestActions(t)

	actions.OpenAddFeed(WindowHandle{})

	if !ui.addFeedOpened {
		t.Error("OpenAddFeed did not reach the native UI")
	}
}

func TestOpenEditFeedPassesFeedToNativeUI(t *testing.T) {
	actions, ui, st := newRemovalTestActions(t)
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed.xml", Title: "测试源"})
	if err != nil {
		t.Fatal(err)
	}

	actions.OpenEditFeed(WindowHandle{}, feed.ID)

	if ui.editFeed.ID != feed.ID || ui.editFeed.URL != feed.URL {
		t.Errorf("OpenEditFeed passed %+v; want feed %d", ui.editFeed, feed.ID)
	}
}

func TestOpenEditFeedNotifiesWhenFeedMissing(t *testing.T) {
	actions, ui, _ := newRemovalTestActions(t)

	actions.OpenEditFeed(WindowHandle{}, 1)

	if ui.editFeed.ID != 0 {
		t.Errorf("a missing feed reached the UI: %+v", ui.editFeed)
	}
	if len(ui.notifications) == 0 {
		t.Error("a missing feed showed no notification")
	}
}

func TestConfirmRemoveFeedDeletesAfterConfirmation(t *testing.T) {
	actions, ui, st := newRemovalTestActions(t)
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed.xml", Title: "测试源"})
	if err != nil {
		t.Fatal(err)
	}
	ui.confirmed = true

	if err := actions.ConfirmRemoveFeed(context.Background(), WindowHandle{}, feed.ID); err != nil {
		t.Fatal(err)
	}
	if !ui.confirmCalled {
		t.Fatal("RemoveFeed bypassed confirmation")
	}
	if got := ui.confirmation.Title; got != "取消订阅「测试源」？" {
		t.Errorf("confirmation title = %q; want %q", got, "取消订阅「测试源」？")
	}
	if !ui.confirmation.Destructive {
		t.Error("destructive confirmation did not reach the UI")
	}
	if _, err := st.Feed(feed.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("st.Feed(%d) = %v; want ErrNotFound", feed.ID, err)
	}
}

func TestConfirmRemoveFeedKeepsFeedWhenCanceled(t *testing.T) {
	actions, ui, st := newRemovalTestActions(t)
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed.xml", Title: "测试源"})
	if err != nil {
		t.Fatal(err)
	}

	if err := actions.ConfirmRemoveFeed(context.Background(), WindowHandle{}, feed.ID); err != nil {
		t.Fatal(err)
	}
	if !ui.confirmCalled {
		t.Fatal("CancelRemoveFeed did not reach the UI")
	}
	if _, err := st.Feed(feed.ID); err != nil {
		t.Fatalf("canceled removal removed feed: %v", err)
	}
}

func TestConfirmRemoveFeedRejectsMissingFeed(t *testing.T) {
	actions, ui, _ := newRemovalTestActions(t)

	if err := actions.ConfirmRemoveFeed(context.Background(), WindowHandle{}, 1); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("ConfirmRemoveFeed(1) = %v; want ErrNotFound", err)
	}
	if ui.confirmCalled {
		t.Error("a missing feed showed a confirmation")
	}
}

func TestConfirmMarkAllReadMarksReadAfterConfirmation(t *testing.T) {
	actions, ui, st := newMarkAllReadTestActions(t)
	feed := addFeedWithUnreadPosts(t, st, "测试源", 2)
	ui.confirmed = true

	changed, err := actions.ConfirmMarkAllRead(context.Background(), WindowHandle{}, feed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !ui.confirmCalled {
		t.Fatal("MarkAllRead bypassed confirmation")
	}
	if got := ui.confirmation.Title; got != "将「测试源」的全部文章标记为已读？" {
		t.Errorf("confirmation title = %q; want %q", got, "将「测试源」的全部文章标记为已读？")
	}
	if got := ui.confirmation.Description; got != "共 2 篇未读文章。" {
		t.Errorf("confirmation description = %q; want %q", got, "共 2 篇未读文章。")
	}
	if got := ui.confirmation.ConfirmLabel; got != "全部已读" {
		t.Errorf("confirmation label = %q; want %q", got, "全部已读")
	}
	if ui.confirmation.Destructive {
		t.Error("mark-all-read confirmation should not be destructive")
	}
	if changed != 2 {
		t.Errorf("changed = %d; want 2", changed)
	}
	if unread := st.Unread(); unread != 0 {
		t.Errorf("unread = %d; want 0", unread)
	}
}

func TestConfirmMarkAllReadKeepsUnreadWhenCanceled(t *testing.T) {
	actions, ui, st := newMarkAllReadTestActions(t)
	feed := addFeedWithUnreadPosts(t, st, "测试源", 2)

	changed, err := actions.ConfirmMarkAllRead(context.Background(), WindowHandle{}, feed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !ui.confirmCalled {
		t.Fatal("canceled mark-all-read did not reach the UI")
	}
	if changed != 0 {
		t.Errorf("changed = %d; want 0", changed)
	}
	if unread := st.Unread(); unread != 2 {
		t.Errorf("unread = %d; want 2", unread)
	}
}

func TestConfirmMarkAllReadAggregatesEveryFeed(t *testing.T) {
	actions, ui, st := newMarkAllReadTestActions(t)
	addFeedWithUnreadPosts(t, st, "甲源", 2)
	addFeedWithUnreadPosts(t, st, "乙源", 1)
	ui.confirmed = true

	changed, err := actions.ConfirmMarkAllRead(context.Background(), WindowHandle{}, AggregateFeedID)
	if err != nil {
		t.Fatal(err)
	}
	if got := ui.confirmation.Title; got != "将全部文章标记为已读？" {
		t.Errorf("confirmation title = %q; want %q", got, "将全部文章标记为已读？")
	}
	if got := ui.confirmation.Description; got != "共 3 篇未读文章。" {
		t.Errorf("confirmation description = %q; want %q", got, "共 3 篇未读文章。")
	}
	if changed != 3 {
		t.Errorf("changed = %d; want 3", changed)
	}
	if unread := st.Unread(); unread != 0 {
		t.Errorf("unread = %d; want 0", unread)
	}
}

func newMarkAllReadTestActions(t *testing.T) (*App, *fakeUI, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	ui := &fakeUI{}
	return New(service.NewFeeds(st), service.NewPosts(st), nil, nil, nil, nil, ui), ui, st
}

// addFeedWithUnreadPosts stores one feed with count fresh unread posts.
func addFeedWithUnreadPosts(t *testing.T, st *store.Store, title string, count int) store.Feed {
	t.Helper()
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/" + title + ".xml", Title: title})
	if err != nil {
		t.Fatal(err)
	}
	posts := make([]store.Post, 0, count)
	for i := range count {
		posts = append(posts, store.Post{
			FeedID: feed.ID,
			GUID:   fmt.Sprintf("%s-%d", title, i),
			Title:  fmt.Sprintf("%s-%d", title, i),
		})
	}
	if _, err := st.MergePosts(feed.ID, posts); err != nil {
		t.Fatal(err)
	}
	return feed
}

func newRemovalTestActions(t *testing.T) (*App, *fakeUI, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	ui := &fakeUI{}
	feeds := service.NewFeeds(st)
	return New(feeds, nil, nil, nil, nil, nil, ui), ui, st
}

func TestOpenLinkUsesConfiguredSurface(t *testing.T) {
	actions, ui := newTestActions(t)

	if err := actions.OpenLink("https://example.com/post"); err != nil {
		t.Fatal(err)
	}
	if ui.externalLink != "https://example.com/post" || ui.windowLink != "" {
		t.Fatalf("browser open = external %q, window %q", ui.externalLink, ui.windowLink)
	}

	prefs := store.DefaultPrefs()
	prefs.OpenLinks = store.OpenLinksWindow
	if _, err := actions.UpdatePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	if err := actions.OpenLink("https://example.com/post"); err != nil {
		t.Fatal(err)
	}
	if ui.windowTitle != "https://example.com/post" || ui.windowLink != "https://example.com/post" {
		t.Fatalf("window open = title %q, link %q", ui.windowTitle, ui.windowLink)
	}
}

func TestUpdateSettingsDraftPreservesLayout(t *testing.T) {
	actions, ui := newTestActions(t)
	prefs := store.DefaultPrefs()
	prefs.PaneSizes = []int{27, 41}
	prefs.SidebarCollapsed = true
	if _, err := actions.UpdatePreferences(prefs); err != nil {
		t.Fatal(err)
	}

	draft := prefs
	draft.Theme = store.ThemeSepia
	draft.PaneSizes = []int{12, 18}
	draft.SidebarCollapsed = false
	stored, err := actions.UpdateSettingsDraft(draft)
	if err != nil {
		t.Fatal(err)
	}

	if stored.Theme != store.ThemeSepia {
		t.Errorf("theme = %q; want sepia", stored.Theme)
	}
	if len(stored.PaneSizes) != 2 || stored.PaneSizes[0] != 27 || stored.PaneSizes[1] != 41 {
		t.Errorf("pane sizes = %v; want [27 41]", stored.PaneSizes)
	}
	if !stored.SidebarCollapsed {
		t.Error("sidebar collapsed state changed")
	}
	if ui.theme != store.ThemeSepia {
		t.Errorf("native theme = %q; want sepia", ui.theme)
	}
}

func TestNotifyForwardsThroughNativeUI(t *testing.T) {
	actions, ui := newTestActions(t)

	actions.Notify("warning", "刷新失败")

	if len(ui.notifications) != 1 {
		t.Fatalf("notifications = %d; want 1", len(ui.notifications))
	}
	if got := ui.notifications[0]; got.Type != "warning" || got.Title != "刷新失败" {
		t.Errorf("notification = %#v; want warning/刷新失败", got)
	}
}

func TestPageShortcutsForwardThroughNativeUI(t *testing.T) {
	actions, ui := newTestActions(t)

	actions.ShowHelp()
	actions.SelectNeighbourFeed(-1)

	if !ui.helpShown {
		t.Error("help shortcut was not forwarded")
	}
	if ui.feedDelta != -1 {
		t.Errorf("feed delta = %d; want -1", ui.feedDelta)
	}
}

func TestSetSidebarPercentClampsPreference(t *testing.T) {
	actions, _ := newTestActions(t)

	actions.SetSidebarPercent(4)
	if got := actions.Preferences().PaneSizes[0]; got != 5 {
		t.Errorf("sidebar percent = %d; want 5", got)
	}

	actions.SetSidebarPercent(95)
	if got := actions.Preferences().PaneSizes[0]; got != 90 {
		t.Errorf("sidebar percent = %d; want 90", got)
	}
}

func TestAddAndSelectFeedMirrorsSelection(t *testing.T) {
	feedXML := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>测试源</title>
<link>https://example.com/</link><description>测试</description>
<item><title>第一篇</title><link>https://example.com/1</link>
<guid>guid-1</guid><pubDate>Wed, 02 Oct 2024 12:00:00 GMT</pubDate></item>
</channel></rss>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = io.WriteString(w, feedXML)
	}))
	t.Cleanup(server.Close)

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})

	model := appstatus.New("")
	hub := appevent.NewHub(model, nil)
	actions := New(
		service.NewFeedsWithHub(st, hub, nil),
		service.NewPosts(st),
		nil,
		service.NewSettings(st),
		service.NewStatus(hub, nil),
		nil,
		&fakeUI{},
	)

	feed, err := actions.addAndSelectFeed(context.Background(), "", server.URL, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if feed.Title != "测试源" {
		t.Errorf("feed title = %q; want %q", feed.Title, "测试源")
	}
	if selected := model.Snapshot().CurrentFeedID; selected != feed.ID {
		t.Errorf("selected feed = %d; want %d", selected, feed.ID)
	}
}

func TestMoveFeedReordersSubscriptions(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})

	var ids []int64
	for _, url := range []string{"https://a.example/feed", "https://b.example/feed", "https://c.example/feed"} {
		feed, err := st.AddFeed(store.Feed{URL: url, Title: url})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, feed.ID)
	}

	model := appstatus.New("")
	hub := appevent.NewHub(model, nil)
	actions := New(
		service.NewFeedsWithHub(st, hub, nil),
		service.NewPosts(st),
		nil,
		service.NewSettings(st),
		service.NewStatus(hub, nil),
		nil,
		&fakeUI{},
	)

	if err := actions.MoveFeed(ids[2], 0); err != nil {
		t.Fatal(err)
	}
	snapshot := model.Snapshot()
	if len(snapshot.Feeds) != 3 || snapshot.Feeds[0].ID != ids[2] {
		t.Fatalf("mirrored order = %+v", snapshot.Feeds)
	}
}

func TestDownloadEnclosureValidatesBeforeDialog(t *testing.T) {
	ui := &fakeUI{savePath: filepath.Join(t.TempDir(), "ep1.mp3")}
	actions := testActions(ui)

	err := actions.DownloadEnclosure(context.Background(), WindowHandle{}, "file:///etc/passwd")
	if err == nil {
		t.Fatal("DownloadEnclosure accepted a non-HTTP address")
	}
	if ui.fileSaveDefault != "" {
		t.Error("the save dialog opened for an unsafe address")
	}
}

func TestDownloadEnclosureSkipsCancelledDialog(t *testing.T) {
	ui := &fakeUI{savePath: ""}
	actions := testActions(ui)

	if err := actions.DownloadEnclosure(context.Background(), WindowHandle{}, "https://cdn.example.com/ep1.mp3"); err != nil {
		t.Fatalf("cancelled dialog returned %v, want nil", err)
	}
}

func TestDownloadEnclosureSuggestsFileName(t *testing.T) {
	ui := &fakeUI{savePath: ""}
	actions := testActions(ui)

	if err := actions.DownloadEnclosure(context.Background(), WindowHandle{}, "https://cdn.example.com/audio/ep1.mp3?token=x"); err != nil {
		t.Fatal(err)
	}
	if ui.fileSaveDefault != "ep1.mp3" {
		t.Errorf("suggested name = %q, want ep1.mp3", ui.fileSaveDefault)
	}
}

func testActions(ui *fakeUI) *App {
	return New(nil, nil, nil, nil, nil, nil, ui)
}

func TestOpenLinkStripsTrackingParams(t *testing.T) {
	actions, ui := newTestActions(t)

	tracked := "https://target.example/page?utm_source=newsletter&id=42"
	if err := actions.OpenLink(tracked); err != nil {
		t.Fatal(err)
	}
	want := "https://target.example/page?id=42"
	if ui.externalLink != want {
		t.Errorf("browser open = %q, want %q", ui.externalLink, want)
	}

	prefs := store.DefaultPrefs()
	prefs.StripTrackers = false
	if _, err := actions.UpdatePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	if err := actions.OpenLink(tracked); err != nil {
		t.Fatal(err)
	}
	if ui.externalLink != tracked {
		t.Errorf("disabled stripping changed the link: %q", ui.externalLink)
	}
}

// TestSelectPostCancelsTheExtractionItLeaves pins the reading-follows-
// selection rule: selecting another article stops the exclusive full-text
// extraction of the one the reader walked away from, and the waiting caller
// learns about it through the context instead of a failure.
func TestSelectPostCancelsTheExtractionItLeaves(t *testing.T) {
	var hold atomic.Bool
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()
	requests := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		if hold.Load() {
			<-releaseCh
		}
		_, _ = w.Write([]byte(`<html><body><article><p>The full readable body of the ` +
			`article keeps going with plenty of text for the extractor to prefer ` +
			`this node.</p></article></body></html>`))
	}))
	t.Cleanup(server.Close)

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed", Title: "源"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.MergePosts(feed.ID, []store.Post{{
		GUID:        "a",
		Title:       "第一篇",
		URL:         server.URL,
		PublishedAt: time.Date(2024, 10, 1, 12, 0, 0, 0, time.UTC),
	}}); err != nil {
		t.Fatal(err)
	}

	model := appstatus.New("")
	hub := appevent.NewHub(model, nil)
	queue := task.NewQueue(hub)
	actions := New(
		service.NewFeedsWithHub(st, hub, queue),
		service.NewPostsWithMediaAndHub(st, nil, hub, queue),
		nil,
		service.NewSettings(st),
		service.NewStatus(hub, nil),
		hub,
		&fakeUI{},
	)
	queue.Run()
	t.Cleanup(queue.Close)

	hold.Store(true)
	errc := make(chan error, 1)
	go func() {
		errc <- actions.ExtractPostFullText(context.Background(), feed.ID, "a")
	}()
	deadline := time.After(5 * time.Second)
	for requests.Load() == 0 {
		select {
		case <-deadline:
			t.Fatal("the extraction never reached the article server")
		case <-time.After(time.Millisecond):
		}
	}

	// The native list selects another article: the extraction the reader
	// left is cancelled, not failed.
	actions.SelectPost(store.PostSummary{FeedID: feed.ID, GUID: "other"}, 0)
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("the abandoned extraction returned %v; want context.Canceled", err)
	}
}
