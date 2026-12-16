package ui

// 偏好设置面板回归测试（nsgo ui.Settings 单页分组卡片布局 + 带样式的 Switch/Select/Input），测试用 TestID 选择器断言交互。

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// newPrefsTestApp 启动偏好设置界面（ui.Settings）的测试实例；cfg 在内容构建前定制 PopupState（如预置忽略名单）。
func newPrefsTestApp(t *testing.T, cfg ...func(*PopupState)) (*nsgotest.App, *prefsState, *PopupState) {
	var prefs *prefsState
	var p *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		p = &PopupState{
			cx:              cx,
			s:               settings.Default(),
			dark:            cx.Dark(),
			settingsSig:     core.NewSignal(cx, 1),
			search:          core.NewSignal(cx, ""),
			hint:            core.NewSignal(cx, ""),
			updResult:       core.NewSignal(cx, updateResult{}),
			updateDialogSig: core.NewSignal(cx, false),
		}
		for _, f := range cfg {
			f(p)
		}
		prefs = newPrefsState(cx, settings.Load())
		return prefs.content(p)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	return app, prefs, p
}

// TestPrefsDefaultTabShowsGeneral 验证：默认选中「通用」tab，其余分类行不显示（tab 切换语义，行 TestID 为 settings-<分类ID>-<项ID>）。
func TestPrefsDefaultTabShowsGeneral(t *testing.T) {
	app, _, _ := newPrefsTestApp(t)

	if !app.Exists("id:settings-general-launch-at-login") {
		t.Fatal("默认 tab 应为通用（登录时启动行可见）")
	}
	for _, row := range []string{
		"id:settings-appearance-theme",
		"id:settings-storage-save-files",
		"id:settings-shortcuts-hotkey",
		"id:settings-about-check-update",
	} {
		if app.Exists(row) {
			t.Fatalf("未选中的分类行不应显示：%s", row)
		}
	}
}

// TestPrefsTabSwitching 验证：点击 tab 切换显示对应分类全部行（其余分类消失），切回通用后控件交互仍正常（翻转+保存）。
func TestPrefsTabSwitching(t *testing.T) {
	app, prefs, _ := newPrefsTestApp(t)

	// 各 tab 的全部行 TestID：防拆分丢项
	tabRows := map[string][]string{
		"general": {
			"settings-general-launch-at-login", "settings-general-clear-history-on-quit",
			"settings-general-clear-history-days", "settings-general-clear-system-clipboard",
			"settings-general-paste-automatically", "settings-general-copy-as-plain-text",
			"settings-general-paste-queue",
		},
		"appearance": {
			"settings-appearance-theme", "settings-appearance-menu-icon",
			"settings-appearance-show-special-symbols", "settings-appearance-image-height",
			"settings-appearance-panel-opacity", "settings-appearance-auto-preview",
		},
		"storage": {
			"settings-storage-save-files", "settings-storage-save-images",
			"settings-storage-save-text", "settings-storage-max-items", "settings-storage-sort-by",
		},
		"shortcuts": {
			"settings-shortcuts-hotkey", "settings-shortcuts-pin-hotkey",
			"settings-shortcuts-delete-hotkey", "settings-shortcuts-preview-hotkey",
			"settings-shortcuts-queue-hotkey",
		},
		"about": {
			"settings-about-version", "settings-about-check-update",
			"settings-about-check-for-updates", "settings-about-update-channel",
		},
	}
	for tab, rows := range tabRows {
		app.Press("id:prefs-tab-" + tab)
		app.Settle()
		for _, row := range rows {
			if !app.Exists("id:" + row) {
				t.Fatalf("tab %s 切换后应显示行 %s", tab, row)
			}
		}
		for other := range tabRows {
			if other == tab {
				continue
			}
			if app.Exists("id:" + tabRows[other][0]) {
				t.Fatalf("tab %s 选中时其他分类行不应显示：%s", tab, tabRows[other][0])
			}
		}
	}

	// 切回通用后控件可用：点击开关翻转信号并触发保存
	app.Press("id:prefs-tab-general")
	app.Settle()
	saved := 0
	prefs.onApply = func() { saved++ }
	before := prefs.launchAtLogin.Get()
	app.Press("id:prefs-launch-at-login")
	app.Settle()
	if prefs.launchAtLogin.Get() == before {
		t.Fatal("切回通用 tab 后开关交互应翻转信号")
	}
	if saved == 0 {
		t.Fatal("切回通用 tab 后开关变更应立即触发保存")
	}
}

