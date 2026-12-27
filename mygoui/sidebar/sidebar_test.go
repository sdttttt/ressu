package sidebar

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
)

// snapshotStore wires the model into a snapshot store the way the app's
// bridge (mygoui/bridge.go) does, so every model change lands in the store
// on its way to the views, and the next Frame re-derives what they show.
func snapshotStore(model *app.Model) *ui.Store[app.Snapshot] {
	state := ui.NewStore(model.Snapshot())
	model.SetChanged(func() { state.Set(model.Snapshot()) })
	return state
}

func TestSidebarShowsSubscriptionActions(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds:  []app.Feed{{ID: 1, Title: "测试源", URL: "https://example.com/feed"}},
		Unread: 2,
	})
	sidebar := New(model, Callbacks{
		Icon: func(context.Context, int64) (app.Icon, error) {
			return app.Icon{}, app.ErrNotFound
		},
	})
	state := snapshotStore(model)

	tester := ui.NewTester(func() { sidebar.View(state) }, 280, 520)
	tester.Frame()

	for _, text := range []string{"订阅源", "测试源"} {
		if !tester.HasText(text) {
			t.Errorf("sidebar is missing %q", text)
		}
	}
	for _, label := range []string{"浮动显示订阅源", "搜索订阅源", "添加订阅源", "刷新全部", "设置"} {
		if _, found := tester.Find(label); !found {
			t.Errorf("sidebar is missing %q action", label)
		}
	}
}

func TestSidebarMatchesWebviewTextSize(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetAppearance(app.ThemeSystem, app.FontSizeSmall, "")
	sidebar := New(model, Callbacks{})

	var fontSize float32
	tester := ui.NewTester(func() {
		fontSize = sidebar.Theme().FontSize
	}, 280, 520)
	tester.Frame()

	if fontSize != textSize {
		t.Errorf("sidebar font size = %v, want %v", fontSize, textSize)
	}
}

func TestSidebarClicksToggleSelectedFeed(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds:  []app.Feed{{ID: 1, Title: "测试源", URL: "https://example.com/feed"}},
		Unread: 2,
	})
	selections := make(chan int64, 2)
	sidebar := New(model, Callbacks{
		Icon: func(context.Context, int64) (app.Icon, error) {
			return app.Icon{}, app.ErrNotFound
		},
		Select: func(feedID int64) {
			selections <- feedID
		},
	})
	state := snapshotStore(model)

	tester := ui.NewTester(func() { sidebar.View(state) }, 280, 520)
	tester.Frame()
	if err := tester.Click("测试源"); err != nil {
		t.Fatalf("click feed: %v", err)
	}
	select {
	case feedID := <-selections:
		if feedID != 1 {
			t.Fatalf("first selection = %d; want 1", feedID)
		}
		model.SetCurrentFeed(feedID)
	case <-time.After(time.Second):
		t.Fatal("first selection was not reported")
	}
	tester.Frame()

	if err := tester.Click("测试源"); err != nil {
		t.Fatalf("click selected feed: %v", err)
	}
	select {
	case feedID := <-selections:
		if feedID != aggregateFeedID {
			t.Fatalf("second selection = %d; want %d", feedID, aggregateFeedID)
		}
	case <-time.After(time.Second):
		t.Fatal("second selection was not reported")
	}
}

func TestSidebarTabSwitcherSwitchesPanes(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds:  []app.Feed{{ID: 1, Title: "测试源", URL: "https://example.com/feed"}},
		Unread: 2,
	})
	tabs := make(chan string, 2)
	sidebar := New(model, Callbacks{
		Icon: func(context.Context, int64) (app.Icon, error) {
			return app.Icon{}, app.ErrNotFound
		},
		SetTab: func(tab string) { tabs <- tab },
	})
	sidebar.search.Set("过滤词")
	state := snapshotStore(model)

	tester := ui.NewTester(func() { sidebar.View(state) }, 280, 520)
	tester.Frame()

	if got := model.Snapshot().SidebarTab; got != app.SidebarTabFeeds {
		t.Fatalf("initial tab = %q, want %q", got, app.SidebarTabFeeds)
	}

	if err := tester.Click("标签"); err != nil {
		t.Fatalf("click tags segment: %v", err)
	}
	tester.Frame()
	if got := model.Snapshot().SidebarTab; got != app.SidebarTabTags {
		t.Errorf("tab after the click = %q, want %q", got, app.SidebarTabTags)
	}
	if got := sidebar.search.Peek(); got != "" {
		t.Errorf("search after switching = %q, want it cleared", got)
	}
	select {
	case got := <-tabs:
		if got != app.SidebarTabTags {
			t.Errorf("reported tab = %q, want %q", got, app.SidebarTabTags)
		}
	case <-time.After(time.Second):
		t.Fatal("the tab change was not reported")
	}

	if err := tester.Click("订阅源"); err != nil {
		t.Fatalf("click feeds segment: %v", err)
	}
	tester.Frame()
	if got := model.Snapshot().SidebarTab; got != app.SidebarTabFeeds {
		t.Errorf("tab after switching back = %q, want %q", got, app.SidebarTabFeeds)
	}
	select {
	case got := <-tabs:
		if got != app.SidebarTabFeeds {
			t.Errorf("reported tab = %q, want %q", got, app.SidebarTabFeeds)
		}
	case <-time.After(time.Second):
		t.Fatal("the tab change back was not reported")
	}
}

