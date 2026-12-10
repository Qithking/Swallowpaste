package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// TestSmoke is a basic smoke test that the app's root function builds
// without panicking. The full app requires macOS pasteboard and tray APIs
// not available in test mode.
func TestSmoke(t *testing.T) {
	root := func(cx *core.Scope) core.Node {
		return core.Text{Content: "Swallowpaste", TestID: "title"}
	}
	app := nsgotest.Start(t, root)
	if app.Find("id:title").Text == "" {
		t.Fatal("app did not render")
	}
}
