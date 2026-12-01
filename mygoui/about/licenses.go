package about

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"strconv"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	guitheme "github.com/sdttttt/ressu/mygoui/theme"
	appwindow "github.com/sdttttt/ressu/mygoui/window"
)

const (
	// licensesWidth is the initial content width of the licenses window.
	licensesWidth = 640

	// licensesHeight is the initial content height of the licenses window.
	licensesHeight = 520

	// licensesListShare is the initial percentage of the window width given
	// to the dependency list pane.
	licensesListShare = float32(32)
)

// licensesWindow guards the single native licenses window.
var licensesWindow struct {
	sync.Mutex
	window *mygo.Window
}

// licenseEntry is the license record of one distributed dependency.
type licenseEntry struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	License string `json:"license"`
	URL     string `json:"url"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
}

// licensesData is the shape of the embedded licenses.json document.
type licensesData struct {
	Version int            `json:"version"`
	Entries []licenseEntry `json:"entries"`
}

//go:embed licenses.json
var licensesJSON []byte

// loadLicenses parses the embedded license data once. It returns nil when
// the embedded file is unreadable; the window then shows a fallback notice.
var loadLicenses = sync.OnceValue(func() []licenseEntry {
	var data licensesData
	if err := json.Unmarshal(licensesJSON, &data); err != nil {
		return nil
	}
	return data.Entries
})

// openLicenses opens the single native licenses window.
func openLicenses(parent *mygo.Window, info Info) {
	licensesWindow.Lock()
	if window := licensesWindow.window; window != nil && !window.IsDestroyed() {
		licensesWindow.Unlock()
		window.Show()
		window.Focus()
		return
	}
	licensesWindow.Unlock()

	view := &licensesView{info: info, entries: loadLicenses(), split: licensesListShare}
	options := mygo.WindowOptions{
		Title:           "开源许可",
		Width:           licensesWidth,
		Height:          licensesHeight,
		UseContentSize:  true,
		MinWidth:        520,
		MinHeight:       420,
		Parent:          parent,
		StateKey:        "licenses",
		BackgroundColor: "light-dark(#ffffff, #101012)",
		Content:         ui.View(func(c *ui.Context) { view.draw(c) }),
	}
	window := appwindow.New(parent, options)
	view.window = window

	licensesWindow.Lock()
	licensesWindow.window = window
	licensesWindow.Unlock()
	window.OnClosed(func() {
		licensesWindow.Lock()
		if licensesWindow.window == window {
			licensesWindow.window = nil
		}
		licensesWindow.Unlock()
	})
}

// licensesView renders the dependency license browser of the licenses window.
type licensesView struct {
	info     Info
	entries  []licenseEntry
	selected int
	split    float32
	window   *mygo.Window
}

// draw renders one frame of the licenses window.
func (v *licensesView) draw(c *ui.Context) {
	theme := guitheme.New(c, guitheme.Appearance{Theme: v.info.Theme, FontSize: v.info.FontSize, FontFamily: v.info.UIFontFamily})

	ui.Themed(c, theme).Fill().Children(func() {
		ui.SplitPercent(c, &v.split, func() { v.drawList(c, theme) }, func() { v.drawDetail(c, theme) }).Fill().Grow(1)

		ui.Box(c).Height(1).Shrink(0).Background(theme.Border)
		ui.Row(c).Shrink(0).Padding(12, 20).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Textf(c, "%d 个组件", len(v.entries)).TextColor(theme.TextMuted).Grow(1)
			if ui.Button(c, "关闭").Clicked() && v.window != nil {
				v.window.Close()
			}
		})
	})
}

// drawList draws the scrollable list of licensed dependencies.
func (v *licensesView) drawList(c *ui.Context, theme *ui.Theme) {
	if v.selected >= len(v.entries) {
		v.selected = max(len(v.entries)-1, 0)
	}
	ui.Scroll(c).Grow(1).MinHeight(0).Padding(8, 12).Children(func() {
		ui.Column(c).Fill().Gap(2).Children(func() {
			for i, entry := range v.entries {
				v.drawEntryRow(c, theme, i, entry)
			}
		})
	})
}

// drawEntryRow draws one dependency row of the list pane; the selected row
// carries a highlight and its license shows in the detail pane.
func (v *licensesView) drawEntryRow(c *ui.Context, theme *ui.Theme, index int, entry licenseEntry) {
	row := ui.ButtonBase(c).
		Key("license-"+strconv.Itoa(index)).
		Grow(1).
		Padding(8, 10).
		Radius(6)
	if index == v.selected {
		row.Background(theme.Selection)
	}
	row.Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, entry.Name).Grow(1).Ellipsis("…")
			ui.Text(c, entry.Version).TextColor(theme.TextMuted)
			ui.Badge(c, entry.License).Background(theme.Surface).TextColor(theme.Text)
		})
	})
	if row.Clicked() {
		v.selected = index
	}
}

// drawDetail draws the selected dependency's license name, link, and full
// text, or a fallback notice when no entry is available.
func (v *licensesView) drawDetail(c *ui.Context, theme *ui.Theme) {
	ui.Scroll(c).Grow(1).MinHeight(0).Padding(16, 20).Children(func() {
		ui.Column(c).Fill().Gap(8).Children(func() {
			if v.selected < 0 || v.selected >= len(v.entries) {
				ui.Text(c, "许可数据缺失").TextColor(theme.TextMuted)
				return
			}
			entry := v.entries[v.selected]
			ui.Text(c, entry.Name).Bold().Ellipsis("…")
			ui.Textf(c, "版本 %s", entry.Version).TextColor(theme.TextMuted)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Badge(c, entry.License).Background(theme.Surface).TextColor(theme.Text)
				ui.Link(c, entry.URL, entry.URL)
			})
			ui.Box(c).Height(1).Shrink(0).Background(theme.Border)
			ui.Text(c, entry.Text).Selectable().Font("monospace")
		})
	})
}

// licenseKindOrder ranks entry kinds in display order.
func licenseKindOrder(kind string) int {
	if kind == "go" {
		return 0
	}
	return 1
}

// compareEntries orders license entries by kind (Go modules first), then
// name, then version; it mirrors the generator's deterministic sort.
func compareEntries(a, b licenseEntry) int {
	if c := cmp.Compare(licenseKindOrder(a.Kind), licenseKindOrder(b.Kind)); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Name, b.Name); c != 0 {
		return c
	}
	return cmp.Compare(a.Version, b.Version)
}
