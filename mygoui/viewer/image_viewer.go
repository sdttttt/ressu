// Package viewer renders native image and generated-snapshot previews.
package viewer

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"math"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
	appwindow "github.com/sdttttt/ressu/mygoui/window"
)

const (
	// imageViewerWidth is the initial content width of a viewer window.
	imageViewerWidth = 960

	// imageViewerHeight is the initial content height of a viewer window.
	imageViewerHeight = 640

	// imageTitleRunes keeps article-controlled alt text from creating an
	// unusably long native window title.
	imageTitleRunes = 80
)

// imageViewerContent holds either a decoded native image or a safe URL for
// formats the native UI cannot decode.
type imageViewerContent struct {
	image ui.ImageSource
	url   string

	data           []byte
	clipboardBytes []byte
	clipboardErr   error
	clipboardReady bool
}

// OpenImage renders validated image bytes in a child window. AVIF falls
// back to a child WebView because the native image decoder cannot read it.
func OpenImage(parent *mygo.Window, data []byte, fallbackURL string, alt string) error {
	content, err := newImageViewerContent(data, fallbackURL)
	if err != nil {
		return err
	}
	openImageViewer(parent, content, alt)
	return nil
}

// newImageViewerContent resolves safe viewer bytes and decodes the native
// image when possible.
func newImageViewerContent(data []byte, viewerURL string) (imageViewerContent, error) {
	image, decodeErr := ui.DecodeImage(data)
	if decodeErr == nil {
		return imageViewerContent{image: image, url: viewerURL, data: data}, nil
	}
	if app.IsAVIF(data) {
		return imageViewerContent{url: viewerURL, data: data}, nil
	}
	return imageViewerContent{}, fmt.Errorf("could not decode the image: %w", decodeErr)
}

// clipboardPNG returns the image as the PNG bytes system clipboards accept.
// The result is prepared lazily and kept for the lifetime of the viewer.
func (content *imageViewerContent) clipboardPNG() ([]byte, error) {
	if content.clipboardReady {
		return content.clipboardBytes, content.clipboardErr
	}

	if bytes.HasPrefix(content.data, []byte("\x89PNG\r\n\x1a\n")) {
		content.clipboardBytes, content.clipboardErr = content.data, nil
	} else {
		content.clipboardBytes, content.clipboardErr = renderClipboardPNG(content.image)
	}
	content.clipboardReady = true
	return content.clipboardBytes, content.clipboardErr
}

// renderClipboardPNG rasterizes a native image at its intrinsic size.
func renderClipboardPNG(source ui.ImageSource) ([]byte, error) {
	width, height := ui.ImageSize(source)
	pixelWidth := int(math.Ceil(float64(width)))
	pixelHeight := int(math.Ceil(float64(height)))
	if pixelWidth <= 0 || pixelHeight <= 0 {
		return nil, errors.New("could not copy an image without dimensions")
	}

	pixels := ui.Render(func() {
		ui.Image(func() ui.ImageSource { return source }).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
	}, pixelWidth, pixelHeight, 1)

	var output bytes.Buffer
	if err := png.Encode(&output, pixels); err != nil {
		return nil, fmt.Errorf("could not encode the copied image: %w", err)
	}
	return output.Bytes(), nil
}

// openImageViewer creates the native viewer window for prepared content.
func openImageViewer(parent *mygo.Window, content imageViewerContent, alt string) {
	options := mygo.WindowOptions{
		Title:           imageTitle(alt),
		Width:           imageViewerWidth,
		Height:          imageViewerHeight,
		UseContentSize:  true,
		MinWidth:        320,
		MinHeight:       240,
		Parent:          parent,
		BackgroundColor: "#000000",
	}

	if content.image != nil {
		var viewer *mygo.Window
		// The view runs once while the window is still being created, so the
		// window reference travels as a pointer: the context menu reads it on
		// every right click, when appwindow.New has returned and set it.
		options.Content = ui.View(func() { imageViewerView(&content, &viewer) })
		viewer = appwindow.New(parent, options)
		return
	} else {
		options.URL = content.url
	}
	appwindow.New(parent, options)
}

// imageViewerView draws the image and its native viewer actions. viewerRef
// is dereferenced each time the menu opens: the view itself runs before the
// viewer window exists, and under 1.0 it never runs again, so a plain
// window value captured here would keep the download action disabled
// forever.
func imageViewerView(content *imageViewerContent, viewerRef **mygo.Window) {
	ui.Image(func() ui.ImageSource { return content.image }).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill)).ContextMenu(func(m *ui.Menu) {
		viewer := *viewerRef
		copyItem := m.Item("复制图片")
		pngData, err := content.clipboardPNG()
		copyItem.Disabled(err != nil)
		copyItem.OnClick(func() {
			if err == nil {
				_ = mygo.Clipboard.WriteImage(pngData)
			}
		})

		downloadItem := m.Item("下载图片")
		downloadItem.Disabled(viewer == nil || len(content.data) == 0)
		downloadItem.OnClick(func() {
			downloadImageViewerImage(viewer, content)
		})
	})
}

// downloadImageViewerImage asks where to keep the image and writes its
// validated bytes to the selected path.
func downloadImageViewerImage(viewer *mygo.Window, content *imageViewerContent) {
	extension := imageExtension(content.data)
	savePath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      viewer,
		Title:       "下载图片",
		DefaultPath: imageDownloadName(extension),
		ButtonLabel: "保存",
		Filters:     []mygo.FileFilter{{Name: "图片", Extensions: []string{strings.TrimPrefix(extension, ".")}}},
	})
	if err != nil {
		showImageSaveError(viewer, err)
		return
	}
	if savePath == "" {
		return
	}
	if err := os.WriteFile(savePath, content.data, 0o600); err != nil {
		showImageSaveError(viewer, fmt.Errorf("could not save the image: %w", err))
	}
}

// showImageSaveError reports a failed download without losing the viewer.
func showImageSaveError(viewer *mygo.Window, err error) {
	_, _ = mygo.Dialog.Message(mygo.MessageOptions{
		Parent:  viewer,
		Type:    mygo.MessageError,
		Title:   "下载失败",
		Message: "无法保存图片",
		Detail:  err.Error(),
	})
}

// imageExtension chooses a download extension from validated image bytes.
func imageExtension(data []byte) string {
	switch app.ContentType(data) {
	case "image/avif":
		return ".avif"
	case "image/bmp":
		return ".bmp"
	case "image/gif":
		return ".gif"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/x-icon", "image/vnd.microsoft.icon":
		return ".ico"
	default:
		return ".png"
	}
}

// imageDownloadName creates a default file name from the current Unix time
// and the image's actual extension.
func imageDownloadName(extension string) string {
	return fmt.Sprintf("%d%s", time.Now().Unix(), extension)
}

// imageTitle chooses a concise, article-controlled window title.
func imageTitle(alt string) string {
	title := strings.Join(strings.Fields(strings.TrimSpace(alt)), " ")
	if title == "" {
		return "图片"
	}

	runes := []rune(title)
	if len(runes) <= imageTitleRunes {
		return title
	}
	return string(runes[:imageTitleRunes]) + "…"
}
