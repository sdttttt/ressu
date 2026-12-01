package about

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestLicensesDataIntegrity(t *testing.T) {
	entries := loadLicenses()
	if len(entries) < 25 {
		t.Fatalf("embedded licenses data has %d entries, want at least 25", len(entries))
	}
	if !slices.IsSortedFunc(entries, compareEntries) {
		t.Error("embedded licenses data is not sorted by kind, name, and version")
	}
	seen := make(map[string]bool, len(entries))
	for i, entry := range entries {
		if entry.Name == "" || entry.Version == "" || entry.License == "" || entry.URL == "" || entry.Text == "" {
			t.Errorf("entry %d (%s) has an empty required field", i, entry.Name)
		}
		if entry.Kind != "go" && entry.Kind != "frontend" {
			t.Errorf("entry %d (%s) has unknown kind %q", i, entry.Name, entry.Kind)
		}
		key := entry.Name + "@" + entry.Version
		if seen[key] {
			t.Errorf("embedded licenses data contains duplicate entry %s", key)
		}
		seen[key] = true
	}
	for _, want := range []string{"github.com/egoist/mygo", "solid-js"} {
		found := slices.ContainsFunc(entries, func(entry licenseEntry) bool {
			return entry.Name == want
		})
		if !found {
			t.Errorf("embedded licenses data is missing %q", want)
		}
	}
}

func TestLicensesViewRendersEntries(t *testing.T) {
	view := &licensesView{
		entries: []licenseEntry{
			{
				Name:    "github.com/mmcdole/gofeed",
				Version: "v1.5.0",
				License: "MIT",
				URL:     "https://pkg.go.dev/github.com/mmcdole/gofeed@v1.5.0",
				Kind:    "go",
				Text:    "Permission is hereby granted, free of charge.",
			},
			{
				Name:    "seroval",
				Version: "1.8.2",
				License: "MIT",
				URL:     "https://www.npmjs.com/package/seroval",
				Kind:    "frontend",
				Text:    "seroval fixture license body.",
			},
		},
		split: licensesListShare,
	}

	tester := ui.NewTester(view.draw, licensesWidth, licensesHeight)
	tester.Frame()
	for _, want := range []string{
		"github.com/mmcdole/gofeed",
		"v1.5.0",
		"seroval",
		"1.8.2",
		"MIT",
		"2 个组件",
		"关闭",
		"Permission is hereby granted, free of charge.",
	} {
		if !tester.HasText(want) {
			t.Errorf("Licenses window is missing %q", want)
		}
	}
	if tester.HasText("seroval fixture license body.") {
		t.Error("unselected entry license text is visible before selection")
	}
}

func TestLicensesViewSelectsEntry(t *testing.T) {
	view := &licensesView{
		entries: []licenseEntry{
			{
				Name:    "github.com/mmcdole/gofeed",
				Version: "v1.5.0",
				License: "MIT",
				URL:     "https://pkg.go.dev/github.com/mmcdole/gofeed@v1.5.0",
				Kind:    "go",
				Text:    "Permission is hereby granted, free of charge.",
			},
			{
				Name:    "seroval",
				Version: "1.8.2",
				License: "MIT",
				URL:     "https://www.npmjs.com/package/seroval",
				Kind:    "frontend",
				Text:    "seroval fixture license body.",
			},
		},
		split: licensesListShare,
	}

	tester := ui.NewTester(view.draw, licensesWidth, licensesHeight)
	tester.Frame()
	if err := tester.Click("seroval"); err != nil {
		t.Fatalf("click license entry: %v", err)
	}
	tester.Frame()
	if !tester.HasText("seroval fixture license body.") {
		t.Error("selecting an entry did not show its license text")
	}
}
