package about

import (
	"cmp"
	_ "embed"
	"encoding/json"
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

// entryKey is the stable id of one dependency: the embedded data is static
// and free of duplicates (the data test pins both), so the name and the
// version together identify an entry across remakes.
func entryKey(entry licenseEntry) string {
	return entry.Name + "@" + entry.Version
}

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

	view := newLicensesView(info, loadLicenses())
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

// newLicensesView builds the licenses view over entries: the selection
// starts on the first entry, the way the field's zero index used to.
func newLicensesView(info Info, entries []licenseEntry) *licensesView {
	selected := ""
	if len(entries) > 0 {
		selected = entryKey(entries[0])
	}
	return &licensesView{
		info:     info,
		entries:  entries,
		selected: ui.NewSignal(selected),
		split:    ui.NewSignal(licensesListShare),
	}
}

// licensesView renders the dependency license browser of the licenses window.
type licensesView struct {
	info    Info
	entries []licenseEntry

	// selected holds the entry key shown in the detail pane; the empty
	// string (or a key the data lost) shows the fallback notice.
	selected *ui.Signal[string]
	split    *ui.Signal[float32]
	window   *mygo.Window
}

// selectedEntry returns the entry the selection names, or nil when the
// selection is empty or stale.
func (v *licensesView) selectedEntry() *licenseEntry {
	key := v.selected.Get()
	for i := range v.entries {
		if entryKey(v.entries[i]) == key {
			return &v.entries[i]
		}
	}
	return nil
}

// draw renders the licenses window. It runs once: the info behind the
// theme is fixed at construction, so the theme tokens pass as plain
// values, and only the selection moves through its signal.
func (v *licensesView) draw() {
	theme := guitheme.New(guitheme.Appearance{Theme: v.info.Theme, FontSize: v.info.FontSize, FontFamily: v.info.UIFontFamily})

	ui.Themed(theme).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.SplitPercent(v.split, func() { v.drawList(theme) }, func() { v.drawDetail(theme) }).Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1))

		ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(theme.Border))
		ui.Row().Style(s.NoShrink(true), s.Padding(12, 20), s.Gap(12), s.Align(s.Center)).Children(func() {
			// The entry count is fixed once the window is made.
			ui.Textf("%d 个组件", len(v.entries)).Style(s.TextColor(theme.TextMuted), s.Grow(1))
			ui.Button("关闭").OnClick(func() {
				if v.window != nil {
					v.window.Close()
				}
			})
		})
	})
}

// drawList draws the scrollable list of licensed dependencies. The rows
// go through For so each keeps its state across remakes under its
// stable key.
func (v *licensesView) drawList(theme *ui.Theme) {
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(8, 12)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(2)).Children(func() {
			ui.For(v.entries, entryKey, func(entry licenseEntry) {
				v.drawEntryRow(theme, entry)
			})
		})
	})
}

// drawEntryRow draws one dependency row of the list pane; the selected row
// carries a highlight, and clicking it shows its license in the detail pane.
func (v *licensesView) drawEntryRow(theme *ui.Theme, entry licenseEntry) {
	key := entryKey(entry)
	row := ui.ButtonBase().
		Key("license-"+key).
		Style(s.Grow(1), s.Padding(8, 10), s.Radius(6), s.Background(func() s.Color {
			if v.selected.Get() == key {
				return theme.Selection
			}
			return s.Transparent
		}))
	row.Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(entry.Name).Style(s.Grow(1), s.Ellipsis("…"))
			ui.Text(entry.Version).Style(s.TextColor(theme.TextMuted))
			ui.Badge(entry.License).Style(s.Background(theme.Surface), s.TextColor(theme.Text))
		})
	})
	row.OnClick(func() {
		v.selected.Set(key)
	})
}

// drawDetail draws the selected dependency's license name, link, and full
// text, or a fallback notice when the selection names no entry (the empty
// data the loader guards against). The pane's content goes through For
// keyed by the entry: moving the selection remakes the row, so the
// made-once Link and the monospace body follow the selected entry.
func (v *licensesView) drawDetail(theme *ui.Theme) {
	selected := func() []licenseEntry {
		if entry := v.selectedEntry(); entry != nil {
			return []licenseEntry{*entry}
		}
		return nil
	}
	ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(16, 20)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8)).Children(func() {
			ui.For(selected, entryKey, func(entry licenseEntry) {
				ui.Text(entry.Name).Style(s.FontWeight(s.Bold), s.Ellipsis("…"))
				ui.Text("版本 " + entry.Version).Style(s.TextColor(theme.TextMuted))
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Badge(entry.License).Style(s.Background(theme.Surface), s.TextColor(theme.Text))
					ui.Link(entry.URL, entry.URL)
				})
				ui.Box().Style(s.Height(1), s.NoShrink(true), s.Background(theme.Border))
				ui.Text(entry.Text).Selectable().Style(s.Font("monospace"))
			})
			ui.Show(func() bool { return v.selectedEntry() == nil }, func() {
				ui.Text("许可数据缺失").Style(s.TextColor(theme.TextMuted))
			})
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
