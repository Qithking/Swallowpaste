// Package ui 的主面板键盘绑定（§12 快捷键）与条目激活/搜索编辑/循环模式。
package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
)

// firstItemID 返回列表第一条的 ID（无条目返回 nil）。
func (p *PopupState) firstItemID() any {
	items := p.items.Get()
	if len(items) == 0 {
		return nil
	}
	return items[0].ID
}

// startCycleWatch 检测修饰键松开：松开后自动确认选中（§11），短间隔轮询直到修饰键松开或弹窗关闭。
func (p *PopupState) startCycleWatch() {
	p.cycleActive = true
	p.cycleMods = p.heldModifiers()
	if !p.cycleMods.alt && !p.cycleMods.shift {
		// 无修饰键：直接退出 cycle 监测
		p.cycleActive = false
		return
	}
	p.watchCycle()
}

// watchCycle 轮询修饰键状态，松开后确认选中。
func (p *PopupState) watchCycle() {
	if !p.cycleActive {
		return
	}
	if p.panel == nil || !p.panel.Visible() {
		p.cycleActive = false
		return
	}
	// 检查修饰键是否仍按住
	if !p.cycleMods.stillHeld(p.cx) {
		// 修饰键已松开：确认选中
		p.cycleActive = false
		p.cx.AfterFunc(0, func() { p.activateWith(p.cx, p.cycleMods) })
		return
	}
	// 继续轮询
	p.cx.AfterFunc(50*time.Millisecond, p.watchCycle)
}

// moveCursor 相对移动高亮（规范 §12.3），delta 为行数。
func (p *PopupState) moveCursor(delta int) {
	items := p.items.Get()
	if len(items) == 0 {
		return
	}
	idx := p.cursorIndex()
	if idx < 0 {
		idx = 0
	}
	next := idx + delta
	if next < 0 {
		next = 0
	}
	if next >= len(items) {
		next = len(items) - 1
	}
	p.selector.SetCursor(items[next].ID)
	p.schedulePreviewAuto()
}

// extendCursor 按住 ⇧ 移动光标并扩展选择：以 anchor（为空时取当前光标）到目标行的过滤前列表区间连选（规范 §12.3）；目标行由当前光标按 delta 移动。
func (p *PopupState) extendCursor(delta int) {
	items := p.items.Get()
	if len(items) == 0 {
		return
	}
	idx := p.cursorIndex()
	if idx < 0 {
		idx = 0
	}
	next := min(max(idx+delta, 0), len(items)-1)
	p.extendSelection(items, next)
	p.schedulePreviewAuto()
}

// moveCursorToStart 高亮第一条（规范 §12.3）。
func (p *PopupState) moveCursorToStart() {
	items := p.items.Get()
	if len(items) == 0 {
		return
	}
	p.selector.SetCursor(items[0].ID)
	p.schedulePreviewAuto()
}

// moveCursorToEnd 高亮最后一条（规范 §12.3）。
func (p *PopupState) moveCursorToEnd() {
	items := p.items.Get()
	if len(items) == 0 {
		return
	}
	p.selector.SetCursor(items[len(items)-1].ID)
	p.schedulePreviewAuto()
}

// cursorIndex 返回当前高亮在列表中的下标，无高亮返回 -1。
func (p *PopupState) cursorIndex() int {
	items := p.items.Get()
	cursorKey := p.selector.Cursor()
	for i := range items {
		if items[i].ID == cursorKey {
			return i
		}
	}
	return -1
}

// deleteSearchLastChar 删除搜索词最后一个字符（⌃H，规范 §12.5）。
func (p *PopupState) deleteSearchLastChar() {
	q := p.search.Get()
	if q == "" {
		return
	}
	runes := []rune(q)
	p.search.Set(string(runes[:len(runes)-1]))
}

// deleteSearchLastWord 删除搜索词最后一个单词（⌃W，§12.5）：先删尾部空格，再删到上一个空格。
func (p *PopupState) deleteSearchLastWord() {
	q := p.search.Get()
	if q == "" {
		return
	}
	runes := []rune(q)
	// 先删尾部空格
	i := len(runes)
	for i > 0 && runes[i-1] == ' ' {
		i--
	}
	// 再删到上一个空格（不含）
	for i > 0 && runes[i-1] != ' ' {
		i--
	}
	p.search.Set(string(runes[:i]))
}

