package ui

// 偏好设置面板回归测试（nsgo ui.Settings 单页分组卡片布局 + 带样式的 Switch/Select/Input），测试用 TestID 选择器断言交互。

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	nsgoui "github.com/nsgo-dev/nsgo/ui"

	"github.com/thking/swallowpaste/internal/appicon"
	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// newPrefsTestApp 启动偏好设置界面（ui.Settings）的测试实例；cfg 在内容构建前定制 PopupState（如预置忽略名单）。
func newPrefsTestApp(t *testing.T, cfg ...func(*PopupState)) (*nsgotest.App, *prefsState, *PopupState) {
	var prefs *prefsState
	var p *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		p = &PopupState{
			cx:            cx,
			s:             settings.Default(),
			settingsSig:   core.NewSignal(cx, 1),
			prefsSig:      core.NewSignal(cx, 1), // P7-8.1
			appearanceSig: core.NewSignal(cx, 1), // P7-8.1
			search:        core.NewSignal(cx, ""),
			hint:          core.NewSignal(cx, ""),
			updResult:     core.NewSignal(cx, updateResult{}),
			update:        popupUpdateState{sig: core.NewSignal(cx, false)},
			deps:          &mockPlatformDeps{}, // P7-8.4：测试注入 mock
		}
		for _, f := range cfg {
			f(p)
		}
		prefs = newPrefsState(cx, settings.Load())
		prefs.ensureAcc = p.deps.EnsureAccessibility // P7-8.4：授权引导走 mock，避免真实 osascript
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
		"id:settings-advanced-sensitive-enabled",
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
			"settings-general-paste-queue", "settings-general-version",
			"settings-general-check-update", "settings-general-check-for-updates",
			"settings-general-update-channel",
		},
		"appearance": {
			"settings-appearance-theme", "settings-appearance-menu-icon",
			"settings-appearance-image-height",
			"settings-appearance-panel-opacity", "settings-appearance-auto-preview",
			"settings-appearance-show-footer",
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
		"advanced": {
			"settings-advanced-sensitive-enabled", "settings-advanced-sensitive-drop",
			"settings-advanced-sensitive-mask", "settings-advanced-sensitive-mask-on-copy",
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

// TestPrefsShowFooterToggle 验证：外观页提供「显示底部菜单」开关，点击翻转并触发保存。
func TestPrefsShowFooterToggle(t *testing.T) {
	app, prefs, _ := newPrefsTestApp(t)
	app.Press("id:prefs-tab-appearance")
	app.Settle()

	if !app.Exists("id:settings-appearance-show-footer") || !app.Exists("id:prefs-show-footer") {
		t.Fatalf("外观页应有「显示底部菜单」开关行，实际 %s", app.Texts())
	}

	saved := 0
	prefs.onApply = func() { saved++ }
	before := prefs.showFooter.Get()
	app.Press("id:prefs-show-footer")
	app.Settle()

	if prefs.showFooter.Get() == before {
		t.Fatal("点击后「显示底部菜单」应翻转")
	}
	if saved == 0 {
		t.Fatal("开关变更应触发保存")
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

// TestPrefsIgnoreSourceList 验证：忽略应用清单在子 tab 列表展示，点「移除」从名单删除并立即保存（r132 ① / r139 统一列表）。
func TestPrefsIgnoreSourceList(t *testing.T) {
	// 移除会真实走 settings.Save + Load，HOME 隔离防污染用户配置
	isolateUserConfigDir(t)
	app, _, _ := newPrefsTestApp(t, func(p *PopupState) {
		p.s.IgnoredSourceApps = []string{"com.example.editor"}
	})

	// 进入忽略分类：默认子 tab 即忽略应用，预置应用行可见
	app.Press("id:prefs-tab-ignore")
	app.Settle()
	if !app.Exists("id:prefs-ignore-remove-apps-0") {
		t.Fatal("忽略应用清单应展示预置来源应用行")
	}
	app.Press("id:prefs-ignore-remove-apps-0")
	app.Settle()

	if app.Exists("id:prefs-ignore-remove-apps-0") {
		t.Fatal("移除后清单不应再有该行（保存并重建生效）")
	}
}

// TestPrefsIgnoreTabsSwitch 验证：忽略分类内三个子 tab 切换仅更换数据源，切换时清错误与草稿行。
func TestPrefsIgnoreTabsSwitch(t *testing.T) {
	app, _, _ := newPrefsTestApp(t, func(p *PopupState) {
		p.s.IgnoredSourceApps = []string{"com.example.editor"}
	})

	// 进入忽略分类：默认子 tab 为忽略应用
	app.Press("id:prefs-tab-ignore")
	app.Settle()
	if !app.Exists("id:prefs-ignore-remove-apps-0") {
		t.Fatal("忽略分类默认应显示忽略应用清单")
	}
	if app.Exists("id:prefs-ignore-remove-types-0") {
		t.Fatal("默认不应显示生成器类型行")
	}

	// 切生成器类型：默认含瞬态类型行，忽略应用行消失
	app.Press("id:prefs-ignore-tab-types")
	app.Settle()
	if !app.Exists("id:prefs-ignore-remove-types-0") {
		t.Fatal("类型子 tab 应显示默认瞬态类型清单")
	}
	if app.Exists("id:prefs-ignore-remove-apps-0") {
		t.Fatal("切换子 tab 后忽略应用清单不应残留显示")
	}

	// 切正则表达式：空清单（无移除按钮）但添加入口可用
	app.Press("id:prefs-ignore-tab-patterns")
	app.Settle()
	if app.Exists("id:prefs-ignore-remove-patterns-0") {
		t.Fatal("正则子 tab 初始无清单不应有行")
	}
	if !app.Exists("id:prefs-ignore-add") {
		t.Fatal("正则子 tab 应显示添加入口")
	}
}

// TestPrefsIgnoreTypesAddRemove 验证：类型清单草稿行添加（成功关闭草稿行、重复拒绝提示、立即落盘）与行移除。
func TestPrefsIgnoreTypesAddRemove(t *testing.T) {
	isolateUserConfigDir(t)
	app, _, p := newPrefsTestApp(t)

	app.Press("id:prefs-tab-ignore")
	app.Settle()
	app.Press("id:prefs-ignore-tab-types")
	app.Settle()

	// 打开草稿行并录入新类型，回车提交
	app.Press("id:prefs-ignore-add")
	app.Settle()
	if !app.Exists("id:settings-ignore-types-new") {
		t.Fatal("点「+ 添加」应出现草稿行")
	}
	app.Focus("id:settings-ignore-types-new")
	app.Type("id:settings-ignore-types-new", "com.test.ignored")
	app.Key("Enter")
	app.Settle()

	if len(p.s.IgnoredPasteboardTypes) != 3 {
		t.Fatalf("提交后类型清单应为 3 条（2 默认 + 1 新增），实际 %v", p.s.IgnoredPasteboardTypes)
	}
	// 草稿行保持开启支持连续添加：紧接录入第二条
	if !app.Exists("id:settings-ignore-types-new") {
		t.Fatal("提交成功后草稿行应保持开启支持连续添加")
	}
	if !app.Exists("id:prefs-ignore-remove-types-2") {
		t.Fatal("新增类型应出现在清单第 3 行")
	}
	app.Focus("id:settings-ignore-types-new")
	app.Type("id:settings-ignore-types-new", "com.test.second")
	app.Key("Enter")
	app.Settle()
	if len(p.s.IgnoredPasteboardTypes) != 4 {
		t.Fatalf("连续添加第二条后类型清单应为 4 条，实际 %v", p.s.IgnoredPasteboardTypes)
	}

	// 重复提交同一类型：错误提示且不入库
	app.Press("id:prefs-ignore-add")
	app.Settle()
	app.Focus("id:settings-ignore-types-new")
	app.Type("id:settings-ignore-types-new", "com.test.ignored")
	app.Key("Enter")
	app.Settle()

	if !app.Exists("id:prefs-ignore-error") {
		t.Fatal("重复条目应显示错误提示")
	}
	if len(p.s.IgnoredPasteboardTypes) != 4 {
		t.Fatalf("重复条目不应入库，实际 %v", p.s.IgnoredPasteboardTypes)
	}
	if !app.Exists("id:settings-ignore-types-new") {
		t.Fatal("提交失败后草稿行应保留供修正")
	}

	// 移除第 1 条默认类型
	app.Press("id:prefs-ignore-remove-types-0")
	app.Settle()
	if len(p.s.IgnoredPasteboardTypes) != 3 {
		t.Fatalf("移除后清单应为 3 条，实际 %v", p.s.IgnoredPasteboardTypes)
	}
}

// TestPrefsIgnorePatternsValidate 验证：非法正则提交显示错误且不入清单，合法正则正常入库。
func TestPrefsIgnorePatternsValidate(t *testing.T) {
	isolateUserConfigDir(t)
	app, _, p := newPrefsTestApp(t)

	app.Press("id:prefs-tab-ignore")
	app.Settle()
	app.Press("id:prefs-ignore-tab-patterns")
	app.Settle()

	app.Press("id:prefs-ignore-add")
	app.Settle()
	app.Focus("id:settings-ignore-patterns-new")
	app.Type("id:settings-ignore-patterns-new", "(unclosed")
	app.Key("Enter")
	app.Settle()

	if !app.Exists("id:prefs-ignore-error") {
		t.Fatal("非法正则应显示错误提示")
	}
	if len(p.s.IgnoredPatterns) != 0 {
		t.Fatalf("非法正则不应入库，实际 %v", p.s.IgnoredPatterns)
	}

	// 修正为合法正则再提交：追加 ")" 补全分组
	app.Focus("id:settings-ignore-patterns-new")
	app.Type("id:settings-ignore-patterns-new", ")")
	app.Key("Enter")
	app.Settle()

	if len(p.s.IgnoredPatterns) != 1 || p.s.IgnoredPatterns[0] != "(unclosed)" {
		t.Fatalf("补全分组后应为合法正则 (unclosed)，实际 %v", p.s.IgnoredPatterns)
	}
	if app.Exists("id:prefs-ignore-error") {
		t.Fatal("提交成功后错误提示应消失")
	}
}

// TestPrefsIgnoreTypesReset 验证：自定义清单点「重置」恢复默认瞬态类型（r138 三组都有重置）。
func TestPrefsIgnoreTypesReset(t *testing.T) {
	isolateUserConfigDir(t)
	app, _, p := newPrefsTestApp(t, func(p *PopupState) {
		p.s.IgnoredPasteboardTypes = []string{"custom.type"}
	})

	app.Press("id:prefs-tab-ignore")
	app.Settle()
	app.Press("id:prefs-ignore-tab-types")
	app.Settle()
	if !app.Exists("id:prefs-ignore-remove-types-0") {
		t.Fatal("预置自定义类型应显示")
	}

	app.Press("id:prefs-ignore-reset")
	app.Settle()

	def := settings.Default()
	if len(p.s.IgnoredPasteboardTypes) != len(def.IgnoredPasteboardTypes) {
		t.Fatalf("重置后应恢复默认清单 %v，实际 %v", def.IgnoredPasteboardTypes, p.s.IgnoredPasteboardTypes)
	}
}

// TestPrefsIgnoreAppPicker 验证：选择应用对话框注入扫描结果后搜索过滤、点击候选行加入名单并关闭对话框。
func TestPrefsIgnoreAppPicker(t *testing.T) {
	isolateUserConfigDir(t)
	app, prefs, p := newPrefsTestApp(t)

	// 不走 openAppPicker（避免真实全盘扫描）：直接注入打开态与扫描结果
	app.Post(func() {
		prefs.appPickerOpen.Set(true)
		prefs.appPickerApps.Set([]appicon.AppEntry{
			{BundleID: "com.example.one", Name: "OneApp"},
			{BundleID: "com.example.edit", Name: "EditApp"},
		})
		prefs.appPickerScan.Set(false)
	})
	app.Settle()

	if !app.Exists("id:prefs-ignore-pick-app-com.example.one") {
		t.Fatal("对话框应列出候选应用")
	}

	// 搜索过滤：只保留名称匹配 "one" 的行
	app.Focus("id:prefs-ignore-pick-search")
	app.Type("id:prefs-ignore-pick-search", "one")
	app.Settle()
	if app.Exists("id:prefs-ignore-pick-app-com.example.edit") {
		t.Fatal("搜索后不匹配的候选行应被过滤")
	}
	if !app.Exists("id:prefs-ignore-pick-app-com.example.one") {
		t.Fatal("搜索后匹配的候选行应保留")
	}

	// 点击候选行：多选勾选（r156），勾选阶段不写入名单也不关闭
	app.Press("id:prefs-ignore-pick-app-com.example.one")
	app.Settle()
	if len(p.s.IgnoredSourceApps) != 0 {
		t.Fatalf("勾选阶段不应写入名单，实际 %v", p.s.IgnoredSourceApps)
	}
	if !app.Exists("id:prefs-ignore-pick-app-com.example.one") {
		t.Fatal("勾选后对话框应保持打开")
	}

	// 清空搜索恢复全部候选，勾选第二个应用（多选）
	app.Post(func() { prefs.appPickerQuery.Set("") })
	app.Settle()
	app.Press("id:prefs-ignore-pick-app-com.example.edit")
	app.Settle()

	// 点「添加」：批量写入勾选并关闭对话框
	app.Press("id:prefs-ignore-pick-confirm")
	app.Settle()

	got := map[string]bool{}
	for _, id := range p.s.IgnoredSourceApps {
		got[id] = true
	}
	if !got["com.example.one"] || !got["com.example.edit"] {
		t.Fatalf("添加后两个勾选应用都应写入忽略名单，实际 %v", p.s.IgnoredSourceApps)
	}
	if app.Exists("id:prefs-ignore-pick-app-com.example.one") {
		t.Fatal("添加后对话框应关闭")
	}
}

// TestPrefsSaveToast 验证：保存提示以右下角 toast 呈现（成功 3 秒自动关闭由框架计时器保证，此处验证 Show 后渲染）。
func TestPrefsSaveToast(t *testing.T) {
	app, prefs, _ := newPrefsTestApp(t)

	// 初始无保存提示
	if app.Exists("text:保存成功") {
		t.Fatal("初始不应显示保存提示")
	}

	// 弹出保存成功 toast（模拟 save 成功路径）
	app.Post(func() {
		prefs.toaster.Show(nsgoui.ToastContent{Type: nsgoui.ToastSuccess, Title: "保存成功", Duration: 3 * time.Second})
	})
	app.Settle()

	if !app.Exists("text:保存成功") {
		t.Fatal("保存成功 toast 应显示")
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

// TestPrefsWindowSurvivesSettingsRebuild 回归（r147）：设置窗口 scope 必须挂应用根作用域。
// 修复前 openPreferences 在事件上下文（OnPress 期间 rt.owner=按钮节点 scope）中调用时
// p.cx.Child() 会把窗口 scope 挂到临时上下文，settingsSig 触发主面板重建时窗口被级联
// 销毁（绕过 OnClosing）。测试在 Dynamic 构建上下文中等价模拟该非根执行场景。
func TestPrefsWindowSurvivesSettingsRebuild(t *testing.T) {
	isolateUserConfigDir(t)
	var st *PopupState
	opened := false
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目甲")})
		st.s.ShowFooter = false
		return core.Dynamic(func(cx *core.Scope) core.Node {
			// 订阅 settingsSig：变化即重建本层（销毁本层内容 scope 及其收养的窗口 scope）
			st.settingsSig.Get()
			// 首轮在 Dynamic 构建上下文（rt.owner=临时内容 scope，等价 OnPress）中打开设置窗口
			if !opened {
				opened = true
				st.openPreferences()
			}
			return st.buildContent(cx)
		})
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()

	if st.prefs.win == nil {
		t.Fatal("前置：设置窗口应已打开")
	}
	if st.prefs.win.Closed() {
		t.Fatal("前置：设置窗口打开后不应立即关闭")
	}

	// 模拟设置窗口内操作（选应用/删除忽略项）→ settingsSig 递增 → 主面板整树重建
	app.Post(func() { st.settingsSig.Set(st.settingsSig.Get() + 1) })
	app.Settle()

	if st.prefs.win.Closed() {
		t.Fatal("主面板重建后设置窗口必须存活（窗口 scope 应挂应用根而非事件上下文）")
	}
}

// ─── 敏感数据防护（能力扩展 15）───

// newSensitiveTestState 构造带敏感配置的 PopupState（不启动 UI），供 Sensitive 回调单测。
func newSensitiveTestState(s settings.Settings) *PopupState {
	return &PopupState{s: s, deps: &mockPlatformDeps{}}
}

// TestPopupStateSensitiveDrop 命中敏感且 SensitiveDrop 开启时返回丢弃。
func TestPopupStateSensitiveDrop(t *testing.T) {
	p := newSensitiveTestState(settings.Settings{
		SensitiveEnabled: true,
		SensitiveDrop:    true,
		SensitiveMask:    false,
	})
	it := history.Item{Kind: history.KindText, Text: "12345678"}
	hit, drop := p.Sensitive(it)
	if !hit || !drop {
		t.Fatalf("期望 hit=true drop=true，得到 hit=%v drop=%v", hit, drop)
	}
}

// TestPopupStateSensitiveMask 命中敏感且仅 SensitiveMask 开启时返回打码入库。
func TestPopupStateSensitiveMask(t *testing.T) {
	p := newSensitiveTestState(settings.Settings{
		SensitiveEnabled: true,
		SensitiveDrop:    false,
		SensitiveMask:    true,
	})
	it := history.Item{Kind: history.KindText, Text: "12345678"}
	hit, drop := p.Sensitive(it)
	if !hit || drop {
		t.Fatalf("期望 hit=true drop=false，得到 hit=%v drop=%v", hit, drop)
	}
}

// TestPopupStateSensitiveNoAction 两个动作开关都关闭时即使命中也不处置。
func TestPopupStateSensitiveNoAction(t *testing.T) {
	p := newSensitiveTestState(settings.Settings{
		SensitiveEnabled: true,
		SensitiveDrop:    false,
		SensitiveMask:    false,
	})
	it := history.Item{Kind: history.KindText, Text: "12345678"}
	hit, drop := p.Sensitive(it)
	if hit || drop {
		t.Fatalf("两个动作开关都关闭时应不处置（hit=false drop=false），得到 hit=%v drop=%v", hit, drop)
	}
}

// TestPopupStateSensitiveDisabled 总开关关闭时恒不处置。
func TestPopupStateSensitiveDisabled(t *testing.T) {
	p := newSensitiveTestState(settings.Settings{
		SensitiveEnabled: false,
		SensitiveDrop:    true,
		SensitiveMask:    true,
	})
	it := history.Item{Kind: history.KindText, Text: "12345678"}
	if hit, _ := p.Sensitive(it); hit {
		t.Fatal("总开关关闭时不应处置")
	}
}

// TestPopupStateSensitiveSourceHit 来源应用命中敏感名单即处置。
func TestPopupStateSensitiveSourceHit(t *testing.T) {
	p := newSensitiveTestState(settings.Settings{
		SensitiveEnabled:    true,
		SensitiveDrop:       true,
		SensitiveSourceApps: []string{"com.agilebits.onepassword"},
	})
	it := history.Item{Kind: history.KindText, Text: "hello", SourceApp: "com.agilebits.onepassword"}
	hit, drop := p.Sensitive(it)
	if !hit || !drop {
		t.Fatalf("来源命中应丢弃，得到 hit=%v drop=%v", hit, drop)
	}
}

// TestPopupStateSensitiveDropPriority Drop 与 Mask 同时开启时丢弃优先（方案 L51）。
func TestPopupStateSensitiveDropPriority(t *testing.T) {
	p := newSensitiveTestState(settings.Settings{
		SensitiveEnabled: true,
		SensitiveDrop:    true,
		SensitiveMask:    true,
	})
	it := history.Item{Kind: history.KindText, Text: "12345678"}
	hit, drop := p.Sensitive(it)
	if !hit || !drop {
		t.Fatalf("两动作同开时应丢弃优先，得到 hit=%v drop=%v", hit, drop)
	}
}

// TestPrefsSensitiveSwitchesPersist 高级 tab 敏感开关点击后立即落盘（方案 L100）。
func TestPrefsSensitiveSwitchesPersist(t *testing.T) {
	isolateUserConfigDir(t)
	app, _, _ := newPrefsTestApp(t, func(p *PopupState) {
		// 真实 save 会触发 refresh，需 store 与 items/menuRow 信号（临时目录隔离）
		p.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 100)
		t.Cleanup(func() { p.store.Close() }) // Windows 上须关闭 db 句柄释放文件锁
		p.items = core.NewSignalFunc[[]history.Item](p.cx, nil, nil)
		p.menuRow = core.NewSignal(p.cx, int64(-1))
	})
	app.Press("id:prefs-tab-advanced")
	app.Settle()
	before := settings.Load()
	for _, id := range []string{"prefs-sensitive-enabled", "prefs-sensitive-drop", "prefs-sensitive-mask", "prefs-sensitive-mask-on-copy"} {
		app.Press("id:" + id)
	}
	app.Settle()
	got := settings.Load()
	if got.SensitiveEnabled == before.SensitiveEnabled || got.SensitiveDrop == before.SensitiveDrop ||
		got.SensitiveMask == before.SensitiveMask || got.SensitiveMaskOnCopy == before.SensitiveMaskOnCopy {
		t.Fatalf("敏感开关点击后应逐项翻转落盘：before(enabled=%v drop=%v mask=%v maskOnCopy=%v) after(%v %v %v %v)",
			before.SensitiveEnabled, before.SensitiveDrop, before.SensitiveMask, before.SensitiveMaskOnCopy,
			got.SensitiveEnabled, got.SensitiveDrop, got.SensitiveMask, got.SensitiveMaskOnCopy)
	}
}

// L7 修复回归：closed 置位后 watchSleep 应在一个分片（≤200ms）内返回 false，不睡满整段。
func TestWatchSleepEarlyExit(t *testing.T) {
	ps := &prefsState{}
	ps.closed.Store(true)
	start := time.Now()
	if ps.watchSleep(3 * time.Second) {
		t.Fatal("closed 后 watchSleep 应返回 false")
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("退出过慢: %v", d)
	}
}

// L7 修复回归：未关闭时应完整等待并返回 true。
func TestWatchSleepFullWait(t *testing.T) {
	ps := &prefsState{}
	start := time.Now()
	if !ps.watchSleep(250 * time.Millisecond) {
		t.Fatal("未关闭时 watchSleep 应返回 true")
	}
	if time.Since(start) < 200*time.Millisecond {
		t.Fatal("等待时间不足")
	}
}
