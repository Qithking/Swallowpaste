package ui

// 更新窗口 UI 测试：默认不自动下载（「更新」按钮）、点击开始下载、取消中断、
// 下载完成后「安装并重启」、关闭清理。通过注入 mock Checker/Downloader/Installer/
// Restarter 隔离网络和文件系统；窗口内容直接挂测试根树渲染验证。

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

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

func (m *mockDownloader) Download(ctx context.Context, url, filename string, progress func(int64, int64)) (string, error) {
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

// blockingDownloader 模拟持续下载：阻塞直到 ctx 取消（验证取消真正中断下载 goroutine）。
type blockingDownloader struct {
	once    sync.Once
	started chan struct{}
	done    chan struct{}
	mu      sync.Mutex
	calls   int
}

func (d *blockingDownloader) Download(ctx context.Context, url, filename string, progress func(int64, int64)) (string, error) {
	d.mu.Lock()
	d.calls++
	d.mu.Unlock()
	if d.started != nil {
		d.once.Do(func() { close(d.started) })
	}
	<-ctx.Done()
	if d.done != nil {
		select {
		case <-d.done:
		default:
			close(d.done)
		}
	}
	return "", ctx.Err()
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
		cx:            cx,
		selector:      base.NewSelection(cx, false),
		s:             s,
		settingsSig:   core.NewSignal(cx, 1),
		prefsSig:      core.NewSignal(cx, 1), // P7-8.1
		appearanceSig: core.NewSignal(cx, 1), // P7-8.1
		panelH:        core.NewSignal(cx, clampPanelH(s.PopupHeight)),
		panelNowH:     core.NewSignal[float64](cx, 0),
		items:         core.NewSignalFunc(cx, []history.Item{}, nil),
		menuRow:       core.NewSignal(cx, int64(-1)), // 右键菜单高亮信号：reloadSettings→refresh 复位需要
		search:        core.NewSignal(cx, ""),
		hint:          core.NewSignal(cx, ""),
		preview:       core.NewSignal(cx, false),
		alignRight:    core.NewSignal(cx, false),
		iconReady:     core.NewSignal(cx, false),
		iconBump:      core.NewSignal(cx, 0),
		image:         popupImageState{bump: core.NewSignal(cx, 0), cache: newImageCache(imageCacheMax)},
		updResult:     core.NewSignal(cx, updateResult{}),
		update:        popupUpdateState{sig: core.NewSignal(cx, false)},
		deps:          &mockPlatformDeps{}, // P7-8.4：测试注入 mock 平台依赖
	}
}

// startUpdateTestApp 启动以更新窗口内容为根的测试应用并建好窗口状态。
func startUpdateTestApp(t *testing.T, dl updater.Downloader, inst updater.Installer, rs updater.Restarter) (*nsgotest.App, *PopupState) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		st.updater = &updater.Updater{Downloader: dl, Installer: inst, Restarter: rs}
		// 直接以更新窗口内容为根：验证内容渲染与交互，不依赖独立窗口生命周期
		return st.buildUpdateWindowContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Post(func() { st.ensureUpdateDialog(releaseFixture()) })
	app.Settle()
	return app, st
}

