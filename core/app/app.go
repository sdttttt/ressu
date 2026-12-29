// Package app defines the application operations shared by the web and
// native interfaces. Services keep the business logic; this layer owns UI
// side effects and state-change broadcasts.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"strings"

	appevent "github.com/sdttttt/ressu/core/internal/event"
	"github.com/sdttttt/ressu/core/internal/media"
	"github.com/sdttttt/ressu/core/internal/sanitize"
	"github.com/sdttttt/ressu/core/internal/service"
	appstatus "github.com/sdttttt/ressu/core/internal/status"
	"github.com/sdttttt/ressu/core/internal/store"
)

// ErrInvalidLink reports a link that is not an absolute HTTP or HTTPS URL.
var ErrInvalidLink = errors.New("invalid link")

// WindowHandle identifies the native window an action targets. It carries an
// opaque toolkit reference so this layer stays UI-framework agnostic; the gui
// adapters unwrap it back into toolkit windows.
type WindowHandle struct {
	native any
}

// NewWindowHandle wraps a toolkit-native window reference.
func NewWindowHandle(native any) WindowHandle {
	return WindowHandle{native: native}
}

// Native returns the wrapped toolkit window reference.
func (h WindowHandle) Native() any { return h.native }

// Notification is one native toast request.
type Notification struct {
	Type  string
	Title string
}

// ConfirmationRequest asks the user before a destructive action.
type ConfirmationRequest struct {
	Title        string
	Description  string
	ConfirmLabel string
	CancelLabel  string
	Destructive  bool
}

// SnapshotViewerCallbacks are the operations a snapshot preview may invoke.
type SnapshotViewerCallbacks struct {
	Save   func(parent WindowHandle, data []byte, fileName string) (string, error)
	Copy   func(data []byte) error
	Notify func(level, message string)
}

// SettingsCallbacks are the operations a native settings surface may invoke.
type SettingsCallbacks struct {
	Load         func() store.Prefs
	Save         func(prefs store.Prefs) (store.Prefs, error)
	DataDir      func() string
	StorageUsage func() service.StorageInfo
	ExportOPML   func(parent WindowHandle) (string, error)
	OpenDataDir  func() error
}

// AddFeedCallbacks are the operations a native subscription surface may
// invoke.
type AddFeedCallbacks struct {
	Appearance func() store.Prefs
	Test       func(ctx context.Context, feedURL string, excludeID int64) (service.FeedPreview, error)
	Add        func(ctx context.Context, title, feedURL, remoteResources string, keepCount int) (store.Feed, error)
	Save       func(ctx context.Context, feedID int64, title, feedURL, remoteResources string, keepCount int) (store.Feed, error)
	ImportOPML func(ctx context.Context, parent WindowHandle) (service.ImportSummary, error)
}

// UI is the set of native side effects an action may perform.
type UI interface {
	SelectOPMLImport(parent WindowHandle) ([]string, error)
	SelectOPMLExport(parent WindowHandle, defaultPath string) (string, error)
	SelectSnapshotSavePath(parent WindowHandle, defaultPath string) (string, error)
	SelectFileSavePath(parent WindowHandle, defaultPath string) (string, error)
	OpenPath(string) error
	OpenExternal(string) error
	OpenLinkWindow(title, link string)
	OpenImageViewer(parent WindowHandle, data []byte, viewerURL, alt string) error
	OpenSnapshotViewer(
		parent WindowHandle,
		data []byte,
		title string,
		callbacks SnapshotViewerCallbacks,
	) error
	OpenAddFeed(parent WindowHandle, callbacks AddFeedCallbacks)
	OpenEditFeed(parent WindowHandle, feed store.Feed, callbacks AddFeedCallbacks)
	OpenSettings(parent WindowHandle, callbacks SettingsCallbacks)
	OpenSnapshotCapture(parent WindowHandle)
	CloseSnapshotCapture(window WindowHandle)
	Confirm(ctx context.Context, parent WindowHandle, request ConfirmationRequest) (bool, error)
	CapturePage(context.Context) ([]byte, error)
	WriteImage([]byte) error
	ApplyTheme(string)
	ShowNotification(Notification)
	SelectNeighbourPost(delta int, onlyUnread bool)
	SelectNeighbourFeed(delta int)
	ShowHelp()
}

