package ui

// 偏好设置面板响应式回归测试。
//
// Bug：prefsState.content 未用 core.Dynamic 包装，activeTab 变化时
// 内容区不切换（Func.Render 不创建 computation，signal 读取不被跟踪）。
// 表现：用户点击标签页后内容区不更新，觉得"设置项无法点击"。

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// TestPrefsTabSwitchContent 验证：点击标签页后内容区切换。
// 修复前：content 无 core.Dynamic，activeTab 变化不触发内容重建。
func TestPrefsTabSwitchContent(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		p := &PopupState{
			cx:     cx,
			s:      settings.Default(),
			dark:   cx.Dark(),
			search: core.NewSignal(cx, ""),
		}
		prefs := newPrefsState(cx, settings.Load())
		return prefs.content(p)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// 初始：General 标签页内容（打开弹窗快捷键）
	if !app.Exists("text:打开弹窗快捷键") {
		t.Fatal("初始应显示 General 标签页内容（打开弹窗快捷键）")
	}

	// 点击「外观」标签页
	app.Press("text:外观")
	app.Settle()

	// 内容区应切换为 Appearance 标签页（弹出位置）
	if !app.Exists("text:弹出位置") {
		t.Fatal("点击外观标签页后内容区应切换（Bug：content 无 core.Dynamic 包装，activeTab 变化不触发重建）")
	}

	// 点击「存储」标签页
	app.Press("text:存储")
	app.Settle()
	if !app.Exists("text:保存文件") {
		t.Fatal("点击存储标签页后内容区应切换")
	}

	// 点击「高级」标签页
	app.Press("text:高级")
	app.Settle()
	if !app.Exists("text:暂停记录") {
		t.Fatal("点击高级标签页后内容区应切换")
	}
}

// TestPrefsToggleChangesLabel 验证：点击开关按钮后标签文字变化（开↔关）。
func TestPrefsToggleChangesLabel(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		p := &PopupState{
			cx:     cx,
			s:      settings.Default(),
			dark:   cx.Dark(),
			search: core.NewSignal(cx, ""),
		}
		prefs := newPrefsState(cx, settings.Load())
		return prefs.content(p)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// General 标签页：登录时自启默认关（第一个「关」按钮）
	if !app.Exists("text:关 >> nth=0") {
		t.Fatal("初始登录时自启应为关")
	}

	// 点击第一个「关」按钮（登录时自启），点击后变「开」
	app.Press("text:关 >> nth=0")
	app.Settle()

	if !app.Exists("text:开 >> nth=0") {
		t.Fatal("点击开关后应变为开")
	}
}

// TestPrefsStatusBarUpdates 验证：保存后状态提示更新。
func TestPrefsStatusBarUpdates(t *testing.T) {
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
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// 初始状态提示为空
	if app.Exists("text:已保存，即时生效") {
		t.Fatal("初始不应显示保存成功提示")
	}

	// 设置状态提示（模拟保存成功）
	app.Post(func() {
		prefs.status.Set("已保存，即时生效")
	})
	app.Settle()

	if !app.Exists("text:已保存，即时生效") {
		t.Fatal("状态提示应响应 status signal 变化（ContentFunc 修复）")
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
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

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
