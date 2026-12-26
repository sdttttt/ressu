package service

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	appevent "github.com/sdttttt/ressu/core/internal/event"
	"github.com/sdttttt/ressu/core/internal/media"
	appstatus "github.com/sdttttt/ressu/core/internal/status"
	"github.com/sdttttt/ressu/core/internal/store"
	"github.com/sdttttt/ressu/core/internal/task"
)

// newQueuedMediaPosts serves st with a local image cache through a started
// task queue, recording every broadcast the hub publishes.
func newQueuedMediaPosts(t *testing.T, st *store.Store) (*Posts, *eventCollector, *task.Queue) {
	t.Helper()
	collector := &eventCollector{}
	hub := appevent.NewHub(appstatus.New("test"), collector.record)
	queue := task.NewQueue(hub)
	cache, err := media.Open(filepath.Join(t.TempDir(), "media"), media.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	posts := NewPostsWithMediaAndHub(st, cache, hub, queue)
	queue.Run()
	t.Cleanup(queue.Close)
	return posts, collector, queue
}

// unmappedImage is a local protocol address whose cache key never has bytes:
// the cache refuses it deterministically and without any network, so the
// queued task exercises the whole lifecycle at millisecond speed.
var unmappedImage = media.Scheme + "://localhost/i/" + strings.Repeat("a", 64)

// blockedImagePNG is a 1x1 PNG the data-URL fast path decodes.
var blockedImagePNG = func() []byte {
	data, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
	)
	if err != nil {
		panic(err)
	}
	return data
}()

// holdConsumer parks one background task on the queue until release closes,
// so everything submitted afterwards stays pending.
func holdConsumer(t *testing.T, queue *task.Queue) (release chan struct{}) {
	t.Helper()
	holderStarted := make(chan struct{})
	release = make(chan struct{})
	queue.Submit(task.Task{Key: "hold", Label: "hold", Run: func(context.Context, func(int)) error {
		close(holderStarted)
		<-release
		return nil
	}})
	select {
	case <-holderStarted:
	case <-time.After(queueTimeout):
		t.Fatal("the holder task never started")
	}
	return release
}

// waitForStartedTaskByKey polls the collector for the started event of the
// given key.
func waitForStartedTaskByKey(t *testing.T, collector *eventCollector, key string) appevent.Event {
	t.Helper()
	deadline := time.After(queueTimeout)
	for {
		for _, e := range collector.of(appevent.EventTaskStarted) {
			if e.Task != nil && e.Task.Key == key {
				return e
			}
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for the started event of %q", key)
		case <-time.After(time.Millisecond):
		}
	}
}

func TestQueuedViewerImageOvertakesOnTheQueue(t *testing.T) {
	st := openStore(t)
	posts, collector, queue := newQueuedMediaPosts(t, st)

	// A held background task occupies the consumer, and a second background
	// task is already waiting, so the interactive download has something to
	// overtake once the holder lets go.
	release := holdConsumer(t, queue)
	queue.Submit(task.Task{Key: "background", Label: "background", Run: func(context.Context, func(int)) error {
		return nil
	}})

	errc := make(chan error, 1)
	go func() {
		_, err := posts.LoadImageForViewer(context.Background(), unmappedImage)
		errc <- err
	}()
	// The submit has no observable signal; the pause lets the interactive
	// download register while the holder keeps the consumer busy.
	time.Sleep(50 * time.Millisecond)

	// The single consumer only reaches the interactive download after the
	// holder returns; draining the interactive channel before the queued
	// background task is the overtake under test.
	close(release)
	waitForStartedTaskByKey(t, collector, imageTaskKey(unmappedImage))

	err := <-errc
	if err == nil {
		t.Fatal("the unmapped image downloaded without any bytes to load")
	}
	fin := waitForFinishedTaskByKey(t, collector, imageTaskKey(unmappedImage))
	if fin.Task.Err == "" || fin.Task.Label != imageTaskLabel {
		t.Fatalf("finished = %+v; want the image label on a reported failure", fin.Task)
	}
	waitForStartedTaskByKey(t, collector, "background")

	// The interactive download landed between the holder and the queued
	// background task.
	var keys []string
	for _, e := range collector.of(appevent.EventTaskStarted) {
		keys = append(keys, e.Task.Key)
	}
	want := []string{"hold", imageTaskKey(unmappedImage), "background"}
	if !slices.Equal(keys, want) {
		t.Fatalf("task keys = %v; want %v", keys, want)
	}
}

