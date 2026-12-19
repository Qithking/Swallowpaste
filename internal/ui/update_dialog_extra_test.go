package ui

// 更新窗口状态机补充单测：retryDownload、closeUpdateDialog 无窗口分支、abortDownload 幂等、
// cancelDownload 复位、resizeUpdateWin 钳制/去重/兜底、startDownload 防重入与无 downloader 拦截。
// 复用 update_dialog_test.go 的 mock 基建（mockDownloader/mockInstaller/mockRestarter/releaseFixture）。

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/updater"
)

// newUpdateDialogOnlyState 构造仅含更新窗口所需字段的 PopupState（不挂 UI 树）。
func newUpdateDialogOnlyState(cx *core.Scope) *PopupState {
	return &PopupState{
		cx:     cx,
		update: popupUpdateState{sig: core.NewSignal(cx, false)},
		deps:   &mockPlatformDeps{},
	}
}

// TestRetryDownloadNoDialog 无对话框时 retryDownload 安全 no-op。
func TestRetryDownloadNoDialog(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() { st.retryDownload() })
	app.Settle()
	if st.update.dialog != nil {
		t.Fatal("无对话框时 retryDownload 不应创建对话框")
	}
}

// TestRetryDownloadTriggersDownload 出错状态下 retryDownload 应委托 startDownload 重新下载。
func TestRetryDownloadTriggersDownload(t *testing.T) {
	dl := &mockDownloader{path: "/tmp/retry.dmg"}
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		st.updater = &updater.Updater{Downloader: dl}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() {
		st.ensureUpdateDialog(releaseFixture())
		st.update.dialog.phase.Set(phaseError) // 出错态
		st.retryDownload()
	})
	settleFor(app, func() bool { return st.update.dialog != nil && st.update.dialog.phase.Get() == phaseReady })
	if st.update.dialog.phase.Get() != phaseReady {
		t.Fatalf("retryDownload 后应进入 phaseReady, got %v", st.update.dialog.phase.Get())
	}
}

// TestCloseUpdateDialogNoWindow 窗口未建立时 closeUpdateDialog 仅清理状态不 panic。
func TestCloseUpdateDialogNoWindow(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() {
		st.ensureUpdateDialog(releaseFixture())
	})
	app.Settle()
	// aw.win 仍为 nil（未 openWithScope）：走仅清理状态分支
	app.Post(func() { st.closeUpdateDialog() })
	app.Settle()
	if st.update.dialog != nil {
		t.Fatal("closeUpdateDialog 应清理对话框状态")
	}
}

// TestAbortDownloadIdempotent 无对话框与无进行中下载时 abortDownload 安全 no-op。
func TestAbortDownloadIdempotent(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() {
		st.abortDownload() // 无 dialog
		st.ensureUpdateDialog(releaseFixture())
		st.abortDownload() // 有 dialog 无下载
		st.abortDownload() // 再次调用幂等
	})
	app.Settle()
	if st.update.dialog == nil {
		t.Fatal("对话框应仍存在")
	}
	if st.update.dialog.cancel != nil {
		t.Fatal("无下载时 cancel 应为 nil")
	}
}

// TestCancelDownloadResetsState 取消下载应复位阶段/进度/文本/错误。
func TestCancelDownloadResetsState(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		st.updater = &updater.Updater{Downloader: &mockDownloader{path: "/tmp/x"}}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() {
		st.ensureUpdateDialog(releaseFixture())
		ud := st.update.dialog
		ud.phase.Set(phaseDownloading)
		ud.progress.Set(0.5)
		ud.progText.Set("下载中")
		ud.errMsg.Set("旧错误")
		st.cancelDownload()
	})
	app.Settle()
	ud := st.update.dialog
	if ud.phase.Get() != phaseIdle {
		t.Fatalf("cancel 后应 phaseIdle, got %v", ud.phase.Get())
	}
	if ud.progress.Get() != 0 || ud.progText.Get() != "" || ud.errMsg.Get() != "" {
		t.Fatalf("cancel 后进度/文本/错误应复位, got prog=%v text=%q err=%q", ud.progress.Get(), ud.progText.Get(), ud.errMsg.Get())
	}
}

// TestCancelDownloadNoDialog 无对话框时 cancelDownload 安全 no-op。
func TestCancelDownloadNoDialog(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() { st.cancelDownload() })
	app.Settle()
}

// TestStartDownloadGuards 无对话框、无 updater、无 Downloader 时 startDownload 均安全返回。
func TestStartDownloadGuards(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() {
		st.startDownload()                       // 无 dialog
		st.updater = &updater.Updater{}          // 有 updater 无 Downloader
		st.ensureUpdateDialog(releaseFixture())
		st.startDownload()                       // Downloader 为 nil
	})
	app.Settle()
	if st.update.dialog.phase.Get() != phaseIdle {
		t.Fatalf("无 Downloader 时不应进入下载态, got %v", st.update.dialog.phase.Get())
	}
}

