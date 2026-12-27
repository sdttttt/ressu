package mygoui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
)

// snapshotStore wires the model into a snapshot store the way bridge.go
// does, so every model change lands in the store and the next Frame
// re-derives what the bar shows.
func testSnapshotStore(model *app.Model) *ui.Store[app.Snapshot] {
	state := ui.NewStore(model.Snapshot())
	model.SetChanged(func() { state.Set(model.Snapshot()) })
	return state
}

func TestStatusBarVersionOpensAbout(t *testing.T) {
	model := app.NewStatusModel("26.11.8")
	opened := false
	status := NewStatusBar(func() {
		opened = true
	})

	tester := ui.NewTester(func() { status.View(testSnapshotStore(model)) }, 640, 60)
	tester.Frame()
	if err := tester.Click("v26.11.8"); err != nil {
		t.Fatal(err)
	}
	if !opened {
		t.Fatal("clicking the version did not open the About window")
	}
}

func TestStatusBarShowsBackgroundTask(t *testing.T) {
	model := app.NewStatusModel("26.11.8")
	model.SetTask(app.Task{Key: "import", Label: "导入订阅源", Done: 1, Total: 3})
	status := NewStatusBar(nil)

	tester := ui.NewTester(func() { status.View(testSnapshotStore(model)) }, 640, 60)
	tester.Frame()

	if !tester.HasText("导入订阅源") || !tester.HasText("1/3") {
		t.Fatal("status bar is missing the running task with its progress")
	}
	info, ok := tester.AccessByRole(ui.RoleProgress, "导入订阅源")
	if !ok {
		t.Fatal("status bar is missing the task progress bar")
	}
	if want := 1.0 / 3.0; info.Now != want {
		t.Fatalf("progress value = %v; want the done/total ratio %v", info.Now, want)
	}
}

func TestStatusBarHidesFinishedTask(t *testing.T) {
	model := app.NewStatusModel("26.11.8")
	model.SetTask(app.Task{Key: "import", Label: "导入订阅源", Done: 3, Total: 3})
	model.ClearTask()
	status := NewStatusBar(nil)

	tester := ui.NewTester(func() { status.View(testSnapshotStore(model)) }, 640, 60)
	tester.Frame()

	if tester.HasText("导入订阅源") {
		t.Fatal("a finished task stayed in the status bar")
	}
	if !tester.HasText("0 订阅源") {
		t.Fatal("the status bar lost its steady content")
	}
}

func TestStatusBarShowsIndeterminateTask(t *testing.T) {
	model := app.NewStatusModel("26.11.8")
	model.SetTask(app.Task{Key: "extract", Label: "提取全文"})
	status := NewStatusBar(nil)

	tester := ui.NewTester(func() { status.View(testSnapshotStore(model)) }, 640, 60)
	tester.Frame()

	if !tester.HasText("提取全文") {
		t.Fatal("status bar is missing the running task label")
	}
	if tester.HasText("0/0") {
		t.Fatal("an indeterminate task showed a progress fraction")
	}
	info, ok := tester.AccessByRole(ui.RoleProgress, "提取全文")
	if !ok {
		t.Fatal("status bar is missing the task progress bar")
	}
	if info.Now >= info.Min {
		t.Fatalf("progress value = %v with min %v; want a negative indeterminate value", info.Now, info.Min)
	}
}

func TestStatusBarShowsOnlyOneProgressIndicatorForRefresh(t *testing.T) {
	model := app.NewStatusModel("26.11.8")
	model.SetTask(app.Task{Key: app.SyncTaskKey, Label: "刷新订阅源", Done: 1, Total: 4})
	status := NewStatusBar(nil)

	tester := ui.NewTester(func() { status.View(testSnapshotStore(model)) }, 640, 60)
	tester.Frame()

	if !tester.HasText("刷新订阅源") || !tester.HasText("1/4") {
		t.Fatal("status bar is missing the refresh task progress")
	}
	// A retired sync broadcast drove a second loading indicator; its
	// copy must stay gone so a refresh renders exactly one progress bar.
	indicators := 0
	for _, info := range tester.AccessAll() {
		if info.Role == ui.RoleProgress {
			indicators++
		}
	}
	if indicators != 1 {
		t.Fatalf("the refresh rendered %d progress indicators; want exactly one", indicators)
	}
	if tester.HasText("正在刷新") {
		t.Fatal("the retired sync progress copy is still rendered")
	}
}

func TestStatusBarShowsFeedErrorBesideLastRefresh(t *testing.T) {
	model := app.NewStatusModel("26.11.8")
	status := NewStatusBar(nil)

	tester := ui.NewTester(func() { status.View(testSnapshotStore(model)) }, 640, 60)
	tester.Frame()
	// The bar reads the tester's clock, so the fetched-at time moves with
	// it: a system-clock time would sit some fifty-odd years away from it.
	// Truncating to the minute keeps the frame steps of the clock (16 ms
	// each) from nudging the difference below the 2-hour boundary.
	fetched := tester.Now().Add(-2 * time.Hour).Truncate(time.Minute)
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds: []app.Feed{{
			ID:            1,
			Title:         "测试源",
			URL:           "https://example.com/feed",
			LastFetchedAt: &fetched,
			LastError:     "the server answered 404 Not Found",
		}},
	})
	model.SetCurrentFeed(1)
	tester.Frame()

	for _, text := range []string{"刷新失败:the server answered 404 Not Found", "上次刷新 2 小时前"} {
		if !tester.HasText(text) {
			t.Errorf("status bar is missing %q", text)
		}
	}
}