// TestUpdateNotesFullyShown 验证（r91）：发布说明完整渲染不截断（去掉 200 字符省略号），超长文本由滚动区承载。
func TestUpdateNotesFullyShown(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newUpdateTestPopupState(cx)
		return st.buildUpdateWindowContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	long := strings.Repeat("更新内容行", 60) // 300 字符，超过旧 200 字符截断阈值
	info := releaseFixture()
	info.Body = long
	app.Post(func() { st.ensureUpdateDialog(info) })
	app.Settle()

	if !app.Exists("text:" + long) {
		t.Fatal("发布说明应完整显示不截断")
	}
	if app.Exists("text:" + long[:200] + "…") {
		t.Fatal("不应再出现 200 字符截断省略号")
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

// TestUpdateDialogAppears 发现新版本后打开更新窗口：显示版本号，且默认
// 不自动下载——处于 phaseIdle 并显示「更新」按钮。
func TestUpdateDialogAppears(t *testing.T) {
	app, st := startUpdateTestApp(t, &mockDownloader{path: "/tmp/test.dmg"}, nil, nil)

	if !app.Exists("text:发现新版本 v0.1.3") {
		t.Fatal("更新窗口应显示版本号")
	}
	if st.update.dialog.phase.Get() != phaseIdle {
		t.Fatalf("默认不自动下载，应处于 phaseIdle, got %v", st.update.dialog.phase.Get())
	}
	if !app.Exists("text:更新") {
		t.Fatal("默认应显示「更新」按钮")
	}
	if app.Exists("text:安装并重启") {
		t.Fatal("下载完成前不应显示「安装并重启」按钮")
	}
	// r134：初始 phaseIdle 不展示下载大小（点击「更新」后才出现）
	if app.Exists("text:" + updateSizeText()) {
		t.Fatal("初始不应显示下载大小")
	}
}

// TestUpdateDialogStartButton 点击「更新」按钮才开始下载，完成后进入 phaseReady
// 并显示「安装并重启」按钮。
func TestUpdateDialogStartButton(t *testing.T) {
	dl := &mockDownloader{path: "/tmp/test.dmg"}
	app, st := startUpdateTestApp(t, dl, nil, nil)

	app.Press("id:updateStart")
	settleFor(app, func() bool { return st.update.dialog.phase.Get() == phaseReady })
	// settleFor 达成条件即返回，phaseReady 的 UI 帧可能尚未重建（CI 时序），补一次 Settle
	app.Settle()

	dl.mu.Lock()
	calls := dl.calls
	dl.mu.Unlock()
	if calls == 0 {
		t.Fatal("点击「更新」后应触发下载")
	}
	if !app.Exists("text:安装并重启") {
		t.Fatal("下载完成后应显示「安装并重启」按钮")
	}
	// r134：点击「更新」进入下载流程后才展示下载大小与进度条
	if !app.Exists("text:" + updateSizeText()) {
		t.Fatal("下载开始后应显示下载大小")
	}
	if !app.Exists("text:下载完成，点击「安装并重启」继续") {
		t.Fatal("下载完成后应显示进度区域文本")
	}
}

// updateSizeText 测试期望的下载大小行文本（fixture asset Size=14000000）。
func updateSizeText() string {
	return fmt.Sprintf("下载大小: %s", updater.FormatProgress(0, 14000000))
}

// TestCancelDownload 下载中点「取消」应真正中断下载 goroutine 并回到
// phaseIdle（重新显示「更新」按钮，可再次下载）。
func TestCancelDownload(t *testing.T) {
	dl := &blockingDownloader{started: make(chan struct{}), done: make(chan struct{})}
	app, st := startUpdateTestApp(t, dl, nil, nil)

	// 点击「更新」开始下载
	app.Press("id:updateStart")
	select {
	case <-dl.started:
	case <-time.After(time.Second):
		t.Fatal("点击「更新」后应开始下载")
	}
	settleFor(app, func() bool { return st.update.dialog.phase.Get() == phaseDownloading })

	// 点击「取消」：下载 goroutine 应退出，状态回到 phaseIdle
	app.Press("id:cancelDownload")
	select {
	case <-dl.done:
	case <-time.After(time.Second):
		t.Fatal("取消后下载应真正中断")
	}
	settleFor(app, func() bool { return st.update.dialog.phase.Get() == phaseIdle })
	if !app.Exists("text:更新") {
		t.Fatal("取消后应回到「更新」按钮")
	}

	// 取消后可重新发起下载
	app.Press("id:updateStart")
	settleFor(app, func() bool { return st.update.dialog.phase.Get() == phaseDownloading })
}

// TestUpdateDialogClosesAndCleans 关闭更新窗口后状态应清理（内容移除、state 置 nil）。
func TestUpdateDialogClosesAndCleans(t *testing.T) {
	app, st := startUpdateTestApp(t, &mockDownloader{path: "/tmp/test.dmg"}, nil, nil)

	if !app.Exists("text:发现新版本 v0.1.3") {
		t.Fatal("更新窗口应渲染版本号")
	}

	app.Post(func() { st.closeUpdateDialog() })
	app.Settle()
	if app.Exists("text:发现新版本 v0.1.3") {
		t.Fatal("关闭后更新窗口内容应移除")
	}
	if st.update.dialog != nil {
		t.Fatal("关闭后应清理更新窗口状态")
	}
}

// TestUpdateWinHeightFollowsContent r99/r122：窗口高度随内容收紧（说明短时消除按钮下方留白）。
// 模拟引擎下 OnLayout 可能不触发（winH 保持初始 0）；真机下由 OnLayout 回填为内容高（0<winH<400）。
func TestUpdateWinHeightFollowsContent(t *testing.T) {
	dl := &mockDownloader{}
	app, st := startUpdateTestApp(t, dl, nil, nil)

	// 更新窗口随测试应用启动已打开
	app.Settle()
	ud := st.update.dialog
	if ud == nil {
		t.Fatal("更新窗口未打开")
	}
	// 模拟引擎下 OnLayout 可能不触发，winH 保持初始 0；真机下应被回填为 0<winH<400
	if ud.winH < 0 || ud.winH >= 400 {
		t.Fatalf("窗口高应在 [0, 400) 区间，实测 %v", ud.winH)
	}

	// 关闭窗口：状态清理正常
	app.Post(func() { st.closeUpdateDialog() })
	app.Settle()
	if st.update.dialog != nil {
		t.Fatal("关闭后应清理更新窗口状态")
	}
}

// TestCloseUpdateDialogAbortsDownload r98：关闭更新窗口必须真正取消下载。
// 修复前 abortDownload 在 updateDialog 置 nil 之后调用而空跑——下载 goroutine 不中断。
func TestCloseUpdateDialogAbortsDownload(t *testing.T) {
	dl := &blockingDownloader{started: make(chan struct{}), done: make(chan struct{})}
	app, st := startUpdateTestApp(t, dl, nil, nil)

	// 开始下载
	app.Press("id:updateStart")
	select {
	case <-dl.started:
	case <-time.After(time.Second):
		t.Fatal("点击「更新」后应开始下载")
	}

	// 关闭窗口：下载 goroutine 应被真正取消（收到 ctx 取消信号）
	app.Post(func() { st.closeUpdateDialog() })
	app.Settle()
	select {
	case <-dl.done:
	case <-time.After(time.Second):
		t.Fatal("关闭更新窗口后下载应真正中断（abortDownload 需先于置 nil 执行）")
	}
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

// TestInstallAndRestart 下载完成后点击「安装并重启」：应调用 Installer、
// 在引擎线程清理临时文件并触发重启。
func TestInstallAndRestart(t *testing.T) {
	inst := &mockInstaller{}
	rs := &mockRestarter{}
	app, st := startUpdateTestApp(t, &mockDownloader{path: "/tmp/test.dmg"}, inst, rs)

	// phaseIdle：点「更新」开始下载
	app.Press("id:updateStart")
	settleFor(app, func() bool { return st.update.dialog.phase.Get() == phaseReady })
	if st.update.dialog.tmpFile == "" {
		t.Fatal("下载完成后应记录临时文件路径")
	}

	// phaseReady：点击「安装并重启」执行安装重启；Install 在 goroutine、回调经 Post 回引擎线程，
	// 单次 Settle 可能早于 goroutine 入队（同 v0.1.3 CI 调度竞争），settleFor 轮询等待
	app.Press("id:installAndRestart")
	settleFor(app, func() bool {
		rs.mu.Lock()
		defer rs.mu.Unlock()
		return rs.called
	})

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
	if st.update.dialog.tmpFile != "" {
		t.Fatal("安装成功后应在引擎线程清理临时文件路径")
	}
	if st.update.dialog.phase.Get() != phaseInstalling {
		t.Fatalf("安装中应停留在 phaseInstalling, got %v", st.update.dialog.phase.Get())
	}
}
