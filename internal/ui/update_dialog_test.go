package ui

// 更新对话框 UI 测试：检查更新按钮响应、对话框出现、进度更新、安装重启。
// 通过注入 mock Checker/Downloader/Installer/Restarter 隔离网络和文件系统。

import (
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
	"github.com/thking/swallowpaste/internal/updater"
)

// mockChecker 模拟 GitHub API 返回。
type mockChecker struct {
	info *updater.ReleaseInfo
	err  error
}

func (m *mockChecker) Check() (*updater.ReleaseInfo, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.info, nil
}

// mockDownloader 模拟下载，直接回调进度并返回虚拟路径。
type mockDownloader struct {
	path  string
	err   error
	mu    sync.Mutex
	calls int
}

func (m *mockDownloader) Download(url, filename string, progress func(int64, int64)) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	if progress != nil {
		progress(5*1024*1024, 20*1024*1024)
		progress(20*1024*1024, 20*1024*1024)
	}
	m.mu.Lock()
	m.calls++
	m.mu.Unlock()
	return m.path, nil
}

// mockInstaller 模拟安装。
type mockInstaller struct {
	mu     sync.Mutex
	called bool
}

func (m *mockInstaller) Install(path string) error {
	m.mu.Lock()
	m.called = true
	m.mu.Unlock()
	return nil
}

// mockRestarter 模拟重启（不真正退出进程）。
type mockRestarter struct {
	mu     sync.Mutex
	called bool
}

func (m *mockRestarter) Restart() error {
	m.mu.Lock()
	m.called = true
	m.mu.Unlock()
	return nil
}

// newUpdateTestPopupState 构造带 mock updater 的 PopupState。
func newUpdateTestPopupState(cx *core.Scope) *PopupState {
	s := settings.Settings{ShowAppIcons: false, PopupWidth: 350}
	return &PopupState{
		cx:          cx,
		selector:    base.NewSelection(cx, false),
		s:           s,
		settingsSig: core.NewSignal(cx, s),
		panelH:      core.NewSignal(cx, clampPanelH(s.PopupHeight)),
		dark:        cx.Dark(),
		items:       core.NewSignalFunc(cx, []history.Item{}, nil),
		search:      core.NewSignal(cx, ""),
		preview:     core.NewSignal(cx, false),
		alignRight:  core.NewSignal(cx, false),
		iconReady:   core.NewSignal(cx, false),
		thumbBump:   core.NewSignal(cx, 0),
		imgBump:     core.NewSignal(cx, 0),
		imgCache:    newImageCache(imageCacheMax),
		updResult:     core.NewSignal(cx, updateResult{}),
		updateDialogSig: core.NewSignal(cx, false),
	}
}

// TestCheckUpdateDevBuild 开发构建下应显示「开发版无法检查更新」。
func TestCheckUpdateDevBuild(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		// 开发构建下 currentVersion() 返回空串
		st.updater = &updater.Updater{
			Checker: &mockChecker{},
		}
		ver, check := st.aboutControls()
		return core.View{
			Style:    core.Style{Direction: core.Column, Padding: core.All(16)},
			Children: []core.Node{ver, check},
		}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Press("id:checkUpdate")
	app.Settle()

	if !app.Exists("text:开发版无法检查更新") {
		t.Fatal("开发构建下应显示「开发版无法检查更新」")
	}
}

// TestUpdateDialogAppears 发现新版本后应弹出更新对话框。
func TestUpdateDialogAppears(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.updater = &updater.Updater{
			Checker: &mockChecker{
				info: &updater.ReleaseInfo{
					TagName: "v0.1.3",
					HTMLURL: "https://github.com/Qithking/Swallowpaste/releases/tag/v0.1.3",
					Body:    "Bug 修复与性能改进",
					Assets: []updater.Asset{
						{Name: "macos.dmg", URL: "https://example.com/macos.dmg", Size: 14000000, Platform: "macos_universal"},
					},
				},
			},
		}
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// 手动触发 openUpdateDialog
	app.Post(func() {
		st.openUpdateDialog(&updater.ReleaseInfo{
			TagName: "v0.1.3",
			Body:    "Bug 修复",
			Assets: []updater.Asset{
				{Name: "macos.dmg", URL: "https://example.com/macos.dmg", Size: 14000000, Platform: "macos_universal"},
			},
		})
	})
	app.Settle()

	if !app.Exists("text:发现新版本 v0.1.3") {
		t.Fatal("更新对话框应显示版本号")
	}
}