// App is the single application-level entry for capabilities exposed to
// the WebView and native interfaces. Web bindings forward here instead of
// calling services directly.
type App struct {
	feeds    *service.Feeds
	posts    *service.Posts
	tags     *service.Tags
	settings *service.Settings
	status   *service.Status
	hub      *appevent.Hub
	ui       UI
}

// New creates the application action layer.
func New(
	feeds *service.Feeds,
	posts *service.Posts,
	tags *service.Tags,
	settings *service.Settings,
	status *service.Status,
	hub *appevent.Hub,
	ui UI,
) *App {
	return &App{
		feeds:    feeds,
		posts:    posts,
		tags:     tags,
		settings: settings,
		status:   status,
		hub:      hub,
		ui:       ui,
	}
}

// ListFeeds returns the subscriptions and total unread count.
func (a *App) ListFeeds() service.FeedsSnapshot {
	return a.feeds.List()
}

// FeedIcon returns the cached icon of a feed.
func (a *App) FeedIcon(ctx context.Context, id int64) (store.Icon, error) {
	return a.feeds.Icon(ctx, id)
}

// TestFeed validates and previews a subscription URL. A stored feed whose ID
// equals excludeID does not count as a duplicate.
func (a *App) TestFeed(ctx context.Context, feedURL string, excludeID int64) (service.FeedPreview, error) {
	return a.feeds.Test(ctx, feedURL, excludeID)
}

// AddFeed subscribes to a feed.
func (a *App) AddFeed(ctx context.Context, title, feedURL, remoteResources string, keepCount int) (store.Feed, error) {
	return a.feeds.Add(ctx, title, feedURL, remoteResources, keepCount)
}

// UpdateFeed changes the address, title, or per-feed settings of a
// subscription.
func (a *App) UpdateFeed(ctx context.Context, id int64, title, feedURL, remoteResources string, keepCount int) (store.Feed, error) {
	return a.feeds.Update(ctx, id, title, feedURL, remoteResources, keepCount)
}

// MoveFeed places the subscription id at index to in the subscription list.
func (a *App) MoveFeed(id int64, to int) error {
	return a.feeds.Move(id, to)
}

// ConfirmRemoveFeed asks before deleting a subscription and its posts.
func (a *App) ConfirmRemoveFeed(ctx context.Context, parent WindowHandle, id int64) error {
	feed, err := a.feeds.Feed(id)
	if err != nil {
		return err
	}
	request := ConfirmationRequest{
		Title:        "取消订阅「" + feed.Title + "」？",
		Description:  "这个订阅源已保存的文章会一并删除，操作无法撤销。",
		ConfirmLabel: "取消订阅",
		CancelLabel:  "取消",
		Destructive:  true,
	}
	confirmed, err := a.ui.Confirm(ctx, parent, request)
	if err != nil {
		return err
	}
	if !confirmed {
		return nil
	}
	return a.feeds.Remove(id)
}

// ConfirmMarkAllRead asks before marking every unread post of a feed read,
// and returns how many changed once confirmed.
func (a *App) ConfirmMarkAllRead(ctx context.Context, parent WindowHandle, feedID int64) (int, error) {
	snapshot := a.feeds.List()
	scope := "全部文章"
	unread := snapshot.Unread
	if feedID != AggregateFeedID {
		feed, err := a.feeds.Feed(feedID)
		if err != nil {
			return 0, err
		}
		scope = "「" + feed.Title + "」的全部文章"
		unread = feed.Unread
	}
	request := ConfirmationRequest{
		Title:        "将" + scope + "标记为已读？",
		Description:  fmt.Sprintf("共 %d 篇未读文章。", unread),
		ConfirmLabel: "全部已读",
		CancelLabel:  "取消",
	}
	confirmed, err := a.ui.Confirm(ctx, parent, request)
	if err != nil {
		return 0, err
	}
	if !confirmed {
		return 0, nil
	}
	return a.MarkAllPostsRead(feedID)
}

