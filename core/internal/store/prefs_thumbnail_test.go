package store

import (
	"encoding/json"
	"testing"
)

func TestPrefsListThumbnailsDefaultOn(t *testing.T) {
	// An older database's prefs JSON has no listThumbnails field: reading
	// it must keep the thumbnails on, the way every version before the
	// toggle drew them. Normalize pins the pointer, so the first save
	// writes an explicit value instead of an absent one.
	var prefs Prefs
	if err := json.Unmarshal([]byte(`{"theme":"system","postSort":"published"}`), &prefs); err != nil {
		t.Fatal(err)
	}
	if !prefs.ShowListThumbnails() {
		t.Fatal("an old prefs JSON without the field read as thumbnails off")
	}
	prefs.Normalize()
	if prefs.ListThumbnails == nil || !*prefs.ListThumbnails {
		t.Fatalf("Normalize did not pin the default on: %v", prefs.ListThumbnails)
	}
	if !prefs.ShowListThumbnails() {
		t.Fatal("Normalize flipped the default thumbnails setting off")
	}
}

func TestPrefsListThumbnailsExplicitOffSurvives(t *testing.T) {
	// A stored explicit false must stay off through a read and a
	// Normalize: only the absent field falls back to the default.
	var prefs Prefs
	if err := json.Unmarshal([]byte(`{"listThumbnails":false}`), &prefs); err != nil {
		t.Fatal(err)
	}
	if prefs.ShowListThumbnails() {
		t.Fatal("an explicit false read as thumbnails on")
	}
	prefs.Normalize()
	if prefs.ListThumbnails == nil || *prefs.ListThumbnails {
		t.Fatalf("Normalize did not keep the stored false: %v", prefs.ListThumbnails)
	}
	if prefs.ShowListThumbnails() {
		t.Fatal("Normalize flipped the stored thumbnails setting on")
	}
}

func TestDefaultPrefsListThumbnailsOn(t *testing.T) {
	if !DefaultPrefs().ShowListThumbnails() {
		t.Fatal("DefaultPrefs starts with the list thumbnails off")
	}
}
