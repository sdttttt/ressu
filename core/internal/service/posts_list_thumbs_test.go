package service

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/sdttttt/ressu/core/internal/media"
	"github.com/sdttttt/ressu/core/internal/store"
)

// setListThumbnails stores the list-thumbnail preference as shown.
func setListThumbnails(t *testing.T, st *store.Store, shown bool) {
	t.Helper()
	prefs := st.Prefs()
	prefs.ListThumbnails = &shown
	if err := st.SetPrefs(prefs); err != nil {
		t.Fatalf("store the preference: %v", err)
	}
}

func TestLoadListImageSkipsDownloadWhenPreferenceOff(t *testing.T) {
	// With the preference off a miss refuses without touching the network:
	// no download serves a thumbnail no list will draw. The unwrapped
	// ErrImageUnavailable marks the refusal — a load that reached the
	// media cache would come back wrapped.
	st := openStore(t)
	posts, _, _ := newQueuedMediaPosts(t, st)
	setListThumbnails(t, st, false)

	_, err := posts.LoadListImage(context.Background(), unmappedImage)
	if !errors.Is(err, media.ErrImageUnavailable) || err.Error() != media.ErrImageUnavailable.Error() {
		t.Fatalf("a refused thumbnail = %v; want the unwrapped image unavailability", err)
	}
}

func TestLoadListImageAnswersCachedBytesWhenPreferenceOff(t *testing.T) {
	// Cached bytes stay readable with the preference off: the toggle
	// governs drawing and downloading, never deletion.
	st := openStore(t)
	posts, _, _ := newQueuedMediaPosts(t, st)
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(blockedImagePNG)

	setListThumbnails(t, st, true)
	loaded, err := posts.LoadListImage(context.Background(), dataURL)
	if err != nil {
		t.Fatalf("the data URL image failed while on: %v", err)
	}

	setListThumbnails(t, st, false)
	cached, err := posts.LoadListImage(context.Background(), dataURL)
	if err != nil {
		t.Fatalf("the cached image failed while off: %v", err)
	}
	if string(cached.Data) != string(loaded.Data) {
		t.Fatal("the cached image answered different bytes")
	}
}

func TestLoadImageForViewerIgnoresListThumbnailPreference(t *testing.T) {
	// The image viewer is the user's own request: the list-thumbnail
	// preference must not stop it. LoadImage still reaches the media
	// cache with the preference off — its failure on a source without
	// bytes comes back wrapped, the load path the refusal skips.
	st := openStore(t)
	posts, _, _ := newQueuedMediaPosts(t, st)
	setListThumbnails(t, st, false)

	_, err := posts.LoadImage(context.Background(), unmappedImage)
	if err == nil || errors.Is(err, media.ErrImageUnavailable) && err.Error() == media.ErrImageUnavailable.Error() {
		t.Fatalf("the viewer path did not attempt the media cache: %v", err)
	}

	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(blockedImagePNG)
	image, err := posts.LoadImageForViewer(context.Background(), dataURL)
	if err != nil {
		t.Fatalf("the viewer failed on a cached source while off: %v", err)
	}
	if string(image.Data) != string(blockedImagePNG) {
		t.Fatal("the viewer answered different bytes")
	}
}