func TestQueuedViewerImageAnswersDataURLsSynchronously(t *testing.T) {
	st := openStore(t)
	posts, collector, _ := newQueuedMediaPosts(t, st)

	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(blockedImagePNG)
	image, err := posts.LoadImageForViewer(context.Background(), dataURL)
	if err != nil {
		t.Fatalf("the data URL image failed: %v", err)
	}
	if string(image.Data) != string(blockedImagePNG) || image.ViewerURL != dataURL {
		t.Fatalf("image = %+v; want the decoded data URL bytes", image)
	}
	if tasks := collector.of(appevent.EventTaskStarted); len(tasks) != 0 {
		t.Fatalf("task started events = %+v; want the fast path to stay off the queue", tasks)
	}
}

func TestQueuedViewerImageMergesSameSource(t *testing.T) {
	st := openStore(t)
	posts, collector, queue := newQueuedMediaPosts(t, st)
	release := holdConsumer(t, queue)

	first := make(chan error, 1)
	go func() {
		_, err := posts.LoadImageForViewer(context.Background(), unmappedImage)
		first <- err
	}()
	// The submit has no observable signal; the pause lets the first request
	// register its slot while the holder keeps its task pending.
	time.Sleep(50 * time.Millisecond)

	// The same image is queued: the second request joins it instead of
	// downloading twice.
	second := make(chan error, 1)
	go func() {
		_, err := posts.LoadImageForViewer(context.Background(), unmappedImage)
		second <- err
	}()
	time.Sleep(50 * time.Millisecond)
	close(release)

	if err := <-second; err == nil {
		t.Fatal("the joined request succeeded without any bytes to load")
	}
	<-first
	fin := waitForFinishedTaskByKey(t, collector, imageTaskKey(unmappedImage))
	if fin.Task.Err == "" {
		t.Fatalf("finished = %+v; want the reported cache failure", fin.Task)
	}
	starts := 0
	for _, e := range collector.of(appevent.EventTaskStarted) {
		if e.Task.Key == imageTaskKey(unmappedImage) {
			starts++
		}
	}
	if starts != 1 {
		t.Fatalf("image downloads started %d times; want the second call to join the first", starts)
	}
}

func TestQueuedViewerImageCancelsSupersededDownload(t *testing.T) {
	st := openStore(t)
	posts, collector, queue := newQueuedMediaPosts(t, st)
	release := holdConsumer(t, queue)

	first := make(chan error, 1)
	go func() {
		_, err := posts.LoadImageForViewer(context.Background(), unmappedImage)
		first <- err
	}()
	time.Sleep(50 * time.Millisecond)

	// The viewer moved on to another image: the pending download of the
	// image it left behind is cancelled, and its waiter learns about it.
	second := unmappedImage + "b"
	secondErr := make(chan error, 1)
	go func() {
		_, err := posts.LoadImageForViewer(context.Background(), second)
		secondErr <- err
	}()
	if err := <-first; err == nil {
		t.Fatal("the superseded download reported success")
	}
	fin := waitForFinishedTaskByKey(t, collector, imageTaskKey(unmappedImage))
	if fin.Task.Err != "cancelled" {
		t.Fatalf("finished = %+v; want a cancelled download", fin.Task)
	}

	close(release)
	if err := <-secondErr; err == nil {
		t.Fatal("the second image downloaded without any bytes to load")
	}
}

func TestQueuedViewerImageDroppedTaskInformsWaiters(t *testing.T) {
	st := openStore(t)
	posts, collector, queue := newQueuedMediaPosts(t, st)

	errc := make(chan error, 1)
	go func() {
		_, err := posts.LoadImageForViewer(context.Background(), unmappedImage)
		errc <- err
	}()
	waitForStartedTaskByKey(t, collector, imageTaskKey(unmappedImage))

	// Closing the queue drops the task; the joined waiter must learn why
	// instead of reading a zero image or blocking forever.
	queue.Close()
	if err := <-errc; err == nil {
		t.Fatal("the dropped download reported success")
	}
}

