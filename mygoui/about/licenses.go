package about

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"strconv"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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

	view := &licensesView{info: info, entries: loadLicenses(), split: ui.NewSignal(licensesListShare)}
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
		Content:         ui.View(func() { view.draw() }),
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
	split    *ui.Signal[float32]
	window   *mygo.Window
}

// draw renders one frame of the licenses window.
func (v *licensesView) draw() {
	theme := guitheme.New(guitheme.Appearance{Theme: v.info.Theme, FontSize: v.info.FontSize, FontFamily: v.info.UIFontFamily})

	ui.Themed(theme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.SplitPercent(v.split, func() { v.drawList(theme) }, func() { v.drawDetail(theme) }).Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1))

		// TODO(mygo 1.0): .Background(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(theme.Border))
		ui.Row().Style(s.NoShrink(true), s.Padding(12, 20), s.Gap(12), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%d 个组件", len(v.entries)).Style(s.TextColor(theme.TextMuted), s.Grow(1))
			ui.Button("关闭").OnClick(func() {
				if v.window != nil {
					v.window.Close()
				}
			})
		})
	})
}

// drawList draws the scrollable list of licensed dependencies.
func (v *licensesView) drawList(theme *ui.Theme) {
	if v.selected >= len(v.entries) {
		v.selected = max(len(v.entries)-1, 0)
	}
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 12)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(2)).Children(func() {
			for i, entry := range v.entries {
				v.drawEntryRow(theme, i, entry)
			}
		})
	})
}

// drawEntryRow draws one dependency row of the list pane; the selected row
// carries a highlight and its license shows in the detail pane.
func (v *licensesView) drawEntryRow(theme *ui.Theme, index int, entry licenseEntry) {
	row := ui.ButtonBase().
		Key("license-"+strconv.Itoa(index)).
		// TODO(mygo 1.0): the selection highlight reads v.selected, a plain field the view reads once; S2 moves it into a signal
		Style(s.Grow(1), s.Padding(8, 10), s.Radius(6), s.Background(func() s.Color {
			if index == v.selected {
				return theme.Selection
			}
			return s.Transparent
		}))
	row.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(entry.Name).Style(s.Grow(1), s.Ellipsis("…"))
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(entry.Version).Style(s.TextColor(theme.TextMuted))
			// TODO(mygo 1.0): .Background(theme.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(theme.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Badge(entry.License).Style(s.Background(theme.Surface), s.TextColor(theme.Text))
		})
	})
	// TODO(mygo 1.0): this handler changes v.selected, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	row.OnClick(func() {
		v.selected = index
	})
}

// drawDetail draws the selected dependency's license name, link, and full
// text, or a fallback notice when no entry is available.
func (v *licensesView) drawDetail(theme *ui.Theme) {
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(16, 20)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if v.selected < 0 || v.selected >= len(v.entries) {
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("许可数据缺失").Style(s.TextColor(theme.TextMuted))
				return
			}
			entry := v.entries[v.selected]
			ui.Text(entry.Name).Style(s.FontWeight(s.Bold), s.Ellipsis("…"))
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("版本 %s", entry.Version).Style(s.TextColor(theme.TextMuted))
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .Background(theme.Surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(theme.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Badge(entry.License).Style(s.Background(theme.Surface), s.TextColor(theme.Text))
				ui.Link(entry.URL, entry.URL)
			})
			// TODO(mygo 1.0): .Background(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(theme.Border))
			ui.Text(entry.Text).Selectable().Style(s.Font("monospace"))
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