// RefreshFeed fetches one subscription.
func (a *App) RefreshFeed(ctx context.Context, id int64) (store.Feed, error) {
	return a.feeds.Refresh(ctx, id)
}

// RefreshAll fetches every subscription.
func (a *App) RefreshAll(ctx context.Context) (service.SyncSummary, error) {
	return a.feeds.RefreshAll(ctx)
}

// RefreshStale fetches subscriptions that have not been fetched recently.
func (a *App) RefreshStale(ctx context.Context) (service.SyncSummary, error) {
	return a.feeds.RefreshStale(ctx)
}

// ImportOPML asks for an OPML file and imports its subscriptions.
func (a *App) ImportOPML(ctx context.Context, parent WindowHandle) (service.ImportSummary, error) {
	paths, err := a.ui.SelectOPMLImport(parent)
	if err != nil {
		slog.Warn("OPML picker failed", "operation", "app.feeds.importOPML", "error", err)
		return service.ImportSummary{}, err
	}
	if len(paths) == 0 {
		return service.ImportSummary{}, nil
	}

	file, err := os.Open(paths[0])
	if err != nil {
		slog.Error("OPML open failed", "operation", "app.feeds.importOPML", "error", err)
		return service.ImportSummary{}, err
	}
	defer func() { _ = file.Close() }()
	return a.feeds.ImportOPML(ctx, file)
}

// ExportOPML asks where to save the subscriptions and writes an OPML file.
func (a *App) ExportOPML(parent WindowHandle) (string, error) {
	data, err := a.feeds.BuildOPML()
	if err != nil {
		return "", err
	}
	path, err := a.ui.SelectOPMLExport(parent, "ressu-subscriptions.opml")
	if err != nil {
		slog.Warn("OPML save picker failed", "operation", "app.feeds.exportOPML", "error", err)
		return "", err
	}
	if path == "" {
		return "", nil
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		slog.Error("OPML write failed", "operation", "app.feeds.exportOPML", "error", err)
		return "", fmt.Errorf("could not save the OPML file: %w", err)
	}
	return path, nil
}

// OpenImage loads an article image and opens it in the native viewer. The
// download runs on the background task queue as an interactive task the
// user waits on; a cached image answers synchronously.
func (a *App) OpenImage(ctx context.Context, parent WindowHandle, source, alt string) error {
	image, err := a.posts.LoadImageForViewer(ctx, source)
	if err != nil {
		return err
	}
	return a.ui.OpenImageViewer(parent, image.Data, image.ViewerURL, alt)
}

// ArticleImage loads an article image for the article list's thumbnail
// render path. With the list-thumbnail preference off it answers cached
// bytes only, so no download serves a thumbnail no list draws; the image
// viewer is unaffected and keeps loading through OpenImage.
func (a *App) ArticleImage(ctx context.Context, source string) ([]byte, error) {
	image, err := a.posts.LoadListImage(ctx, source)
	if err != nil {
		return nil, err
	}
	return image.Data, nil
}

// DownloadEnclosure saves a post attachment through the native save dialog.
// The address must pass the public-URL policy before the dialog opens; the
// download itself runs on the background task queue as an interactive task,
// and the dialog's completion feedback stays with the caller.
func (a *App) DownloadEnclosure(ctx context.Context, parent WindowHandle, source string) error {
	if err := media.ValidateSource(source); err != nil {
		return err
	}
	path, err := a.ui.SelectFileSavePath(parent, media.FileName(source))
	if err != nil {
		return err
	}
	if path == "" {
		return nil
	}
	return a.posts.DownloadAttachment(ctx, source, path)
}

// ListPosts returns a page of posts.
func (a *App) ListPosts(query service.PostQuery) (service.PostPage, error) {
	return a.posts.List(query)
}

