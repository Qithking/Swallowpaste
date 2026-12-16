// Package ui 的条目编辑器（§8）：Sheet 模态表单，编辑标题、内容与置顶快捷键字母，经 history.Store.Update 写库后刷新。
package ui

import (
	"errors"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"github.com/thking/swallowpaste/internal/history"
)

// errItemGone 编辑的条目已被并发删除时的占位错误。
var errItemGone = errors.New("条目不存在")

// editorState 持有条目编辑器打开期间的编辑状态（信号不随 Dialog 重渲染重置）。
type editorState struct {
	open    *core.Signal[bool]   // Dialog 开关
	title   *core.Signal[string] // 标题（Preview）
	content *core.Signal[string] // 内容（Text）
	pinKey  *core.Signal[string] // 置顶快捷键字母（A–Z，仅置顶时可用）
	warning *core.Signal[string] // 警告条文本

	itemID int64 // 被编辑条目 ID
	kind   history.ItemKind
	pinned bool
}

// newEditorState 从指定条目初始化编辑状态。
func newEditorState(cx *core.Scope, it *history.Item) *editorState {
	es := &editorState{
		open:    core.NewSignal(cx, true),
		title:   core.NewSignal(cx, it.Preview),
		content: core.NewSignal(cx, it.Text),
		pinKey:  core.NewSignal(cx, it.PinKey),
		warning: core.NewSignal(cx, ""),
		itemID:  it.ID,
		kind:    it.Kind,
		pinned:  it.Pinned,
	}
	// 图片/文件条目不可编辑内容（预留富文本格式化丢失提示）
	if it.Kind == history.KindImage || it.Kind == history.KindFile {
		es.warning.Set("内容为图片或文件，不可编辑。")
	}
	return es
}

// availablePinKeys 返回未占用的字母键列表（A–Z 中排除已被其他置顶条目使用的）。
func (p *PopupState) availablePinKeys(currentKey string) []string {
	used := map[string]bool{}
	for _, it := range p.items.Get() {
		if it.Pinned && it.PinKey != "" && it.ID != p.editorItemID() {
			used[it.PinKey] = true
		}
	}
	var keys []string
	for c := 'A'; c <= 'Z'; c++ {
		k := string(c)
		if !used[k] || k == currentKey {
			keys = append(keys, k)
		}
	}
	return keys
}

// editorItemID 返回当前编辑器打开的条目 ID（0 表示未打开）。
func (p *PopupState) editorItemID() int64 {
	if p.editor != nil {
		return p.editor.itemID
	}
	return 0
}

// openEditor 打开条目编辑器（规范 §8，预览工具栏「编辑」按钮调用）。
func (p *PopupState) openEditor(it *history.Item) {
	if p.editor != nil && p.editor.open.Get() {
		return // 已有编辑器打开
	}
	p.editor = newEditorState(p.cx, it)
}

// closeEditor 关闭编辑器并清理状态。
func (p *PopupState) closeEditor() {
	if p.editor == nil {
		return
	}
	p.editor.open.Set(false)
	p.editor = nil
}

// saveEditor 保存编辑器内容到数据库并刷新列表（规范 §8 Done）。
func (p *PopupState) saveEditor() {
	if p.editor == nil {
		return
	}
	es := p.editor
	title := strings.TrimSpace(es.title.Get())
	content := es.content.Get()
	pinKey := strings.ToUpper(strings.TrimSpace(es.pinKey.Get()))
	// 非置顶条目清除 pinKey
	if !es.pinned {
		pinKey = ""
	}
	// 图片/文件条目不改内容字段，但需保留原伴随文本（混合条目的 Text）
	if es.kind == history.KindImage || es.kind == history.KindFile {
		orig, ok := p.store.Get(es.itemID)
		if !ok {
			// 条目已被并发删除：中止保存，避免回填空串清空混合条目伴随文本
			p.reportStoreErr("读取条目", errItemGone)
			return
		}
		content = orig.Text // 回填原伴随文本，防止 Update 清空
	}
	if title == "" {
		title = "（无标题）"
	}
	if err := p.store.Update(es.itemID, title, content, pinKey); err != nil {
		p.reportStoreErr("保存条目", err)
		return
	}
	p.refresh()
	p.closeEditor()
}

