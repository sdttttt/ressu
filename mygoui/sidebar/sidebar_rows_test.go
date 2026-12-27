package sidebar

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
)

func TestSidebarTagsEmptyStateShowsHintOnly(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds:  []app.Feed{{ID: 1, Title: "测试源", URL: "https://example.com/feed"}},
		Unread: 120,
	})
	model.SetSidebarTab(app.SidebarTabTags)
	sidebar := New(model, Callbacks{
		Icon: func(context.Context, int64) (app.Icon, error) {
			return app.Icon{}, app.ErrNotFound
		},
	})

	state := snapshotStore(model)
	tester := ui.NewTester(func() { sidebar.View(state) }, 280, 520)
	tester.Frame()

	// With no tag at all the pane collapses to the empty-state hint: the
	// all-posts row stays out, since there is nothing to switch back to.
	if tester.HasText("全部文章") {
		t.Error("the all-posts row rendered in the tag-less empty state")
	}
	if !tester.HasText("还没有标签") {
		t.Fatal("the empty-state hint is missing")
	}
	if !tester.HasText("选中文章文字或点击上方的 + 创建一个标签。") {
		t.Fatal("the empty-state guidance line is missing")
	}
}

func TestSidebarTagFilterEmptyStateKeepsAllPostsRow(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds: []app.Feed{{ID: 1, Title: "测试源", URL: "https://example.com/feed"}},
	})
	model.SetTags([]app.Tag{
		{ID: 1, Name: "甲标签", Color: "red"},
		{ID: 2, Name: "乙标签", Color: "blue"},
	})
	model.SetSidebarTab(app.SidebarTabTags)
	sidebar := New(model, Callbacks{
		Icon: func(context.Context, int64) (app.Icon, error) {
			return app.Icon{}, app.ErrNotFound
		},
	})
	sidebar.search.Set("不匹配的词")
	state := snapshotStore(model)

	tester := ui.NewTester(func() { sidebar.View(state) }, 280, 520)
	tester.Frame()

	// A filter that hides every tag keeps the all-posts row, beside a
	// hint that the filter matched nothing.
	if !tester.HasText("全部文章") {
		t.Fatal("the all-posts row is missing in the filtered empty state")
	}
	if !tester.HasText("没有匹配的标签") {
		t.Error("the filtered-empty hint is missing")
	}
	for _, tag := range []string{"甲标签", "乙标签"} {
		if tester.HasText(tag) {
			t.Errorf("the filtered tag row %q still renders", tag)
		}
	}
}

func TestSidebarFeedsPaneShowsEveryRow(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds: []app.Feed{
			{ID: 1, Title: "测试源", URL: "https://example.com/feed"},
			{ID: 2, Title: "另一源", URL: "https://example.org/feed"},
		},
	})
	model.SetSidebarTab(app.SidebarTabFeeds)
	model.SetCurrentFeed(1)
	sidebar := New(model, Callbacks{
		Icon: func(context.Context, int64) (app.Icon, error) {
			return app.Icon{}, app.ErrNotFound
		},
	})

	state := snapshotStore(model)
	tester := ui.NewTester(func() { sidebar.View(state) }, 280, 520)
	tester.Frame()

	// The feeds pane lists every subscription and no all-posts row; the
	// framework sidebar marks the chosen row among them.
	if !tester.HasText("测试源") {
		t.Fatal("the chosen feed row is missing")
	}
	if !tester.HasText("另一源") {
		t.Error("the second feed row is missing")
	}
	if tester.HasText("全部文章") {
		t.Error("the feeds pane shows the tag pane's all-posts row")
	}
}