func TestSidebarSelectNeighbourClampsToFeedBounds(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds: []app.Feed{
			{ID: 1, Title: "第一个", URL: "https://example.com/one"},
			{ID: 2, Title: "第二个", URL: "https://example.com/two"},
			{ID: 3, Title: "第三个", URL: "https://example.com/three"},
		},
	})
	selections := make(chan int64, 4)
	sidebar := New(model, Callbacks{
		Select: func(feedID int64) {
			selections <- feedID
		},
	})
	model.SetCurrentFeed(2)

	sidebar.SelectNeighbour(-1)
	assertSelection(t, selections, 1)
	model.SetCurrentFeed(1)

	sidebar.SelectNeighbour(-1)
	assertSelection(t, selections, 1)

	sidebar.SelectNeighbour(1)
	assertSelection(t, selections, 2)
}

func assertSelection(t *testing.T, selections <-chan int64, want int64) {
	t.Helper()
	select {
	case got := <-selections:
		if got != want {
			t.Fatalf("selection = %d; want %d", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("selection was not reported")
	}
}

func TestSidebarClicksSelectTags(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds:  []app.Feed{{ID: 1, Title: "测试源", URL: "https://example.com/feed"}},
		Unread: 2,
	})
	model.SetTags([]app.Tag{
		{ID: 1, Name: "甲标签", Color: "red"},
		{ID: 2, Name: "乙标签", Color: "blue"},
	})
	model.SetSidebarTab(app.SidebarTabTags)
	selections := make(chan int64, 4)
	sidebar := New(model, Callbacks{
		Icon: func(context.Context, int64) (app.Icon, error) {
			return app.Icon{}, app.ErrNotFound
		},
		SelectTag: func(tagID int64) { selections <- tagID },
	})
	state := snapshotStore(model)

	tester := ui.NewTester(func() { sidebar.View(state) }, 280, 520)
	tester.Frame()

	if err := tester.Click("甲标签"); err != nil {
		t.Fatalf("click tag: %v", err)
	}
	select {
	case got := <-selections:
		if got != 1 {
			t.Fatalf("tag selection = %d; want 1", got)
		}
	case <-time.After(time.Second):
		t.Fatal("the tag selection was not reported")
	}
	model.SetCurrentTag(1)
	tester.Frame()

	// Clicking the chosen tag again keeps its view: unselecting a tag
	// happens through its deletion or the all-posts row.
	if err := tester.Click("甲标签"); err != nil {
		t.Fatalf("click chosen tag: %v", err)
	}
	tester.Frame()
	select {
	case got := <-selections:
		t.Fatalf("re-clicking the chosen tag reported %d", got)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestSidebarClicksAllPostsRow(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds:  []app.Feed{{ID: 1, Title: "测试源", URL: "https://example.com/feed"}},
		Unread: 2,
	})
	model.SetTags([]app.Tag{
		{ID: 1, Name: "甲标签", Color: "red"},
		{ID: 2, Name: "乙标签", Color: "blue"},
	})
	model.SetSidebarTab(app.SidebarTabTags)
	model.SetCurrentTag(1)
	selections := make(chan int64, 2)
	sidebar := New(model, Callbacks{
		Icon: func(context.Context, int64) (app.Icon, error) {
			return app.Icon{}, app.ErrNotFound
		},
		SelectTag: func(tagID int64) { selections <- tagID },
	})
	state := snapshotStore(model)

	tester := ui.NewTester(func() { sidebar.View(state) }, 280, 520)
	tester.Frame()

	if err := tester.Click("全部文章"); err != nil {
		t.Fatalf("click all-posts row: %v", err)
	}
	select {
	case got := <-selections:
		if got != aggregateFeedID {
			t.Fatalf("all-posts selection = %d; want %d", got, aggregateFeedID)
		}
	case <-time.After(time.Second):
		t.Fatal("the all-posts selection was not reported")
	}
}

