package mygoui

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	appdialog "github.com/sdttttt/ressu/mygoui/dialog"
	appsidebar "github.com/sdttttt/ressu/mygoui/sidebar"
	guitheme "github.com/sdttttt/ressu/mygoui/theme"
)

func TestAppViewRendersNativeHelpAndFeedShortcuts(t *testing.T) {
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds: []app.Feed{
			{ID: 1, Title: "第一个", URL: "https://example.com/one"},
			{ID: 2, Title: "第二个", URL: "https://example.com/two"},
		},
	})
	selections := make(chan int64, 2)
	sidebar := appsidebar.New(model, appsidebar.Callbacks{
		Icon: func(context.Context, int64) (app.Icon, error) {
			return app.Icon{}, app.ErrNotFound
		},
		Select: func(feedID int64) {
			selections <- feedID
		},
	})
	help := appdialog.NewHelp(func() guitheme.Appearance {
		return guitheme.Appearance{Theme: "system", FontSize: "small"}
	})
	view := NewAppView(model, func() {}, nil, nil, help, sidebar, nil, nil, nil)
	model.SetCurrentFeed(2)

	tester := ui.NewTester(view.View, 900, 600)
	tester.Frame()
	tester.Key(ui.Shift, ui.KeySlash)
	tester.Frame()
	if !tester.HasText("快捷键") || !tester.HasText("上一个订阅源") {
		t.Fatal("help shortcut did not show the native help modal")
	}

	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	tester.Key(0, ui.KeyL)
	select {
	case feedID := <-selections:
		if feedID != 2 {
			t.Fatalf("next feed selection = %d; want 2", feedID)
		}
	case <-time.After(time.Second):
		t.Fatal("next feed selection was not reported")
	}
}

// TestAppViewShowsHelpForRebuiltQuestionMark covers the Shift+/ key an input
// method rebuilds outside text fields: the character is stripped, so the
// event carries no logical key and only the physical slash key. The window
// shortcut on that shape opens the help modal wherever the focus is.
func TestAppViewShowsHelpForRebuiltQuestionMark(t *testing.T) {
	help := appdialog.NewHelp(func() guitheme.Appearance {
		return guitheme.Appearance{Theme: "system", FontSize: "small"}
	})
	view := NewAppView(app.NewStatusModel(""), func() {}, nil, nil, help, nil, nil, nil, nil)
	tester := ui.NewTester(view.View, 900, 600)
	tester.Frame()
	tester.KeyAt(ui.Shift, ui.KeySlash)
	tester.Frame()
	if !tester.HasText("快捷键") || !tester.HasText("上一个订阅源") {
		t.Fatal("rebuilt ? key did not show the help modal")
	}
}
