// Package mygoui draws the parts of the reader that MyGO renders directly.
package mygoui

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	guitheme "github.com/sdttttt/ressu/mygoui/theme"
)

// StatusBar draws the reader's bottom status bar with MyGO native UI.
type StatusBar struct {
	onAbout func()
}

// NewStatusBar draws the state the window reads from the snapshot store
// (see bridge.go). Clicking the version opens the About window through
// onAbout, when it is not nil.
func NewStatusBar(onAbout func()) *StatusBar {
	return &StatusBar{onAbout: onAbout}
}

// feedRefresh is the current feed's refresh state as the bar shows it: a
// failure beside the fetched-at time. Selecting it as a plain value
// instead of the snapshot's *store.Feed pointer keeps a republished feed
// list from waking these bindings unless the shown state itself moved.
type feedRefresh struct {
	lastError string
	fetchedAt time.Time // zero when the feed has never fetched
}

// taskDisplay is the running task as the bar shows it. The zero struct
// means no task runs and the bar keeps its steady layout.
type taskDisplay struct {
	running  bool
	label    string
	progress float64
	count    string // the done/total text, empty for an indeterminate task
}

// taskDisplayOf maps a snapshot task onto what the bar binds. A task
// without a total maps to a negative progress, which asks the bar for its
// animated indeterminate mode.
func taskDisplayOf(task *app.Task) taskDisplay {
	if task == nil {
		return taskDisplay{}
	}
	d := taskDisplay{running: true, label: task.Label}
	if task.Total > 0 {
		d.progress = float64(task.Done) / float64(task.Total)
		d.count = fmt.Sprintf("%d/%d", task.Done, task.Total)
	} else {
		d.progress = -1
	}
	return d
}

