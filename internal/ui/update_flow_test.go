package ui

// 更新流程回归测试（r61）：①结果行点击打开更新对话框 ②检查失败结果可见（不卡「检查中」）
// ③内嵌 nsgo.yaml 版本显示 ④面板显示自动检查 + 页脚更新 badge。
// 复用 update_dialog_test.go 的 mock 基建。

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
	"github.com/thking/swallowpaste/internal/updater"
)

// releaseFixture 测试用发布信息（新版本 v0.1.3，含三平台资产）。
func releaseFixture() *updater.ReleaseInfo {
	return &updater.ReleaseInfo{
		TagName: "v0.1.3",
		HTMLURL: "https://github.com/Qithking/Swallowpaste/releases/tag/v0.1.3",
		Body:    "Bug 修复与性能改进",
		Assets: []updater.Asset{
			{Name: "macos.dmg", URL: "https://example.com/macos.dmg", Size: 14000000, Platform: "macos_universal"},
			{Name: "windows-setup.exe", URL: "https://example.com/windows-setup.exe", Size: 14000000, Platform: "windows_x64"},
			{Name: "linux.AppImage", URL: "https://example.com/linux.AppImage", Size: 14000000, Platform: "linux_x64"},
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
		return core.View{Children: []core.Node{check}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Press("id:checkUpdate")
	settleFor(app, func() bool { return st.updResult.Get().Text != "检查中…" })

	if !app.Exists("text:检查失败：connect timeout") {
		t.Fatalf("检查失败后结果行应显示失败原因，实际 updResult=%+v", st.updResult.Get())
	}
}

// TestResultRowOpensUpdateDialog 发现新版本的结果行点击后应重新打开更新对话框
// （而非打开 GitHub 发布页）。
func TestResultRowOpensUpdateDialog(t *testing.T) {
	SetEmbeddedVersion("0.1.2")
	t.Cleanup(func() { SetEmbeddedVersion("") })

	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.updater = &updater.Updater{Checker: &mockChecker{info: releaseFixture()}}
		_, check := st.aboutControls()
		return core.View{Children: []core.Node{check}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Press("id:checkUpdate")
	settleFor(app, func() bool { return st.update.dialog != nil })

	// 检查更新发现新版本会自动弹对话框（现有行为）——先关掉，再专门验证结果行点击
	app.Post(func() { st.closeUpdateDialog() })
	app.Settle()

	app.Press("id:updateResult")
	app.Settle()

	if st.update.dialog == nil {
		t.Fatal("点击结果行应重新打开更新窗口")
	}
}

// TestEmbeddedVersionShown 内嵌 nsgo.yaml 版本后，开发构建也应显示真实版本号
// （与 GitHub 发布 tag 同源），而非「开发版」。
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
// （版本基准与 GitHub tag 同源）。
func TestCheckUpdateWithEmbeddedVersion(t *testing.T) {
	SetEmbeddedVersion("0.1.2")
	t.Cleanup(func() { SetEmbeddedVersion("") })

	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.updater = &updater.Updater{Checker: &mockChecker{info: releaseFixture()}}
		_, check := st.aboutControls()
		return core.View{Children: []core.Node{check}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Press("id:checkUpdate")
	settleFor(app, func() bool { return st.update.dialog != nil })

	if st.updResult.Get().Version != "v0.1.3" {
		t.Fatalf("内嵌版本后检查更新应发现新版本, got %+v", st.updResult.Get())
	}
}

// TestAutoCheckOnPanelShown 开启自动检查更新后，面板显示应静默检查；发现新版本不直接弹独立更新窗口
// （新窗口抢焦点会触发主面板 HideOnBlur 收起，r133），仅更新页脚版本号 badge。
func TestAutoCheckOnPanelShown(t *testing.T) {
	SetEmbeddedVersion("0.1.2")
	t.Cleanup(func() { SetEmbeddedVersion("") })

	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.s.CheckForUpdatesAuto = true
		st.updater = &updater.Updater{Checker: &mockChecker{info: releaseFixture()}}
		return core.View{Children: []core.Node{}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Post(func() { st.autoCheckUpdate() })
	settleFor(app, func() bool { return st.updResult.Get().Version != "" })

	if st.updResult.Get().Version != "v0.1.3" {
		t.Fatalf("自动检查应记录新版本号, got %+v", st.updResult.Get())
	}
	if st.update.dialog != nil {
		t.Fatal("自动检查发现新版本不应直接弹独立更新窗口（会收起主面板）")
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
		return core.View{Children: []core.Node{}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Post(func() { st.autoCheckUpdate() })
	app.Settle()

	if st.updResult.Get().Version != "" {
		t.Fatal("未开启自动检查不应发起检查请求")
	}
}

// TestFooterUpdateBadge 页脚「关于」行右侧显示「当前版本 -> 新版本」，点新版本号打开更新窗口，点「关于」仍打开关于窗口。
func TestFooterUpdateBadge(t *testing.T) {
	SetEmbeddedVersion("0.1.2")
	t.Cleanup(func() { SetEmbeddedVersion("") })

	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.s.ShowFooter = true
		// 预置发现新版本后的状态
		st.updResult.Set(updateResult{Text: "发现新版本 v0.1.3", Version: "v0.1.3", Release: releaseFixture()})
		return core.View{Children: []core.Node{st.buildFooter(cx)}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	if !app.Exists("text:v0.1.2") {
		t.Fatalf("页脚「关于」行应显示当前版本号（带 v 前缀），实际 %s", app.Texts())
	}
	if !app.Exists("text:->") {
		t.Fatal("发现新版本时页脚应显示「当前版本 -> 新版本」分隔符")
	}
	if !app.Exists("text:v0.1.3") {
		t.Fatal("发现新版本时页脚应显示新版本号（保留 tag 的 v 前缀）")
	}

	app.Press("id:footerUpdateBadge")
	app.Settle()

	if st.update.dialog == nil {
		t.Fatal("点击新版本号应打开更新窗口")
	}
}

// TestFooterVersionNoUpdate 无新版本时页脚只显示当前版本号，不出现可点击的更新入口。
func TestFooterVersionNoUpdate(t *testing.T) {
	SetEmbeddedVersion("0.1.2")
	t.Cleanup(func() { SetEmbeddedVersion("") })

	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.s.ShowFooter = true
		st.updResult.Set(updateResult{Text: "已是最新版本"})
		return core.View{Children: []core.Node{st.buildFooter(cx)}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	if !app.Exists("text:v0.1.2") {
		t.Fatalf("页脚应显示当前版本号（带 v 前缀），实际 %s", app.Texts())
	}
	if app.Exists("text:->") || app.Exists("id:footerUpdateBadge") {
		t.Fatal("无新版本时不应出现「-> 新版本」更新入口")
	}
}

// TestUpdateChannelChangeRebuildsChecker（r80）设置中切换更新通道保存后，reloadSettings
// 应按新通道重建检查器并同步通道快照。修复前：Checker 仅在应用启动时创建一次，
// 运行中改通道检查/下载仍走旧通道，需重启应用才生效（下载 URL 由检查结果携带通道前缀）。
func TestUpdateChannelChangeRebuildsChecker(t *testing.T) {
	// 隔离 HOME 目录，避免写入真实用户配置
	isolateUserConfigDir(t)

	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 20)
		t.Cleanup(func() { st.store.Close() }) // Windows 上须关闭 db 句柄释放文件锁
		// 模拟 app.go 启动注入：Checker 按启动时刻的通道（github）创建
		st.updater = &updater.Updater{Checker: updater.NewChecker("github", "stable"), Channel: "github"}
		return core.View{Children: []core.Node{}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	// 模拟偏好设置把通道切为 proxy 并保存：写盘 → reloadSettings，检查器应重建
	app.Post(func() {
		s := settings.Load()
		s.UpdateChannel = "proxy"
		if err := settings.Save(s); err != nil {
			t.Fatalf("保存设置失败: %v", err)
		}
		old := st.updater.Checker
		st.reloadSettings()
		if st.updater.Channel != "proxy" {
			t.Fatalf("通道切为 proxy 并 reloadSettings 后，通道快照应为 proxy，实际 %q", st.updater.Channel)
		}
		if st.updater.Checker == old {
			t.Fatal("通道变更后检查器应按新通道重建，实际未重建")
		}
	})
	app.Settle()

	// 切回 github 同样重建
	app.Post(func() {
		s := settings.Load()
		s.UpdateChannel = "github"
		if err := settings.Save(s); err != nil {
			t.Fatalf("保存设置失败: %v", err)
		}
		old := st.updater.Checker
		st.reloadSettings()
		if st.updater.Channel != "github" || st.updater.Checker == old {
			t.Fatalf("通道切回 github 后应重建检查器：channel=%q", st.updater.Channel)
		}
	})
	app.Settle()
}
