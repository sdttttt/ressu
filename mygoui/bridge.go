package mygoui

import "github.com/egoist/mygo/ui"

// The state bridge carries the status model into the retained UI. Since mygo
// 1.0 each view function runs once, so surfaces can no longer poll
// model.Snapshot() per frame; instead the model's change callback funnels
// through AppView.StatusChanged into a single ui.Store of the snapshot, and
// views read that store. AppView owns the store and the two splitter
// signals for the window's lifetime; the window context is captured when
// the view first runs and the snapshot is re-published through Context.Post,
// the sanctioned cross-goroutine hop. Post drops its payload once the window
// is destroyed (the platform guard clears the native window first), so the
// hub may keep calling StatusChanged after close without a liveness check.
//
// How later batches consume the bridge (S2b status bar, S2c sidebar, S2d
// post list, ...): take *ui.Store[app.Snapshot] as a View parameter (AppView
// passes a.state), derive one Select per displayed value, and hand the memo
// to the property. Textf and friends accept memos directly; style attributes
// take them via s.Dynamic:
//
//	func (b *StatusBar) View(st *ui.Store[app.Snapshot]) {
//		unread := st.Select(func(s *app.Snapshot) int { return s.Unread })
//		ui.Textf("%d 未读", unread).Style(...)
//		task := st.Select(func(s *app.Snapshot) *app.Task { return s.Task })
//		ui.Show(func() bool { return task.Get() != nil }, ...)
//	}
//
// Read a snapshot once only for values that cannot change after the view is
// made; anything the model mirrors later must go through Select. Never write
// signals or the store in a view body — writes belong in handlers, Watch
// applies, and Post-ed functions (SyncSnapshot is the pattern).

// bindSplitter mirrors splitter drags into a surface: when mygo writes the
// signal during a drag, apply records the new percent on the surface's
// mirrored field and schedules the debounced preference save. Writes the
// status model itself performs (SetLayout, SetListPercent) arrive through
// SyncSnapshot, which copies the mirrored field first, so this apply then
// sees the values already equal and skips: the two directions cannot loop.
// Runs on the UI thread (Watch applies run with the window's context), which
// keeps the mirrored field's writes off the hub's goroutines.
func bindSplitter(sig *ui.Signal[float32], mirrored *float32, save func()) {
	ui.Watch(func() float32 { return sig.Get() }, func(v, _ float32) {
		if v == *mirrored {
			return
		}
		*mirrored = v
		save()
	})
}

// StatusChanged is the endpoint of the status model's change callback: the
// hub publishes inside its own goroutine chain, so this only posts the work
// onto the window. Before the view's first run nothing reads the store yet,
// and View's opening Post re-publishes a full snapshot, so interim changes
// dropped here are invisible. After the window closes Post drops silently.
func (a *AppView) StatusChanged() {
	if c := a.ctx.Load(); c != nil {
		c.Post(a.SyncSnapshot)
	}
}

// SyncSnapshot publishes the model's current snapshot onto the bridge. Runs
// on the UI thread (every caller arrives through Context.Post): signal and
// store writes are safe here, and the layout copies into the surfaces run on
// the same thread as bindSplitter's writes, so the mirrored percent fields
// have a single writing goroutine again.
func (a *AppView) SyncSnapshot() {
	snapshot := a.model.Snapshot()
	if a.sidebar != nil {
		a.sidebar.SyncLayout()
	}
	if a.postList != nil {
		a.postList.SyncLayout()
	}
	// Signals compare by ==, so mirrors of unchanged values wake nothing;
	// watch out for SyncLayout above: it copies the mirrored fields before
	// the signals set them, which keeps bindSplitter from re-persisting a
	// model-driven change as if the user had dragged it.
	a.sidebarPct.Set(snapshot.SidebarPercent)
	a.listPct.Set(snapshot.ListPercent)
	a.state.Set(snapshot)
}
