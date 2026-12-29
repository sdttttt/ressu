package settings

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
)

// newTestView builds a settings view over prefs with the given save hook,
// the way Open does: every signal the run-once view reads is seeded, so
// the first frame has complete figures.
func newTestView(t *testing.T, prefs app.Prefs, save func(app.Prefs) (app.Prefs, error)) *settingsView {
	t.Helper()
	callbacks := Callbacks{
		Load:    func() app.Prefs { return prefs },
		Save:    save,
		DataDir: func() string { return t.TempDir() },
		StorageUsage: func() app.StorageInfo {
			return app.StorageInfo{
				DBBytes:              48 << 20,
				ImageCacheBytes:      120 << 20,
				ImageCacheLimitBytes: 256 << 20,
			}
		},
		ExportOPML:  func(*mygo.Window) (string, error) { return "", nil },
		OpenDataDir: func() error { return nil },
	}
	storage := app.StorageInfo{}
	if callbacks.StorageUsage != nil {
		storage = callbacks.StorageUsage()
	}
	return &settingsView{
		callbacks:        callbacks,
		prefs:            prefs,
		appearance:       ui.NewSignal(appearanceOf(prefs)),
		err:              ui.NewSignal(""),
		notice:           ui.NewSignal(""),
		storage:          ui.NewSignal(storage),
		uiFontDraft:      ui.NewSignal(fontFamilyLabel(prefs.UIFontFamily)),
		articleFontDraft: ui.NewSignal(fontFamilyLabel(prefs.ArticleFontFamily)),
	}
}

func TestSettingsViewRendersPreferences(t *testing.T) {
	prefs := app.DefaultPrefs()
	view := newTestView(t, prefs, func(next app.Prefs) (app.Prefs, error) { return next, nil })

	tester := ui.NewTester(view.draw, settingsWidth, settingsHeight)
	for _, want := range []string{
		"数据库大小：48.0 MB",
		"当前缓存占用：120.0 MB / 上限 256.0 MB",
	} {
		if !tester.HasText(want) {
			t.Errorf("Settings window is missing %q", want)
		}
	}
}

func TestSettingsViewRendersFontAndReadingFields(t *testing.T) {
	prefs := app.DefaultPrefs()
	view := newTestView(t, prefs, func(next app.Prefs) (app.Prefs, error) { return next, nil })

	tester := ui.NewTester(view.draw, settingsWidth, settingsHeight)
	for _, want := range []string{"界面字体", "文章字体", "文章字号", "文章行高"} {
		if !tester.HasText(want) {
			t.Errorf("Settings window is missing %q", want)
		}
	}
}

func TestSettingsFooterFollowsSignals(t *testing.T) {
	// The footer shows one of three states: a failing save keeps its
	// error until the next save, a success replaces it with a notice
	// that clears itself after noticeDuration, and the static hint
	// stands otherwise.
	prefs := app.DefaultPrefs()
	view := newTestView(t, prefs, func(next app.Prefs) (app.Prefs, error) { return next, nil })

	tester := ui.NewTester(view.draw, settingsWidth, settingsHeight)
	if !tester.HasText("更改会自动保存") {
		t.Fatal("footer does not show the static hint initially")
	}

	view.fail(errors.New("磁盘已满"))
	if !tester.HasText("操作失败：磁盘已满") {
		t.Error("footer does not show the error after a failed save")
	}
	if tester.HasText("更改会自动保存") {
		t.Error("the static hint stands beside the error")
	}

	view.succeed("已保存")
	if tester.HasText("操作失败：磁盘已满") {
		t.Error("the error outlived a successful save")
	}
	if !tester.HasText("已保存") {
		t.Error("footer does not show the success notice")
	}

	// The notice clears itself when the timer passes.
	tester.Advance(noticeDuration + 20*time.Millisecond)
	if tester.HasText("已保存") {
		t.Error("the success notice never cleared")
	}
	if !tester.HasText("更改会自动保存") {
		t.Error("footer does not fall back to the static hint")
	}

	// A second action restarts the timer: the first expiry must not cut
	// the second notice short.
	view.succeed("已导出订阅列表")
	tester.Advance(noticeDuration - 100*time.Millisecond)
	view.succeed("已保存")
	tester.Advance(noticeDuration - 900*time.Millisecond)
	if !tester.HasText("已保存") {
		t.Error("the earlier timer cut the second notice short")
	}
	tester.Advance(time.Second)
	if tester.HasText("已保存") {
		t.Error("the second notice never cleared")
	}
}

