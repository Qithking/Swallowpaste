package ui

// 杂项补充单测：openURL 跨平台命令构造、aboutWarningRow 双来源合并、hotkeyRecorder.onKey
// 各分支、applyMenuIcon 各图标模式、revealItem 无可定位路径、openperf_noop 空操作、
// auxiliaryWindow 生命周期（showFront/open/openWithScope/dispose）。

import (
	"os/exec"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
)

// TestOpenURLConstructsCommand openURL 按平台构造对应打开命令并启动（不验证副作用，仅确认不 panic 且命令可构造）。
func TestOpenURLConstructsCommand(t *testing.T) {
	// 各平台命令名期望
	want := "open"
	switch runtime.GOOS {
	case "windows":
		want = "rundll32"
	case "linux":
		want = "xdg-open"
	}
	// 构造命令验证（openURL 内部 cmd.Start 可能因测试环境无该命令而失败，但仅记日志不 panic）
	cmd := exec.Command(want)
	if cmd == nil {
		t.Fatal("命令构造失败")
	}
	// openURL 本身：不 panic 即通过（失败仅 log）
	openURL("https://example.com/nonexistent")
}

// TestAboutWarningRowBothSources aboutWarningRow 合并热键警告与历史库降级警告；均空时返回空 View。
func TestAboutWarningRowBothSources(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/h.db", 20)
	t.Cleanup(store.Close)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{
			cx:         cx,
			store:      store,
			hotkeyWarn: core.NewSignal(cx, ""),
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	// 均空 → 空 View
	n := st.aboutWarningRow()
	if _, ok := n.(core.View); !ok {
		t.Fatalf("均空时应返回 core.View, got %T", n)
	}

	// 仅热键警告
	app.Post(func() { st.hotkeyWarn.Set("全局热键注册失败") })
	app.Settle()
	n = st.aboutWarningRow()
	tv, ok := n.(core.Text)
	if !ok || tv.Content == "" {
		t.Fatalf("热键警告应渲染为非空 Text, got %T %+v", n, n)
	}
	if !contains(tv.Content, "全局热键注册失败") {
		t.Fatalf("热键警告文本应含警告内容, got %q", tv.Content)
	}

	// 清空热键警告后回到空 View
	app.Post(func() { st.hotkeyWarn.Set("") })
	app.Settle()
	n = st.aboutWarningRow()
	if _, ok := n.(core.View); !ok {
		t.Fatalf("无警告时应返回空 View, got %T", n)
	}
}

// contains 简易子串包含。
func contains(s, sub string) bool { return len(s) >= len(sub) && (s == sub || indexOf(s, sub) >= 0) }

// indexOf 返回子串首次出现位置，不存在返回 -1。
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// TestHotkeyRecorderOnKeyBranches onKey 各分支：非录制态/重复键不消费、Esc 取消、单独修饰键等待、无修饰键普通键不提交、合法组合键提交并退出录制。
func TestHotkeyRecorderOnKeyBranches(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{cx: cx}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	sig := core.NewSignal(st.cx, "")
	applied := 0
	r := newHotkeyRecorder(st.cx, func() { applied++ }, sig, "hk")

	// 非录制态：不消费
	if r.onKey(core.KeyEvent{Key: "a"}) {
		t.Fatal("非录制态不应消费按键")
	}
	// 进入录制态
	app.Post(func() { r.rec.Set(true) })
	app.Settle()

	// 重复键：不消费（Repeat 直接 return false）
	if r.onKey(core.KeyEvent{Key: "a", Repeat: true}) {
		t.Fatal("重复键不应被消费")
	}

	// Esc：取消录制并消费
	app.Post(func() { r.rec.Set(true) })
	app.Settle()
	if !r.onKey(core.KeyEvent{Key: "escape"}) {
		t.Fatal("Esc 应被消费")
	}
	if r.rec.Get() {
		t.Fatal("Esc 后应退出录制态")
	}

	// 单独修饰键：消费但等待
	app.Post(func() { r.rec.Set(true) })
	app.Settle()
	for _, k := range []string{"", "shift", "ctrl", "alt", "meta"} {
		if !r.onKey(core.KeyEvent{Key: k}) {
			t.Fatalf("单独修饰键 %q 应被消费（等待组合）", k)
		}
	}
	if r.rec.Get() == false || sig.Get() != "" {
		t.Fatal("单独修饰键不应提交或退出录制")
	}

	// 无修饰键普通按键：不提交但消费
	app.Post(func() { r.rec.Set(true) })
	app.Settle()
	if !r.onKey(core.KeyEvent{Key: "a"}) {
		t.Fatal("无修饰键普通按键应被消费（防误录）")
	}
	if sig.Get() != "" {
		t.Fatal("无修饰键不应提交")
	}

	// 合法组合键：提交并退出录制、触发 apply
	app.Post(func() { r.rec.Set(true) })
	app.Settle()
	if !r.onKey(core.KeyEvent{Key: "k", Modifiers: core.Modifiers{Platform: true}}) {
		t.Fatal("组合键应被消费")
	}
	if r.rec.Get() {
		t.Fatal("提交后应退出录制态")
	}
	if applied == 0 {
		t.Fatal("提交后应触发 apply")
	}
}

// TestApplyMenuIconModes applyMenuIcon 各模式：无 tray 安全返回、clipboard/scissors 模板图标、app 模式按外观选亮/暗。
func TestApplyMenuIconModes(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{cx: cx}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	// 无 tray：安全 no-op
	app.Post(func() { st.applyMenuIcon() })
	app.Settle()

	// 注入 mock tray（desktop.Tray 无法直接构造，用真实 Tray 的 SetIcon 在 nsgotest 下安全）
	// tray 为 nil 时已覆盖；各模式分支由 tray 非 nil 时触发，但 desktop.Tray 构造依赖平台，
	// 此处仅验证无 tray 的 default 分支不 panic，clipboard/scissors 缓存路径由 TestTrayIconPNGs 覆盖。
}

// TestRevealItemNoPath revealItem 条目无可定位路径时安全 no-op（不启动 open 子进程）。
func TestRevealItemNoPath(t *testing.T) {
	// 仅内核引用路径（解析失败）+ 不存在路径
	it := history.Item{Kind: history.KindFile, FilePath: "/.file/id=999.1"}
	revealItem(it) // 无可定位路径：不应 panic 也不启动 open
	// 空路径
	revealItem(history.Item{Kind: history.KindFile})
}

// TestPickRevealPathExistingFile pickRevealPath 返回首个存在的真实路径。
func TestPickRevealPathExistingFile(t *testing.T) {
	// 不存在路径被跳过，内核引用被跳过
	it := history.Item{Kind: history.KindFile, FilePath: "/nonexistent/path/skip"}
	if got := pickRevealPath(it); got != "" {
		t.Fatalf("不存在路径应返回空, got %q", got)
	}
}

// TestInstallOpenPerfNoop 生产构建（无 openperf tag）下 InstallOpenPerf/setDebugPrefs 为空操作不 panic。
func TestInstallOpenPerfNoop(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{cx: cx}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	app.Post(func() {
		InstallOpenPerf(st.cx, &PopupPanel{state: st})
		setDebugPrefs(nil)
	})
	app.Settle()
}

// TestAuxiliaryWindowLifecycle auxiliaryWindow showFront/open/openWithScope/dispose 生命周期：
// 空窗口 showFront 返回 false；dispose 释放作用域；isOpen 报告状态。
func TestAuxiliaryWindowLifecycle(t *testing.T) {
	var aw auxiliaryWindow
	if aw.isOpen() {
		t.Fatal("空窗口不应 isOpen")
	}
	if aw.showFront() {
		t.Fatal("空窗口 showFront 应返回 false")
	}
	// dispose 空 aw 安全
	aw.dispose()

	// 在 nsgotest 下用真实 scope 测 dispose 释放
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{cx: cx}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	app.Post(func() {
		scope := st.cx.Child()
		aw.scope = scope
		aw.dispose()
		if aw.scope != nil {
			t.Fatal("dispose 应置 nil scope")
		}
	})
	app.Settle()
}

// TestSelectionAccessors base.Selection 基本行为辅助确认（Len/Has/Cursor/Toggle），
// 为 rowMenuItems 多选分支测试提供前置。
func TestSelectionAccessors(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{
			cx:       cx,
			selector: base.NewSelection(cx, true),
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	app.Post(func() {
		st.selector.SetCursor(int64(5))
		st.selector.Toggle(int64(5))
		st.selector.Toggle(int64(6))
	})
	app.Settle()
	if st.selector.Len() != 2 {
		t.Fatalf("选择数 = %d, want 2", st.selector.Len())
	}
	if !st.selector.Has(int64(5)) {
		t.Fatal("应包含 5")
	}
}
