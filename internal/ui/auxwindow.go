// Package ui 的附属窗口生命周期管理器：统一管理关于/偏好设置/更新窗口的 scope+window 创建、复用、关闭释放。
// 消除 about.go / prefs.go / update_dialog.go 中重复的 showFront→Dispose旧scope→Child→OpenWindow→OnClosing 模式（P7-8.3）。
package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// auxiliaryWindow 管理附属窗口的 scope+window 生命周期：已开则前置复用，OnClosing 自动释放作用域。
// 使用：aw.open(parent, opts, contentFn, onClosingFn)；外部预建 scope 场景用 aw.openWithScope(...)。
type auxiliaryWindow struct {
	win   *core.Window // 窗口引用（nil 表示未打开）
	scope *core.Scope  // 窗口内容作用域（随窗口关闭 Dispose 释放）
}

// isOpen 报告窗口是否已打开且未关闭。
func (aw *auxiliaryWindow) isOpen() bool {
	return aw.win != nil && !aw.win.Closed()
}

// showFront 已有未关闭窗口时显示并前置聚焦，返回 true 表示已复用。
func (aw *auxiliaryWindow) showFront() bool {
	if !aw.isOpen() {
		return false
	}
	if !aw.win.Visible() {
		aw.win.Show()
	}
	aw.win.Focus()
	return true
}

// open 打开窗口：已打开时前置复用返回 false，否则创建新作用域+窗口返回 true。
// onClosing 是窗口关闭时的额外回调（在作用域释放之前调用，与原各窗口 OnClosing 时序一致），可为 nil。
func (aw *auxiliaryWindow) open(parent *core.Scope, opts desktop.WindowOptions, content func(*core.Scope) core.Node, onClosing func()) bool {
	if aw.showFront() {
		return false
	}
	// 释放上轮残留作用域（异常关闭未清理时兜底）
	if aw.scope != nil {
		aw.scope.Dispose()
	}
	var scope *core.Scope
	parent.Run(func() { scope = parent.Child() }) // 窗口 scope 挂应用根，避免主面板重建级联销毁
	return aw.openWithScope(scope, opts, content, onClosing)
}

// openWithScope 使用外部预创建的 scope 打开窗口（偏好设置等需在 open 前创建 scope 初始化编辑状态的场景）。
// 调用方负责 scope 已创建但未 Dispose；本方法接管后续生命周期管理。
func (aw *auxiliaryWindow) openWithScope(scope *core.Scope, opts desktop.WindowOptions, content func(*core.Scope) core.Node, onClosing func()) bool {
	if aw.showFront() {
		return false
	}
	// 释放上轮残留作用域（异常关闭未清理时兜底）
	if aw.scope != nil && aw.scope != scope {
		aw.scope.Dispose()
	}
	aw.scope = scope
	aw.win = desktop.OpenWindow(scope, opts, content)
	aw.win.OnClosing(scope, func(*core.WindowClosing) {
		if onClosing != nil {
			onClosing()
		}
		if aw.scope != nil {
			aw.scope.Dispose()
			aw.scope = nil
		}
		aw.win = nil
	})
	return true
}

// dispose 仅释放作用域不关闭窗口（用于窗口已被外部关闭后的清理）。
func (aw *auxiliaryWindow) dispose() {
	if aw.scope != nil {
		aw.scope.Dispose()
		aw.scope = nil
	}
	aw.win = nil
}
