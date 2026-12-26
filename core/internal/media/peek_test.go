package media

import (
	"testing"
	"time"
)

func TestPeekAnswersUsableBytesWithoutNetwork(t *testing.T) {
	dir := t.TempDir()
	source := "https://cdn.example/fresh.png"
	newTestCacheEntry(t, dir, source, []byte("fresh bytes"), time.Now())

	cache, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	// Any download attempt fails the test: Peek must answer from the cache.
	cache.client = newClient()

	entry, ok := cache.Peek(source)
	if !ok {
		t.Fatal("Peek missed a fresh cached image")
	}
	if entry.Key != keyFor(source) || entry.Size != int64(len("fresh bytes")) {
		t.Fatalf("entry = %+v; want the fresh cache entry", entry)
	}

	data := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	entry, ok = cache.Peek(data)
	if !ok {
		t.Fatal("Peek missed a data URL")
	}
	if entry.SourceURL != data || entry.Size == 0 {
		t.Fatalf("entry = %+v; want the decoded data URL entry", entry)
	}
}

func TestPeekReportsSourcesThatMustDownload(t *testing.T) {
	dir := t.TempDir()
	staleSource := "https://cdn.example/stale.png"
	newTestCacheEntry(t, dir, staleSource, []byte("stale bytes"), time.Now().Add(-freshTTL-time.Minute))

	cache, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()

	for _, source := range []string{
		staleSource,                          // mapped, but past the fresh TTL
		"https://cdn.example/never-seen.png", // no mapping at all
		"::not-a-url::",                      // rejected by the source policy
	} {
		if _, ok := cache.Peek(source); ok {
			t.Errorf("Peek accepted %q, which has no usable bytes", source)
		}
	}
}
