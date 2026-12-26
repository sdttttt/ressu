package addtag

import (
	"errors"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/sdttttt/ressu/core/app"
)

// stubCallbacks returns inert callbacks for rendering tests.
func stubCallbacks(prefs app.Prefs) Callbacks {
	return Callbacks{
		Appearance: func() app.Prefs { return prefs },
		Create: func(string, []string, string) (app.Tag, error) {
			return app.Tag{}, nil
		},
		CreateAndAttach: func(string, []string, string, app.PostRef) (app.Tag, error) {
			return app.Tag{}, nil
		},
	}
}

func TestAddTagViewRendersPrefilledDraft(t *testing.T) {
	prefs := app.DefaultPrefs()
	view := &addTagView{
		callbacks: stubCallbacks(prefs),
		prefs:     prefs,
		attached:  true,
		postRef:   app.PostRef{FeedID: 3, GUID: "g"},
	}
	view.applyDraft("机器学习", "机器学习", view.postRef, true)

	tester := renderAddTag(t, view)
	for _, want := range []string{
		"标签名称",
		"关键词",
		"多个关键词用逗号分隔，命中即打标。",
		"创建并归类",
		"关键词命中的文章会在刷新时自动打标",
	} {
		if !tester.HasText(want) {
			t.Errorf("Prefilled add-tag window is missing %q", want)
		}
	}
}

func TestAddTagViewRendersBlankDraft(t *testing.T) {
	prefs := app.DefaultPrefs()
	view := &addTagView{callbacks: stubCallbacks(prefs), prefs: prefs}

	tester := renderAddTag(t, view)
	// TextInput values and placeholders do not appear as labels, so the
	// modes are told apart by their submit button.
	if !tester.HasText("创建标签") {
		t.Error("Blank add-tag window is missing the create button")
	}
	if tester.HasText("创建并归类") {
		t.Error("Blank add-tag window should not render the attach button")
	}
}

func TestAddTagViewRendersPendingAndError(t *testing.T) {
	prefs := app.DefaultPrefs()
	view := &addTagView{callbacks: stubCallbacks(prefs), prefs: prefs, attached: true}
	view.applyDraft("机器学习", "机器学习", app.PostRef{FeedID: 3, GUID: "g"}, true)
	view.pending = true

	tester := renderAddTag(t, view)
	if !tester.HasText("正在创建…") {
		t.Error("Pending add-tag window is missing the pending button")
	}

	view.pending = false
	view.fail(errors.New("名称已被占用"))
	tester = renderAddTag(t, view)
	if !tester.HasText("创建失败：名称已被占用") {
		t.Error("Add-tag window is missing the operation error")
	}
}

func TestAddTagViewShownColorHashesTheName(t *testing.T) {
	prefs := app.DefaultPrefs()
	view := &addTagView{callbacks: stubCallbacks(prefs), prefs: prefs}
	view.applyDraft("机器学习", "", app.PostRef{}, false)

	untouched := view.shownColor()
	if !slices.Contains(app.TagPalette, untouched) {
		t.Errorf("shownColor = %q, want a palette keyword", untouched)
	}
	if again := view.shownColor(); again != untouched {
		t.Errorf("shownColor changed across draws: %q then %q", untouched, again)
	}

	view.color = "red"
	view.colorTouched = true
	if got := view.shownColor(); got != "red" {
		t.Errorf("shownColor = %q, want the hand-picked red", got)
	}
}

func TestAddTagViewApplyDraftResetsState(t *testing.T) {
	prefs := app.DefaultPrefs()
	view := &addTagView{callbacks: stubCallbacks(prefs), prefs: prefs, attached: true}
	view.applyDraft("机器学习", "机器学习", app.PostRef{FeedID: 3, GUID: "g"}, true)
	view.color = "red"
	view.colorTouched = true
	view.pending = true
	view.fail(errors.New("名称已被占用"))

	view.applyDraft("新闻", "", app.PostRef{}, false)
	if view.name != "新闻" || view.keywords != "" || view.color != "" || view.colorTouched || view.pending || view.err != "" {
		t.Errorf("applyDraft left state behind: %+v", view)
	}
	if view.attached {
		t.Error("applyDraft kept the attach mode of the previous draft")
	}
}

func TestSplitKeywordsKeepsRawEntries(t *testing.T) {
	got := splitKeywords("AI, 大模型 , LLM")
	want := []string{"AI", " 大模型 ", " LLM"}
	if len(got) != len(want) {
		t.Fatalf("splitKeywords = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("splitKeywords[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// renderAddTag renders one frame of the view.
func renderAddTag(t *testing.T, view *addTagView) *ui.Tester {
	t.Helper()
	return ui.NewTester(view.draw, addTagWidth, addTagHeight)
}
