package sidebar

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
)

// assertRowOnPill checks that a row's content sits centered on the
// selection pill behind it: the pill and the row must share the same
// vertical center, or the highlight reads as a plate towering over the
// text instead of a row highlight.
func assertRowOnPill(t *testing.T, tester *ui.Tester, pillLabel, rowText string) {
	t.Helper()
	pill, ok := tester.Find(pillLabel)
	if !ok {
		t.Fatalf("the %q pill is missing", pillLabel)
	}
	row, ok := tester.Find(rowText)
	if !ok {
		t.Fatalf("the %q row is missing", rowText)
	}
	pillCenter := pill.Y + pill.H/2
	rowCenter := row.Y + row.H/2
	if diff := pillCenter - rowCenter; diff < -0.5 || diff > 0.5 {
		t.Errorf("the %q row is not centered on the %q pill: centers %v vs %v",
			rowText, pillLabel, rowCenter, pillCenter)
	}
}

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

	tester := ui.NewTester(sidebar.View, 280, 520)
	tester.Frame()

	// With no tag at all the pane collapses to the empty-state hint: the
	// all-posts row and the selection pill stay out, since there is
	// nothing to switch back to or highlight.
	if _, ok := tester.Find("选中标签"); ok {
		t.Error("the selection pill rendered in the tag-less empty state")
	}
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

func TestSidebarTagFilterEmptyStateKeepsRowOnPill(t *testing.T) {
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
	sidebar.search = "不匹配的词"

	tester := ui.NewTester(sidebar.View, 280, 520)
	tester.Frame()

	// A filter that hides every tag leaves the all-posts row and a hint
	// in one column; the row must still hold its fixed height.
	assertRowOnPill(t, tester, "选中标签", "全部文章")
	if !tester.HasText("没有匹配的标签") {
		t.Error("the filtered-empty hint is missing")
	}
}

func TestSidebarFeedPillSitsOnSelectedRow(t *testing.T) {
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

	tester := ui.NewTester(sidebar.View, 280, 520)
	tester.Frame()

	// The feeds tab has no all-posts row and its empty state draws no
	// pill at all; the one selection it shows must sit on its row.
	assertRowOnPill(t, tester, "选中订阅源", "测试源")
}

func TestTagSelectionPillSlidesBetweenTags(t *testing.T) {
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

	tester := ui.NewTester(sidebar.View, 280, 520)
	tester.Frame()

	// The all-posts view is selected first, so the pill starts on its
	// row, one pitch above the first tag.
	pillStart, ok := tester.Find("选中标签")
	if !ok {
		t.Fatal("the selection pill is missing")
	}
	if _, ok := tester.Find("全部文章"); !ok {
		t.Fatal("the all-posts row is missing")
	}

	// Selecting the first tag freezes the pill until time advances.
	model.SetCurrentTag(1)
	tester.Frame()
	pillMid, _ := tester.Find("选中标签")
	if pillMid.Y != pillStart.Y {
		t.Errorf("the pill jumped without time advancing: %v -> %v", pillStart.Y, pillMid.Y)
	}

	tester.Advance(2 * time.Second)
	tester.Frame()
	assertRowOnPill(t, tester, "选中标签", "甲标签")
	pillEnd, _ := tester.Find("选中标签")
	if moved := pillEnd.Y - pillStart.Y; moved < feedRowHeight+feedRowGap-0.01 {
		t.Errorf("the pill slid short of one row pitch: %v", moved)
	}

	model.SetCurrentTag(2)
	tester.Frame()
	tester.Advance(2 * time.Second)
	tester.Frame()
	assertRowOnPill(t, tester, "选中标签", "乙标签")
}