func TestSidebarKeyboardMovesSelection(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds: []app.Feed{
			{ID: 1, Title: "源一", URL: "https://example.com/one"},
			{ID: 2, Title: "源二", URL: "https://example.com/two"},
		},
	})
	selections := make(chan int64, 2)
	sidebar := New(model, Callbacks{
		Icon: func(context.Context, int64) (app.Icon, error) {
			return app.Icon{}, app.ErrNotFound
		},
		Select: func(feedID int64) { selections <- feedID },
	})
	model.SetCurrentFeed(1)

	state := snapshotStore(model)
	tester := ui.NewTester(func() { sidebar.View(state) }, 280, 520)
	tester.Frame()
	if err := tester.Click("源二"); err != nil {
		t.Fatalf("click second feed: %v", err)
	}
	select {
	case got := <-selections:
		if got != 2 {
			t.Fatalf("click selection = %d; want 2", got)
		}
	case <-time.After(time.Second):
		t.Fatal("the click selection was not reported")
	}
	model.SetCurrentFeed(2)
	tester.Frame()

	// With the sidebar focused by that click, the framework's Up arrow
	// chooses the previous row; Changed forwards the new id to the model.
	tester.Key(0, ui.KeyUp)
	tester.Frame()

	select {
	case got := <-selections:
		if got != 1 {
			t.Fatalf("keyboard selection = %d; want 1", got)
		}
	case <-time.After(time.Second):
		t.Fatal("the keyboard selection was not reported")
	}
}

func TestSidebarDragReordersFeeds(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds: []app.Feed{
			{ID: 1, Title: "源一", URL: "https://example.com/one"},
			{ID: 2, Title: "源二", URL: "https://example.com/two"},
			{ID: 3, Title: "源三", URL: "https://example.com/three"},
		},
	})
	type move struct {
		id int64
		to int
	}
	moves := make(chan move, 2)
	sidebar := New(model, Callbacks{
		Icon: func(context.Context, int64) (app.Icon, error) {
			return app.Icon{}, app.ErrNotFound
		},
		Move: func(draggedID int64, to int) {
			moves <- move{draggedID, to}
		},
	})
	state := snapshotStore(model)

	tester := ui.NewTester(func() { sidebar.View(state) }, 280, 520)
	tester.Frame()
	one, ok := tester.Find("源一")
	if !ok {
		t.Fatal("the first feed row is missing")
	}
	// Dropping 源一 on the bottom half of 源三 places it after 源三: index
	// 2 in the resulting list.
	afterThree, ok := tester.Find("移动到「源三」之后")
	if !ok {
		t.Fatal("the after-drop zone of the third feed is missing")
	}
	start := ui.Point{X: one.X + one.W/2, Y: one.Y + one.H/2}
	target := ui.Point{X: afterThree.X + afterThree.W/2, Y: afterThree.Y + afterThree.H/2}

	tester.PressButton(start, 0, 1)
	for k := 1; k <= 4; k++ {
		f := float32(k) / 4
		tester.MoveTo(ui.Point{X: start.X + (target.X-start.X)*f, Y: start.Y + (target.Y-start.Y)*f})
	}
	tester.ReleaseButton(target, 0)

	select {
	case got := <-moves:
		if got.id != 1 || got.to != 2 {
			t.Fatalf("move = %+v, want {1 2}", got)
		}
	case <-time.After(time.Second):
		t.Fatal("the drop did not report a move")
	}
}

func TestSidebarDisablesDragWhileFiltering(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds: []app.Feed{
			{ID: 1, Title: "源一", URL: "https://example.com/one"},
			{ID: 2, Title: "源二", URL: "https://example.com/two"},
		},
	})
	moved := make(chan struct{}, 1)
	sidebar := New(model, Callbacks{
		Icon: func(context.Context, int64) (app.Icon, error) {
			return app.Icon{}, app.ErrNotFound
		},
		Move: func(int64, int) { moved <- struct{}{} },
	})
	sidebar.search.Set("源一")
	state := snapshotStore(model)

	tester := ui.NewTester(func() { sidebar.View(state) }, 280, 520)
	tester.Frame()
	one, ok := tester.Find("源一")
	if !ok {
		t.Fatal("the filtered feed row is missing")
	}
	if _, found := tester.Find("移动到「源一」之前"); found {
		t.Error("drop zones should not render while filtering")
	}

	two, _ := tester.Find("源二")
	from := ui.Point{X: one.X + one.W/2, Y: one.Y + one.H/2}
	to := ui.Point{X: two.X + two.W/2, Y: two.Y + two.H/2}
	tester.PressButton(from, 0, 1)
	tester.MoveTo(to)
	tester.ReleaseButton(to, 0)

	select {
	case <-moved:
		t.Fatal("a move was reported while filtering")
	case <-time.After(100 * time.Millisecond):
	}
}
