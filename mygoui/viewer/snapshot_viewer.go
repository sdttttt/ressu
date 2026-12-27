package viewer

import (
	"errors"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	guitheme "github.com/sdttttt/ressu/mygoui/theme"
	appwindow "github.com/sdttttt/ressu/mygoui/window"
)

const (
	// snapshotViewerWidth is the initial content width of the preview window.
	snapshotViewerWidth = 960

	// snapshotViewerHeight is the initial content height of the preview window.
	snapshotViewerHeight = 640

	// snapshotTitleRunes keeps article-controlled titles from filling the
	// snapshot toolbar and window title.
	snapshotTitleRunes = 80
)

// SnapshotCallbacks handles actions for a generated article snapshot.
type SnapshotCallbacks struct {
	Save   func(parent *mygo.Window, data []byte, title string) (string, error)
	Copy   func(data []byte) error
	Notify func(level, message string)
}

// snapshotViewerContent draws a stitched snapshot and its native actions.
type snapshotViewerContent struct {
	image     imageViewerContent
	title     string
	callbacks SnapshotCallbacks
	parent    *mygo.Window
	window    *mygo.Window
	busy      bool
}

// OpenSnapshot opens a native window showing a generated snapshot.
func OpenSnapshot(
	parent *mygo.Window,
	data []byte,
	title string,
	callbacks SnapshotCallbacks,
) error {
	content, err := newSnapshotViewerContent(data, title, parent, callbacks)
	if err != nil {
		return err
	}

	window := appwindow.New(parent, mygo.WindowOptions{
		Title:           content.title,
		Width:           snapshotViewerWidth,
		Height:          snapshotViewerHeight,
		UseContentSize:  true,
		MinWidth:        640,
		MinHeight:       480,
		Parent:          parent,
		StateKey:        "snapshot-viewer",
		BackgroundColor: "#ffffff",
		Content:         ui.View(func() { content.draw() }),
	})
	content.window = window
	return nil
}

// newSnapshotViewerContent validates and decodes a stitched PNG.
func newSnapshotViewerContent(
	data []byte,
	title string,
	parent *mygo.Window,
	callbacks SnapshotCallbacks,
) (*snapshotViewerContent, error) {
	image, err := newImageViewerContent(data, "")
	if err != nil {
		return nil, err
	}
	if image.image == nil {
		return nil, errors.New("the snapshot is not a native image")
	}
	return &snapshotViewerContent{
		image:     image,
		title:     snapshotTitle(title),
		callbacks: callbacks,
		parent:    parent,
	}, nil
}

// draw renders the preview toolbar and scrollable snapshot image.
func (v *snapshotViewerContent) draw() {
	theme := guitheme.New(guitheme.Appearance{Theme: app.ThemeLight, FontSize: app.FontSizeMedium})
	ui.Themed(theme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// TODO(mygo 1.0): .Background(theme.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Background)).Children(func() {
			// TODO(mygo 1.0): .Padding(theme.Space(3)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Gap(theme.Space(3)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Gap(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.NoShrink(true), s.Padding(theme.Space(3), theme.Space(4)), s.Gap(theme.Space(3)), s.Align(s.Center)).
				Children(func() {
					// TODO(mygo 1.0): .TextColor(theme.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(v.title).
						Style(s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.Ellipsis("…"), s.FontWeight(600), s.TextColor(theme.Text))
					v.drawSave()
					v.drawCopy()
				})
			// TODO(mygo 1.0): .Background(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.NoShrink(true), s.Width(s.Fill), s.Height(1), s.Background(theme.Border))
			// TODO(mygo 1.0): .Padding(theme.Space(4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(theme.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(theme.Space(4)), s.Background(theme.Background)).
				Children(func() {
					width, height := ui.ImageSize(v.image.image)
					// TODO(mygo 1.0): .AspectRatio(width / height) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.AspectRatio(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Image(func() ui.ImageSource { return v.image.image }).
						Style(s.MaxWidth(s.Percent(100)), s.AspectRatio(width/height))
				})
		})
	})
}

// drawSave renders the save action and reports its result.
func (v *snapshotViewerContent) drawSave() {
	save := ui.PrimaryButton("保存")
	save.Disabled(v.busy)
	save.OnClick(func() {
		if v.busy || v.callbacks.Save == nil {
			return
		}
		v.busy = true
		path, err := v.callbacks.Save(v.parent, v.image.data, v.title)
		v.busy = false
		if err != nil {
			v.notify("error", "无法保存快照")
			return
		}
		if path == "" {
			return
		}
		v.notify("success", "快照已保存")
		v.notify("info", path)
	})
}

// drawCopy renders the clipboard action and reports its result.
func (v *snapshotViewerContent) drawCopy() {
	copy := ui.Button("复制")
	copy.Disabled(v.busy)
	copy.OnClick(func() {
		if v.busy || v.callbacks.Copy == nil {
			return
		}
		v.busy = true
		err := v.callbacks.Copy(v.image.data)
		v.busy = false
		if err != nil {
			v.notify("error", "无法复制快照")
			return
		}
		v.notify("success", "快照已复制到剪贴板")
	})
}

// notify forwards a result to application notifications, falling back to the
// viewer when no queue is available in tests.
func (v *snapshotViewerContent) notify(level, message string) {
	if v.callbacks.Notify == nil {
		return
	}
	v.callbacks.Notify(level, message)
	if v.window != nil && !v.window.IsDestroyed() {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		v.window.Invalidate()
	}
}

// snapshotTitle chooses a concise, article-controlled snapshot title.
func snapshotTitle(title string) string {
	title = strings.Join(strings.Fields(strings.TrimSpace(title)), " ")
	if title == "" {
		return "文章快照"
	}
	if runes := []rune(title); len(runes) > snapshotTitleRunes {
		return string(runes[:snapshotTitleRunes]) + "…"
	}
	return title
}
