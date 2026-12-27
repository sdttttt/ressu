// Command seed writes a subscription with two posts straight into an E2E
// build's data directory, so the smoke test (scripts/e2e-smoke.py) can
// exercise the reader paths that need articles. Run from the repository
// root:
//
//	go run ./e2e/seed
//
// The directory is the one e2e_automation.go resolves (RESSU_E2E_DATA, or
// the default under os.TempDir). Seeding is idempotent: a feed that is
// already present is reported and left alone. It bypasses the fetch
// pipeline on purpose — safedial refuses loopback addresses in production
// builds, and the local fetch chain is already covered by the httptest
// suites — so the smoke scenario stays deterministic and network-free.
// This is a test tool and never ships in release builds.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	appcore "github.com/sdttttt/ressu/core/app"
)

// seedURL is a placeholder that safedial would reject if anything ever
// fetched it: the seeded feed only ever lives in the database.
const seedURL = "https://e2e.ressu.invalid/smoke.xml"

func main() {
	dir := flag.String("data", filepath.Join(os.TempDir(), "ressu-e2e-data"),
		"E2E user data directory (RESSU_E2E_DATA of the e2e build)")
	flag.Parse()

	st, err := appcore.OpenStore(*dir)
	if err != nil {
		log.Fatalf("seed: open store in %s: %v", *dir, err)
	}
	defer func() { _ = st.Close() }()

	for _, existing := range st.Feeds() {
		if existing.URL == seedURL {
			fmt.Printf("seed: feed %d already present: %s\n", existing.ID, existing.Title)
			return
		}
	}

	feed, err := st.AddFeed(appcore.Feed{
		URL:       seedURL,
		Title:     "E2E Feed",
		SiteURL:   "https://e2e.ressu.invalid/",
		Language:  "en",
		CreatedAt: time.Now(),
	})
	if err != nil {
		log.Fatalf("seed: add feed: %v", err)
	}

	now := time.Now()
	posts := []appcore.Post{
		{
			GUID:        "e2e-smoke-1",
			Title:       "E2E smoke post one",
			URL:         "https://e2e.ressu.invalid/posts/1",
			Author:      "e2e",
			Content:     "<p>Body of the first smoke post.</p>",
			PublishedAt: now.Add(-2 * time.Hour),
		},
		{
			GUID:        "e2e-smoke-2",
			Title:       "E2E smoke post two",
			URL:         "https://e2e.ressu.invalid/posts/2",
			Author:      "e2e",
			Content:     "<p>Body of the second smoke post.</p>",
			PublishedAt: now.Add(-1 * time.Hour),
		},
	}
	added, err := st.MergePosts(feed.ID, posts)
	if err != nil {
		log.Fatalf("seed: merge posts: %v", err)
	}
	if added != len(posts) {
		log.Fatalf("seed: merged %d of %d posts", added, len(posts))
	}
	fmt.Printf("seed: added feed %d (%s) with %d posts\n", feed.ID, feed.Title, added)
}
