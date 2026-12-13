package ui

// 快捷键录制控件（r40）：替代偏好设置里的手动文本输入（手动输入
// 格式易错且无法校验——用户原话「快捷键的设置不能修改为自动录制吗」）。
//
// 交互：点击控件进入录制态（边框 Accent 高亮 + 提示「按下组合键…」
// 并自聚焦），按下组合键经 core.KeyEvent.Shortcut() 捕获为
// RegisterHotKey 形式（如 "shift+meta+k"）立即保存；Esc 取消；
// 失焦自动退出录制态；单独修饰键等待组合完成；无修饰键的普通按键
// 不提交（全局快捷键必须带修饰键，防误录后全局拦截普通输入）。
//
// 存储格式与 desktop.RegisterHotKey / driver.NormalizeKey 完全兼容：
// 旧配置值（cmd/mod 别名形式）显示与读取不受影响（NormalizeKey 幂等）。

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// hotkeyRecorder 一个快捷键的录制控件。sig 为该快捷键的编辑信号
// （NormalizeKey 形式，空=未设置），rec 标记是否录制中。
// Render 用指针接收者：行控件以 &ps.xxxCtl 挂入设置分区。
type hotkeyRecorder struct {
	cx     *core.Scope          // rec 信号挂载作用域（构造方传入）
	apply  func()               // 应用/保存回调（调用方包装闭包保持间接引用）
	sig    *core.Signal[string] // 快捷键值
	rec    *core.Signal[bool]   // 录制中？
	testID string
	ref    core.Ref // 自身引用：录制态自聚焦以接收按键
}

// newHotkeyRecorder 构造录制控件（rec 信号挂在调用方传入的作用域上；
// apply 用包装闭包传入以保持间接性——onApply 会重新赋值）。
func newHotkeyRecorder(cx *core.Scope, apply func(), sig *core.Signal[string], testID string) hotkeyRecorder {
	return hotkeyRecorder{
		cx:     cx,
		apply:  apply,
		sig:    sig,
		rec:    core.NewSignal(cx, false),
		testID: testID,
	}
}

// start 进入录制态并自聚焦（点击不带来键盘焦点，须显式聚焦才能收到
// OnKeyDown）。
func (r *hotkeyRecorder) start() {
	r.rec.Set(true)
	r.ref.Focus()
}

// onKey 录制态下捕获按键。返回 true 表示已消费该键。
func (r *hotkeyRecorder) onKey(e core.KeyEvent) bool {
	if !r.rec.Get() || e.Repeat {
		return false
	}
	switch e.Key {
	case "escape": // 取消录制
		r.rec.Set(false)
		return true
	case "", "shift", "ctrl", "alt", "meta": // 单独修饰键：等待组合完成
		return true
	}
	if !e.Modifiers.Control && !e.Modifiers.Alt && !e.Modifiers.Shift && !e.Modifiers.Platform {
		return true // 无修饰键的普通按键不提交，防误录全局拦截
	}
	s := e.Shortcut()
	if s == "" {
		return true
	}
	r.sig.Set(s)
	r.rec.Set(false)
	r.apply()
	return true
}

// Render 录制控件按钮化两态：常态为 ui.Button ButtonSecondary 同款
// 的低透明度填充按钮（悬停/按下经 GroupStyle 自动反馈），录制中
// 叠加 Accent 填充与描边；文字经 ContentFunc 响应式切换提示与键帽
// 显示（⇧⌘K 样式），颜色随录制态在 Muted/Accent 间切换。
func (r *hotkeyRecorder) Render(cx *core.Scope) core.Node {
	return core.View{
		Ref:       &r.ref,
		TestID:    r.testID,
		Focusable: func() bool { return true },
		OnPress:   func(core.PressEvent) { r.start() },
		OnBlur:    func() { r.rec.Set(false) },
		OnKeyDown: r.onKey,
		StyleFunc: func() core.Style {
			// 按钮化样式（用户反馈不像可点击按钮）：照 ui.Button
			// ButtonSecondary 的填充模式（文字色低透明度填充，对任何
			// 底色都成立），悬停/按下经 GroupStyle 自动反馈；录制态
			// 叠加 Accent 填充与描边示活跃。
			colors := ui.ColorsOf(cx)
			rest, hover, pressed := ui.Alpha(colors.Text(), 0.08), ui.Alpha(colors.Text(), 0.12), ui.Alpha(colors.Text(), 0.18)
			borderColor, borderWidth := core.Color(0), core.Points(0)
			if r.rec.Get() {
				acc := colors.Accent()
				rest, hover, pressed = ui.Alpha(acc, 0.12), ui.Alpha(acc, 0.18), ui.Alpha(acc, 0.25)
				borderColor, borderWidth = acc, 1
			}
			return core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				MinWidth:       core.Pt(140),
				MinHeight:      core.Pt(28),
				Padding:        core.Symmetric(0, 12),
				CornerRadius:   ui.RadiusControl,
				Background:     rest,
				BorderWidth:    borderWidth,
				BorderColor:    borderColor,
				GroupStyle: &core.GroupStyle{
					Hover:  &core.Style{Background: hover},
					Active: &core.Style{Background: pressed},
				},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					switch {
					case r.rec.Get():
						return "按下组合键…"
					case r.sig.Get() == "":
						return "点击录制"
					}
					return cx.KeyLabel(r.sig.Get())
				},
				StyleFunc: func() core.Style {
					// 文字色随录制态切换（常态 Muted，录制中 Accent）
					color := ui.ColorsOf(cx).Muted()
					if r.rec.Get() {
						color = ui.ColorsOf(cx).Accent()
					}
					return core.Style{FontSize: 13, Color: color}
				},
			},
		},
	}
}