// TestPrefsToggleSwitch 验证：点击开关后信号值翻转并立即保存；不依赖初始值（从 settings.Load 装载真实配置），onApply 注入记号避免测试写真实配置文件。
func TestPrefsToggleSwitch(t *testing.T) {
	app, prefs, _ := newPrefsTestApp(t)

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

// TestPastePermissionIndicator 验证：授权状态信号驱动指示控件——未授权渲染「去授权」按钮，已授权切换为绿点（按钮消失）。不点击按钮（OnPress 会真实执行系统授权引导）。
func TestPastePermissionIndicator(t *testing.T) {
	app, prefs, _ := newPrefsTestApp(t)

	prefs.pastePermitted.Set(pastePermDenied)
	app.Settle()
	if !app.Exists("id:prefs-paste-permission") {
		t.Fatal("未授权时应显示「去授权」按钮")
	}

	prefs.pastePermitted.Set(pastePermGranted)
	app.Settle()
	if app.Exists("id:prefs-paste-permission") {
		t.Fatal("已授权时应切换为绿点指示（按钮消失）")
	}
}

// TestHotkeyRecorderCaptures 验证：点击录制控件进入录制态，按下组合键自动捕获并立即保存，随后退出录制态。
func TestHotkeyRecorderCaptures(t *testing.T) {
	app, prefs, _ := newPrefsTestApp(t)

	saved := 0
	prefs.onApply = func() { saved++ }

	// 快捷键行在「快捷键设置」tab 下
	app.Press("id:prefs-tab-shortcuts")
	app.Settle()

	app.Press("id:prefs-hotkey")
	app.Settle()
	if !prefs.hotkeyCtl.rec.Get() {
		t.Fatal("点击录制控件后应进入录制态")
	}

	// OnPress 已自聚焦（Ref.Focus 标记 Focused），headless 下 app.Focus 会拒绝非输入控件，故直接派发组合键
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

// TestPrefsInputSubmitSaves 验证：输入框编辑后回车即保存（无保存按钮；失焦保存走同一 apply 路径，真机验收）。
func TestPrefsInputSubmitSaves(t *testing.T) {
	app, prefs, _ := newPrefsTestApp(t)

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

// TestPrefsPanelOpacityInput 验证（r90）：外观节「主界面透明度」行存在，输入合法值后信号更新、回车触发保存；越界值由 save 钳制（0.30-1.00 之外保留原值，与数值项同一模式）。
func TestPrefsPanelOpacityInput(t *testing.T) {
	app, prefs, _ := newPrefsTestApp(t)

	saved := 0
	prefs.onApply = func() { saved++ }

	// 透明度行在「外观」tab 下
	app.Press("id:prefs-tab-appearance")
	app.Settle()

	if !app.Exists("id:settings-appearance-panel-opacity") {
		t.Fatal("外观节应显示「主界面透明度」行")
	}

	before := prefs.panelOpacity.Get()
	app.Focus("id:prefs-panel-opacity")
	app.Type("id:prefs-panel-opacity", "0.8")
	app.Settle()

	// Type 为追加语义（headless 输入框无清空先选）：断言信号已变化即可，精确值解析由 save 钳制逻辑保证
	if prefs.panelOpacity.Get() == before {
		t.Fatal("输入后信号应更新")
	}

	app.Key("Enter")
	app.Settle()

	if saved == 0 {
		t.Fatal("输入框提交后应触发保存（无保存按钮）")
	}
}

// TestPrefsIgnoreSourceList 验证：忽略来源应用名单在设置页分组展示，点「移除」从名单删除并立即保存（r132 ①）。
func TestPrefsIgnoreSourceList(t *testing.T) {
	// 移除会真实走 settings.Save + Load，HOME 隔离防污染用户配置
	t.Setenv("HOME", t.TempDir())
	app, _, _ := newPrefsTestApp(t, func(p *PopupState) {
		p.s.IgnoredSourceApps = []string{"com.example.editor"}
	})

	if !app.Exists("text:com.example.editor") {
		t.Fatal("名单分组应展示来源应用")
	}

	app.Press("id:prefs-ignore-remove-0")
	app.Settle()

	if app.Exists("text:com.example.editor") {
		t.Fatal("移除后名单不应再展示该应用（保存并重建生效）")
	}
}

// TestPrefsStatusBarUpdates 验证：状态提示响应 status signal 变化。
func TestPrefsStatusBarUpdates(t *testing.T) {
	app, prefs, _ := newPrefsTestApp(t)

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

// TestSettingsChangeRebuildsUI 验证：settingsSig 变化时 buildContent 重建，使 p.s 的新值（如 ShowTitle）生效。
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

	// 修改设置并触发 settingsSig（模拟 reloadSettings：版本号递增）
	app.Post(func() {
		st.s.ShowTitle = true
		st.settingsSig.Set(st.settingsSig.Get() + 1)
	})
	app.Settle()

	if !app.Exists("text:Swallowpaste") {
		t.Fatal("设置变化后应显示标题（settingsSig 触发 buildContent 重建）")
	}
}
