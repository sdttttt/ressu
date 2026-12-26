package event

import (
	"sync"
	"testing"
	"time"

	appstatus "github.com/sdttttt/ressu/core/internal/status"
	"github.com/sdttttt/ressu/core/internal/store"
)

func TestEventValidate(t *testing.T) {
	syncState := &appstatus.SyncState{Active: true, Total: 1}
	feeds := &appstatus.FeedsSnapshot{}
	appearance := &Appearance{Theme: "system", FontSize: "medium"}
	prefs := &store.Prefs{}
	selection := &Selection{}
	posts := &PostsChanged{}
	postSelection := &PostSelection{FeedID: 1, GUID: "first"}
	post := &store.PostSummary{FeedID: 1, GUID: "first", Read: true}

	tests := []struct {
		name  string
		event Event
		valid bool
	}{
		{"snapshot", Event{EID: EventStateSnapshot, Sync: syncState, Feeds: feeds, Appearance: appearance, Selection: selection}, true},
		{"sync started", Event{EID: EventSyncStarted, Sync: syncState}, true},
		{"sync progress", Event{EID: EventSyncProgress, Sync: syncState}, true},
		{"sync finished", Event{EID: EventSyncFinished, Sync: syncState}, true},
		{"feeds", Event{EID: EventFeedsChanged, Feeds: feeds}, true},
		{"posts", Event{EID: EventPostsChanged, Posts: posts}, true},
		{"tags", Event{EID: EventTagsChanged, Tags: &TagsChanged{Tags: []store.Tag{{ID: 1, Name: "Go"}}}}, true},
		{"appearance", Event{EID: EventAppearanceChanged, Appearance: appearance}, true},
		{"prefs", Event{EID: EventPrefsChanged, Prefs: prefs}, true},
		{"selection", Event{EID: EventSelectionChanged, Selection: selection}, true},
		{"post selected", Event{EID: EventPostSelected, PostSelection: postSelection, Post: post}, true},
		{"post updated", Event{EID: EventPostUpdated, Post: post}, true},
		{"post fulltext", Event{EID: EventPostFullText, FullText: &FullText{FeedID: 1, GUID: "g", Content: "c"}}, true},
		{"task started", Event{EID: EventTaskStarted, Task: &TaskState{Key: "refresh"}}, true},
		{"task progress", Event{EID: EventTaskProgress, Task: &TaskState{Key: "refresh", Done: 1, Total: 3}}, true},
		{"task finished", Event{EID: EventTaskFinished, Task: &TaskState{Key: "refresh", Total: 3, Err: "cancelled"}}, true},
		{"missing sync", Event{EID: EventSyncStarted}, false},
		{"missing feeds", Event{EID: EventFeedsChanged}, false},
		{"missing posts", Event{EID: EventPostsChanged}, false},
		{"missing tags", Event{EID: EventTagsChanged}, false},
		{"missing appearance", Event{EID: EventAppearanceChanged}, false},
		{"missing prefs", Event{EID: EventPrefsChanged}, false},
		{"missing selection", Event{EID: EventSelectionChanged}, false},
		{"missing post selected", Event{EID: EventPostSelected}, false},
		{"empty post selection", Event{EID: EventPostSelected, PostSelection: &PostSelection{FeedID: 1}}, false},
		{"post selected without summary", Event{EID: EventPostSelected, PostSelection: postSelection}, false},
		{"missing post updated", Event{EID: EventPostUpdated}, false},
		{"empty post update", Event{EID: EventPostUpdated, Post: &store.PostSummary{FeedID: 1}}, false},
		{"missing post fulltext", Event{EID: EventPostFullText}, false},
		{"empty post fulltext", Event{EID: EventPostFullText, FullText: &FullText{FeedID: 1}}, false},
		{"missing task", Event{EID: EventTaskStarted}, false},
		{"empty task key", Event{EID: EventTaskFinished, Task: &TaskState{}}, false},
		{"unknown", Event{EID: EventID("unknown")}, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.event.Validate()
			if test.valid && err != nil {
				t.Fatalf("Validate() = %v", err)
			}
			if !test.valid && err == nil {
				t.Fatal("Validate() = nil, want an error")
			}
		})
	}
}

