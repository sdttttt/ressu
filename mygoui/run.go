package mygoui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"
	"github.com/egoist/mygo/ui"

	appcore "github.com/sdttttt/ressu/core/app"
	appabout "github.com/sdttttt/ressu/mygoui/about"
	appdialog "github.com/sdttttt/ressu/mygoui/dialog"
	apppostheader "github.com/sdttttt/ressu/mygoui/postheader"
	apppostlist "github.com/sdttttt/ressu/mygoui/postlist"
	appsidebar "github.com/sdttttt/ressu/mygoui/sidebar"
	guitheme "github.com/sdttttt/ressu/mygoui/theme"
	"github.com/sdttttt/ressu/mygoui/webendpoint"
)

const (
	appDeveloper  = "sdttttt"
	appEmail      = "sendaihazuki@foxmail.com"
	appSourceCode = "https://github.com/sdttttt/ressu"
)

// Run wires the core services, native UI, and WebView bindings together and
// starts the application. It returns only when the application exits.
func Run() {
	app := mygo.App
	app.SetName("Ressu")
	// bbolt opens the database as a single writer, so a second instance
	// would die on an obscure file-lock error instead of doing anything
	// useful. Request the lock before any storage opens: a later launch
	// hands its command line to the running instance and exits quietly
	// with a zero status, and that instance brings its window back
	// (OnSecondInstance below).
	if !app.RequestSingleInstanceLock() {
		return
	}
	// Both this callback and the assignment of mainWin run on the UI
	// event loop, so the plain variable needs no synchronization.
	var mainWin *mygo.Window
	app.OnSecondInstance(func([]string, string) {
		if mainWin == nil || mainWin.IsDestroyed() {
			return
		}
		if mainWin.IsMinimized() {
			mainWin.Restore()
		}
		mainWin.Show()
		mainWin.Focus()
	})
	if os.Getenv("MYGO_GENERATE") != "" {
		generateDir := filepath.Join(os.TempDir(), "ressu-generate")
		if err := os.MkdirAll(generateDir, 0o750); err != nil {
			fatal("generate data path failed", err)
		}
		app.SetPath(mygo.PathUserData, generateDir)
		app.SetPath(mygo.PathCache, filepath.Join(generateDir, "cache"))
		app.SetPath(mygo.PathLogs, filepath.Join(generateDir, "logs"))
	}
	dir, err := app.Path(mygo.PathUserData)
	if err != nil {
		fatal("user data path failed", err)
	}
	logFile, err := appcore.OpenLog(dir, appcore.LogOptions{})
	if err != nil {
		slog.Warn("log file disabled", "operation", "logging.open", "error", err)
	} else {
		defer func() { _ = logFile.Close() }()
		slog.SetDefault(logFile.Logger())
	}
	cacheDir, err := app.Path(mygo.PathCache)
	if err != nil {
		fatal("cache path failed", err)
	}
	st, err := appcore.OpenStore(dir)
	if err != nil {
		fatal("database open failed", err)
	}
	defer func() { _ = st.Close() }()
	slog.Info("application starting", "operation", "app.start")

	articleMedia, err := appcore.OpenMedia(filepath.Join(cacheDir, "articles"), appcore.MediaOptions{
		MaxBytes: int64(st.Prefs().ImageCacheLimit) << 20,
	})
	if err != nil {
		fatal("article media cache open failed", err)
	}
	defer func() { _ = articleMedia.Close() }()
	if err := protocol.Handle(appcore.MediaScheme, articleMedia.Handler()); err != nil {
		fatal("media protocol registration failed", err)
	}

	prefs := st.Prefs()
	statusModel := appcore.NewStatusModel(app.Version())
	statusModel.SetAppearance(prefs.Theme, prefs.FontSize, prefs.UIFontFamily)
	statusModel.SetReduceMotion(prefs.ReduceMotion)
	statusModel.SetListThumbnails(prefs.ShowListThumbnails())
	sidebarPercent := float32(18)
	if len(prefs.PaneSizes) == 2 {
		sidebarPercent = float32(prefs.PaneSizes[0])
	}
	statusModel.SetLayout(prefs.SidebarCollapsed, sidebarPercent)
	listPercent := float32(30)
	if len(prefs.PaneSizes) == 2 {
		listPercent = float32(prefs.PaneSizes[1])
	}
	statusModel.SetListPercent(listPercent)
	statusModel.SetPostSort(prefs.PostSort)
	statusModel.SetSidebarTab(prefs.SidebarTab)
	hub := appcore.NewHub(statusModel, webendpoint.BroadcastEvent)
	// Refreshes run on the queue: same-key submissions merge while one is
	// pending or running, and Close on the exit path cancels the batch in
	// flight. Register the Close before the store's so a finishing task
	// still sees an open database.
	queue := appcore.NewQueue(hub)
	feeds := appcore.NewFeedsWithHub(st, hub, queue)
	queue.Run()
	defer queue.Close()
	hub.FeedsChanged(feeds.List())
	posts := appcore.NewPostsWithMediaAndHub(st, articleMedia, hub, queue)
	tags := appcore.NewTagsWithHub(st, hub, queue)
	// Seed the stored tags into the model the same way runtime changes
	// reach it, so the tags pane draws them on start; the registry
	// otherwise only arrives with the first tag change of the run.
	hub.TagsChanged(tags.List())
	settings := appcore.NewSettingsWithMedia(st, articleMedia)
	pageReady := make(chan struct{}, 1)
	status := appcore.NewStatus(hub, func() {
		select {
		case pageReady <- struct{}{}:
		default:
		}
	})
	notifications := appdialog.NewNotifications(func() guitheme.Appearance {
		snapshot := statusModel.Snapshot()
		return guitheme.Appearance{Theme: snapshot.Theme, FontSize: snapshot.FontSize, FontFamily: snapshot.UIFontFamily}
	})
	confirmations := appdialog.NewConfirmations(func() guitheme.Appearance {
		prefs := st.Prefs()
		return guitheme.Appearance{Theme: prefs.Theme, FontSize: prefs.FontSize, FontFamily: prefs.UIFontFamily}
	})
	help := appdialog.NewHelp(func() guitheme.Appearance {
		prefs := st.Prefs()
		return guitheme.Appearance{Theme: prefs.Theme, FontSize: prefs.FontSize, FontFamily: prefs.UIFontFamily}
	})
	nativeUI := NewNativeUI(notifications, confirmations)
	actions := appcore.New(feeds, posts, tags, settings, status, hub, nativeUI)
	sidebar := appsidebar.New(statusModel, SidebarCallbacks(actions))
	postList := apppostlist.New(statusModel, PostListCallbacks(actions))
	postHeader := apppostheader.New(statusModel, PostHeaderCallbacks(actions))
	nativeUI.SetHelp(help)
	nativeUI.SetSidebar(sidebar)
	nativeUI.SetPostList(postList)
	mygo.BindAs("Feeds", webendpoint.NewWebEndpoint(actions))
	mygo.Bind(
		webendpoint.NewPosts(actions),
		webendpoint.NewSettings(actions),
		webendpoint.NewSnapshot(actions),
		webendpoint.NewStatus(actions),
	)
	foreground := appcore.NewForegroundRefresher(func(ctx context.Context) {
		if _, err := feeds.RefreshStale(ctx); err != nil && !errors.Is(err, appcore.ErrRefreshing) {
			slog.Warn("refresh on foreground failed",
				"operation", "app.foregroundRefresh", "error", err)
		}
	})
	app.OnDidResignActive(foreground.ResignActive)
	app.OnDidBecomeActive(foreground.BecomeActive)

	app.WhenReady(func() {
		prefs := st.Prefs()
		nativeUI.ApplyTheme(prefs.Theme)
		setMenu(actions, help.Show)
		about := newAboutInfo(app.Version())
		win, err := openWindow(statusModel, pageReady, func() {
			go func() {
				if prefs.RefreshOnStart {
					if _, err := feeds.RefreshStale(context.Background()); err != nil && !errors.Is(err, appcore.ErrRefreshing) {
						slog.Warn("refresh on start failed",
							"operation", "app.startRefresh", "error", err)
					}
				}
				// The queued backfill lands behind the startup refresh:
				// FIFO order puts fresh posts before stale tags, and the
				// merge semantics still collapse it with any backfill a
				// finished refresh queued itself.
				tags.EnqueueBackfill()
			}()
		}, foreground, app.IsActive, about, notifications, confirmations, help, sidebar, postHeader, postList, actions)
		if err != nil {
			fatal("main window creation failed", err)
		}
		mainWin = win
	})

	if err := app.Run(); err != nil {
		fatal("application run failed", err)
	}
	slog.Info("application stopped", "operation", "app.stop")
}

