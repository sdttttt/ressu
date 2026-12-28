package sidebar

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
)

// iconPNG is a w×h RGBA picture as PNG bytes.
func iconPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecodeIconCapsLongerSide(t *testing.T) {
	source, err := decodeIcon(iconPNG(t, 512, 128))
	if err != nil {
		t.Fatal(err)
	}
	if w, h := ui.ImageSize(source); w != iconMaxSide || h != 16 {
		t.Errorf("512×128 icon decoded to %gx%g, want %dx16", w, h, iconMaxSide)
	}
}

func TestDecodeIconDoesNotEnlarge(t *testing.T) {
	source, err := decodeIcon(iconPNG(t, 8, 8))
	if err != nil {
		t.Fatal(err)
	}
	if w, h := ui.ImageSize(source); w != 8 || h != 8 {
		t.Errorf("8×8 icon decoded to %gx%g, want 8x8", w, h)
	}
}

// iconTestSidebar builds a sidebar with one feed whose icon callback
// serves picture, removed sending the removal through callbacks the way
// the row menu does. The removal lands its model change through the
// window context's Post, as the real feeds.changed chain does: writing
// the model from the callback goroutine races the tester's frames.
func iconTestSidebar(t *testing.T, picture []byte, icon func(context.Context, int64) (app.Icon, error), removed chan<- int64) (*Sidebar, *ui.Tester) {
	t.Helper()
	model := app.NewStatusModel("")
	model.SetFeeds(app.StatusFeedsSnapshot{
		Feeds:  []app.Feed{{ID: 1, Title: "测试源", URL: "https://example.com/feed", IconURL: "https://example.com/i.png"}},
		Unread: 1,
	})
	var sidebar *Sidebar
	sidebar = New(model, Callbacks{
		Icon: icon,
		Remove: func(_ *mygo.Window, feedID int64) {
			if removed != nil {
				removed <- feedID
			}
			ctx := sidebar.ctx.Load()
			if ctx == nil {
				t.Error("sidebar had no window context to land the removal on")
				return
			}
			ctx.Post(func() {
				model.SetFeeds(app.StatusFeedsSnapshot{Feeds: nil, Unread: 0})
			})
		},
	})
	state := snapshotStore(model)
	tester := ui.NewTester(func() { sidebar.View(state) }, 280, 520)
	tester.Frame()
	return sidebar, tester
}

// waitSidebarIcons polls until cond, driven by tester frames that run the
// load landings, and fails once the deadline passes.
func waitSidebarIcons(t *testing.T, sidebar *Sidebar, tester *ui.Tester, cond func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		sidebar.mu.Lock()
		done := cond()
		sidebar.mu.Unlock()
		if done {
			return
		}
		tester.Frame()
		if time.Now().After(deadline) {
			t.Fatal(message)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSidebarRemoveFeedDropsCachedIcon(t *testing.T) {
	picture := iconPNG(t, 32, 32)
	removed := make(chan int64, 1)
	sidebar, tester := iconTestSidebar(t, picture, func(context.Context, int64) (app.Icon, error) {
		return app.Icon{Data: picture}, nil
	}, removed)
	waitSidebarIcons(t, sidebar, tester, func() bool { return len(sidebar.icons) > 0 }, "icon did not land")

	sidebar.removeFeed(1)
	if <-removed != 1 {
		t.Error("the removal did not reach the application")
	}
	tester.Frame()

	sidebar.mu.Lock()
	defer sidebar.mu.Unlock()
	if len(sidebar.icons) != 0 {
		t.Errorf("a removed feed kept %d cached icon(s)", len(sidebar.icons))
	}
	if len(sidebar.loadingIcons) != 0 {
		t.Errorf("a removed feed kept %d in-flight load(s)", len(sidebar.loadingIcons))
	}
}

func TestSidebarRemoveFeedMidFlightDiscardsLanding(t *testing.T) {
	picture := iconPNG(t, 32, 32)
	release := make(chan struct{})
	removed := make(chan int64, 1)
	sidebar, tester := iconTestSidebar(t, picture, func(context.Context, int64) (app.Icon, error) {
		<-release
		return app.Icon{Data: picture}, nil
	}, removed)
	waitSidebarIcons(t, sidebar, tester, func() bool { return len(sidebar.loadingIcons) > 0 }, "icon load did not start")

	// The feed is removed while its icon is loading; when the load lands
	// after the removal, the landing must find its loading flag gone and
	// discard itself.
	sidebar.removeFeed(1)
	if <-removed != 1 {
		t.Error("the removal did not reach the application")
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		time.Sleep(10 * time.Millisecond)
	}

	sidebar.mu.Lock()
	defer sidebar.mu.Unlock()
	if len(sidebar.icons) != 0 {
		t.Error("a discarded landing wrote its icon back")
	}
	if len(sidebar.loadingIcons) != 0 {
		t.Errorf("a discarded landing kept its loading flag (%d)", len(sidebar.loadingIcons))
	}
}
