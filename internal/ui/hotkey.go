package ui

// 快捷键录制控件：点击录制组合键（Esc 取消/失焦退出），格式与 desktop.RegisterHotKey 兼容；无修饰键不提交防误录。

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// hotkeyRecorder 一个快捷键的录制控件。
type hotkeyRecorder struct {
	cx     *core.Scope          // rec 信号挂载作用域
	apply  func()               // 保存回调（间接引用）
	sig    *core.Signal[string] // 快捷键值
	rec    *core.Signal[bool]   // 录制中？
	testID string
	ref    core.Ref // 录制态自聚焦以接收按键
}

// newHotkeyRecorder 构造录制控件。
func newHotkeyRecorder(cx *core.Scope, apply func(), sig *core.Signal[string], testID string) hotkeyRecorder {
	return hotkeyRecorder{
		cx:     cx,
		apply:  apply,
		sig:    sig,
		rec:    core.NewSignal(cx, false),
		testID: testID,
	}
}

// start 进入录制态并自聚焦以接收按键。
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

// Render 两态按钮：常态低透明度填充（悬停/按下经 GroupStyle 自动反馈），录制中叠加 Accent 填充与描边；文字响应式切换提示与键帽显示，颜色随录制态切换。
func (r *hotkeyRecorder) Render(cx *core.Scope) core.Node {
	return core.View{
		Ref:       &r.ref,
		TestID:    r.testID,
		Focusable: func() bool { return true },
		OnPress:   func(core.PressEvent) { r.start() },
		OnBlur:    func() { r.rec.Set(false) },
		OnKeyDown: r.onKey,
		StyleFunc: func() core.Style {
			// 照 ui.Button ButtonSecondary 的填充模式（文字色低透明度填充，对任何底色都成立），录制态叠加 Accent 填充与描边示活跃。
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
				Cursor:         core.CursorPointer,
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
