// Package ui 的附属窗口：「偏好设置」（顶部 tab 栏按分类切换 + 分组卡片布局，可滚动）。控件直接绑定信号即时写盘生效，重复打开时前置已有窗口。
package ui

import (
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/thking/swallowpaste/internal/appicon"
	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/paste"
	"github.com/thking/swallowpaste/internal/settings"
)

// pastePermitted 辅助功能授权状态三态值。
const (
	pastePermUnknown = iota // 探测中，状态指示不显示
	pastePermGranted        // 已授权，绿点
	pastePermDenied         // 未授权，「去授权」按钮
)

// pastePermDot 实心圆点 SVG（lucide 无实心 Circle 变体；currentColor 跟随 Icon tint）。
var pastePermDot = core.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="currentColor"><circle cx="12" cy="12" r="9"/></svg>`))

func pastePermDotSVG() *core.SVG { return pastePermDot }

// prefsState 持有偏好设置窗口打开期间的编辑状态（信号在应用作用域创建，不随内容重渲染重置）；debugPrefs 全局变量已移至 openperf_debug.go 仅 -tags openperf 构建编译，避免生产包泄漏状态。

type prefsState struct {
	// 窗口作用域：快捷键录制控件信号挂载用（newPrefsState 赋值）
	cx *core.Scope
	// surfaceScope 偏好设置窗口内容作用域：背景暗色判定读它才能跟随系统外观变化
	surfaceScope *core.Scope

	// 顶部 tab 选中分类 ID（general/appearance/storage/shortcuts/advanced），重开窗口随新状态重置回通用
	tab *core.Signal[string]

	// 忽略分类（r139）：子 tab + 统一列表
	ignoreTab          *core.Signal[string] // 分类内子 tab（apps/types/patterns），默认忽略应用
	ignoreErr          *core.Signal[string] // 清单操作错误提示（空=隐藏，非法/重复条目回退并提示）
	ignoreAddOpen      *core.Signal[string] // 草稿行所在子 tab（空=无草稿行）：点「+ 添加」追加草稿行进入编辑态
	ignoreAddDraft     string               // 草稿行编辑缓冲（普通字段，OnChange 不触发重建避免焦点丢失）
	ignoreAddCommitted bool                 // 草稿行提交标志（跨 Dynamic 重建共享，防止旧闭包 OnBlur 重复提交）
	ignoreDrafts       map[string]string    // 已有条目行内编辑缓冲：key "子tab:索引" → 编辑中值，提交后清除

	// 选择应用对话框（r139）
	appPickerOpen   *core.Signal[bool]               // 对话框开关
	appPickerApps   *core.Signal[[]appicon.AppEntry] // 扫描结果（后台 goroutine 写入）
	appPickerScan   *core.Signal[bool]               // 扫描进行中
	appPickerQuery  *core.Signal[string]             // 搜索词（列表 Dynamic 过滤，搜索框自身不重建保焦点）
	appPickerTarget *core.Signal[string]             // 目标名单（ignore=忽略来源 / sensitive=敏感来源）
	appPickerPicked *core.Signal[[]string]           // 对话框多选勾选的 bundle id（r156）

	// 通用
	launchAtLogin        *core.Signal[bool]
	checkForUpdatesAuto  *core.Signal[bool]
	updateTrack          *core.Signal[string]
	updateChannel        *core.Signal[string]
	clearHistoryOnQuit   *core.Signal[bool]
	clearHistoryDays     *core.Signal[string]
	clearSystemClipboard *core.Signal[bool]

	// 敏感数据防护（能力扩展 15）
	sensitiveEnabled    *core.Signal[bool]
	sensitiveDrop       *core.Signal[bool]
	sensitiveMask       *core.Signal[bool]
	sensitiveMaskOnCopy *core.Signal[bool]
	// 5 条内置规则各自的 Signal：避免 sensitiveRulesSection 每次 Dynamic 重建时新建（D6）
	sensitiveRules map[string]*core.Signal[bool]

	// 外观
	theme                    *core.Signal[string]
	panelLayout              *core.Signal[string]
	menuIcon                 *core.Signal[string]
	imageHeight              *core.Signal[string]
	panelOpacity             *core.Signal[string]
	openPreviewAutomatically *core.Signal[bool]
	showFooter               *core.Signal[bool]

	// 存储
	saveFiles  *core.Signal[bool]
	saveImages *core.Signal[bool]
	saveText   *core.Signal[bool]
	sortBy     *core.Signal[string]
	maxItems   *core.Signal[string]

	// 快捷键设置
	hotkey        *core.Signal[string]
	pinHotkey     *core.Signal[string]
	deleteHotkey  *core.Signal[string]
	previewHotkey *core.Signal[string]

	// 粘贴增强（r108 ⑥⑦⑧）：自动粘贴 / 复制为纯文本 / 序列粘贴开关与触发键
	pasteAuto        *core.Signal[bool]
	copyAsPlainText  *core.Signal[bool]
	pasteQueue       *core.Signal[bool]
	pasteQueueHotkey *core.Signal[string]

	// pastePermitted 辅助功能授权状态（仅 macOS 探测）：pastePermUnknown 探测中 / pastePermGranted 已授权 / pastePermDenied 未授权
	pastePermitted *core.Signal[int]

	// pasteHint 权限区补充提示（Linux「安装工具」点击后展示安装命令，避免按钮无实际动作）
	pasteHint *core.Signal[string]

	// pasteWatchRunning 权限轮询单飞标志：轮询进行中重复点击「去授权」不叠加 goroutine
	pasteWatchRunning atomic.Bool

	// closed 窗口是否已关闭：后台授权探测/轮询据此退出并丢弃过期 Post
	closed atomic.Bool

	// 快捷键录制控件（替代手动文本输入）；newPrefsState 尾部构造需引用 st 自身
	hotkeyCtl  hotkeyRecorder
	pinCtl     hotkeyRecorder
	deleteCtl  hotkeyRecorder
	previewCtl hotkeyRecorder
	queueCtl   hotkeyRecorder

	// 保存提示：右下角 toast 栈（成功 3 秒自动关闭，失败持续显示）
	toaster *ui.Toaster

	// 立即生效回调：控件变更时触发写盘+刷新；content(p) 装配为 save(p)，测试注入空操作。
	onApply func()

	// ensureAcc 辅助功能授权引导函数（P7-8.4：默认 paste.EnsureAccessibility，测试注入空操作）
	ensureAcc func() error
}

// newPrefsState 从当前配置初始化编辑状态。
func newPrefsState(cx *core.Scope, s settings.Settings) *prefsState {
	str := func(v string) *core.Signal[string] { return core.NewSignal(cx, v) }
	flag := func(v bool) *core.Signal[bool] { return core.NewSignal(cx, v) }
	st := &prefsState{
		// 顶部 tab：默认通用
		tab: str("general"),

		// 忽略分类（r139）：子 tab 默认忽略应用
		ignoreTab:     str("apps"),
		ignoreErr:     str(""),
		ignoreAddOpen: str(""),
		ignoreDrafts:  map[string]string{},

		// 选择应用对话框（r139）
		appPickerOpen:   flag(false),
		appPickerApps:   core.NewSignalFunc[[]appicon.AppEntry](cx, nil, nil),
		appPickerScan:   flag(false),
		appPickerQuery:  str(""),
		appPickerTarget: str("ignore"),
		appPickerPicked: core.NewSignalFunc[[]string](cx, nil, nil),

		// 通用
		launchAtLogin:        flag(s.LaunchAtLogin),
		checkForUpdatesAuto:  flag(s.CheckForUpdatesAuto),
		updateTrack:          str(s.UpdateTrack),
		updateChannel:        str(s.UpdateChannel),
		clearHistoryOnQuit:   flag(s.ClearHistoryOnQuit),
		clearHistoryDays:     str(strconv.Itoa(s.ClearHistoryDays)),
		clearSystemClipboard: flag(s.ClearSystemClipboard),

		// 敏感数据防护（能力扩展 15）
		sensitiveEnabled:    flag(s.SensitiveEnabled),
		sensitiveDrop:       flag(s.SensitiveDrop),
		sensitiveMask:       flag(s.SensitiveMask),
		sensitiveMaskOnCopy: flag(s.SensitiveMaskOnCopy),
		sensitiveRules: map[string]*core.Signal[bool]{
			clipboard.SensitiveRuleDigits8:   flag(clipboard.RuleEnabled(s.SensitiveRules, clipboard.SensitiveRuleDigits8)),
			clipboard.SensitiveRuleHex32:     flag(clipboard.RuleEnabled(s.SensitiveRules, clipboard.SensitiveRuleHex32)),
			clipboard.SensitiveRuleBase64_20: flag(clipboard.RuleEnabled(s.SensitiveRules, clipboard.SensitiveRuleBase64_20)),
			clipboard.SensitiveRuleKeyword:   flag(clipboard.RuleEnabled(s.SensitiveRules, clipboard.SensitiveRuleKeyword)),
			clipboard.SensitiveRuleOTP6:      flag(clipboard.RuleEnabled(s.SensitiveRules, clipboard.SensitiveRuleOTP6)),
		},

		pasteAuto:       flag(s.PasteAutomatically),
		copyAsPlainText: flag(s.CopyAsPlainText),
		pasteQueue:      flag(s.PasteQueue),
		pastePermitted:  core.NewSignal(cx, pastePermUnknown),
		pasteHint:       core.NewSignal(cx, ""),

		// 外观
		theme:                    str(s.Theme),
		panelLayout:              str(s.PanelLayout),
		menuIcon:                 str(s.MenuIcon),
		imageHeight:              str(strconv.FormatFloat(s.ImageHeight, 'f', -1, 64)),
		panelOpacity:             str(strconv.FormatFloat(s.PanelOpacity, 'f', -1, 64)),
		openPreviewAutomatically: flag(s.OpenPreviewAutomatically),
		showFooter:               flag(s.ShowFooter),

		// 存储
		saveFiles:  flag(s.SaveFiles),
		saveImages: flag(s.SaveImages),
		saveText:   flag(s.SaveText),
		sortBy:     str(s.SortBy),
		maxItems:   str(strconv.Itoa(s.MaxItems)),

		// 快捷键设置
		hotkey:           str(s.HotkeyStr),
		pinHotkey:        str(s.PinHotkey),
		deleteHotkey:     str(s.DeleteHotkey),
		previewHotkey:    str(s.PreviewHotkey),
		pasteQueueHotkey: str(s.PasteQueueHotkey),

		onApply:   func() {},
		ensureAcc: paste.EnsureAccessibility,
	}
	st.cx = cx
	st.toaster = ui.NewToaster(cx)
	// 录制控件在字面量外构造：需要引用 st 自身
	st.hotkeyCtl = newHotkeyRecorder(st.cx, func() { st.onApply() }, st.hotkey, "prefs-hotkey")
	st.pinCtl = newHotkeyRecorder(st.cx, func() { st.onApply() }, st.pinHotkey, "prefs-pin-hotkey")
	st.deleteCtl = newHotkeyRecorder(st.cx, func() { st.onApply() }, st.deleteHotkey, "prefs-delete-hotkey")
	st.previewCtl = newHotkeyRecorder(st.cx, func() { st.onApply() }, st.previewHotkey, "prefs-preview-hotkey")
	st.queueCtl = newHotkeyRecorder(st.cx, func() { st.onApply() }, st.pasteQueueHotkey, "prefs-queue-hotkey")
	return st
}

// openPreferences 打开「偏好设置」窗口（P7-8.3：使用 auxiliaryWindow 统一管理生命周期）。
func (p *PopupState) openPreferences() {
	if p.prefs.showFront() {
		return
	}
	var scope *core.Scope
	p.cx.Run(func() { scope = p.cx.Child() }) // 窗口 scope 挂应用根，避免主面板重建级联销毁
	prefs := newPrefsState(scope, settings.Load())
	setDebugPrefs(prefs) // openperf 构建中赋值给全局变量，生产构建为空操作（见 openperf_debug.go / openperf_noop.go）
	// 显示名表已由应用启动阶段预热（见 app.go）：此处不再触发全盘扫描，避免秒级 plutil 子进程风暴拖慢本窗口首帧渲染
	prefs.probePastePermission()
	// P1：打开偏好页时回读系统真实开机自启状态校正开关，避免用户在系统里手动关掉后偏好页仍显示「开」。
	prefs.syncLaunchAtLoginFromSystem(p)
	p.prefs.openWithScope(scope, desktop.WindowOptions{
		Title:  "偏好设置",
		Width:  640,
		Height: 600,
	}, func(cx *core.Scope) core.Node {
		prefs.surfaceScope = cx
		return prefs.content(p)
	}, func() {
		prefs.closed.Store(true)
	})
}

// switchControl macOS 原生样式开关（v0.6.0 起自动用系统开关，无则回退内置样式）；SizeSmall 行内更小巧。
func (ps *prefsState) switchControl(sig *core.Signal[bool], testID, label string) ui.Switch {
	return ui.Switch{
		Checked:  sig.Get,
		OnChange: func(v bool) { sig.Set(v); ps.onApply() },
		Label:    label,
		Size:     ui.SizeSmall,
		TestID:   testID,
	}
}

// pasteAutoControl 自动粘贴开关：开启时后台引导授权（macOS 未授权辅助功能则打开系统设置面板）。
func (ps *prefsState) pasteAutoControl() ui.Switch {
	sw := ps.switchControl(ps.pasteAuto, "prefs-paste-automatically", "自动粘贴")
	orig := sw.OnChange
	sw.OnChange = func(v bool) {
		orig(v)
		if v {
			go func() { _ = ps.ensureAcc() }()
		}
	}
	return sw
}

// pasteAutoRow 自定义行：授权指示跟随标题文字（复刻 FormRow 布局），开关保持与其他行右对齐不受挤压。
func (ps *prefsState) pasteAutoRow(item ui.SettingsItem, testID string) core.Node {
	colors := ui.ColorsOf(ps.windowScope())
	desc := ui.Text(item.Description, 11.5, ui.Regular, colors.Muted)
	desc.Style.LineHeight = 15
	return core.View{
		Label:  item.Title,
		TestID: testID,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(40), Padding: core.Symmetric(6, 12)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 1, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							ui.Text(item.Title, 13, ui.Regular, colors.Text),
							ps.pastePermissionIndicator(),
						},
					},
					desc,
				},
			},
			core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{item.Control}},
		},
	}
}

// probePastePermission 后台探测粘贴可用性（macOS 探测辅助功能授权；Linux 检查 xdotool/ydotool 安装），更新状态信号；探测为进程内查询不卡 UI（P3-4.5 后 macOS 无子进程）。
func (ps *prefsState) probePastePermission() {
	// Windows 无需权限也无需外部工具，不显示指示器
	if runtime.GOOS == "windows" {
		return
	}
	go func() {
		ok := paste.Available()
		if ps.closed.Load() {
			return
		}
		ps.cx.Post(func() {
			if ps.closed.Load() {
				return
			}
			if ok {
				ps.pastePermitted.Set(pastePermGranted)
			} else {
				ps.pastePermitted.Set(pastePermDenied)
			}
		})
	}()
}

// watchSleep 分段等待 d（100ms 片）：窗口关闭立即返回 false（L7 修复，替代整段 Sleep 阻塞）。
func (ps *prefsState) watchSleep(d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); {
		if ps.closed.Load() {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
	return !ps.closed.Load()
}

// watchPastePermission 「去授权」后后台轮询：授权完成自动刷新为绿点，窗口关闭（closed）立即退出；设 5 分钟超时上限（100 轮 × 3 秒），超时后停止轮询，用户需重新点击「去授权」（P1-2.6 修复）。
func (ps *prefsState) watchPastePermission() {
	// 单飞去重：已有轮询进行中时直接返回，防止连点叠加 goroutine
	if !ps.pasteWatchRunning.CompareAndSwap(false, true) {
		return
	}
	defer ps.pasteWatchRunning.Store(false)
	// 超时上限：5 分钟（100 轮 × 3 秒），避免用户不授权也不关窗口时永久轮询
	const maxRounds = 100
	for i := 0; i < maxRounds; i++ {
		// 窗口已关闭：退出轮询
		if ps.closed.Load() {
			return
		}
		// L7 修复：3 秒等待拆成 100ms 片，关窗后最多 100ms 退出而非睡满整段
		if !ps.watchSleep(3 * time.Second) {
			return
		}
		if paste.Available() {
			ps.cx.Post(func() {
				if !ps.closed.Load() {
					ps.pastePermitted.Set(pastePermGranted)
				}
			})
			return
		}
	}
	// 超时：最后一轮探测可能恰逢用户刚完成授权（3 秒间隔内），再探测一次避免误报未授权
	if paste.Available() {
		ps.cx.Post(func() {
			if !ps.closed.Load() {
				ps.pastePermitted.Set(pastePermGranted)
			}
		})
		return
	}
	ps.cx.Post(func() {
		if !ps.closed.Load() {
			ps.pastePermitted.Set(pastePermDenied)
		}
	})
}

// pastePermissionIndicator 授权状态指示：绿点=已授权/工具已安装；「去授权」按钮=macOS 未授权；「安装工具」按钮=Linux 工具缺失；探测中不显示。
func (ps *prefsState) pastePermissionIndicator() core.Node {
	green := core.RGB(0x34C759) // macOS 系统绿
	return core.Dynamic(func(cx *core.Scope) core.Node {
		switch ps.pastePermitted.Get() {
		case pastePermGranted:
			return ui.Icon(pastePermDotSVG, 10, func() core.Color { return green })
		case pastePermDenied:
			// macOS 未授权显示「去授权」；Linux 工具缺失显示「安装工具」，点击后工具仍缺失则展示引导文案
			isLinux := runtime.GOOS == "linux"
			label := "去授权"
			if isLinux {
				label = "安装工具"
			}
			onPress := func() {
				go func() {
					if err := ps.ensureAcc(); err != nil {
						ps.cx.Post(func() {
							if !ps.closed.Load() {
								ps.pasteHint.Set("终端安装 xdotool 或 ydotool 后点击重试")
							}
						})
					}
				}()
				go ps.watchPastePermission()
			}
			// macOS 未授权：tag 胶囊样式（warn 橙色），点击仍触发授权引导
			if !isLinux {
				return base.Button{
					TestID:   "prefs-paste-permission",
					OnPress:  func(core.PressEvent) { onPress() },
					Style:    core.Style{Cursor: core.CursorPointer},
					Children: []core.Node{ui.Badge{Text: label, Variant: ui.BadgeWarn}},
				}
			}
			btn := ui.Button{Text: label, Variant: ui.ButtonGhost, TestID: "prefs-paste-permission", OnPress: onPress}
			return core.View{
				StyleFunc: func() core.Style {
					return core.Style{AlignItems: core.AlignCenter, Gap: 6}
				},
				Children: []core.Node{
					btn,
					core.Text{
						ContentFunc: func() string { return ps.pasteHint.Get() },
						Style:       core.Style{FontSize: 12, Color: core.RGB(0x888888)},
					},
				},
			}
		}
		return core.View{}
	})
}

// selectControl 带样式的下拉选择。
func (ps *prefsState) selectControl(sig *core.Signal[string], options []ui.Option[string], label string) ui.Select[string] {
	return ui.Select[string]{
		Options:     options,
		Value:       sig.Get,
		OnChange:    func(v string) { sig.Set(v); ps.onApply() },
		Label:       label,
		Placeholder: "未设置",
	}
}

// inputControl 带样式的文本输入框：编辑中只更新信号，失焦/回车才触发保存，dirty 门控防未编辑误存，统一 120pt 宽。
func (ps *prefsState) inputControl(sig *core.Signal[string], testID, hint, label string) ui.Input {
	dirty := false
	apply := func() {
		if dirty {
			dirty = false
			ps.onApply()
		}
	}
	return ui.Input{
		Value:       sig.Get,
		OnChange:    func(v string) { sig.Set(v); dirty = true },
		OnSubmit:    func(string) { apply() },
		OnBlur:      apply,
		Placeholder: hint,
		Label:       label,
		Style:       core.Style{Width: core.Pt(120)},
		TestID:      testID,
	}
}

// ignoreOps 忽略清单统一编辑操作绑定：三小类共用列表行控件与底部按钮，仅数据源与回调不同。
type ignoreOps struct {
	title       string                  // 卡片内标题
	desc        string                  // 卡片下方说明文字（Maccy 风格）
	empty       string                  // 空清单引导文案
	placeholder string                  // 草稿行占位提示
	items       func() []string         // 当前清单（UI 线程读）
	add         func(string) error      // 追加并保存
	setAt       func(int, string) error // 行内编辑并保存（失败回退）
	removeAt    func(int)               // 删除并保存
	reset       func()                  // 恢复默认并保存
	pickApps    bool                    // 是否显示「选择应用…」（仅忽略应用）
}

// opsForSub 绑定子 tab 对应清单的操作：apps=来源应用 / types=剪切板类型 / patterns=正则表达式。
func (ps *prefsState) opsForSub(p *PopupState, sub string) ignoreOps {
	switch sub {
	case "types":
		return ignoreOps{
			title: "忽略剪切板类型", empty: "暂无忽略类型", placeholder: "如 com.agilebits.onepassword",
			desc:  "忽略指定剪贴板类型的内容，内容不会进入历史记录。默认提供了一些常见应用的类型，可按需添加自定义类型。",
			items: func() []string { return p.s.IgnoredPasteboardTypes },
			add:   p.addIgnoredPasteboardType, setAt: p.setIgnoredPasteboardType,
			removeAt: p.removeIgnoredPasteboardType, reset: p.resetIgnoredPasteboardTypes,
		}
	case "patterns":
		return ignoreOps{
			title: "忽略正则表达式", empty: "暂无忽略规则", placeholder: "如 ^\\d{6}$",
			desc:  "忽略匹配正则表达式的文本或文件路径，内容不会进入历史记录。",
			items: func() []string { return p.s.IgnoredPatterns },
			add:   p.addIgnoredPattern, setAt: p.setIgnoredPattern,
			removeAt: p.removeIgnoredPattern, reset: p.resetIgnoredPatterns,
		}
	default: // apps
		return ignoreOps{
			title: "忽略来源应用", empty: "暂无忽略应用", placeholder: "如 com.agilebits.onepassword",
			desc:  "忽略来自这些应用的剪贴板内容，内容不会进入历史记录。",
			items: func() []string { return p.s.IgnoredSourceApps },
			add: func(v string) error {
				return p.addToStringList(func() []string { return p.s.IgnoredSourceApps }, func(l []string) { p.s.IgnoredSourceApps = l }, v)
			},
			// 按索引删除（带边界保护）：双击/重复点击时 UI 尚未重建，直接索引旧列表会越界 panic 导致应用退出
			setAt: p.setIgnoredSourceAppAt, removeAt: p.removeIgnoredSourceAppAt,
			reset: p.resetIgnoredSourceApps, pickApps: true,
		}
	}
}

// ignorePane 忽略分类页：顶部小号下划线子 tab（与外层胶囊大 tab 层级区分）+ 唯一列表区域，切换子 tab 仅更换数据源。
func (ps *prefsState) ignorePane(p *PopupState) core.Node {
	return core.View{
		StyleFunc: func() core.Style { return core.Style{Direction: core.Column, Gap: core.Points(16)} },
		Children: []core.Node{
			ui.Tabs[string]{
				Variant: ui.TabsUnderline,
				Size:    ui.SizeSmall,
				Options: []ui.Option[string]{
					{Value: "apps", Label: "忽略应用", TestID: "prefs-ignore-tab-apps"},
					{Value: "types", Label: "剪切板类型", TestID: "prefs-ignore-tab-types"},
					{Value: "patterns", Label: "正则表达式", TestID: "prefs-ignore-tab-patterns"},
				},
				Value:    ps.ignoreTab.Get,
				OnChange: func(v string) { ps.ignoreTab.Set(v); ps.ignoreErr.Set(""); ps.ignoreAddOpen.Set("") },
				Label:    "忽略规则小类",
				TestID:   "prefs-ignore-tabs",
			},
			// 唯一列表区域：读 ignoreTab / prefsSig / ignoreErr / ignoreAddOpen，任一变化重建
			core.Dynamic(func(cx *core.Scope) core.Node {
				return ps.ignoreListCard(p, ps.ignoreTab.Get())
			}),
		},
	}
}

// ignoreListCard 忽略清单卡片：统一列表行（已有条目=无边框 Input 行内编辑 + 行尾移除按钮；草稿行=带边框 Input）+ 底部按钮行（+ 添加 / 选择应用…；右 重置）+ 错误提示行。
func (ps *prefsState) ignoreListCard(p *PopupState, sub string) core.Node {
	p.prefsSig.Get() // 清单保存后重建（P7-8.1：设置页专用信号）
	subErr := ps.ignoreErr.Get()
	addOpen := ps.ignoreAddOpen.Get() == sub
	ops := ps.opsForSub(p, sub)

	rows := make([]core.Node, 0, len(ops.items())+2)
	// 标题在卡片内首行（对齐 Maccy 截图），FormSection 自动加分隔线
	rows = append(rows, core.View{
		StyleFunc: func() core.Style {
			return core.Style{Padding: core.Symmetric(8, 12)}
		},
		Children: []core.Node{core.Text{
			ContentFunc: func() string { return ops.title },
			Style:       core.Style{FontSize: 13},
		}},
	})
	for i := range ops.items() {
		rows = append(rows, ps.ignoreRow(p, ops, sub, i))
	}
	if addOpen {
		rows = append(rows, ps.ignoreAddRow(ops, sub))
	}
	if len(rows) == 0 {
		rows = append(rows, core.View{
			StyleFunc: func() core.Style {
				return core.Style{JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Padding: core.Symmetric(20, 12)}
			},
			Children: []core.Node{core.Text{
				ContentFunc: func() string { return ops.empty },
				Style:       core.Style{FontSize: 13, Color: p.textSecondary()},
			}},
		})
	}

	var left core.Node
	if ops.pickApps {
		// 忽略应用仅支持从「选择应用」对话框添加，不提供手输入口
		left = ps.ignoreAppPickerButton(p, sub)
	} else {
		left = core.View{
			StyleFunc: func() core.Style {
				return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: core.Points(8)}
			},
			Children: []core.Node{
				ui.Button{Icon: lucide.Plus, Variant: ui.ButtonGhost, Label: "添加",
					TestID: "prefs-ignore-add",
					OnPress: func() {
						ps.ignoreErr.Set("")
						ps.ignoreAddDraft = ""
						ps.ignoreAddCommitted = false
						ps.ignoreAddOpen.Set(sub)
					}},
			},
		}
	}
	footer := []core.Node{left}
	footer = append(footer, ui.Button{Text: "重置", Variant: ui.ButtonOutline, TestID: "prefs-ignore-reset",
		OnPress: func() { ops.reset(); ps.ignoreErr.Set(""); ps.ignoreAddOpen.Set("") }})

	children := []core.Node{
		ui.FormSection{Footer: ops.desc, Children: rows, CardStyleFunc: func() core.Style {
			// 卡片撑满可用高度（对齐 Maccy 截图大卡片），空清单时不塌缩
			base := core.Style{MinHeight: core.Pt(380)}
			if ps.prefDark(p) {
				return base
			}
			return base.Merge(core.Style{Background: core.RGBA(0xFFFFFF, 1), BorderWidth: 1, BorderColor: p.borderColor()})
		}},
		core.View{
			StyleFunc: func() core.Style {
				return core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter}
			},
			Children: footer,
		},
	}
	if subErr != "" {
		children = append(children, core.View{TestID: "prefs-ignore-error", Children: []core.Node{core.Text{
			ContentFunc: func() string { return ps.ignoreErr.Get() },
			Style:       core.Style{FontSize: 12, Color: core.RGBA(0xD9534F, 1)},
		}}})
	}
	return core.View{StyleFunc: func() core.Style { return core.Style{Direction: core.Column, Gap: core.Points(12)} }, Children: children}
}

// ignoreRow 忽略清单行：apps=图标+显示名（不可编辑，− 在行尾）；types/patterns=无边框 Input 行内编辑（失焦/回车提交，失败提示并回退）；行间分隔线由 FormSection 的 divided 统一绘制，行自身不再画线避免双线。
func (ps *prefsState) ignoreRow(p *PopupState, ops ignoreOps, sub string, i int) core.Node {
	key := sub + ":" + strconv.Itoa(i)
	removeBtn := ui.Button{Icon: lucide.Minus, Variant: ui.ButtonGhost, Label: "移除",
		TestID: "prefs-ignore-remove-" + sub + "-" + strconv.Itoa(i),
		OnPress: func() {
			delete(ps.ignoreDrafts, key)
			ops.removeAt(i)
			ps.ignoreErr.Set("")
		}}
	if sub == "apps" {
		// 来源应用行：图标 + 显示名（选中应用后仅展示不可改，删除名单走 − 按钮）
		if p.namesReady != nil {
			p.namesReady.Get() // 跟踪：显示名就绪后重渲染补画中文名
		}
		id := ops.items()[i]
		name := appicon.Name(id)
		if name == "" {
			name = id
		}
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: core.Points(10), Padding: core.Symmetric(4, 12)}
			},
			Children: []core.Node{
				ps.appPickerIcon(p, id),
				core.Text{ContentFunc: func() string { return name },
					MaxLines: 1,
					Style:    core.Style{FontSize: 13, FlexGrow: 1}},
				removeBtn,
			},
		}
	}
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Direction: core.Row, AlignItems: core.AlignCenter, Gap: core.Points(8),
				Padding: core.Symmetric(4, 12),
			}
		},
		Children: []core.Node{
			ui.Input{
				Value: func() string {
					if d, ok := ps.ignoreDrafts[key]; ok {
						return d
					}
					return ops.items()[i]
				},
				OnChange:    func(v string) { ps.ignoreDrafts[key] = v },
				OnSubmit:    func(string) { ps.ignoreCommit(ops, key, i) },
				OnBlur:      func() { ps.ignoreCommit(ops, key, i) },
				Placeholder: ops.placeholder,
				StyleFunc: func() core.Style {
					// FillRest 占满行宽把 − 推到行尾；core.Zero 显式清边框（零值在 Merge 中不覆盖），透明背景盖掉默认白底
					return ui.FillRest.Merge(core.Style{BorderWidth: core.Zero, Background: core.RGBA(0xffffff, 0)})
				},
				TestID: "settings-ignore-" + sub + "-" + strconv.Itoa(i),
			},
			removeBtn,
		},
	}
}

// ignoreAddRow 草稿行（点「+ 添加」出现在列表尾部）：无边框 Input，回车/失焦提交——空值关闭、成功清草稿保持开启、失败保留并提示；committed 存 prefsState 跨 Dynamic 重建共享防旧闭包重复提交（P4-5.4），OnChange（新输入）时重置，OnSubmit 后的 OnBlur 不重复提交也不因空草稿关闭。
func (ps *prefsState) ignoreAddRow(ops ignoreOps, sub string) core.Node {
	commit := func() {
		if ps.ignoreAddCommitted {
			return
		}
		ps.ignoreAddCommitted = true
		if strings.TrimSpace(ps.ignoreAddDraft) == "" {
			ps.ignoreAddOpen.Set("") // 空草稿失焦：收起草稿行
			return
		}
		if err := ops.add(ps.ignoreAddDraft); err != nil {
			ps.ignoreErr.Set(err.Error()) // 保留草稿行供修正
			ps.ignoreAddCommitted = false
			return
		}
		ps.ignoreAddDraft = ""
		ps.ignoreErr.Set("")
		// 不重置 ignoreAddCommitted：防止 OnSubmit 后的 OnBlur 再次触发 commit，用户开始输入新内容时通过 OnChange 重置（见下）
	}
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(4, 12)}
		},
		Children: []core.Node{
			ui.Input{
				Value:       func() string { return ps.ignoreAddDraft },
				OnChange:    func(v string) { ps.ignoreAddDraft = v; ps.ignoreAddCommitted = false }, // 用户输入新内容时重置提交标志
				OnSubmit:    func(string) { commit() },
				OnBlur:      func() { commit() },
				Placeholder: ops.placeholder,
				StyleFunc: func() core.Style {
					return ui.FillRest.Merge(core.Style{BorderWidth: core.Zero, Background: core.RGBA(0xffffff, 0)})
				},
				TestID: "settings-ignore-" + sub + "-new",
			},
		},
	}
}

// ignoreCommit 提交已有条目的行内编辑：草稿与原值相同则跳过；成功清草稿（保存内 bump 重建），失败提示且重建后回退显示原值。
func (ps *prefsState) ignoreCommit(ops ignoreOps, key string, i int) {
	v, ok := ps.ignoreDrafts[key]
	if !ok {
		return
	}
	// 行已被删除后草稿仍残留时旧闭包可能触发：越界保护并清草稿
	items := ops.items()
	if i < 0 || i >= len(items) {
		delete(ps.ignoreDrafts, key)
		return
	}
	if v == items[i] {
		delete(ps.ignoreDrafts, key)
		return
	}
	if err := ops.setAt(i, v); err != nil {
		ps.ignoreErr.Set(err.Error())
	}
	delete(ps.ignoreDrafts, key)
}

// ignoreAppPickerButton 「选择应用…」入口（仅忽略应用子 tab）：与「+ 添加」并排。
func (ps *prefsState) ignoreAppPickerButton(p *PopupState, sub string) core.Node {
	return ui.Button{Text: "选择应用…", Variant: ui.ButtonOutline, TestID: "prefs-ignore-pick",
		OnPress: func() { ps.openAppPicker("ignore") }}
}

// openAppPicker 打开应用选择对话框：列表优先读启动预热的缓存秒开；未就绪时先让对话框完成首帧渲染，再后台全盘扫描并经 Prime 回填缓存（启动预热失败的兜底）。target 为目标名单："ignore"=忽略来源，"sensitive"=敏感来源（能力扩展 15）。
func (ps *prefsState) openAppPicker(target string) {
	ps.appPickerTarget.Set(target)
	ps.appPickerQuery.Set("")
	ps.appPickerPicked.Set(nil)
	ps.appPickerScan.Set(true)
	ps.appPickerOpen.Set(true)
	go func() {
		apps := appicon.Apps()
		if apps == nil {
			// 启动预热未完成（启动后极早点击）：先让对话框完成首帧渲染再扫描，避免子进程风暴撞首帧
			time.Sleep(400 * time.Millisecond)
			if apps = appicon.Apps(); apps == nil { // 复查：睡眠期间预热可能已完成
				apps = appicon.ListInstalledApps()
				appicon.Prime(apps)
			}
		}
		if ps.closed.Load() {
			return
		}
		ps.cx.Post(func() {
			if ps.closed.Load() {
				return
			}
			ps.appPickerApps.Set(apps)
			ps.appPickerScan.Set(false)
		})
	}()
}

// appPickerDialog 应用选择对话框：搜索过滤 + 应用列表多选勾选（r156），「添加」批量加入名单；已加入行置灰不可选。
func (ps *prefsState) appPickerDialog(p *PopupState) core.Node {
	label := "选择要加入忽略名单的应用"
	if ps.appPickerTarget.Get() == "sensitive" {
		label = "选择要加入敏感来源的应用"
	}
	return base.Dialog{
		Open: ps.appPickerOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				ps.appPickerOpen.Set(false)
			}
		},
		OnCancel: func() { ps.appPickerOpen.Set(false) },
		Label:    label,
		// 半透明遮罩压暗底层，与弹框拉开层次（r156）
		BackdropStyleFunc: func() core.Style { return core.Style{Background: core.RGBA(0x000000, 0.35)} },
		// 层内边距撑出弹框与设置窗口边缘的间距（r158）
		LayerStyle: core.Style{Padding: core.All(24)},
		PopupStyle: core.Style{
			Width:        core.Pt(480),
			MinHeight:    core.Pt(420),
			Padding:      core.All(16),
			Gap:          12,
			Background:   p.panelTint(),
			CornerRadius: core.Points(12),
			// 描边区分弹框与背景页面
			BorderWidth: 1, BorderColor: p.borderColor(),
		},
		Children: []core.Node{
			// 搜索框在列表 Dynamic 外：编辑只更新信号刷新列表，自身不重建保焦点
			ui.Input{
				Value:       ps.appPickerQuery.Get,
				OnChange:    ps.appPickerQuery.Set,
				Placeholder: "搜索应用名称或 bundle id",
				TestID:      "prefs-ignore-pick-search",
			},
			core.Scroll{
				Style: ui.FillRest,
				Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
					return ps.appPickerList(p)
				})},
			},
			// 底部按钮行（base.Dialog 无 Footer 字段）：取消关闭不加入，添加批量写入勾选
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: core.Points(10), FlexShrink: core.NoShrink}
				},
				Children: []core.Node{
					ui.Button{Text: "取消", Variant: ui.ButtonOutline, TestID: "prefs-ignore-pick-cancel",
						OnPress: func() { ps.appPickerOpen.Set(false) }},
					ui.Button{Text: "添加", Variant: ui.ButtonPrimary, TestID: "prefs-ignore-pick-confirm",
						OnPress: func() {
							target := ps.appPickerTarget.Get()
							for _, id := range ps.appPickerPicked.Get() {
								if target == "sensitive" {
									p.addSensitiveSourceApp(id)
								} else {
									p.addIgnoredSourceApp(id)
								}
							}
							ps.appPickerOpen.Set(false)
						}},
				},
			},
		},
	}
}

// appPickerList 应用选择列表：按搜索词过滤（名称/bundle id 不区分大小写），扫描中显示进度提示。
func (ps *prefsState) appPickerList(p *PopupState) core.Node {
	if ps.appPickerScan.Get() {
		return core.Text{ContentFunc: func() string { return "正在扫描已安装应用…" },
			Style: core.Style{FontSize: 13, Color: p.textSecondary(), Padding: core.All(12)}}
	}
	apps := ps.appPickerApps.Get()
	q := strings.ToLower(ps.appPickerQuery.Get())
	picked := ps.appPickerPicked.Get() // 依赖：勾选变化重建列表
	var rows []core.Node
	for _, a := range apps {
		if q != "" && !strings.Contains(strings.ToLower(a.Name), q) && !strings.Contains(strings.ToLower(a.BundleID), q) {
			continue
		}
		rows = append(rows, ps.appPickerRow(p, a, picked))
	}
	if len(rows) == 0 {
		return core.Text{ContentFunc: func() string { return "无匹配应用" },
			Style: core.Style{FontSize: 13, Color: p.textSecondary(), Padding: core.All(12)}}
	}
	return core.View{StyleFunc: func() core.Style { return core.Style{Direction: core.Column} }, Children: rows}
}

// appPickerRow 单个候选应用行（普通 View 行，非按钮：避免按钮默认边框/背景叠出表格框观感）：图标 + 名称 + bundle id，底部分隔线，悬停淡背景，点击为多选勾选（r156），已加入名单行置灰不可选；target 为 "ignore"=忽略来源 / "sensitive"=敏感来源，决定「添加」写入哪个名单。
func (ps *prefsState) appPickerRow(p *PopupState, a appicon.AppEntry, picked []string) core.Node {
	p.settingsSig.Get() // 名单变化（添加后）重建刷新置灰态
	target := ps.appPickerTarget.Get()
	added := p.IgnoredSource(a.BundleID)
	if target == "sensitive" {
		added = p.sensitiveSourceAppExists(a.BundleID)
	}
	now := false
	for _, id := range picked {
		if id == a.BundleID {
			now = true
			break
		}
	}
	return core.View{
		TestID: "prefs-ignore-pick-app-" + a.BundleID,
		OnPress: func(core.PressEvent) {
			if added {
				return
			}
			// 勾选切换：已选移除、未选追加（多选 r156）
			next := make([]string, 0, len(picked)+1)
			has := false
			for _, id := range picked {
				if id == a.BundleID {
					has = true
					continue
				}
				next = append(next, id)
			}
			if !has {
				next = append(next, a.BundleID)
			}
			ps.appPickerPicked.Set(next)
		},
		StyleFunc: func() core.Style {
			st := core.Style{
				Direction: core.Row, AlignItems: core.AlignCenter, Gap: core.Points(10),
				Padding: core.Symmetric(8, 12),
				// 只画底部分隔线（Borders 限定边，否则四边画线呈表格框）
				BorderWidth: 1, Borders: core.Edges{Bottom: 1}, BorderColor: p.borderColor(),
				Cursor: core.CursorPointer,
			}
			if now {
				st.Background = core.RGBA(0x0A84FF, 0.16) // 勾选中：淡系统蓝底
			} else if !added {
				st.Hover = &core.Style{Background: core.RGBA(0x888888, 0.12)}
			}
			return st
		},
		Children: []core.Node{
			ps.appPickerIcon(p, a.BundleID),
			core.View{
				StyleFunc: func() core.Style { return core.Style{Direction: core.Column, Gap: 2, FlexGrow: 1} }, // FlexGrow 伸展把 ✓ 推至行尾
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return a.Name },
						StyleFunc: func() core.Style {
							s := core.Style{FontSize: 13}
							if added {
								s.Color = p.textSecondary()
							}
							return s
						}},
					core.Text{ContentFunc: func() string { return a.BundleID },
						Style: core.Style{FontSize: 11, Color: p.textSecondary()}},
				},
			},
			core.Text{ContentFunc: func() string {
				if now {
					return "✓"
				}
				return ""
			}, Style: core.Style{FontSize: 14, Color: core.RGBA(0x0A84FF, 1)}},
		},
	}
}

// appPickerIcon 候选应用图标（20pt）：复用来源图标缓存读取，找不到返回占位图标，缓存未命中触发异步加载（WarmPNG）完成后经回调刷新，渲染路径绝不执行子进程。
func (ps *prefsState) appPickerIcon(p *PopupState, bundleID string) core.Node {
	if data, err := appicon.PNG(bundleID); err == nil && len(data) > 0 {
		return core.Image{Source: core.ImageSource{Data: data}, Style: core.Style{Width: core.Pt(24), Height: core.Pt(24)}}
	}
	appicon.WarmPNG(bundleID) // 异步加载，完成后回调刷新
	return core.Icon{SVG: lucide.AppWindow(), Label: "应用", Style: core.Style{FontSize: 24, Color: p.textSecondary()}}
}

// content 构建偏好设置界面（顶部 tab 栏 + 按分类切换的分组卡片内容 + 右下角保存 toast）；亮色灰底白卡，暗色默认层级；控件变更立即保存生效，无保存按钮。
func (ps *prefsState) content(p *PopupState) core.Node {
	ps.onApply = func() { ps.save(p) }
	return core.View{
		StyleFunc: func() core.Style {
			st := ui.FillRest.Merge(core.Style{Direction: core.Column})
			if !ps.prefDark(p) {
				// 亮色：整窗统一灰底，滚动区高度不足时 Windows 不再露出默认底色
				st.Background = core.RGBA(0xECECEC, 1)
			}
			return st
		},
		Children: []core.Node{
			ps.tabBar(p),
			core.Scroll{
				Style: ui.FillRest,
				Children: []core.Node{core.Dynamic(func(pageCx *core.Scope) core.Node {
					// 页面包 Dynamic：读取 tab 信号与 settingsSig，tab 切换或忽略名单增删等设置保存后整页重建（r132 ①）
					return core.View{
						Children: ps.pageNodes(p, ps.tab.Get()),
						// 底色由窗口根统一设置（亮色灰底/暗色默认），卡片白色由 FormSection.CardStyleFunc 提供
						StyleFunc: func() core.Style {
							// 顶部 10 为 tab 栏与首卡间距的一半（r155）：左右下保持 20
							return core.Style{Direction: core.Column, Padding: core.Edges{Top: 0, Right: 20, Bottom: 10, Left: 20}, Gap: core.Points(20)}
						},
					}
				})},
			},
			// 选择应用对话框（r139 忽略应用）：模态 overlay 挂在设置窗口根
			ps.appPickerDialog(p),
			// 保存提示 toast：右下角堆叠（overlay 不占布局空间）
			ui.Toasts{Toaster: ps.toaster, Placement: ui.ToastBottomEnd},
		},
	}
}

// tabBar 顶部 tab 栏：分类即 tab（Segmented 等宽），切换仅改 tab 信号，内容区随之过滤重建。
func (ps *prefsState) tabBar(p *PopupState) core.Node {
	return core.View{
		Style: core.Style{FlexShrink: core.NoShrink, Padding: core.Symmetric(12, 16)},
		Children: []core.Node{
			ui.Tabs[string]{
				Variant:  ui.TabsSegmented,
				Equal:    true,
				Options:  ps.tabOptions(p),
				Value:    ps.tab.Get,
				OnChange: func(v string) { ps.tab.Set(v) },
				Label:    "设置分区",
				TestID:   "prefs-tabs",
			},
		},
	}
}

// tabOptions 从分类数据生成 tab 选项（ID 与标题同源，未来增删分类自动同步为 tab）。
func (ps *prefsState) tabOptions(p *PopupState) []ui.Option[string] {
	cats := ps.categories(p)
	opts := make([]ui.Option[string], 0, len(cats))
	for _, cat := range cats {
		opts = append(opts, ui.Option[string]{Value: cat.ID, Label: cat.Title, TestID: "prefs-tab-" + cat.ID})
	}
	return opts
}

// windowScope 偏好页渲染作用域：优先窗口内容作用域（跟随系统外观变化），未就绪回退应用作用域。
func (ps *prefsState) windowScope() *core.Scope {
	if ps.surfaceScope != nil {
		return ps.surfaceScope
	}
	return ps.cx
}

func (ps *prefsState) prefDark(p *PopupState) bool {
	return ps.windowScope().Dark()
}

// pageNodes 单个分类（tabID 对应）的分组卡片节点；分类大标题移除（tab 即分区标题），分组小标题保留。
func (ps *prefsState) pageNodes(p *PopupState, tabID string) []core.Node {
	p.settingsSig.Get() // 跟踪设置版本：忽略名单增删等保存后整页重建（r132 ①）
	var nodes []core.Node
	for _, cat := range ps.categories(p) {
		if cat.ID != tabID {
			continue
		}
		if cat.ID == "ignore" {
			// 忽略分类：子 tab + 统一列表特殊渲染（r139），无分组卡片
			nodes = append(nodes, ps.ignorePane(p))
			continue
		}
		for _, group := range cat.Groups {
			rows := make([]core.Node, 0, len(group.Items))
			for _, item := range group.Items {
				testID := "settings-" + cat.ID + "-" + item.ID
				if item.ID == "paste-automatically" {
					rows = append(rows, ps.pasteAutoRow(item, testID))
					continue
				}
				rows = append(rows, ui.FormRow{
					Title:   item.Title,
					Detail:  item.Description,
					Control: item.Control,
					TestID:  testID,
				})
			}
			// 敏感数据防护：开关、来源名单、内置规则各自独立成卡（能力扩展 15）
			if group.Title == "敏感数据防护" {
				nodes = append(nodes,
					ui.FormSection{Title: group.Title, Children: rows, CardStyleFunc: ps.cardStyleFunc(p)},
					ps.sensitiveSourceSection(p),
					ps.sensitiveRulesSection(p))
				continue
			}
			nodes = append(nodes, ui.FormSection{
				Title:         group.Title,
				Children:      rows,
				CardStyleFunc: ps.cardStyleFunc(p),
			})
		}
	}
	return nodes
}

// cardStyleFunc 分组卡片样式：暗色沿用 FormSection 默认层级，亮色白卡+淡描边。
func (ps *prefsState) cardStyleFunc(p *PopupState) func() core.Style {
	return func() core.Style {
		if ps.prefDark(p) {
			return core.Style{}
		}
		return core.Style{Background: core.RGBA(0xFFFFFF, 1), BorderWidth: 1, BorderColor: p.borderColor()}
	}
}

// categories 偏好设置分类（通用/外观/存储/快捷键设置/高级；原关于内容并入通用），各分类由独立的构建器方法提供（P4-5.2：从内联声明拆分为按分类方法）。
func (ps *prefsState) categories(p *PopupState) []ui.SettingsCategory {
	return []ui.SettingsCategory{
		ps.generalCategory(p),
		{
			// 忽略分类（r139）：分组卡片由 pageNodes 特殊渲染（子 tab + 统一列表）
			ID:    "ignore",
			Title: "忽略",
			Icon:  lucide.EyeOff,
		},
		ps.appearanceCategory(),
		ps.storageCategory(),
		ps.shortcutsCategory(),
		ps.advancedCategory(),
	}
}

// generalCategory 通用分类：启动/清除/粘贴增强设置 + 关于与更新（P4-5.2 拆分）。
func (ps *prefsState) generalCategory(p *PopupState) ui.SettingsCategory {
	verCtrl, updCtrl := p.aboutControls()
	generalGroups := []ui.SettingsGroup{
		{
			Items: []ui.SettingsItem{
				{
					ID:          "launch-at-login",
					Title:       "登录时启动",
					Description: "开机登录后自动运行 Swallowpaste",
					Control:     ps.switchControl(ps.launchAtLogin, "prefs-launch-at-login", "登录时启动"),
				},
				{
					ID:          "clear-history-on-quit",
					Title:       "退出时清除历史记录",
					Description: "清除距今天超过设定天数的旧条目（置顶条目不受影响）",
					Control:     ps.switchControl(ps.clearHistoryOnQuit, "prefs-clear-history-on-quit", "退出时清除历史记录"),
				},
				{
					ID:          "clear-history-days",
					Title:       "保留天数",
					Description: "仅保留最近 N 天内复制的历史，超出部分在退出时清除（0=全部清除，默认 1 天）",
					Control:     ps.inputControl(ps.clearHistoryDays, "prefs-clear-history-days", "0=全部清除，默认 1 天", "保留天数"),
				},
				{
					ID:      "clear-system-clipboard",
					Title:   "退出时清除系统剪切板",
					Control: ps.switchControl(ps.clearSystemClipboard, "prefs-clear-system-clipboard", "退出时清除系统剪切板"),
				},
				{
					ID:          "paste-automatically",
					Title:       "自动粘贴",
					Description: "开启后回车键直接把条目粘贴到当前应用；绿点表示 macOS 辅助功能已授权，未授权时可点击「去授权」完成设置",
					Control:     ps.pasteAutoControl(),
				},
				{
					ID:      "copy-as-plain-text",
					Title:   "复制为纯文本",
					Control: ps.switchControl(ps.copyAsPlainText, "prefs-copy-as-plain-text", "复制为纯文本"),
				},
				{
					ID:          "paste-queue",
					Title:       "序列粘贴模式",
					Description: "开启后可右键条目选「加入序列队列」，按触发键逐条粘贴；开关与触发键改动均需重启生效",
					Control:     ps.switchControl(ps.pasteQueue, "prefs-paste-queue", "序列粘贴模式"),
				},
			},
		},
		{
			Title: "关于",
			// 原关于 tab 内容合并至通用（r151）：更新设置在前，版本信息在后（r154 调序）
			Items: []ui.SettingsItem{
				{
					ID:      "check-for-updates",
					Title:   "自动检查更新",
					Control: ps.switchControl(ps.checkForUpdatesAuto, "prefs-check-for-updates", "自动检查更新"),
				},
				{
					ID:    "update-track",
					Title: "更新版本",
					Control: ps.selectControl(ps.updateTrack, []ui.Option[string]{
						{Value: "stable", Label: "稳定版"},
						{Value: "beta", Label: "测试版"},
					}, "更新版本"),
				},
				{
					ID:    "update-channel",
					Title: "更新通道",
					Control: ps.selectControl(ps.updateChannel, []ui.Option[string]{
						{Value: "github", Label: "GitHub 官网"},
						{Value: "proxy", Label: "gh-proxy.com 代理"},
					}, "更新通道"),
				},
				{
					ID:          "version",
					Title:       "Swallowpaste",
					Description: "macOS 剪贴板历史工具 · Copyright © 2026 thking",
					Control:     verCtrl,
				},
				{
					ID:          "check-update",
					Title:       "检查更新",
					Description: "以 GitHub 最新发布为版本基准",
					Control:     updCtrl,
				},
			},
		},
	}
	return ui.SettingsCategory{
		ID:     "general",
		Title:  "通用",
		Icon:   lucide.Settings,
		Groups: generalGroups,
	}
}

// appearanceCategory 外观分类：外观（深浅）/主题（列表或时间轴）/菜单图标/图片行高/透明度/自动预览/显示底部菜单。
func (ps *prefsState) appearanceCategory() ui.SettingsCategory {
	return ui.SettingsCategory{
		ID:    "appearance",
		Title: "外观",
		Icon:  lucide.Palette,
		Groups: []ui.SettingsGroup{
			{
				Items: []ui.SettingsItem{
					{
						ID:    "theme",
						Title: "外观",
						Control: ps.selectControl(ps.theme, []ui.Option[string]{
							{Value: "dark", Label: "深色"},
							{Value: "light", Label: "浅色"},
							{Value: "system", Label: "跟随系统"},
						}, "外观"),
					},
					{
						ID:    "panel-layout",
						Title: "主题",
						Control: ps.selectControl(ps.panelLayout, []ui.Option[string]{
							{Value: "list", Label: "列表"},
							{Value: "timeline", Label: "时间轴"},
						}, "主题"),
					},
					{
						ID:          "menu-icon",
						Title:       "显示菜单图标",
						Description: "默认应用图标，支持系统剪切板与剪刀",
						Control: ps.selectControl(ps.menuIcon, []ui.Option[string]{
							{Value: "app", Label: "应用图标"},
							{Value: "clipboard", Label: "系统剪切板图标"},
							{Value: "scissors", Label: "剪刀图标"},
						}, "显示菜单图标"),
					},
					{
						ID:          "image-height",
						Title:       "图片行高",
						Description: "默认50",
						Control:     ps.inputControl(ps.imageHeight, "prefs-image-height", "1-200", "图片行高"),
					},
					{
						ID:          "panel-opacity",
						Title:       "主界面透明度",
						Description: "默认 0.92，范围 0.30-1.00",
						Control:     ps.inputControl(ps.panelOpacity, "prefs-panel-opacity", "0.30-1.00", "主界面透明度"),
					},
					{
						ID:          "auto-preview",
						Title:       "开启自动预览",
						Description: "开启后支持鼠标移动展开/关闭预览面板",
						Control:     ps.switchControl(ps.openPreviewAutomatically, "prefs-auto-preview", "开启自动预览"),
					},
					{
						ID:          "show-footer",
						Title:       "显示底部菜单",
						Description: "关闭后隐藏主面板底部的清除/偏好设置/关于/退出菜单",
						Control:     ps.switchControl(ps.showFooter, "prefs-show-footer", "显示底部菜单"),
					},
				},
			},
		},
	}
}

// storageCategory 存储分类：保存类型/数量/排序方式（P4-5.2 拆分）。
func (ps *prefsState) storageCategory() ui.SettingsCategory {
	return ui.SettingsCategory{
		ID:    "storage",
		Title: "存储",
		Icon:  lucide.HardDrive,
		Groups: []ui.SettingsGroup{
			{
				Items: []ui.SettingsItem{
					{
						ID:      "save-files",
						Title:   "保存文件",
						Control: ps.switchControl(ps.saveFiles, "prefs-save-files", "保存文件"),
					},
					{
						ID:      "save-images",
						Title:   "保存图片",
						Control: ps.switchControl(ps.saveImages, "prefs-save-images", "保存图片"),
					},
					{
						ID:      "save-text",
						Title:   "保存文本",
						Control: ps.switchControl(ps.saveText, "prefs-save-text", "保存文本"),
					},
					{
						ID:          "max-items",
						Title:       "数量",
						Description: "默认100",
						Control:     ps.inputControl(ps.maxItems, "prefs-max-items", "默认100", "数量"),
					},
					{
						ID:    "sort-by",
						Title: "排序方式",
						Control: ps.selectControl(ps.sortBy, []ui.Option[string]{
							{Value: "last_copy", Label: "上次复制时间"},
							{Value: "first_copy", Label: "首次复制时间"},
							{Value: "copy_count", Label: "复制次数"},
						}, "排序方式"),
					},
				},
			},
		},
	}
}

// shortcutsCategory 快捷键分类：打开窗口/置顶/删除/预览/序列粘贴（P4-5.2 拆分）。
func (ps *prefsState) shortcutsCategory() ui.SettingsCategory {
	return ui.SettingsCategory{
		ID:    "shortcuts",
		Title: "快捷键设置",
		Icon:  lucide.Keyboard,
		Groups: []ui.SettingsGroup{
			{
				Items: []ui.SettingsItem{
					{
						ID:          "hotkey",
						Title:       "打开窗口",
						Description: "点击录制，修改后需重启应用生效",
						Control:     &ps.hotkeyCtl,
					},
					{
						ID:      "pin-hotkey",
						Title:   "置顶",
						Control: &ps.pinCtl,
					},
					{
						ID:      "delete-hotkey",
						Title:   "删除",
						Control: &ps.deleteCtl,
					},
					{
						ID:          "preview-hotkey",
						Title:       "自动预览",
						Description: "与外观下的开启自动预览同一功能",
						Control:     &ps.previewCtl,
					},
					{
						ID:          "queue-hotkey",
						Title:       "序列粘贴",
						Description: "队列非空时按此键粘贴下一条，空时唤起面板收集（重启生效）",
						Control:     &ps.queueCtl,
					},
				},
			},
		},
	}
}

// advancedCategory 高级分类：敏感数据防护设置（P4-5.2 拆分）。
func (ps *prefsState) advancedCategory() ui.SettingsCategory {
	return ui.SettingsCategory{
		ID:    "advanced",
		Title: "高级",
		Icon:  lucide.SlidersHorizontal,
		Groups: []ui.SettingsGroup{
			{
				Title: "敏感数据防护",
				// 敏感数据防护（能力扩展 15）：总开关 + 处置动作 + 来源名单 + 内置规则（r151 迁入高级 tab）
				Items: []ui.SettingsItem{
					{
						ID:          "sensitive-enabled",
						Title:       "敏感数据防护",
						Description: "自动识别密码、验证码、密钥等敏感内容，按下方动作处置（默认关闭）",
						Control:     ps.switchControl(ps.sensitiveEnabled, "prefs-sensitive-enabled", "敏感数据防护"),
					},
					{
						ID:          "sensitive-drop",
						Title:       "不记录敏感内容",
						Description: "命中敏感规则的内容不进入历史记录（与「打码展示」同时开启时丢弃优先）",
						Control:     ps.switchControl(ps.sensitiveDrop, "prefs-sensitive-drop", "不记录敏感内容"),
					},
					{
						ID:          "sensitive-mask",
						Title:       "打码展示",
						Description: "命中敏感规则的内容仍入库，但列表与预览以掩码显示，复制默认仍写原文",
						Control:     ps.switchControl(ps.sensitiveMask, "prefs-sensitive-mask", "打码展示"),
					},
					{
						ID:          "sensitive-mask-on-copy",
						Title:       "复制也打码",
						Description: "打码展示模式下，复制敏感条目时写入掩码而非原文（默认关）",
						Control:     ps.switchControl(ps.sensitiveMaskOnCopy, "prefs-sensitive-mask-on-copy", "复制也打码"),
					},
				},
			},
		},
	}
}

// sensitiveSourceSection 敏感来源应用名单：标题 + 只读行（图标+显示名+−）+ 底部「选择应用…/重置」，复用忽略名单的展示与操作模式，数据源独立（p.s.SensitiveSourceApps）。
func (ps *prefsState) sensitiveSourceSection(p *PopupState) core.Node {
	p.settingsSig.Get() // 名单变化后重建
	apps := p.s.SensitiveSourceApps
	rows := make([]core.Node, 0, len(apps)+1)
	rows = append(rows, core.View{
		StyleFunc: func() core.Style { return core.Style{Padding: core.Symmetric(8, 12)} },
		Children: []core.Node{core.Text{
			ContentFunc: func() string { return "敏感来源应用" },
			Style:       core.Style{FontSize: 13},
		}},
	})
	if len(apps) == 0 {
		rows = append(rows, core.View{
			StyleFunc: func() core.Style {
				return core.Style{JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Padding: core.Symmetric(20, 12)}
			},
			Children: []core.Node{core.Text{
				ContentFunc: func() string { return "暂无敏感来源应用" },
				Style:       core.Style{FontSize: 13, Color: p.textSecondary()},
			}},
		})
	}
	for i := range apps {
		id := apps[i]
		name := appicon.Name(id)
		if name == "" {
			name = id
		}
		idx := i
		removeBtn := ui.Button{Icon: lucide.Minus, Variant: ui.ButtonGhost, Label: "移除",
			TestID:  "prefs-sensitive-remove-" + strconv.Itoa(idx),
			OnPress: func() { p.removeSensitiveSourceAppAt(idx) }}
		rows = append(rows, core.View{
			StyleFunc: func() core.Style {
				return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: core.Points(10), Padding: core.Symmetric(4, 12)}
			},
			Children: []core.Node{
				ps.appPickerIcon(p, id),
				core.Text{ContentFunc: func() string { return name },
					MaxLines: 1, Style: core.Style{FontSize: 13, FlexGrow: 1}},
				removeBtn,
			},
		})
	}
	// 底部按钮行：选择应用…（左）+ 重置（右）
	rows = append(rows, core.View{
		StyleFunc: func() core.Style {
			return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: core.Points(10), Padding: core.Symmetric(8, 12)}
		},
		Children: []core.Node{
			ui.Button{Text: "选择应用…", Variant: ui.ButtonOutline, TestID: "prefs-sensitive-pick",
				OnPress: func() { ps.openAppPicker("sensitive") }},
			core.View{Style: core.Style{FlexGrow: 1}},
			ui.Button{Text: "重置", Variant: ui.ButtonGhost, TestID: "prefs-sensitive-reset",
				OnPress: func() { p.resetSensitiveSourceApps() }},
		},
	})
	return ui.FormSection{
		Title:    "敏感来源应用",
		Footer:   "来自这些应用的剪贴板内容视为敏感，按上方动作处置（与忽略来源名单相互独立）。",
		Children: rows,
		CardStyleFunc: func() core.Style {
			base := core.Style{MinHeight: core.Pt(120)}
			if ps.prefDark(p) {
				return base
			}
			return base.Merge(core.Style{Background: core.RGBA(0xFFFFFF, 1), BorderWidth: 1, BorderColor: p.borderColor()})
		},
	}
}

// sensitiveRulesSection 内置敏感特征规则列表：只读描述 + 开关（可逐条启用/禁用）。
func (ps *prefsState) sensitiveRulesSection(p *PopupState) core.Node {
	p.settingsSig.Get()
	ids := []string{
		clipboard.SensitiveRuleDigits8,
		clipboard.SensitiveRuleHex32,
		clipboard.SensitiveRuleBase64_20,
		clipboard.SensitiveRuleKeyword,
		clipboard.SensitiveRuleOTP6,
	}
	rows := make([]core.Node, 0, len(ids))
	for _, id := range ids {
		rid := id
		sig, _ := ps.sensitiveRules[rid]
		if sig == nil {
			continue
		}
		sw := ui.Switch{
			Checked: sig.Get,
			OnChange: func(v bool) {
				sig.Set(v)
				p.setSensitiveRule(rid, v)
			},
			Label:  rid,
			Size:   ui.SizeSmall,
			TestID: "prefs-sensitive-rule-" + rid,
		}
		rows = append(rows, ui.FormRow{
			Title:   rid,
			Detail:  clipboard.SensitiveRuleDesc[rid],
			Control: sw,
			TestID:  "settings-advanced-sensitive-rule-" + rid,
		})
	}
	return ui.FormSection{
		Title:    "内置敏感特征规则",
		Footer:   "命中任一启用规则即视为敏感；规则为内置不可增删，仅可开关。",
		Children: rows,
		CardStyleFunc: func() core.Style {
			if ps.prefDark(p) {
				return core.Style{}
			}
			return core.Style{Background: core.RGBA(0xFFFFFF, 1), BorderWidth: 1, BorderColor: p.borderColor()}
		},
	}
}

// sensitiveRuleEnabled 报告规则是否启用（未列出默认启用）：委托引擎单源判断。
func (p *PopupState) sensitiveRuleEnabled(id string) bool {
	return clipboard.RuleEnabled(p.s.SensitiveRules, id)
}

// save 解析表单并写回配置文件（数值解析失败时保留原值）；p 用于保存成功后触发弹窗侧 reloadSettings。
func (ps *prefsState) save(p *PopupState) {
	// 窗口外的字段以当前文件为准，避免误改
	s := settings.Load()
	prevLaunch := s.LaunchAtLogin // P2：记录本次保存前的落盘值，判断开机自启是否变更

	// 通用
	s.LaunchAtLogin = ps.launchAtLogin.Get()
	s.CheckForUpdatesAuto = ps.checkForUpdatesAuto.Get()
	s.UpdateTrack = ps.updateTrack.Get()
	s.UpdateChannel = ps.updateChannel.Get()
	s.ClearHistoryOnQuit = ps.clearHistoryOnQuit.Get()
	// 清除天数：非法或负数保留原值（0=全部清除）
	var bad []string // L11 修复：记录被忽略的非法数值字段，保存后 toast 明示
	if v, err := strconv.Atoi(ps.clearHistoryDays.Get()); err == nil && v >= 0 {
		s.ClearHistoryDays = v
	} else {
		bad = append(bad, "清除天数")
	}
	s.ClearSystemClipboard = ps.clearSystemClipboard.Get()

	// 外观
	s.Theme = ps.theme.Get()
	s.PanelLayout = ps.panelLayout.Get()
	s.MenuIcon = ps.menuIcon.Get()
	if v, err := strconv.ParseFloat(ps.imageHeight.Get(), 64); err == nil && v > 0 {
		s.ImageHeight = v
	} else {
		bad = append(bad, "图片高度")
	}
	// 主界面透明度：0.30-1.00 之外保留原值
	if v, err := strconv.ParseFloat(ps.panelOpacity.Get(), 64); err == nil && v >= 0.3 && v <= 1 {
		s.PanelOpacity = v
	} else {
		bad = append(bad, "透明度(0.3-1)")
	}
	s.OpenPreviewAutomatically = ps.openPreviewAutomatically.Get()
	s.ShowFooter = ps.showFooter.Get()

	// 存储
	s.SaveFiles = ps.saveFiles.Get()
	s.SaveImages = ps.saveImages.Get()
	s.SaveText = ps.saveText.Get()
	if v, err := strconv.Atoi(ps.maxItems.Get()); err == nil && v > 0 {
		s.MaxItems = v
	} else {
		bad = append(bad, "最大条数")
	}
	s.SortBy = ps.sortBy.Get()

	// 快捷键设置（保存后立即生效：reloadSettings 运行时重注册热键）
	s.HotkeyStr = ps.hotkey.Get()
	s.PinHotkey = ps.pinHotkey.Get()
	s.DeleteHotkey = ps.deleteHotkey.Get()
	s.PreviewHotkey = ps.previewHotkey.Get()
	s.PasteQueueHotkey = ps.pasteQueueHotkey.Get()

	// 粘贴增强（r108 ⑥⑦⑧）
	s.PasteAutomatically = ps.pasteAuto.Get()
	s.CopyAsPlainText = ps.copyAsPlainText.Get()
	s.PasteQueue = ps.pasteQueue.Get()

	// 敏感数据防护（能力扩展 15）
	s.SensitiveEnabled = ps.sensitiveEnabled.Get()
	s.SensitiveDrop = ps.sensitiveDrop.Get()
	s.SensitiveMask = ps.sensitiveMask.Get()
	s.SensitiveMaskOnCopy = ps.sensitiveMaskOnCopy.Get()

	if err := settings.Save(s); err != nil {
		ps.toaster.Show(ui.ToastContent{Type: ui.ToastError, Title: "保存失败", Description: err.Error(), Duration: -1})
		return
	}
	// 保存后即时生效：重新加载设置并刷新 UI
	p.reloadSettings()
	// P2：开机自启有变更时回读系统真值确认，未生效则补充失败提示（底层 SetLaunchAtLogin 无返回值）。
	if s.LaunchAtLogin != prevLaunch {
		ps.verifyLaunchAtLogin(p, s.LaunchAtLogin)
	}
	// 成功提示：右下角 toast；有非法数值字段时改用 warning 明示哪些值被忽略（L11）
	if len(bad) > 0 {
		ps.toaster.Show(ui.ToastContent{Type: ui.ToastWarning, Title: "已保存（部分数值无效）", Description: "保留原值：" + strings.Join(bad, "、"), Duration: 5 * time.Second})
	} else {
		ps.toaster.Show(ui.ToastContent{Type: ui.ToastSuccess, Title: "保存成功", Duration: 3 * time.Second})
	}
}

// verifyLaunchAtLogin 回读系统真实开机自启状态，与期望不符时提示未生效（P2：底层 SetLaunchAtLogin 无返回值）。
func (ps *prefsState) verifyLaunchAtLogin(p *PopupState, want bool) {
	p.deps.LaunchAtLogin(ps.cx, func(actual bool) {
		if !ps.closed.Load() && actual != want {
			ps.toaster.Show(ui.ToastContent{Type: ui.ToastWarning, Title: "开机自启未生效", Description: "系统可能要求以 App 包运行或被安全策略拦截，请在系统登录项中确认", Duration: 6 * time.Second})
		}
	})
}

// syncLaunchAtLoginFromSystem 打开偏好页时回读系统真值校正开关显示（P1，仅刷新显示不写盘：Set 信号不触发 onApply）。
func (ps *prefsState) syncLaunchAtLoginFromSystem(p *PopupState) {
	p.deps.LaunchAtLogin(ps.cx, func(on bool) {
		if !ps.closed.Load() && ps.launchAtLogin.Get() != on {
			ps.launchAtLogin.Set(on)
		}
	})
}