// View binds the status bar to the snapshot store. Every displayed value
// is a Select over the store, so a republished snapshot wakes only the
// bindings whose slice of it moved; bridge.go is the publishing side.
func (b *StatusBar) View(st *ui.Store[app.Snapshot]) {
	c := ui.Current()
	appearance := st.Select(func(s *app.Snapshot) guitheme.Appearance {
		return guitheme.Appearance{Theme: s.Theme, FontSize: s.FontSize, FontFamily: s.UIFontFamily}
	})
	theme := func() *ui.Theme { return guitheme.New(appearance.Get()) }
	fontScale := func() float32 { return guitheme.FontScale(appearance.Get().FontSize) }
	height := func() float32 { return guitheme.StatusBarContentHeight * fontScale() }
	feedCount := st.Select(func(s *app.Snapshot) int { return s.FeedCount })
	unread := st.Select(func(s *app.Snapshot) int { return s.Unread })
	task := st.Select(func(s *app.Snapshot) taskDisplay { return taskDisplayOf(s.Task) })
	refresh := st.Select(func(s *app.Snapshot) feedRefresh {
		f := s.CurrentFeed
		if f == nil {
			return feedRefresh{}
		}
		r := feedRefresh{lastError: f.LastError}
		if f.LastFetchedAt != nil {
			r.fetchedAt = *f.LastFetchedAt
		}
		return r
	})
	version := st.Select(func(s *app.Snapshot) string { return s.Version })

	// nowAt is the bar's clock for the relative fetched-at text: the 0.11
	// bar asked for a repaint at the next whole minute, so here the clock
	// steps forward at every whole minute (scheduleRelativeTick keeps the
	// chain going) and the text binding below re-derives itself. The timer
	// stops when this mount of the bar goes away.
	nowAt := ui.NewSignal(c.Now())
	var stopRelativeTick func()
	scheduleRelativeTick(c, nowAt, &stopRelativeTick)
	ui.OnCleanup(func() {
		if stopRelativeTick != nil {
			stopRelativeTick()
		}
	})

	ui.Column().Style(s.NoShrink(true)).Children(func() {
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(func() s.Color { return theme().Border }))
		ui.Themed(theme).Style(s.Height(height), s.NoShrink(true)).Children(func() {
			// progressWidth keeps the task's progress bar compact enough
			// for a row that also shows its label and done/total count.
			progressWidth := func() float32 { return 96 * fontScale() }
			spacing := func() float32 { return 12 * fontScale() }
			gap := func() float32 { return 8 * fontScale() }
			ui.Row().Style(s.Height(height), s.PaddingX(spacing), s.PaddingY(0), s.Gap(gap), s.Align(s.Center)).
				Role(ui.RoleStatus).Label("应用状态").Children(func() {
				ui.Textf("%d 订阅源", feedCount).
					Style(s.TextColor(func() s.Color { return theme().TextMuted }), s.FontFeatures("tnum"))
				divider(theme, fontScale)
				ui.Badge(func() string { return fmt.Sprintf("%d 未读", unread.Get()) }).
					Style(s.Background(func() s.Color { return theme().Surface }), s.TextColor(func() s.Color { return theme().Text }))

				ui.Show(func() bool { return task.Get().running }, func() {
					divider(theme, fontScale)
					ui.Text(func() string { return task.Get().label }).
						Style(s.TextColor(func() s.Color { return theme().TextMuted }), s.MinWidth(0), s.SingleLine(true))
					// A negative value asks the bar for its animated
					// indeterminate mode when the task has no total.
					ui.ProgressBar(func() float64 { return task.Get().progress }).
						Label(func() string { return task.Get().label }).
						Style(s.Width(progressWidth), s.NoShrink(true))
					ui.Show(func() bool { return task.Get().count != "" }, func() {
						ui.Text(func() string { return task.Get().count }).
							Style(s.TextColor(func() s.Color { return theme().TextMuted }), s.FontFeatures("tnum"), s.MinWidth(0), s.SingleLine(true))
					})
				})

				ui.Row().Style(s.Grow(1))

				ui.Show(func() bool { return refresh.Get().lastError != "" }, func() {
					ui.Text(func() string { return "刷新失败:" + refresh.Get().lastError }).
						Style(s.TextColor(func() s.Color { return theme().Danger }), s.MinWidth(0), s.SingleLine(true)).
						Tooltip(func() string { return refresh.Get().lastError })
				})
				ui.Show(func() bool { return !refresh.Get().fetchedAt.IsZero() }, func() {
					ui.Show(func() bool { return refresh.Get().lastError != "" }, func() {
						divider(theme, fontScale)
					})
					ui.Text(func() string {
						return "上次刷新 " + relativeTime(nowAt.Get(), refresh.Get().fetchedAt)
					}).Style(s.TextColor(func() s.Color { return theme().TextMuted }), s.FontFeatures("tnum"), s.SingleLine(true))
				})

				ui.Show(func() bool { return version.Get() != "" }, func() {
					ui.Show(func() bool {
						r := refresh.Get()
						return r.lastError != "" || !r.fetchedAt.IsZero()
					}, func() {
						divider(theme, fontScale)
					})
					ver := ui.Textf("v%s", version).
						Style(s.TextColor(func() s.Color { return theme().TextMuted }), s.FontFeatures("tnum"))
					if b.onAbout != nil {
						ver.Style(s.Cursor(s.CursorPointer)).
							Tooltip("关于 Ressu").Focusable().OnClick(b.onAbout)
					}
				})
			})
		})
	})
}

// scheduleRelativeTick steps the bar's clock forward at every whole
// minute, which re-runs the binding that derives the relative fetched-at
// text even while no event republishes the snapshot. The 0.11 bar asked
// for a repaint at the same cadence. The cancel of the timer currently
// scheduled lands in cancelSlot, so the caller can stop the chain when
// the bar's mount goes away.
func scheduleRelativeTick(c *ui.Context, nowAt *ui.Signal[time.Time], cancelSlot *func()) {
	now := c.Now()
	next := now.Truncate(time.Minute).Add(time.Minute)
	// The 10ms spare keeps the tick just past the boundary the truncation
	// rounds to, as the 0.11 scheduling did.
	*cancelSlot = c.After(next.Sub(now)+10*time.Millisecond, func() {
		nowAt.Set(c.Now())
		scheduleRelativeTick(c, nowAt, cancelSlot)
	})
}

func divider(theme func() *ui.Theme, fontScale func() float32) {
	ui.Box().Style(s.Width(1), s.Height(func() float32 { return 14 * fontScale() }), s.NoShrink(true),
		s.Background(func() s.Color { return theme().Border })).
		Role(ui.RoleSeparator).Label("分隔线")
}

func relativeTime(now, fetched time.Time) string {
	minutes := int(now.Sub(fetched).Minutes())
	if minutes < 1 {
		return "刚刚"
	}
	if minutes < 60 {
		return fmt.Sprintf("%d 分钟前", minutes)
	}

	hours := minutes / 60
	if hours < 24 {
		return fmt.Sprintf("%d 小时前", hours)
	}
	return fmt.Sprintf("%d 天前", hours/24)
}
