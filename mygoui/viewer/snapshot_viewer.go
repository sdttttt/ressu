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
// The busy signal backs the disabled look of the save/copy actions: the
// callbacks run synchronously on the UI thread, but a native dialog pumps
// its own nested event loop, so the flag also guards re-entry.
type snapshotViewerContent struct {
	image     imageViewerContent
	title     string
	callbacks SnapshotCallbacks
	parent    *mygo.Window
	busy      *ui.Signal[bool]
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

	appwindow.New(parent, mygo.WindowOptions{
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
		busy:      ui.NewSignal(false),
	}, nil
}

// draw renders the preview toolbar and scrollable snapshot image. The
// snapshot viewer always uses the fixed light theme, so every style reads
// the theme once and never needs a reactive attribute.
func (v *snapshotViewerContent) draw() {
	theme := guitheme.New(guitheme.Appearance{Theme: app.ThemeLight, FontSize: app.FontSizeMedium})
	ui.Themed(theme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Background)).Children(func() {
			ui.Row().Style(s.NoShrink(true), s.Padding(theme.Space(3), theme.Space(4)), s.Gap(theme.Space(3)), s.Align(s.Center)).
				Children(func() {
					ui.Text(v.title).
						Style(s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.Ellipsis("…"), s.FontWeight(600), s.TextColor(theme.Text))
					v.drawSave()
					v.drawCopy()
				})
			ui.Box().Style(s.NoShrink(true), s.Width(s.Fill), s.Height(1), s.Background(theme.Border))
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(theme.Space(4)), s.Background(theme.Background)).
				Children(func() {
					width, height := ui.ImageSize(v.image.image)
					ui.Image(func() ui.ImageSource { return v.image.image }).
						Style(s.MaxWidth(s.Percent(100)), s.AspectRatio(width/height))
				})
		})
	})
}

// drawSave renders the save action and reports its result.
func (v *snapshotViewerContent) drawSave() {
	save := ui.PrimaryButton("保存")
	save.Disabled(func() bool { return v.busy.Get() })
	save.OnClick(func() {
		if v.busy.Get() || v.callbacks.Save == nil {
			return
		}
		v.busy.Set(true)
		path, err := v.callbacks.Save(v.parent, v.image.data, v.title)
		v.busy.Set(false)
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
	copy.Disabled(func() bool { return v.busy.Get() })
	copy.OnClick(func() {
		if v.busy.Get() || v.callbacks.Copy == nil {
			return
		}
		v.busy.Set(true)
		err := v.callbacks.Copy(v.image.data)
		v.busy.Set(false)
		if err != nil {
			v.notify("error", "无法复制快照")
			return
		}
		v.notify("success", "快照已复制到剪贴板")
	})
}

// notify forwards a result to application notifications. The 0.11 host
// also invalidated the viewer window here to repaint the busy look; in
// 1.0 the busy signal already drives the disabled binding, and toasts
// reach the main window through the Notifications queue on their own.
func (v *snapshotViewerContent) notify(level, message string) {
	if v.callbacks.Notify == nil {
		return
	}
	v.callbacks.Notify(level, message)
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