func TestHubUpdatesModelAndStampsEvents(t *testing.T) {
	model := appstatus.New("1.2.3")
	var (
		mu      sync.Mutex
		emitted []Event
	)
	hub := NewHub(model, func(e Event) error {
		mu.Lock()
		defer mu.Unlock()
		emitted = append(emitted, e)
		return nil
	})
	now := time.Date(2026, time.November, 9, 12, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	hub.now = func() time.Time { return now }

	hub.FeedsChanged(appstatus.FeedsSnapshot{
		Feeds:  []store.Feed{{ID: 1, Title: "A"}},
		Unread: 3,
	})
	hub.SelectionChanged(1)
	hub.PostSelected(
		appstatus.PostSelection{FeedID: 1, GUID: "first"},
		store.PostSummary{FeedID: 1, GUID: "first", Title: "First", Read: false},
		1,
	)
	hub.PostUpdated(store.PostSummary{FeedID: 1, GUID: "first", Read: true, Starred: true})
	hub.PostsChanged(PostsChanged{FeedID: 1, New: 2})
	hub.AppearanceChanged(store.ThemeSepia, store.FontSizeLarge, store.FontFamilyMono)
	hub.PrefsChanged(store.Prefs{
		Theme:     store.ThemeSepia,
		FontSize:  store.FontSizeLarge,
		PaneSizes: []int{18, 30},
	})
	hub.SyncStarted(appstatus.SyncState{Active: true, Total: 2})
	hub.SyncProgress(appstatus.SyncState{Active: true, Done: 1, Total: 2, FeedID: 1, Feed: "A"})
	hub.PublishSnapshot()

	if len(emitted) != 10 {
		t.Fatalf("emitted = %d events", len(emitted))
	}
	for i, e := range emitted {
		if e.Revision != uint64(i+1) {
			t.Errorf("event %d revision = %d", i, e.Revision)
		}
		if !e.OccurredAt.Equal(now.UTC()) {
			t.Errorf("event %d time = %s, want %s", i, e.OccurredAt, now.UTC())
		}
	}

	postSelectionEvent := emitted[2]
	if postSelectionEvent.EID != EventPostSelected || postSelectionEvent.PostSelection == nil ||
		postSelectionEvent.PostSelection.GUID != "first" || postSelectionEvent.Direction != 1 ||
		postSelectionEvent.Post == nil || postSelectionEvent.Post.Title != "First" {
		t.Fatalf("post selection event = %+v", postSelectionEvent)
	}
	postEvent := emitted[3]
	if postEvent.EID != EventPostUpdated || postEvent.Post == nil || !postEvent.Post.Starred {
		t.Fatalf("post update event = %+v", postEvent)
	}

	prefsEvent := emitted[6]
	if prefsEvent.EID != EventPrefsChanged || prefsEvent.Prefs == nil ||
		prefsEvent.Prefs.Theme != store.ThemeSepia {
		t.Fatalf("prefs event = %+v", prefsEvent)
	}
	if len(prefsEvent.Prefs.PaneSizes) != 2 || prefsEvent.Prefs.PaneSizes[0] != 18 {
		t.Fatalf("prefs pane sizes = %v; want [18 30]", prefsEvent.Prefs.PaneSizes)
	}

	snapshot := emitted[9]
	if snapshot.EID != EventStateSnapshot || snapshot.Sync == nil || snapshot.Feeds == nil ||
		snapshot.Appearance == nil || snapshot.Selection == nil {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.Sync.Done != 1 || snapshot.Sync.Total != 2 {
		t.Errorf("snapshot sync = %+v", snapshot.Sync)
	}
	if len(snapshot.Feeds.Feeds) != 1 || snapshot.Feeds.Unread != 3 {
		t.Errorf("snapshot feeds = %+v", snapshot.Feeds)
	}
	if snapshot.Appearance.Theme != store.ThemeSepia ||
		snapshot.Appearance.FontSize != store.FontSizeLarge ||
		snapshot.Appearance.UIFontFamily != store.FontFamilyMono {
		t.Errorf("snapshot appearance = %+v", snapshot.Appearance)
	}
	if snapshot.Selection.FeedID != 1 {
		t.Errorf("snapshot selection = %+v", snapshot.Selection)
	}
	if snapshot.Posts != nil || snapshot.Tags != nil || snapshot.Prefs != nil ||
		snapshot.PostSelection != nil || snapshot.Post != nil || snapshot.Task != nil {
		t.Errorf("snapshot carried transient state: %+v", snapshot)
	}

	modelSnapshot := model.Snapshot()
	if modelSnapshot.CurrentFeedID != 1 || modelSnapshot.FeedCount != 1 ||
		modelSnapshot.Unread != 3 || modelSnapshot.Sync.Done != 1 {
		t.Errorf("model snapshot = %+v", modelSnapshot)
	}
	if modelSnapshot.CurrentPost.GUID != "first" || !modelSnapshot.Post.Read ||
		modelSnapshot.PostVersion != 1 || modelSnapshot.PostsVersion != 1 {
		t.Errorf("model post state = %+v", modelSnapshot)
	}
	if modelSnapshot.SelectedPost.GUID != "first" || !modelSnapshot.SelectedPost.Read ||
		!modelSnapshot.SelectedPost.Starred {
		t.Errorf("model selected post = %+v", modelSnapshot.SelectedPost)
	}
	if modelSnapshot.SidebarCollapsed || modelSnapshot.SidebarPercent != 18 {
		t.Errorf("model layout = %+v; want docked 18%%", modelSnapshot)
	}
}

func TestHubSerializesConcurrentPublishes(t *testing.T) {
	model := appstatus.New("1.0.0")
	var emitted []Event
	hub := NewHub(model, func(e Event) error {
		emitted = append(emitted, e)
		return nil
	})

	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			hub.SyncProgress(appstatus.SyncState{Active: true, Total: 1})
		}()
	}
	wg.Wait()

	if len(emitted) != 20 {
		t.Fatalf("emitted = %d events", len(emitted))
	}
	for i, e := range emitted {
		if e.Revision != uint64(i+1) {
			t.Fatalf("event %d revision = %d", i, e.Revision)
		}
	}
}

