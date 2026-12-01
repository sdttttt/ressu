package about

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/mygoui/assets"
)

func TestAboutViewRendersMetadata(t *testing.T) {
	view := &aboutView{
		info: Info{
			Version:    "26.11.8",
			BuildDate:  "2026-11-10",
			SourceCode: "https://github.com/sdttttt/ressu",
			Developer:  "sdttttt",
			Email:      "sendaihazuki@foxmail.com",
		},
	}

	tester := ui.NewTester(view.draw, aboutWidth, aboutHeight)
	for _, want := range []string{
		"Ressu",
		"版本 26.11.8",
		"Source Code",
		"https://github.com/sdttttt/ressu",
		"构建日期",
		"2026-11-10",
		"邮箱",
		"sendaihazuki@foxmail.com",
		"听见了吗，那远方的汽笛声。",
		"开源许可…",
	} {
		if !tester.HasText(want) {
			t.Errorf("About window is missing %q", want)
		}
	}
	if tester.HasText("关闭") {
		t.Error("About window still contains a close button")
	}
}

func TestAboutLicensesButtonFiresCallback(t *testing.T) {
	fired := false
	view := &aboutView{
		info:         Info{Version: "26.11.8"},
		openLicenses: func() { fired = true },
	}

	tester := ui.NewTester(view.draw, aboutWidth, aboutHeight)
	tester.Frame()
	if err := tester.Click("开源许可…"); err != nil {
		t.Fatalf("click licenses button: %v", err)
	}
	if !fired {
		t.Fatal("clicking the licenses button did not fire the callback")
	}
}

func TestAboutAvatarDecodes(t *testing.T) {
	if _, err := ui.DecodeBitmap(assets.AboutAvatar); err != nil {
		t.Fatalf("decode About avatar: %v", err)
	}
}