// buildEditorDialog 构建条目编辑器 Dialog（规范 §8，最小 540×360 pt，覆盖在弹窗之上）。
func (p *PopupState) buildEditorDialog() core.Node {
	if p.editor == nil || !p.editor.open.Get() {
		return core.View{}
	}
	es := p.editor

	// 标题输入框
	titleInput := core.Input{
		Placeholder: "条目标题",
		Value:       es.title.Get,
		OnChange:    es.title.Set,
		Disabled:    func() bool { return es.kind == history.KindImage },
		Style: core.Style{
			FlexGrow: 1, Height: core.Pt(26), FontSize: 13, Color: p.textPrimary(),
		},
	}

	// 置顶快捷键选择器（仅置顶条目显示）
	var pinKeyRow core.Node
	if es.pinned {
		// 构建可用字母列表
		availKeys := p.availablePinKeys(es.pinKey.Get())
		items := []base.SelectItem{
			{Title: "（无）", Value: ""},
		}
		for _, k := range availKeys {
			items = append(items, base.SelectItem{Title: "⌘" + k, Value: k})
		}
		pinKeyRow = core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				core.Text{
					Content: "快捷键:",
					Style:   core.Style{FontSize: 13, Color: p.textSecondary(), MinWidth: core.Pt(60)},
				},
				base.Select{
					Items: func() []base.SelectItem { return items },
					Value: func() *string { v := es.pinKey.Get(); return &v },
					OnChange: func(val *string) {
						if val != nil {
							es.pinKey.Set(*val)
						} else {
							es.pinKey.Set("")
						}
					},
					Style: core.Style{FontSize: 13, Color: p.textPrimary()},
				},
			},
		}
	}

	// 内容编辑区
	var contentArea core.Node
	if es.kind == history.KindImage || es.kind == history.KindFile {
		// 图片/文件条目：显示不可编辑提示
		contentArea = core.View{
			Style: core.Style{
				Direction: core.Column, JustifyContent: core.JustifyCenter,
				AlignItems: core.AlignCenter, FlexGrow: 1,
				BorderWidth: 1, BorderColor: p.borderColor(), CornerRadius: core.Points(8),
			},
			Children: []core.Node{
				core.Text{
					Content: "内容为图片或文件，不可编辑",
					Style:   core.Style{FontSize: 13, Color: p.textSecondary()},
				},
			},
		}
	} else {
		contentArea = core.View{
			Style: core.Style{
				Direction: core.Column, FlexGrow: 1,
				BorderWidth: 1, BorderColor: p.borderColor(), CornerRadius: core.Points(8),
				Padding: core.All(8),
			},
			Children: []core.Node{
				core.Input{
					Placeholder: "输入内容...",
					Value:       es.content.Get,
					OnChange:    es.content.Set,
					Multiline:   true,
					Style: core.Style{
						FlexGrow: 1, FontSize: 13, Color: p.textPrimary(),
						MinHeight: core.Pt(180),
					},
				},
			},
		}
	}

	// 警告条
	var warningBar core.Node
	if w := es.warning.Get(); w != "" {
		warningBar = core.View{
			Style: core.Style{
				Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6,
				Padding:     core.Symmetric(6, 8),
				BorderWidth: 1, BorderColor: core.RGBA(0xff9500, 0.3), // 橙色边框
				CornerRadius: core.Points(6),
			},
			Children: []core.Node{
				core.Text{
					Content: "⚠",
					Style:   core.Style{FontSize: 13, Color: core.RGBA(0xff9500, 1)},
				},
				core.Text{
					Content: w,
					Style:   core.Style{FontSize: 12, Color: core.RGBA(0xff9500, 1)},
				},
			},
		}
	}

	// Dialog 主体
	return base.Dialog{
		Open: es.open.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				p.closeEditor()
			}
		},
		OnCancel:               func() { p.closeEditor() },
		OnConfirm:              func() { p.saveEditor() },
		Label:                  "编辑条目",
		NoCloseOnEscape:        false,
		NoCloseOnBackdropPress: false,
		PopupStyle: core.Style{
			Width:        core.Pt(540),
			MinHeight:    core.Pt(360),
			Padding:      core.All(20),
			Gap:          12,
			Background:   p.panelTint(),
			CornerRadius: core.Points(12),
		},
		Children: []core.Node{
			// 标题行
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					core.Text{
						Content: "标题:",
						Style:   core.Style{FontSize: 13, Color: p.textSecondary(), MinWidth: core.Pt(60)},
					},
					titleInput,
				},
			},
			// 置顶快捷键行（仅置顶条目）
			pinKeyRow,
			// 警告条
			warningBar,
			// 内容编辑区
			contentArea,
			// 按钮行
			core.View{
				Style: core.Style{
					Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8,
				},
				Children: []core.Node{
					base.Button{
						Label:   "取消",
						OnPress: func(core.PressEvent) { p.closeEditor() },
						Style: core.Style{
							FontSize: 13, Padding: core.Symmetric(4, 12),
							CornerRadius: core.Points(6), Cursor: core.CursorPointer,
						},
						Children: []core.Node{core.Text{
							Content: "取消",
							Style:   core.Style{FontSize: 13, Color: p.textPrimary()},
						}},
					},
					base.Button{
						Label:   "完成",
						OnPress: func(core.PressEvent) { p.saveEditor() },
						Style: core.Style{
							FontSize: 13, Padding: core.Symmetric(4, 12),
							CornerRadius: core.Points(6), Cursor: core.CursorPointer,
							Background: accentBg,
						},
						Children: []core.Node{core.Text{
							Content: "完成 ⌘⏎",
							Style:   core.Style{FontSize: 13, Color: accentText},
						}},
					},
				},
			},
		},
	}
}
