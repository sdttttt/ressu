package mygoui

import "testing"

func TestTagMenuSelectionTrimsAndFlattens(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"blank", "   \n\t ", ""},
		{"plain", "机器学习", "机器学习"},
		{"padded", "  机器学习  ", "机器学习"},
		{"multiline", "第一行\n第二行\t第三行", "第一行 第二行 第三行"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tagMenuSelection(tt.in); got != tt.want {
				t.Errorf("tagMenuSelection(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestTagMenuItemLabelTruncatesByRunes(t *testing.T) {
	short := "机器学习"
	if got := tagMenuItemLabel(short); got != short {
		t.Errorf("tagMenuItemLabel(%q) = %q, want the selection itself", short, got)
	}

	long := []rune("一二三四五六七八九十一二三四五六七八九十一二三四五")
	want := string(long[:tagMenuItemMaxRunes]) + "…"
	if got := tagMenuItemLabel(string(long)); got != want {
		t.Errorf("tagMenuItemLabel(truncated) = %q, want %q", got, want)
	}
}
