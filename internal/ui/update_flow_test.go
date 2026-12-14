package ui

// 更新流程回归测试（r61）：①结果行点击打开更新对话框 ②检查失败结果可见（不卡「检查中」）
// ③内嵌 nsgo.yaml 版本显示 ④面板显示自动检查 + 页脚更新 badge。
// 复用 update_dialog_test.go 的 mock 基建。

import (
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/updater"
)

// releaseFixture 测试用发布信息（新版本 v0.1.3，macOS 资产）。
func releaseFixture() *updater.ReleaseInfo {
	return &updater.ReleaseInfo{
		TagName: "v0.1.3",
		HTMLURL: "https://github.com/Qithking/Swallowpaste/releases/tag/v0.1.3",
		Body:    "Bug 修复与性能改进",
		Assets: []updater.Asset{
			{Name: "macos.dmg", URL: "https://example.com/macos.dmg", Size: 14000000, Platform: "macos_universal"},
		},
	}
}

// settleFor 等待异步 goroutine 完成并消化 Post 回调（至条件满足或超时）。
// 每轮带真实 sleep 让出调度：checkUpdate 在后台 goroutine 里跑 Check 并经 Post
// 回主线程，CI 慢调度下纯 Settle 循环全速空转可能先于 goroutine 完成耗尽（v0.1.3
// CI 上 TestAutoCheckOnPanelShown 偶发零值失败即此因），sleep 给 goroutine 调度机会。
// 等不到时直接返回，由调用方断言给出具体失败原因。
func settleFor(app *nsgotest.App, cond func() bool) {
	deadline := time.Now().Add(time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			return
		}
		app.Settle()
		time.Sleep(time.Millisecond)
	}
}

// TestCheckUpdateFailureShowsResult 设置页点检查更新，检查失败（网络错误）后结果行
// 应显示失败原因而不是停留在「检查中」（用户报告：永远停在检查中）。
func TestCheckUpdateFailureShowsResult(t *testing.T) {
	SetEmbeddedVersion("0.1.2")
	t.Cleanup(func() { SetEmbeddedVersion("") })

	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.updater = &updater.Updater{Checker: &mockChecker{err: errors.New("connect timeout")}}
		// 模拟设置页「关于」分组内容 + 更新对话框挂载点
		_, check := st.aboutControls()
		return core.View{Children: []core.Node{check, st.mountUpdateDialog()}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Press("id:checkUpdate")
	settleFor(app, func() bool { return st.updResult.Get().Text != "检查中…" })

	if !app.Exists("text:检查失败：connect timeout") {
		t.Fatalf("检查失败后结果行应显示失败原因，实际 updResult=%+v", st.updResult.Get())
	}
}

// TestResultRowOpensUpdateDialog 发现新版本的结果行点击后应重新打开更新对话框
//（而非打开 GitHub 发布页）。
func TestResultRowOpensUpdateDialog(t *testing.T) {
	SetEmbeddedVersion("0.1.2")
	t.Cleanup(func() { SetEmbeddedVersion("") })

	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.updater = &updater.Updater{Checker: &mockChecker{info: releaseFixture()}}
		_, check := st.aboutControls()
		return core.View{Children: []core.Node{check, st.mountUpdateDialog()}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Press("id:checkUpdate")
	settleFor(app, func() bool { return st.updateDialog != nil })

	// 检查更新发现新版本会自动弹对话框（现有行为）——先关掉，再专门验证结果行点击
	app.Post(func() { st.closeUpdateDialog() })
	app.Settle()

	app.Press("id:updateResult")
	app.Settle()

	if st.updateDialog == nil || !st.updateDialog.open.Get() {
		t.Fatal("点击结果行应重新打开更新对话框")
	}
}

// TestEmbeddedVersionShown 内嵌 nsgo.yaml 版本后，开发构建也应显示真实版本号
//（与 GitHub 发布 tag 同源），而非「开发版」。
func TestEmbeddedVersionShown(t *testing.T) {
	SetEmbeddedVersion("0.1.2")
	t.Cleanup(func() { SetEmbeddedVersion("") })

	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		ver, _ := st.aboutControls()
		return core.View{Children: []core.Node{ver}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	if !app.Exists("text:版本 0.1.2") {
		t.Fatal("应显示内嵌的 nsgo.yaml 版本号，而非「开发版」")
	}
}

// TestCheckUpdateWithEmbeddedVersion 内嵌版本后开发构建也具备检查更新能力
//（版本基准与 GitHub tag 同源）。
func TestCheckUpdateWithEmbeddedVersion(t *testing.T) {
	SetEmbeddedVersion("0.1.2")
	t.Cleanup(func() { SetEmbeddedVersion("") })

	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.updater = &updater.Updater{Checker: &mockChecker{info: releaseFixture()}}
		_, check := st.aboutControls()
		return core.View{Children: []core.Node{check, st.mountUpdateDialog()}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Press("id:checkUpdate")
	settleFor(app, func() bool { return st.updateDialog != nil })

	if st.updResult.Get().Version != "v0.1.3" {
		t.Fatalf("内嵌版本后检查更新应发现新版本, got %+v", st.updResult.Get())
	}
}

// TestAutoCheckOnPanelShown 开启自动检查更新后，面板显示应静默检查并在发现新版本时
// 弹出更新确认对话框；静默模式不显示「检查中」。
func TestAutoCheckOnPanelShown(t *testing.T) {
	SetEmbeddedVersion("0.1.2")
	t.Cleanup(func() { SetEmbeddedVersion("") })

	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.s.CheckForUpdatesAuto = true
		st.updater = &updater.Updater{Checker: &mockChecker{info: releaseFixture()}}
		return core.View{Children: []core.Node{st.mountUpdateDialog()}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Post(func() { st.autoCheckUpdate() })
	settleFor(app, func() bool { return st.updateDialog != nil })

	if st.updResult.Get().Version != "v0.1.3" {
		t.Fatalf("自动检查应记录新版本号, got %+v", st.updResult.Get())
	}
	if st.updateDialog == nil || !st.updateDialog.open.Get() {
		t.Fatal("发现新版本应弹出更新确认对话框")
	}
	if app.Exists("text:检查中…") {
		t.Fatal("自动检查应为静默模式，不显示「检查中」")
	}
}

// TestAutoCheckDisabled 未开启自动检查设置时不发起检查。
func TestAutoCheckDisabled(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.s.CheckForUpdatesAuto = false
		st.updater = &updater.Updater{Checker: &mockChecker{info: releaseFixture()}}
		return core.View{Children: []core.Node{st.mountUpdateDialog()}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Post(func() { st.autoCheckUpdate() })
	app.Settle()

	if st.updResult.Get().Version != "" {
		t.Fatal("未开启自动检查不应发起检查请求")
	}
}

// TestFooterUpdateBadge 发现新版本后主面板页脚「关于」后应显示版本号 badge，
// 点击 badge 打开更新对话框；「关于」文字本身仍打开关于窗口。
func TestFooterUpdateBadge(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.s.ShowFooter = true
		// 预置发现新版本后的状态
		st.updResult.Set(updateResult{Text: "发现新版本 v0.1.3", Version: "v0.1.3", Release: releaseFixture()})
		return core.View{Children: []core.Node{st.buildFooter(cx), st.mountUpdateDialog()}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	if !app.Exists("text:v0.1.3") {
		t.Fatal("页脚「关于」后应显示新版本号 badge")
	}

	app.Press("id:footerUpdateBadge")
	app.Settle()

	if st.updateDialog == nil || !st.updateDialog.open.Get() {
		t.Fatal("点击版本号 badge 应打开更新对话框")
	}
}