func TestSettingsSaveUpdatesAppearance(t *testing.T) {
	// Saving re-seeds the preview from the normalized result: the themed
	// tree repaints (the memo sees a new theme) when an appearance field
	// changed.
	prefs := app.DefaultPrefs()
	view := newTestView(t, prefs, func(next app.Prefs) (app.Prefs, error) {
		next.Theme = app.ThemeDark
		return next, nil
	})

	tester := ui.NewTester(view.draw, settingsWidth, settingsHeight)
	if view.appearance.Get().Theme != app.ThemeSystem {
		t.Fatalf("appearance starts as stored: %q", view.appearance.Get().Theme)
	}

	view.save()
	if view.appearance.Get().Theme != app.ThemeDark {
		t.Errorf("appearance did not follow the saved prefs: %q", view.appearance.Get().Theme)
	}
	if view.prefs.Theme != app.ThemeDark {
		t.Errorf("draft did not adopt the saved prefs: %q", view.prefs.Theme)
	}
	_ = tester
}

func TestFontFamilyLabelAndValue(t *testing.T) {
	if got := fontFamilyLabel(app.FontFamilySystem); got != "系统默认" {
		t.Errorf("fontFamilyLabel(system) = %q", got)
	}
	if got := fontFamilyLabel(app.FontFamilySerif); got != "衬线" {
		t.Errorf("fontFamilyLabel(serif) = %q", got)
	}
	custom := `"Microsoft YaHei", Arial`
	if got := fontFamilyLabel(custom); got != custom {
		t.Errorf("fontFamilyLabel(custom) = %q, want %q", got, custom)
	}

	if got := fontFamilyValue("等宽"); got != app.FontFamilyMono {
		t.Errorf("fontFamilyValue(等宽) = %q", got)
	}
	if got := fontFamilyValue("  衬线  "); got != app.FontFamilySerif {
		t.Errorf("fontFamilyValue(trimmed label) = %q", got)
	}
	if got := fontFamilyValue(""); got != app.FontFamilySystem {
		t.Errorf("fontFamilyValue(empty) = %q, want %q", got, app.FontFamilySystem)
	}
	if got := fontFamilyValue(custom); got != custom {
		t.Errorf("fontFamilyValue(custom) = %q, want %q", got, custom)
	}
}

func TestSettingsViewListThumbnailToggle(t *testing.T) {
	// The switch starts on (the default every install and every older
	// database reads), shows the memory-savings hint, and a click saves
	// the preference the list's bridge mirrors.
	prefs := app.DefaultPrefs()
	saved := make(chan app.Prefs, 1)
	view := newTestView(t, prefs, func(next app.Prefs) (app.Prefs, error) {
		saved <- next
		return next, nil
	})

	tester := ui.NewTester(view.draw, settingsWidth, settingsHeight)
	if !tester.HasText("文章列表预览图") {
		t.Fatal("settings window is missing the list-thumbnail field")
	}
	if !tester.HasText("关闭后文章列表卡片不再加载和显示预览缩略图，预计节省约 35 MB 常驻内存。") {
		t.Error("settings window is missing the list-thumbnail hint")
	}
	if !view.prefs.ShowListThumbnails() {
		t.Fatal("the draft starts with the list thumbnails off")
	}

	if err := tester.Click("文章列表预览图"); err != nil {
		t.Fatalf("click the list-thumbnail switch: %v", err)
	}
	select {
	case next := <-saved:
		if next.ShowListThumbnails() {
			t.Error("clicking the switch saved the thumbnails on")
		}
		if next.ListThumbnails == nil {
			t.Error("the saved preference left the pointer unset")
		}
	case <-time.After(time.Second):
		t.Fatal("clicking the switch did not save")
	}
	if !tester.HasText("已保存") {
		t.Error("the save notice never showed")
	}
}