func TestQueuedAttachmentRunsOnTheQueue(t *testing.T) {
	st := openStore(t)
	posts, collector, _ := newQueuedMediaPosts(t, st)

	// The private-address attachment is refused before any request, which
	// keeps the queued task deterministic and offline.
	source := "https://127.0.0.1/ep1.mp3"
	dest := filepath.Join(t.TempDir(), "ep1.mp3")
	key := attachmentTaskKey(source, dest)

	if err := posts.DownloadAttachment(context.Background(), source, dest); err == nil {
		t.Fatal("the refused attachment download reported success")
	}
	fin := waitForFinishedTaskByKey(t, collector, key)
	if fin.Task.Err == "" {
		t.Fatalf("finished = %+v; want the reported refusal", fin.Task)
	}
	if fin.Task.Label != "下载附件：ep1.mp3" {
		t.Fatalf("attachment label = %q; want the suggested file name", fin.Task.Label)
	}
	if len(collector.of(appevent.EventTaskStarted)) == 0 {
		t.Fatal("the attachment never reached the queue")
	}
}

func TestQueuedAttachmentMergesSameTarget(t *testing.T) {
	st := openStore(t)
	posts, collector, queue := newQueuedMediaPosts(t, st)
	release := holdConsumer(t, queue)

	source := "https://127.0.0.1/ep1.mp3"
	dest := filepath.Join(t.TempDir(), "ep1.mp3")
	key := attachmentTaskKey(source, dest)

	first := make(chan error, 1)
	go func() {
		first <- posts.DownloadAttachment(context.Background(), source, dest)
	}()
	// The submit has no observable signal; the pause lets it register
	// while the holder keeps the queue busy.
	time.Sleep(50 * time.Millisecond)

	second := make(chan error, 1)
	go func() {
		second <- posts.DownloadAttachment(context.Background(), source, dest)
	}()
	// The same pause lets the joined save register before the holder lets
	// the queue run the download.
	time.Sleep(50 * time.Millisecond)
	close(release)

	if err := <-first; err == nil {
		t.Fatal("the refused download reported success")
	}
	if err := <-second; err == nil {
		t.Fatal("the joined download reported success")
	}
	fin := waitForFinishedTaskByKey(t, collector, key)
	if fin.Task.Err == "" {
		t.Fatalf("finished = %+v; want the reported refusal", fin.Task)
	}
	// The holder task of the merge window is not one of the downloads.
	starts := 0
	for _, e := range collector.of(appevent.EventTaskStarted) {
		if e.Task.Key == key {
			starts++
		}
	}
	if starts != 1 {
		t.Fatalf("attachment downloads started %d times; want the second save to join the first", starts)
	}
}

func TestQueuedAttachmentKeepsDifferentTargets(t *testing.T) {
	st := openStore(t)
	posts, collector, _ := newQueuedMediaPosts(t, st)

	source := "https://127.0.0.1/ep1.mp3"
	dir := t.TempDir()
	first := make(chan error, 1)
	second := make(chan error, 1)
	go func() {
		first <- posts.DownloadAttachment(context.Background(), source, filepath.Join(dir, "a.mp3"))
	}()
	go func() {
		second <- posts.DownloadAttachment(context.Background(), source, filepath.Join(dir, "b.mp3"))
	}()

	if err := <-first; err == nil {
		t.Fatal("the first download reported success")
	}
	if err := <-second; err == nil {
		t.Fatal("the second download reported success")
	}
	// Different target paths are different downloads even for one address.
	if starts := collector.lenOf(appevent.EventTaskStarted); starts != 2 {
		t.Fatalf("attachment downloads started %d times; want one per target path", starts)
	}
}

func TestAttachmentTaskKeySeparatesTargets(t *testing.T) {
	source := "https://cdn.example.com/ep1.mp3"
	if attachmentTaskKey(source, "/tmp/a") == attachmentTaskKey(source, "/tmp/b") {
		t.Fatal("two target paths shared one download key")
	}
	if attachmentTaskKey(source, "/tmp/a") != imageTaskKey(source)+"@/tmp/a" {
		t.Fatal("the attachment key lost the media key of its address")
	}
	if !strings.HasPrefix(imageTaskKey(source), "media:") {
		t.Fatalf("image key = %q; want the media prefix", imageTaskKey(source))
	}
}

func TestQueuedViewerImageRefusesWithoutMediaCache(t *testing.T) {
	st := openStore(t)

	// A viewer request without a media cache is refused before the queue,
	// matching the plain viewer contract.
	empty := NewPostsWithMediaAndHub(st, nil, nil, nil)
	if _, err := empty.LoadImageForViewer(context.Background(), unmappedImage); err == nil {
		t.Fatal("the viewer answered without a media cache")
	}
}
