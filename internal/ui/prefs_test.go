package ui

// 偏好设置面板回归测试（ui.Settings 标准设置界面版）。
//
// 历史问题：
//  1. 旧手绘版本 content 未包 core.Dynamic，activeTab 变化时内容区
//     不切换（Func.Render 不创建 computation，signal 读取不被跟踪）；
//  2. 手绘控件渲染成纯文本「开/关」，不像可操作的设置控件（用户反馈）。
//
// 现版本整体换用 nsgo ui.Settings 单页分组卡片布局（HideSidebar +
// Narrow：小节标题 + FormSection 卡片行，无侧栏导航）与带样式的
// Switch/Select/Input；测试用 TestID 选择器断言交互。

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// newPrefsTestApp 启动偏好设置界面（ui.Settings）的测试实例。
func newPrefsTestApp(t *testing.T) (*nsgotest.App, *prefsState) {
	var prefs *prefsState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		p := &PopupState{
			cx:     cx,
			s:      settings.Default(),
			dark:   cx.Dark(),
			search: core.NewSignal(cx, ""),
		}
		prefs = newPrefsState(cx, settings.Load())
		return prefs.content(p)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	return app, prefs
}

// TestPrefsAllCategoriesShown 验证：单页分组卡片布局下 4 个分类的行
// 全部直接显示（HideSidebar，无导航）。行 TestID 为
// settings-<分类ID>-<项ID>。
func TestPrefsAllCategoriesShown(t *testing.T) {
	app, _ := newPrefsTestApp(t)

	for _, row := range []string{
		"id:settings-general-launch-at-login", // 通用
		"id:settings-appearance-theme",        // 外观
		"id:settings-storage-save-files",      // 存储
		"id:settings-shortcuts-hotkey",        // 快捷键设置
	} {
		if !app.Exists(row) {
			t.Fatalf("单页布局应直接显示 %s（无需导航）", row)
		}
	}
}

// TestPrefsToggleSwitch 验证：点击开关后信号值翻转并立即保存。
// 不依赖初始值：newPrefsState 从 settings.Load 装载真实配置；
// onApply 注入记号（避免测试写真实配置文件）。
func TestPrefsToggleSwitch(t *testing.T) {
	app, prefs := newPrefsTestApp(t)

	saved := 0
	prefs.onApply = func() { saved++ }

	before := prefs.launchAtLogin.Get()
	app.Press("id:prefs-launch-at-login")
	app.Settle()

	if prefs.launchAtLogin.Get() == before {
		t.Fatal("点击开关后「登录时启动」的值应翻转")
	}
	if saved == 0 {
		t.Fatal("开关变更应立即触发保存（无保存按钮）")
	}
}

// TestHotkeyRecorderCaptures 验证：点击录制控件进入录制态，按下组合键
// 自动捕获并立即保存，随后退出录制态（r40：替代手动文本输入）。
func TestHotkeyRecorderCaptures(t *testing.T) {
	app, prefs := newPrefsTestApp(t)

	saved := 0
	prefs.onApply = func() { saved++ }

	app.Press("id:prefs-hotkey")
	app.Settle()
	if !prefs.hotkeyCtl.rec.Get() {
		t.Fatal("点击录制控件后应进入录制态")
	}

	// OnPress 已自聚焦（Ref.Focus 标记 Focused），headless 下 app.Focus
	// 会拒绝非输入控件，故直接派发组合键
	app.Key("shift+meta+k")
	app.Settle()

	if got := prefs.hotkey.Get(); got != "shift+meta+k" {
		t.Fatalf("组合键应被捕获为 shift+meta+k，实际 %q", got)
	}
	if saved == 0 {
		t.Fatal("捕获组合键后应立即触发保存")
	}
	if prefs.hotkeyCtl.rec.Get() {
		t.Fatal("捕获组合键后应退出录制态")
	}
}

// TestPrefsInputSubmitSaves 验证：输入框编辑后回车即保存（无保存按钮；
// 失焦保存走同一 apply 路径，真机验收）。
func TestPrefsInputSubmitSaves(t *testing.T) {
	app, prefs := newPrefsTestApp(t)

	saved := 0
	prefs.onApply = func() { saved++ }
	before := prefs.clearHistoryDays.Get()

	app.Focus("id:prefs-clear-history-days")
	app.Type("id:prefs-clear-history-days", "7")
	app.Settle()

	if prefs.clearHistoryDays.Get() == before {
		t.Fatal("输入后信号应更新")
	}

	// 回车触发提交保存
	app.Key("Enter")
	app.Settle()

	if saved == 0 {
		t.Fatal("输入框提交后应触发保存（无保存按钮）")
	}
}

// TestPrefsStatusBarUpdates 验证：状态提示响应 status signal 变化。
func TestPrefsStatusBarUpdates(t *testing.T) {
	app, prefs := newPrefsTestApp(t)

	// 初始状态提示为空
	if app.Exists("text:已保存") {
		t.Fatal("初始不应显示保存提示")
	}

	// 设置状态提示（模拟保存成功）
	app.Post(func() {
		prefs.status.Set("已保存")
	})
	app.Settle()

	if !app.Exists("text:已保存") {
		t.Fatal("状态提示应响应 status signal 变化（ContentFunc）")
	}
}

// TestSettingsChangeRebuildsUI 验证：settingsSig 变化时 buildContent 重建，
// 使 p.s 的新值（如 ShowTitle）生效。
func TestSettingsChangeRebuildsUI(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目甲")})
		st.s.ShowTitle = false
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	// 初始：ShowTitle=false，不显示标题
	if app.Exists("text:Swallowpaste") {
		t.Fatal("初始不应显示标题")
	}

	// 修改设置并触发 settingsSig（模拟 reloadSettings）
	app.Post(func() {
		st.s.ShowTitle = true
		st.settingsSig.Set(st.s)
	})
	app.Settle()

	if !app.Exists("text:Swallowpaste") {
		t.Fatal("设置变化后应显示标题（settingsSig 触发 buildContent 重建）")
	}
}