func TestHubRejectsInvalidEvent(t *testing.T) {
	model := appstatus.New("1.0.0")
	emitted := 0
	hub := NewHub(model, func(Event) error {
		emitted++
		return nil
	})

	hub.Publish(Event{EID: EventFeedsChanged})

	if emitted != 0 {
		t.Fatalf("emitted = %d invalid events", emitted)
	}
	if snapshot := model.Snapshot(); snapshot.FeedCount != 0 {
		t.Errorf("invalid event changed the model: %+v", snapshot)
	}
}

func TestHubPublishesTagsChanged(t *testing.T) {
	var emitted []Event
	hub := NewHub(nil, func(e Event) error {
		emitted = append(emitted, e)
		return nil
	})

	tags := []store.Tag{{ID: 1, Name: "Go", Color: "blue", Keywords: []string{"golang"}}}
	hub.TagsChanged(tags)

	if len(emitted) != 1 {
		t.Fatalf("emitted = %d events", len(emitted))
	}
	e := emitted[0]
	if e.EID != EventTagsChanged || e.Tags == nil ||
		len(e.Tags.Tags) != 1 || e.Tags.Tags[0].Name != "Go" {
		t.Fatalf("tags changed event = %+v", e)
	}
	if e.Revision != 1 {
		t.Errorf("revision = %d, want 1", e.Revision)
	}
}

func TestHubPublishesTaskEvents(t *testing.T) {
	var emitted []Event
	hub := NewHub(nil, func(e Event) error {
		emitted = append(emitted, e)
		return nil
	})

	hub.TaskStarted(TaskState{Key: "refresh", Label: "Refreshing", Total: 3})
	hub.TaskProgress(TaskState{Key: "refresh", Label: "Refreshing", Done: 1, Total: 3})
	hub.TaskFinished(TaskState{Key: "refresh", Label: "Refreshing", Done: 3, Total: 3})

	if len(emitted) != 3 {
		t.Fatalf("emitted = %d events", len(emitted))
	}
	wantEIDs := []EventID{EventTaskStarted, EventTaskProgress, EventTaskFinished}
	for i, e := range emitted {
		if e.EID != wantEIDs[i] {
			t.Errorf("event %d eid = %q; want %q", i, e.EID, wantEIDs[i])
		}
		if e.Task == nil || e.Task.Key != "refresh" || e.Task.Label != "Refreshing" {
			t.Errorf("event %d task state = %+v", i, e.Task)
		}
		if e.Revision != uint64(i+1) {
			t.Errorf("event %d revision = %d; want %d", i, e.Revision, i+1)
		}
	}
	if emitted[1].Task.Done != 1 {
		t.Errorf("progress done = %d; want 1", emitted[1].Task.Done)
	}
	if emitted[2].Task.Done != 3 || emitted[2].Task.Err != "" {
		t.Errorf("finished state = %+v; want done 3 without error", emitted[2].Task)
	}
}