// newAboutInfo gathers the metadata shown by the native About window.
func newAboutInfo(version string) appabout.Info {
	buildDate := "未知"
	if date := appcore.Date(); !date.IsZero() {
		buildDate = date.Format("2006-01-02")
	}
	return appabout.Info{
		Version:    version,
		BuildDate:  buildDate,
		SourceCode: appSourceCode,
		Developer:  appDeveloper,
		Email:      appEmail,
	}
}

// fatal records a startup error and exits before the application becomes usable.
func fatal(message string, err error) {
	slog.Error(message, "operation", "app.startup", "error", err)
	os.Exit(1)
}

// openWindow creates the main window hidden and shows it once the page has
// mounted, so startup shows a splash instead of a blank window. onReady runs
// once the window is shown.
func openWindow(
	statusModel *appcore.Model,
	pageReady <-chan struct{},
	onReady func(),
	foreground *appcore.ForegroundRefresher,
	isActive func() bool,
	about appabout.Info,
	notifications *appdialog.Notifications,
	confirmations *appdialog.Confirmations,
	help *appdialog.Help,
	sidebar *appsidebar.Sidebar,
	postHeader *apppostheader.Header,
	postList *apppostlist.List,
	actions *appcore.App,
) (*mygo.Window, error) {
	var win *mygo.Window
	view := NewAppView(statusModel, func() {
		info := about
		snapshot := statusModel.Snapshot()
		info.Theme = snapshot.Theme
		info.FontSize = snapshot.FontSize
		info.UIFontFamily = snapshot.UIFontFamily
		appabout.Open(win, info)
	}, notifications, confirmations, help, sidebar, postHeader, postList, actions)
	win = mygo.NewWindow(mygo.WindowOptions{
		Title:           "Ressu",
		Width:           1200,
		Height:          800,
		MinWidth:        900,
		MinHeight:       600,
		StateKey:        "main",
		Hidden:          true,
		BackgroundColor: "light-dark(#ffffff, #101012)",
		Content:         ui.View(view.View),
	})
	notifications.Attach(win)
	confirmations.Attach(win)
	help.Attach(win)
	sidebar.Attach(win)
	postHeader.Attach(win)
	postList.Attach(win)
	// The model's change callback funnels through the view's state bridge:
	// StatusChanged posts the snapshot onto the UI thread (see bridge.go),
	// where it lands in the store the views read. The 1.0 views run once,
	// so Invalidate here would repaint without re-running anything.
	statusModel.SetChanged(view.StatusChanged)

	var once sync.Once
	show := func() {
		if win.IsDestroyed() {
			return
		}
		once.Do(func() {
			win.Show()
			onReady()
		})
	}

	page, err := win.NewWebView(mygo.WebViewOptions{
		URL:             "/",
		BackgroundColor: "light-dark(#ffffff, #101012)",
	})
	if err != nil {
		win.Destroy()
		return nil, fmt.Errorf("create reader page: %w", err)
	}
	view.SetPage(page)
	attachTagContextMenu(page, win, statusModel, actions)
	win.Invalidate()
	newPageLifecycle(win, view, func(page *mygo.WebView) {
		// The page drops and recreates itself on minimize and restore, and
		// a context-menu listener dies with its page, so the recreated one
		// needs the hook again.
		attachTagContextMenu(page, win, statusModel, actions)
	})

	timer := time.AfterFunc(5*time.Second, show)
	go func() {
		<-pageReady
		timer.Stop()
		show()
	}()
	win.OnBlur(func() { foreground.WindowBlurred(isActive()) })
	win.OnFocus(func() { foreground.WindowFocused(isActive()) })
	win.OnClosed(func() { timer.Stop() })
	return win, nil
}
