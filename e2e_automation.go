// e2e_automation.go ships the automation-plugin build used by the E2E smoke
// test (scripts/e2e-smoke.py, workflow .github/workflows/e2e.yml). Build it
// with:
//
//	go build -tags e2e -ldflags "-X github.com/egoist/mygo.production=1"
//
// after the frontend is built (`bun run build:web`): the webview is loaded
// from disk at startup, relative to the working directory (the repository
// root), so the binary must start there.
//
// The tag keeps the file out of normal and release builds; `mygo build`
// cannot carry it because its production builds add `mygo_noinspector`,
// which compiles the automation plugin down to a stub.
//
// The tag only compiles the automation plugin in — it does not switch the
// app into a test sandbox by itself. Test mode is triggered by the
// MYGO_AUTOMATION environment variable (the same one the plugin listens
// on), so an e2e binary launched without it behaves exactly like a normal
// build: real name, real data directories, harmless to run by mistake.
package main

import (
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	// The automation plugin listens on the socket named by MYGO_AUTOMATION
	// and serves the JSON protocol the smoke test drives the app with.
	_ "github.com/egoist/mygo/plugins/automation"
)

func init() {
	// The frontend mirrors what `mygo build` embeds: the built webview as
	// the mygo://localhost frontend, which a plain `go build` leaves unset.
	// It is loaded from disk at startup instead of //go:embed'ed: the
	// embed directive resolved against webview/dist, a build artifact
	// absent from git, so even `go list -deps` failed on a clean checkout
	// ("pattern all:webview/dist: no matching files found") and broke CI
	// far from anything e2e-related. The smoke script starts the binary
	// from the repository root, where `bun run build:web` has left dist.
	mygo.SetFrontend(os.DirFS("webview/dist"))

	// Test isolation only kicks in when MYGO_AUTOMATION is set — the same
	// condition under which the automation plugin listens on its socket.
	// Without the variable the e2e binary is indistinguishable from a
	// normal build, so accidentally launching it is harmless.
	if os.Getenv("MYGO_AUTOMATION") != "" {
		// The single-instance lock is keyed by the application name: rename
		// the E2E instance so it never collides with a Ressu the user is
		// running.
		mygo.App.SetName("Ressu e2e")

		// Keep the smoke test's data out of the user's profile: bbolt opens
		// its database in the user data directory, and the window state
		// persists there too. A prior run's directory is reused, so a feed
		// seeded by e2e/seed survives across smoke runs.
		dir := os.Getenv("RESSU_E2E_DATA")
		if dir == "" {
			dir = filepath.Join(os.TempDir(), "ressu-e2e-data")
		}
		mygo.App.SetPath(mygo.PathUserData, dir)
		mygo.App.SetPath(mygo.PathCache, filepath.Join(dir, "cache"))
		mygo.App.SetPath(mygo.PathLogs, filepath.Join(dir, "logs"))
	}
}