// cycleNext 循环下移高亮（规范 §11）。
func (p *PopupState) cycleNext() {
	items := p.items.Get()
	if len(items) == 0 {
		return
	}
	cursorKey := p.selector.Cursor()
	// 找到当前索引
	idx := 0
	for i := range items {
		if items[i].ID == cursorKey {
			idx = i
			break
		}
	}
	// 下移一条，到底循环回第一条
	next := (idx + 1) % len(items)
	p.selector.SetCursor(items[next].ID)
	p.schedulePreviewAuto()
}

// bindKeys 注册弹窗内快捷键（§10/§12），绑定在面板内容作用域，仅面板聚焦时生效。
func (p *PopupState) bindKeys(panelCx *core.Scope) {
	cx := p.cx
	// ⏎ / ⌅：以当前修饰键选中（§10）
	panelCx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, func() { p.activateSelected(cx) })
	panelCx.OnKeyWith("alt+enter", core.KeyOptions{When: core.KeyAlways}, func() {
		p.activateWith(cx, modifiers{alt: true})
	})
	panelCx.OnKeyWith("alt+shift+enter", core.KeyOptions{When: core.KeyAlways}, func() {
		p.activateWith(cx, modifiers{alt: true, shift: true})
	})

	// 删除快捷键（默认 ⌥⌫）：删除高亮条目（§12.2）；bindKeys 仅在 NewPopupPanel 时执行一次，修改后重启生效
	panelCx.OnKeyWith(hotkeyOrDefault(p.s.DeleteHotkey, "alt+backspace"), core.KeyOptions{When: core.KeyAlways}, func() { p.deleteSelected() })
	// 裸 ⌫（r132 ②，KeyNotEditing）：仅非编辑态生效——搜索框聚焦时按键让位 Input 正常退格（光标保真），非聚焦时删高亮条目。删除快捷键自定义为裸 ⌫ 时不重复注册（同键绑定会都执行）
	if hotkeyOrDefault(p.s.DeleteHotkey, "alt+backspace") != "backspace" {
		panelCx.OnKeyWith("backspace", core.KeyOptions{When: core.KeyNotEditing}, p.deleteSelected)
	}
	// 置顶快捷键（默认 ⌥P）：置顶/取消置顶（§12.2）
	panelCx.OnKeyWith(hotkeyOrDefault(p.s.PinHotkey, "alt+p"), core.KeyOptions{When: core.KeyAlways}, func() { p.togglePinSelected() })

	// ⌘1-9：选中第 n 条（§12.4）
	for i := 1; i <= 9; i++ {
		n := i
		panelCx.OnKeyWith(fmt.Sprintf("mod+%d", n), core.KeyOptions{}, func() {
			p.activateIndex(cx, n-1)
		})
	}

	// ⌘A–⌘Z：选中对应置顶条目（§12.4 / §6.2），让位规则见文档 §12.4
	for c := 'a'; c <= 'z'; c++ {
		key := string(c)
		panelCx.OnKeyWith("mod+"+key, core.KeyOptions{}, func() { p.activatePinKey(cx, key) })
	}

	// 列表导航（§12.3）：搜索框始终聚焦故用 KeyAlways。↓/⌃N/⌃J 高亮下一条
	panelCx.OnKeyWith("down", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(1) })
	panelCx.OnKeyWith("ctrl+n", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(1) })
	panelCx.OnKeyWith("ctrl+j", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(1) })
	// ↑ / ⌃P：高亮上一条
	panelCx.OnKeyWith("up", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(-1) })
	panelCx.OnKeyWith("ctrl+p", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(-1) })
	// ⇧↓ / ⇧↑：扩展多选（无锚点时以当前光标为锚，见 extendSelection；交互文档 §12.3）
	panelCx.OnKeyWith("shift+down", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.extendCursor(1) })
	panelCx.OnKeyWith("shift+up", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.extendCursor(-1) })
	// ⌘↓ / ⌥↓ / Page Down：高亮最后一条
	panelCx.OnKeyWith("mod+down", core.KeyOptions{When: core.KeyAlways}, func() { p.moveCursorToEnd() })
	panelCx.OnKeyWith("alt+down", core.KeyOptions{When: core.KeyAlways}, func() { p.moveCursorToEnd() })
	panelCx.OnKeyWith("pagedown", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(10) })
	// ⌘↑ / ⌥↑ / Page Up：高亮第一条
	panelCx.OnKeyWith("mod+up", core.KeyOptions{When: core.KeyAlways}, func() { p.moveCursorToStart() })
	panelCx.OnKeyWith("alt+up", core.KeyOptions{When: core.KeyAlways}, func() { p.moveCursorToStart() })
	panelCx.OnKeyWith("pageup", core.KeyOptions{AllSurfaces: true, When: core.KeyAlways, Repeat: true}, func() { p.moveCursor(-10) })
	// Home / End：第一条 / 最后一条
	panelCx.OnKeyWith("home", core.KeyOptions{When: core.KeyAlways}, func() { p.moveCursorToStart() })
	panelCx.OnKeyWith("end", core.KeyOptions{When: core.KeyAlways}, func() { p.moveCursorToEnd() })

	// ⌃Space（默认 ⌃Space）：切换预览侧栏（§12.2/§7）
	panelCx.OnKeyWith(hotkeyOrDefault(p.s.PreviewHotkey, "ctrl+space"), core.KeyOptions{When: core.KeyAlways}, func() {
		p.togglePreview()
	})

	// 搜索编辑（§12.5）：Input 聚焦时生效必须 KeyAlways。⌃U 清空搜索词
	panelCx.OnKeyWith("ctrl+u", core.KeyOptions{When: core.KeyAlways}, func() { p.search.Set("") })
	// ⌃H：删除搜索词最后一个字符
	panelCx.OnKeyWith("ctrl+h", core.KeyOptions{When: core.KeyAlways}, func() { p.deleteSearchLastChar() })
	// ⌃W：删除搜索词最后一个单词
	panelCx.OnKeyWith("ctrl+w", core.KeyOptions{When: core.KeyAlways}, func() { p.deleteSearchLastWord() })

	// Esc：关闭弹窗（§12.3）
	panelCx.OnKeyWith("escape", core.KeyOptions{}, func() { p.hidePanel() })

	// ⌘,：打开偏好设置（§12.4）
	panelCx.OnKeyWith("mod+,", core.KeyOptions{}, func() {
		p.openPreferences()
	})
	// ⌘Q：退出应用（§12.4），退出前按设置清理历史/系统剪贴板
	panelCx.OnKeyWith("mod+q", core.KeyOptions{}, func() {
		p.quitCleanup()
		p.CloseStore()
		p.deps.RequestQuit(cx)
	})
	// ⌘⌥⌫：清除未置顶条目（§12.4）
	panelCx.OnKeyWith("mod+alt+backspace", core.KeyOptions{When: core.KeyAlways}, func() { p.clearUnpinned() })
	// ⌘⌥⇧⌫：清除全部条目（§12.4）
	panelCx.OnKeyWith("mod+alt+shift+backspace", core.KeyOptions{When: core.KeyAlways}, func() { p.clearAll() })
}