func TestHubMirrorsTaskIntoModel(t *testing.T) {
	model := appstatus.New("1.2.3")
	hub := NewHub(model, nil)

	hub.TaskStarted(TaskState{Key: "import", Label: "Importing", Total: 5})
	snapshot := model.Snapshot()
	if snapshot.Task == nil || snapshot.Task.Key != "import" ||
		snapshot.Task.Label != "Importing" || snapshot.Task.Done != 0 || snapshot.Task.Total != 5 {
		t.Fatalf("started task = %+v; want import Importing 0/5", snapshot.Task)
	}

	hub.TaskProgress(TaskState{Key: "import", Label: "Importing", Done: 2, Total: 7})
	if snapshot = model.Snapshot(); snapshot.Task == nil || snapshot.Task.Done != 2 || snapshot.Task.Total != 7 {
		t.Fatalf("progress task = %+v; want done 2 of 7", snapshot.Task)
	}

	hub.TaskFinished(TaskState{Key: "import", Label: "Importing", Done: 7, Total: 7, Err: "boom"})
	if snapshot = model.Snapshot(); snapshot.Task != nil {
		t.Fatalf("finished kept a task in the mirror: %+v", snapshot.Task)
	}
}

func TestHubSeedsStoredTagsIntoFreshModel(t *testing.T) {
	model := appstatus.New("1.2.3")
	hub := NewHub(model, func(Event) error { return nil })

	if snapshot := model.Snapshot(); len(snapshot.Tags) != 0 {
		t.Fatalf("fresh model tags = %+v, want none", snapshot.Tags)
	}

	tags := []store.Tag{
		{ID: 1, Name: "Go", Color: "blue", Keywords: []string{"golang"}},
		{ID: 2, Name: "Life", Color: "green"},
	}
	hub.TagsChanged(tags)

	snapshot := model.Snapshot()
	if len(snapshot.Tags) != len(tags) ||
		snapshot.Tags[0].ID != 1 || snapshot.Tags[1].ID != 2 {
		t.Fatalf("seeded tags = %+v, want %d tags", snapshot.Tags, len(tags))
	}
}

func TestHubRoutesFeedAndTagSelection(t *testing.T) {
	model := appstatus.New("1.2.3")
	var emitted []Event
	hub := NewHub(model, func(e Event) error {
		emitted = append(emitted, e)
		return nil
	})

	hub.TagSelectionChanged(5)
	if len(emitted) != 1 || emitted[0].EID != EventSelectionChanged {
		t.Fatalf("tag selection event = %+v", emitted)
	}
	if emitted[0].Selection.FeedID != 0 || emitted[0].Selection.TagID != 5 {
		t.Fatalf("tag selection payload = %+v; want {0 5}", emitted[0].Selection)
	}
	if model.Snapshot().CurrentTagID != 5 || model.Snapshot().CurrentFeedID != 0 {
		t.Fatalf("tag selection = (%d, %d); want (0, 5)",
			model.Snapshot().CurrentFeedID, model.Snapshot().CurrentTagID)
	}

	hub.SelectionChanged(1)
	if model.Snapshot().CurrentFeedID != 1 || model.Snapshot().CurrentTagID != 0 {
		t.Fatalf("feed selection = (%d, %d); want (1, 0)",
			model.Snapshot().CurrentFeedID, model.Snapshot().CurrentTagID)
	}

	hub.PublishSnapshot()
	snapshot := emitted[len(emitted)-1]
	if snapshot.EID != EventStateSnapshot || snapshot.Selection == nil ||
		snapshot.Selection.FeedID != 1 || snapshot.Selection.TagID != 0 {
		t.Fatalf("snapshot selection = %+v; want {1 0}", snapshot.Selection)
	}
}