// GetPost returns one complete post.
func (a *App) GetPost(feedID int64, guid string) (store.Post, error) {
	return a.posts.Get(feedID, guid)
}

// ExtractPostFullText pulls the readable body of an article page and
// broadcasts it to reading surfaces. Nothing is stored.
func (a *App) ExtractPostFullText(ctx context.Context, feedID int64, guid string) error {
	return a.posts.ExtractFullText(ctx, feedID, guid)
}

// MarkPostRead changes one post's read state.
func (a *App) MarkPostRead(feedID int64, guid string, read bool) error {
	return a.posts.MarkRead(feedID, guid, read)
}

// TogglePostRead flips one post's read state.
func (a *App) TogglePostRead(feedID int64, guid string) (store.PostSummary, error) {
	return a.posts.ToggleRead(feedID, guid)
}

// MarkAllPostsRead marks every post of a feed as read.
func (a *App) MarkAllPostsRead(feedID int64) (int, error) {
	return a.posts.MarkAllRead(feedID)
}

// TogglePostStar changes one post's starred state.
func (a *App) TogglePostStar(feedID int64, guid string) (store.PostSummary, error) {
	return a.posts.ToggleStar(feedID, guid)
}

// CreateTag stores a new tag. The name must be unique; an empty color picks
// a palette color from the name.
func (a *App) CreateTag(name string, keywords []string, color string) (store.Tag, error) {
	return a.tags.Create(name, keywords, color)
}

// CreateAndAttachTag creates a tag and attaches it to one post, for the
// selection-based creation flow. A stored tag with the same name is attached
// instead of creating a new one.
func (a *App) CreateAndAttachTag(name string, keywords []string, color string, ref service.PostRef) (store.Tag, error) {
	return a.tags.CreateAndAttach(name, keywords, color, ref)
}

// BackfillTags matches every stored post against the tag keywords once and
// appends the hits to the tags the posts already carry.
func (a *App) BackfillTags() (int, error) {
	return a.tags.Backfill()
}

// ListTags returns every stored tag in creation order.
func (a *App) ListTags() []store.Tag {
	return a.tags.List()
}

// AttachTag adds a tag to one post. Attaching a tag the post already carries
// keeps the post as it is.
func (a *App) AttachTag(ref service.PostRef, tagID int64) error {
	return a.tags.Attach(ref, tagID)
}

// DetachTag removes a tag from one post. Detaching a tag the post does not
// carry keeps the post as it is.
func (a *App) DetachTag(ref service.PostRef, tagID int64) error {
	return a.tags.Detach(ref, tagID)
}

// UpdateTagColor replaces the palette color of a tag.
func (a *App) UpdateTagColor(id int64, color string) error {
	return a.tags.UpdateColor(id, color)
}

// ConfirmRemoveTag asks before deleting a tag and detaching it from every
// post that carries it.
func (a *App) ConfirmRemoveTag(ctx context.Context, parent WindowHandle, id int64) error {
	tag, err := a.tags.Tag(id)
	if err != nil {
		return err
	}
	request := ConfirmationRequest{
		Title:        "删除标签「" + tag.Name + "」？",
		Description:  "这个标签会从所有文章上摘除，操作无法撤销。",
		ConfirmLabel: "删除标签",
		CancelLabel:  "取消",
		Destructive:  true,
	}
	confirmed, err := a.ui.Confirm(ctx, parent, request)
	if err != nil {
		return err
	}
	if !confirmed {
		return nil
	}
	return a.tags.Delete(id)
}

// CaptureSnapshot captures the visible page for one scroll position.
func (a *App) CaptureSnapshot(ctx context.Context, request service.SnapshotCaptureRequest) ([]byte, error) {
	if err := service.ValidateSnapshotCapture(request); err != nil {
		return nil, err
	}
	data, err := a.ui.CapturePage(ctx)
	if err != nil {
		slog.Warn("snapshot capture failed",
			"operation", "app.posts.captureSnapshot", "error", err)
	}
	return data, err
}

