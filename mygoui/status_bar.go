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
	model   *app.Model
	onAbout func()
}

// NewStatusBar draws the state kept by model.
func NewStatusBar(model *app.Model, onAbout func()) *StatusBar {
	return &StatusBar{model: model, onAbout: onAbout}
}

// View builds one frame of the status bar.
func (b *StatusBar) View() {
	snapshot := b.model.Snapshot()
	theme := guitheme.New(guitheme.Appearance{Theme: snapshot.Theme, FontSize: snapshot.FontSize, FontFamily: snapshot.UIFontFamily})
	fontScale := guitheme.FontScale(snapshot.FontSize)
	height := guitheme.StatusBarContentHeight * fontScale
	// progressWidth keeps the task's progress bar compact enough for a
	// row that also shows its label and done/total count.
	progressWidth := 96 * fontScale
	spacing := 12 * fontScale
	gap := 8 * fontScale

	ui.Column().Style(s.NoShrink(true)).Children(func() {
		// TODO(mygo 1.0): .Background(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(theme.Border))
		// TODO(mygo 1.0): .Height(height) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Themed(theme).Style(s.Height(height), s.NoShrink(true)).Children(func() {
			// TODO(mygo 1.0): .Height(height) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Padding(spacing) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Gap(gap) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Height(height), s.Padding(0, spacing), s.Gap(gap), s.Align(s.Center)).
				Role(ui.RoleStatus).Label("应用状态").Children(func() {
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%d 订阅源", snapshot.FeedCount).
					Style(s.TextColor(theme.TextMuted), s.FontFeatures("tnum"))
				divider(theme, fontScale)
				// TODO(mygo 1.0): .Background(theme.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(theme.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Badge(fmt.Sprintf("%d 未读", snapshot.Unread)).
					Style(s.Background(theme.Surface), s.TextColor(theme.Text))

				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if snapshot.Task != nil {
					divider(theme, fontScale)
					// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("%s", snapshot.Task.Label).
						Style(s.TextColor(theme.TextMuted), s.MinWidth(0), s.SingleLine(true))
					// A negative value asks the bar for its animated
					// indeterminate mode when the task has no total.
					// TODO(mygo 1.0): .Width(progressWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.ProgressBar(taskProgressValue(snapshot.Task)).
						Label(snapshot.Task.Label).Style(s.Width(progressWidth), s.NoShrink(true))
					if snapshot.Task.Total > 0 {
						// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Textf("%d/%d", snapshot.Task.Done, snapshot.Task.Total).
							Style(s.TextColor(theme.TextMuted), s.FontFeatures("tnum"), s.MinWidth(0), s.SingleLine(true))
					}
				}

				ui.Row().Style(s.Grow(1))

				feed := snapshot.CurrentFeed
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if feed != nil && feed.LastError != "" {
					// TODO(mygo 1.0): .TextColor(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("刷新失败:%s", feed.LastError).Style(s.TextColor(theme.Danger), s.MinWidth(0), s.SingleLine(true)).Tooltip(feed.LastError)
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if feed != nil && feed.LastFetchedAt != nil {
					if feed.LastError != "" {
						divider(theme, fontScale)
					}
					fetched := *feed.LastFetchedAt
					// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("上次刷新 %s", relativeTime(snapshot.RelativeStart, fetched)).
						Style(s.TextColor(theme.TextMuted), s.FontFeatures("tnum"), s.SingleLine(true))
					scheduleRelativeRefresh(snapshot.RelativeStart)
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if snapshot.Version != "" {
					if feed != nil && (feed.LastError != "" || feed.LastFetchedAt != nil) {
						divider(theme, fontScale)
					}
					// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					version := ui.Textf("v%s", snapshot.Version).
						Style(s.TextColor(theme.TextMuted), s.FontFeatures("tnum"))
					if b.onAbout != nil {
						version.Style(s.Cursor(s.CursorPointer)).
							Tooltip("关于 Ressu").Focusable().OnClick(b.onAbout)
					}
				}
			})
		})
	})
}

// taskProgressValue maps a task onto the progress bar's value: the
// done/total ratio when the total is known, and a negative value (the
// bar's indeterminate mode) when it is not.
func taskProgressValue(task *app.Task) float64 {
	if task.Total <= 0 {
		return -1
	}
	return float64(task.Done) / float64(task.Total)
}

func divider(theme *ui.Theme, fontScale float32) {
	// TODO(mygo 1.0): .Background(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(s.Width(1), s.Height(14*fontScale), s.NoShrink(true), s.Background(theme.Border)).
		Role(ui.RoleSeparator).Label("分隔线")
}

func scheduleRelativeRefresh(now time.Time) {
	c := ui.Current()
	next := now.Truncate(time.Minute).Add(time.Minute)
	// TODO(mygo1.0 S2): the old frame request redrew the relative time; the
	// view runs once in 1.0, so the fetched-at text must become a signal for
	// this timer to change anything visible.
	c.After(next.Sub(now)+10*time.Millisecond, func() {})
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