// TestUpdateDialogInstallButton 点击安装并重启按钮应触发下载。
func TestUpdateDialogInstallButton(t *testing.T) {
	dl := &mockDownloader{path: "/tmp/test.dmg"}
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.updater = &updater.Updater{
			Downloader: dl,
		}
		// 直接打开对话框
		st.openUpdateDialog(&updater.ReleaseInfo{
			TagName: "v0.1.3",
			Assets: []updater.Asset{
				{Name: "macos.dmg", URL: "https://example.com/macos.dmg", Size: 14000000, Platform: "macos_universal"},
			},
		})
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	if !app.Exists("text:发现新版本 v0.1.3") {
		t.Fatal("更新对话框应出现")
	}

	app.Press("id:installAndRestart")
	app.Settle()

	dl.mu.Lock()
	if dl.calls == 0 {
		t.Fatal("点击安装并重启后应触发下载")
	}
	dl.mu.Unlock()
}

// TestFormatProgressFromUpdater 验证 updater.FormatProgress 逻辑。
func TestFormatProgressFromUpdater(t *testing.T) {
	got := updater.FormatProgress(0, 0)
	if got != "0 B" {
		t.Errorf("FormatProgress(0,0) = %q, want %q", got, "0 B")
	}
	got = updater.FormatProgress(5*1024*1024, 20*1024*1024)
	if got != "5.0 MB / 20.0 MB (25%)" {
		t.Errorf("FormatProgress(5MB,20MB) = %q, want %q", got, "5.0 MB / 20.0 MB (25%)")
	}
}

// TestUpdateDialogShowsInAboutWindow 更新对话框应在宿主窗口（关于/偏好设置）内渲染：
// 窗口内容挂载 mountUpdateDialog 后，openUpdateDialog 置开信号即出现对话框，不依赖主面板。
func TestUpdateDialogShowsInAboutWindow(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		// 模拟关于窗口内容：尾部挂更新对话框挂载点（修复后 openAbout 的结构）
		return core.View{
			Style:    core.Style{Direction: core.Column, Padding: core.All(16)},
			Children: []core.Node{st.mountUpdateDialog()},
		}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// 模拟 checkUpdate 发现新版本后的 Post 回调路径
	app.Post(func() {
		st.openUpdateDialog(&updater.ReleaseInfo{
			TagName: "v0.1.3",
			Body:    "Bug 修复",
			Assets: []updater.Asset{
				{Name: "macos.dmg", URL: "https://example.com/macos.dmg", Size: 14000000, Platform: "macos_universal"},
			},
		})
	})
	app.Settle()

	if !app.Exists("text:发现新版本 v0.1.3") {
		t.Fatal("宿主窗口内应渲染出更新对话框")
	}

	// 关闭后对话框应从窗口内容中移除
	app.Post(func() { st.closeUpdateDialog() })
	app.Settle()
	if app.Exists("text:发现新版本 v0.1.3") {
		t.Fatal("关闭后更新对话框应移除")
	}
}

// TestInstallAndRestart 下载完成后点击「安装并重启」：应调用 Installer、
// 在引擎线程清理临时文件并触发重启。
func TestInstallAndRestart(t *testing.T) {
	inst := &mockInstaller{}
	rs := &mockRestarter{}
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.updater = &updater.Updater{
			Downloader: &mockDownloader{path: "/tmp/test.dmg"},
			Installer:  inst,
			Restarter:  rs,
		}
		st.openUpdateDialog(&updater.ReleaseInfo{
			TagName: "v0.1.3",
			Assets: []updater.Asset{
				{Name: "macos.dmg", URL: "https://example.com/macos.dmg", Size: 14000000, Platform: "macos_universal"},
			},
		})
		return core.View{Children: []core.Node{st.mountUpdateDialog()}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// phaseIdle：第一次点击触发下载
	app.Press("id:installAndRestart")
	app.Settle()
	if st.updateDialog == nil || st.updateDialog.phase.Get() != phaseReady {
		t.Fatalf("下载完成后应进入 phaseReady, got %v", st.updateDialog.phase.Get())
	}
	if st.updateDialog.tmpFile == "" {
		t.Fatal("下载完成后应记录临时文件路径")
	}

	// phaseReady：第二次点击执行安装重启
	app.Press("id:installAndRestart")
	app.Settle()

	inst.mu.Lock()
	called := inst.called
	inst.mu.Unlock()
	if !called {
		t.Fatal("应调用 Installer.Install")
	}
	rs.mu.Lock()
	called = rs.called
	rs.mu.Unlock()
	if !called {
		t.Fatal("应调用 Restarter.Restart")
	}
	// 清理在 Post（引擎线程）内执行：Settle 后应已生效
	if st.updateDialog.tmpFile != "" {
		t.Fatal("安装成功后应在引擎线程清理临时文件路径")
	}
	if st.updateDialog.phase.Get() != phaseInstalling {
		t.Fatalf("安装中应停留在 phaseInstalling, got %v", st.updateDialog.phase.Get())
	}
}