// StitchSnapshot joins page captures and opens the native snapshot preview
// for parent.
func (a *App) StitchSnapshot(
	parent WindowHandle,
	title string,
	tiles []service.SnapshotTile,
) error {
	return a.stitchSnapshot(parent, title, tiles)
}

// CancelSnapshotCapture closes the snapshot capture window.
func (a *App) CancelSnapshotCapture(window WindowHandle) {
	a.ui.CloseSnapshotCapture(window)
}

// SnapshotTarget identifies the article selected for snapshot capture. The
// boolean is false when no article is selected.
func (a *App) SnapshotTarget() (appstatus.PostSelection, string, bool) {
	selection, _ := a.hub.SelectedPost()
	if selection.GUID == "" {
		return appstatus.PostSelection{}, "", false
	}
	title := ""
	for _, feed := range a.feeds.List().Feeds {
		if feed.ID == selection.FeedID {
			title = feed.Title
			break
		}
	}
	return selection, title, true
}

// stitchSnapshot joins page captures and opens the native preview for parent.
func (a *App) stitchSnapshot(
	parent WindowHandle,
	title string,
	tiles []service.SnapshotTile,
) error {
	data, err := a.posts.StitchSnapshot(context.Background(), tiles)
	if err != nil {
		return err
	}
	return a.ui.OpenSnapshotViewer(parent, data, title, SnapshotViewerCallbacks{
		Save: func(snapshotParent WindowHandle, snapshotData []byte, fileName string) (string, error) {
			return a.saveSnapshot(snapshotParent, fileName, snapshotData)
		},
		Copy:   a.copySnapshot,
		Notify: a.Notify,
	})
}

// saveSnapshot asks where to save a stitched snapshot and writes it.
func (a *App) saveSnapshot(parent WindowHandle, fileName string, data []byte) (string, error) {
	if err := service.ValidateSnapshotImage(data); err != nil {
		return "", err
	}
	path, err := a.ui.SelectSnapshotSavePath(parent, service.SnapshotFileName(fileName))
	if err != nil {
		slog.Warn("snapshot save picker failed", "operation", "app.posts.saveSnapshot", "error", err)
		return "", err
	}
	if path == "" {
		return "", nil
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		slog.Error("snapshot write failed", "operation", "app.posts.saveSnapshot", "error", err)
		return "", fmt.Errorf("could not save the snapshot: %w", err)
	}
	return path, nil
}

// copySnapshot puts a stitched snapshot on the clipboard.
func (a *App) copySnapshot(data []byte) error {
	if err := service.ValidateSnapshotImage(data); err != nil {
		slog.Warn("invalid snapshot image", "operation", "app.posts.copySnapshot", "error", err)
		return err
	}
	if err := a.ui.WriteImage(data); err != nil {
		slog.Warn("snapshot copy failed", "operation", "app.posts.copySnapshot", "error", err)
		return err
	}
	return nil
}

// Preferences returns the current preferences.
func (a *App) Preferences() store.Prefs {
	return a.settings.Get()
}

// UpdatePreferences stores preferences and broadcasts every affected change.
func (a *App) UpdatePreferences(prefs store.Prefs) (store.Prefs, error) {
	stored, err := a.settings.Update(prefs)
	if err != nil {
		return store.Prefs{}, err
	}
	a.ui.ApplyTheme(stored.Theme)
	if a.hub != nil {
		a.hub.AppearanceChanged(stored.Theme, stored.FontSize, stored.UIFontFamily)
		a.hub.PrefsChanged(stored)
	}
	return stored, nil
}

// UpdateSettingsDraft saves a native settings draft while preserving layout
// fields that the native surface does not edit.
func (a *App) UpdateSettingsDraft(prefs store.Prefs) (store.Prefs, error) {
	current := a.settings.Get()
	prefs.PaneSizes = append([]int(nil), current.PaneSizes...)
	prefs.SidebarCollapsed = current.SidebarCollapsed
	prefs.SidebarTab = current.SidebarTab
	return a.UpdatePreferences(prefs)
}

// DataDir returns the app's data directory.
func (a *App) DataDir() string {
	return a.settings.DataDir()
}

