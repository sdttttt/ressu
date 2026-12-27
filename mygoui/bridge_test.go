package mygoui

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	appsidebar "github.com/sdttttt/ressu/mygoui/sidebar"
)

// TestStatusBridgeMirrorsModelIntoViews covers the model → StatusChanged →
// Post → SyncSnapshot leg of the bridge with the same wiring openWindow
// installs: a model change must reach the snapshot store, mirror the layout
// into the splitter signal, and switch the docked/overlay split.
func TestStatusBridgeMirrorsModelIntoViews(t *testing.T) {
	model := app.NewStatusModel("")
	sidebar := appsidebar.New(model, appsidebar.Callbacks{})
	view := NewAppView(model, func() {}, nil, nil, nil, sidebar, nil, nil, nil)
	model.SetChanged(view.StatusChanged)

	tester := ui.NewTester(view.View, 900, 600)
	tester.Frame()
	if !tester.HasText("还没有订阅源") {
		t.Fatal("docked sidebar not mounted on first frame")
	}

	model.SetLayout(true, 42)
	tester.Frame()
	if tester.HasText("还没有订阅源") {
		t.Fatal("model collapse did not switch the layout to the overlay")
	}
	if got := view.sidebarPct.Peek(); got != 42 {
		t.Fatalf("sidebar percent mirror = %v; want 42", got)
	}
	if got := *sidebar.SplitPercent(); got != 42 {
		t.Fatalf("mirrored pane percent = %v; want 42", got)
	}

	model.SetLayout(false, 42)
	tester.Frame()
	if !tester.HasText("还没有订阅源") {
		t.Fatal("model restore did not remount the docked sidebar")
	}
}

// TestSplitterSignalWritesBackAndPersists covers the drag leg of the bridge:
// mygo writes the splitter signal during a drag, the watch mirrors the value
// onto the surface, and the debounced preference save fires once. Setting
// the same value again (a model mirror of an unchanged percent) must wake
// nothing and re-persist nothing.
func TestSplitterSignalWritesBackAndPersists(t *testing.T) {
	model := app.NewStatusModel("")
	// SavePanePercent's debounce fires on a timer goroutine, so the capture
	// needs the same synchronization the production callback gets from
	// app.App's locked settings layer.
	var mu sync.Mutex
	var saved float32 = -1
	read := func() float32 { mu.Lock(); defer mu.Unlock(); return saved }
	sidebar := appsidebar.New(model, appsidebar.Callbacks{
		SetPanePercent: func(percent float32) { mu.Lock(); saved = percent; mu.Unlock() },
	})
	view := NewAppView(model, func() {}, nil, nil, nil, sidebar, nil, nil, nil)

	tester := ui.NewTester(view.View, 900, 600)
	tester.Frame()

	view.sidebarPct.Set(45)
	tester.Frame()
	if got := *sidebar.SplitPercent(); got != 45 {
		t.Fatalf("mirrored pane percent = %v; want 45", got)
	}
	if !waitFor(t, 2*time.Second, func() bool { return read() == 45 }) {
		t.Fatalf("preference save = %v; want 45", read())
	}

	mu.Lock()
	saved = -1
	mu.Unlock()
	view.sidebarPct.Set(45)
	tester.Frame()
	time.Sleep(700 * time.Millisecond)
	if got := read(); got != -1 {
		t.Fatalf("equal value re-saved the preference: %v", got)
	}
}

// TestPageSignalRemountsReaderPane covers the page leg of the bridge: the
// lifecycle drops and recreates the reader page on minimize, and since the
// view runs once, only the Dynamic in drawReaderPane can follow the page
// signal. Each write must remake that subtree (RemakeRead), not just the
// first mount.
func TestPageSignalRemountsReaderPane(t *testing.T) {
	model := app.NewStatusModel("")
	view := NewAppView(model, func() {}, nil, nil, nil, nil, nil, nil, nil)

	tester := ui.NewTester(view.View, 900, 600)
	tester.Frame()

	// A real *mygo.WebView has no native side in a Tester (SurfaceWebView
	// dereferences its window), so the resume leg injects the official test
	// double straight into the page signal; SetPage(nil) still covers the
	// suspend leg exactly as the lifecycle drops it.
	view.page.Set(&ui.TestWebView{})
	tester.Frame()
	if !remade(t, tester, "app_view.go", ui.RemakeRead) {
		t.Fatal("SetPage did not remake the reader pane subtree")
	}

	view.SetPage(nil)
	tester.Frame()
	if n := remakesAt(t, tester, "app_view.go"); n < 2 {
		t.Fatalf("page drop remakes = %d; want the pane remade again", n)
	}
}

// remakesAt counts remakes of Dynamic calls made in file after the first
// frame, which is where drawReaderPane's Dynamic lives.
func remakesAt(t *testing.T, tester *ui.Tester, file string) int {
	t.Helper()
	n := 0
	for _, r := range tester.Remakes() {
		if strings.Contains(r.At, file) && r.Cause == ui.RemakeRead {
			n++
		}
	}
	return n
}

func remade(t *testing.T, tester *ui.Tester, file string, cause ui.RemakeCause) bool {
	t.Helper()
	for _, r := range tester.Remakes() {
		if strings.Contains(r.At, file) && r.Cause == cause {
			return true
		}
	}
	return false
}

// waitFor polls cond until it holds or the timeout passes.
func waitFor(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return cond()
}