// activateIndex 选中并激活第 index 条（⌘n 语义）。
func (p *PopupState) activateIndex(cx *core.Scope, index int) {
	items := p.items.Get()
	if index < 0 || index >= len(items) {
		return
	}
	p.selector.SetCursor(items[index].ID)
	p.activateSelected(cx)
}

// activatePinKey 选中并激活 PinKey 匹配的置顶条目（⌘A–⌘Z 语义，§12.4）。
func (p *PopupState) activatePinKey(cx *core.Scope, key string) {
	items := p.items.Get()
	want := strings.ToUpper(key)
	for i := range items {
		if items[i].Pinned && items[i].PinKey == want {
			p.selector.SetCursor(items[i].ID)
			p.activateSelected(cx)
			return
		}
	}
}

// activateSelected 按当前修饰键与设置执行选中动作。
func (p *PopupState) activateSelected(cx *core.Scope) {
	p.activateWith(cx, p.heldModifiers())
}

// activateWith 按指定修饰键执行选中动作。
func (p *PopupState) activateWith(cx *core.Scope, m modifiers) {
	act := p.actionFor(m)
	if act == actionNone {
		return // 未定义组合：弹窗保持打开
	}

	items := p.items.Get()
	if len(items) == 0 {
		return
	}

	// 查找选中条目
	cursorKey := p.selector.Cursor()
	var target *history.Item
	for i := range items {
		if items[i].ID == cursorKey {
			target = &items[i]
			break
		}
	}
	// 无选中时回退到第一条
	if target == nil {
		target = &items[0]
	}

	// 执行动作并收尾（清空搜索词、关闭弹窗）
	p.performActionAndClose(cx, target, act)
}

// performActionAndClose 执行动作并收尾：清空搜索词、关闭弹窗；入队动作（r108 ⑧）保留面板与搜索继续点选。
func (p *PopupState) performActionAndClose(cx *core.Scope, it *history.Item, act action) {
	p.performAction(cx, it, act)
	if act == actionQueueAdd {
		return
	}
	p.search.Set("")
	if p.panel != nil {
		p.panel.Hide()
	}
}
