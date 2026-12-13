package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain 在 nsgo test -target 下把主线程让给平台。
func TestMain(m *testing.M) { nsgotest.Main(m) }

// TestSmoke 冒烟测试：根函数构建不 panic（完整应用依赖 macOS 剪贴板与托盘 API，测试模式不可用）。
func TestSmoke(t *testing.T) {
	root := func(cx *core.Scope) core.Node {
		return core.Text{Content: "Swallowpaste", TestID: "title"}
	}
	app := nsgotest.Start(t, root)
	if app.Find("id:title").Text == "" {
		t.Fatal("app did not render")
	}
}
