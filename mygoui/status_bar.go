// Package mygoui draws the parts of the reader that MyGO renders directly.
package mygoui

import (
	"fmt"
	"time"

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
func (b *StatusBar) View(c *ui.Context) {
	snapshot := b.model.Snapshot()
	theme := guitheme.New(c, guitheme.Appearance{Theme: snapshot.Theme, FontSize: snapshot.FontSize, FontFamily: snapshot.UIFontFamily})
	fontScale := guitheme.FontScale(snapshot.FontSize)
	height := guitheme.StatusBarContentHeight * fontScale
	// progressWidth keeps the task's progress bar compact enough for a
	// row that also shows its label and done/total count.
	progressWidth := 96 * fontScale
	spacing := 12 * fontScale
	gap := 8 * fontScale

	ui.Column(c).Shrink(0).Children(func() {
		ui.Box(c).Height(1).Shrink(0).Background(theme.Border)
		ui.Themed(c, theme).Height(height).Shrink(0).Children(func() {
			ui.Row(c).Height(height).Padding(0, spacing).Gap(gap).AlignItems(ui.Center).
				Role(ui.RoleStatus).Label("应用状态").Children(func() {
				ui.Textf(c, "%d 订阅源", snapshot.FeedCount).
					TextColor(theme.TextMuted).FontFeatures("tnum")
				divider(c, theme, fontScale)
				ui.Badge(c, fmt.Sprintf("%d 未读", snapshot.Unread)).
					Background(theme.Surface).TextColor(theme.Text)

				if snapshot.Task != nil {
					divider(c, theme, fontScale)
					ui.Textf(c, "%s", snapshot.Task.Label).
						TextColor(theme.TextMuted).MinWidth(0).SingleLine()
					// A negative value asks the bar for its animated
					// indeterminate mode when the task has no total.
					ui.Progress(c, taskProgressValue(snapshot.Task)).
						Label(snapshot.Task.Label).Width(progressWidth).Shrink(0)
					if snapshot.Task.Total > 0 {
						ui.Textf(c, "%d/%d", snapshot.Task.Done, snapshot.Task.Total).
							TextColor(theme.TextMuted).FontFeatures("tnum").
							MinWidth(0).SingleLine()
					}
				}

				ui.Row(c).Grow(1)

				feed := snapshot.CurrentFeed
				if feed != nil && feed.LastError != "" {
					ui.Textf(c, "刷新失败:%s", feed.LastError).TextColor(theme.Danger).
						Tooltip(feed.LastError).MinWidth(0).SingleLine()
				}
				if feed != nil && feed.LastFetchedAt != nil {
					if feed.LastError != "" {
						divider(c, theme, fontScale)
					}
					fetched := *feed.LastFetchedAt
					ui.Textf(c, "上次刷新 %s", relativeTime(snapshot.RelativeStart, fetched)).
						TextColor(theme.TextMuted).FontFeatures("tnum").SingleLine()
					scheduleRelativeRefresh(c, snapshot.RelativeStart)
				}
				if snapshot.Version != "" {
					if feed != nil && (feed.LastError != "" || feed.LastFetchedAt != nil) {
						divider(c, theme, fontScale)
					}
					version := ui.Textf(c, "v%s", snapshot.Version).
						TextColor(theme.TextMuted).FontFeatures("tnum")
					if b.onAbout != nil {
						version.Cursor(ui.CursorPointer).Tooltip("关于 Ressu").
							Focusable().OnClick(b.onAbout)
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

func divider(c *ui.Context, theme *ui.Theme, fontScale float32) {
	ui.Box(c).Width(1).Height(14 * fontScale).Shrink(0).Background(theme.Border).
		Role(ui.RoleSeparator).Label("分隔线")
}

func scheduleRelativeRefresh(c *ui.Context, now time.Time) {
	next := now.Truncate(time.Minute).Add(time.Minute)
	c.After(next.Sub(now) + 10*time.Millisecond)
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