// TestStartDownloadReentryGuard 已有下载进行中时拒绝重入。
func TestStartDownloadReentryGuard(t *testing.T) {
	dl := &blockingDownloader{started: make(chan struct{}), done: make(chan struct{})}
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		st.updater = &updater.Updater{Downloader: dl}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() {
		st.ensureUpdateDialog(releaseFixture())
		st.startDownload()
	})
	app.Settle() // 让 Post 回调执行：startDownload 同步设置 phaseDownloading 并启动下载 goroutine
	// 等首次下载启动
	select {
	case <-dl.started:
	case <-afterTimeout():
		t.Fatal("首次下载应启动")
	}
	app.Settle()
	callsBefore := dl.calls
	app.Post(func() { st.startDownload() }) // 重入应被拒
	app.Settle()
	if dl.calls != callsBefore {
		t.Fatalf("重入应被拒绝，调用次数不应增加: before=%d after=%d", callsBefore, dl.calls)
	}
	// 清理：取消下载让 goroutine 退出
	app.Post(func() { st.closeUpdateDialog() })
	app.Settle()
	select {
	case <-dl.done:
	case <-afterTimeout():
		t.Fatal("关闭后下载应中断")
	}
}

// TestInstallAndRestartGuards 无对话框/无 updater 时 installAndRestart 安全返回。
func TestInstallAndRestartGuards(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() {
		st.installAndRestart() // 无 dialog
		st.updater = &updater.Updater{}
		st.ensureUpdateDialog(releaseFixture())
		st.installAndRestart() // 有 dialog 无 Installer
	})
	app.Settle()
	if st.update.dialog.phase.Get() != phaseInstalling {
		t.Fatalf("无 Installer 时仍应进入 installing 态（Install 为 nil 跳过），got %v", st.update.dialog.phase.Get())
	}
}

// TestResizeUpdateWinGuards resizeUpdateWin 无对话框跳过、非正高度跳过；上限钳制/同值去重需真实窗口 Frame，由 update_dialog_test.go 的窗口测试覆盖。
func TestResizeUpdateWinGuards(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() {
		// 无 dialog（临时置 nil）→ 安全返回
		st.resizeUpdateWin(nil, 100)
		st.ensureUpdateDialog(releaseFixture())
		ud := st.update.dialog
		ud.winH = 0
		// h<=0 跳过
		st.resizeUpdateWin(nil, 0)
		st.resizeUpdateWin(nil, -5)
		if ud.winH != 0 {
			t.Fatalf("非正高度应跳过, winH=%v", ud.winH)
		}
	})
	app.Settle()
}

// TestEnsureUpdateDialogReuses ensureUpdateDialog 已存在时复用不重建。
func TestEnsureUpdateDialogReuses(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() {
		st.ensureUpdateDialog(releaseFixture())
	})
	app.Settle()
	first := st.update.dialog
	app.Post(func() {
		st.ensureUpdateDialog(releaseFixture()) // 复用
	})
	app.Settle()
	if st.update.dialog != first {
		t.Fatal("已存在的对话框应被复用而非重建")
	}
}

// TestReleaseUpdateDialog releaseUpdateDialog 清理状态、递增代次、释放信号作用域。
func TestReleaseUpdateDialog(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() {
		st.ensureUpdateDialog(releaseFixture())
	})
	app.Settle()
	genBefore := st.update.gen
	app.Post(func() { st.releaseUpdateDialog() })
	app.Settle()
	if st.update.dialog != nil {
		t.Fatal("releaseUpdateDialog 应置 nil 对话框")
	}
	if st.update.gen <= genBefore {
		t.Fatal("releaseUpdateDialog 应递增代次")
	}
	if st.update.sig.Get() {
		t.Fatal("releaseUpdateDialog 应置 false 建立信号")
	}
}

// TestBuildUpdateBodyNoDialog 无对话框时 buildUpdateBody 返回空 View。
func TestBuildUpdateBodyNoDialog(t *testing.T) {
	var st *PopupState
	var rootCx *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		rootCx = cx
		return st.buildUpdateWindowContent(rootCx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	// 无 dialog：内容为空，不应 panic
}

// TestOpenUpdateDialogEnsuresState openUpdateDialog 首次调用应建立对话框状态（showFront 复用路径需真实窗口，由 update_dialog_test 覆盖）。
func TestOpenUpdateDialogEnsuresState(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateDialogOnlyState(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() { st.openUpdateDialog(releaseFixture()) })
	app.Settle()
	if st.update.dialog == nil {
		t.Fatal("openUpdateDialog 应建立对话框状态")
	}
}

// afterTimeout 返回 2 秒超时通道，供 select 等待用。
func afterTimeout() <-chan time.Time { return time.After(2 * time.Second) }