// OpenDataDir shows the data directory in the file manager.
func (a *App) OpenDataDir() error {
	if err := a.ui.OpenPath(a.settings.DataDir()); err != nil {
		slog.Warn("data directory open failed",
			"operation", "app.settings.openDataDir", "error", err)
		return err
	}
	return nil
}

// OpenLink opens an absolute HTTP or HTTPS link according to the preferences.
func (a *App) OpenLink(link string) error {
	link = strings.TrimSpace(link)
	if link == "" {
		return nil
	}
	parsed, err := url.Parse(link)
	if err != nil || parsed.Host == "" ||
		(strings.ToLower(parsed.Scheme) != "http" && strings.ToLower(parsed.Scheme) != "https") {
		return ErrInvalidLink
	}
	if a.settings.Get().StripTrackers {
		// The article context is gone at click time, so self-referencing
		// parameters such as ref keep their value-based exception there.
		link = sanitize.StripTrackingParams(link, "")
	}
	if a.settings.Get().OpenLinks == store.OpenLinksWindow {
		a.ui.OpenLinkWindow(link, link)
		return nil
	}
	if err := a.ui.OpenExternal(link); err != nil {
		slog.Warn("external link open failed",
			"operation", "app.settings.openLink", "externalHost", parsed.Host, "error", err)
		return err
	}
	return nil
}

// OpenSettings opens the native settings surface with action callbacks.
func (a *App) OpenSettings(parent WindowHandle) {
	a.ui.OpenSettings(parent, SettingsCallbacks{
		Load:         a.settings.Get,
		Save:         a.UpdateSettingsDraft,
		DataDir:      a.settings.DataDir,
		StorageUsage: a.settings.StorageUsage,
		ExportOPML:   a.ExportOPML,
		OpenDataDir:  a.OpenDataDir,
	})
}

// OpenAddFeed opens the native subscription surface.
func (a *App) OpenAddFeed(parent WindowHandle) {
	a.ui.OpenAddFeed(parent, a.addFeedCallbacks())
}

// OpenEditFeed opens the native subscription surface pre-filled for editing.
func (a *App) OpenEditFeed(parent WindowHandle, feedID int64) {
	feed, err := a.feeds.Feed(feedID)
	if err != nil {
		slog.Warn("feed edit lookup failed",
			"operation", "app.feeds.openEditFeed", "feedId", feedID, "error", err)
		a.Notify("error", "打开编辑失败")
		return
	}
	a.ui.OpenEditFeed(parent, feed, a.addFeedCallbacks())
}

// addFeedCallbacks wires the native subscription surface to feed operations.
func (a *App) addFeedCallbacks() AddFeedCallbacks {
	return AddFeedCallbacks{
		Appearance: a.settings.Get,
		Test:       a.TestFeed,
		Add:        a.addAndSelectFeed,
		Save:       a.UpdateFeed,
		ImportOPML: a.ImportOPML,
	}
}

// Notify shows a native application notification.
func (a *App) Notify(level, message string) {
	a.ui.ShowNotification(Notification{Type: level, Title: message})
}

// RequestSnapshot opens the capture window for the selected post snapshot.
func (a *App) RequestSnapshot(parent WindowHandle) {
	a.ui.OpenSnapshotCapture(parent)
}

// SetSidebarCollapsed stores the native sidebar's collapsed preference.
func (a *App) SetSidebarCollapsed(collapsed bool) {
	prefs := a.settings.Get()
	if prefs.SidebarCollapsed == collapsed {
		return
	}
	prefs.SidebarCollapsed = collapsed
	if _, err := a.UpdatePreferences(prefs); err != nil {
		slog.Warn("native sidebar collapse save failed",
			"operation", "app.sidebar.setCollapsed", "collapsed", collapsed, "error", err)
		a.Notify("error", "保存侧边栏状态失败")
	}
}

// SetSidebarTab stores the native sidebar's selected pane preference.
func (a *App) SetSidebarTab(tab string) {
	prefs := a.settings.Get()
	if prefs.SidebarTab == tab {
		return
	}
	prefs.SidebarTab = tab
	if _, err := a.UpdatePreferences(prefs); err != nil {
		slog.Warn("native sidebar tab save failed",
			"operation", "app.sidebar.setTab", "tab", tab, "error", err)
		a.Notify("error", "保存侧边栏状态失败")
	}
}

// SetSidebarPercent stores the native sidebar's docked width percentage.
func (a *App) SetSidebarPercent(percent float32) {
	prefs := a.settings.Get()
	sideWidth := min(max(int(math.Round(float64(percent))), 5), 90)
	listWidth := 30
	if len(prefs.PaneSizes) == 2 {
		listWidth = prefs.PaneSizes[1]
	}
	if len(prefs.PaneSizes) == 2 && prefs.PaneSizes[0] == sideWidth {
		return
	}
	prefs.PaneSizes = []int{sideWidth, listWidth}
	if _, err := a.UpdatePreferences(prefs); err != nil {
		slog.Warn("native sidebar width save failed",
			"operation", "app.sidebar.setPanePercent", "percent", percent, "error", err)
		a.Notify("error", "保存侧边栏宽度失败")
	}
}

// SetListPercent stores the native article list's docked width percentage.
func (a *App) SetListPercent(percent float32) {
	prefs := a.settings.Get()
	listWidth := min(max(int(math.Round(float64(percent))), 18), 55)
	sideWidth := 18
	if len(prefs.PaneSizes) == 2 {
		sideWidth = prefs.PaneSizes[0]
	}
	if len(prefs.PaneSizes) == 2 && prefs.PaneSizes[1] == listWidth {
		return
	}
	prefs.PaneSizes = []int{sideWidth, listWidth}
	if _, err := a.UpdatePreferences(prefs); err != nil {
		slog.Warn("native list width save failed",
			"operation", "app.postList.setPanePercent", "percent", percent, "error", err)
		a.Notify("error", "保存文章栏宽度失败")
	}
}

// SelectFeed broadcasts the feed selected by a page.
func (a *App) SelectFeed(ctx context.Context, feedID int64) {
	a.status.SelectFeed(ctx, feedID)
}

// SelectTag broadcasts the tag selected by a native surface; zero selects
// all posts again.
func (a *App) SelectTag(tagID int64) {
	a.status.SelectTag(context.Background(), tagID)
}

// SelectPost broadcasts the article selected by the native list. The
// direction tells surfaces how the new post relates to the previous
// selection in the list: 1 later, -1 earlier, 0 unknown. Selecting another
// article stops the full-text extraction of the one the reader left, so
// the exclusive extraction slot follows the reading.
func (a *App) SelectPost(post store.PostSummary, direction int) {
	a.posts.CancelExtractExcept(post.FeedID, post.GUID)
	a.status.SelectPost(context.Background(), post, direction)
}

// addAndSelectFeed subscribes to a feed and broadcasts its selection.
func (a *App) addAndSelectFeed(ctx context.Context, title, feedURL, remoteResources string, keepCount int) (store.Feed, error) {
	feed, err := a.AddFeed(ctx, title, feedURL, remoteResources, keepCount)
	if err != nil {
		return store.Feed{}, err
	}
	a.SelectFeed(ctx, feed.ID)
	return feed, nil
}

// PageReady marks the reader page as ready to receive a full snapshot.
func (a *App) PageReady(ctx context.Context) {
	a.status.PageReady(ctx)
}

// SelectNeighbourPost moves the native article list from a page shortcut.
func (a *App) SelectNeighbourPost(delta int, onlyUnread bool) {
	a.ui.SelectNeighbourPost(delta, onlyUnread)
}

// SelectNeighbourFeed moves the native subscription selection from a page shortcut.
func (a *App) SelectNeighbourFeed(delta int) {
	a.ui.SelectNeighbourFeed(delta)
}

// ShowHelp opens the native keyboard shortcut modal.
func (a *App) ShowHelp() {
	a.ui.ShowHelp()
}
