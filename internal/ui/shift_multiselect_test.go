package ui

// Shift 多选排查（diagnosing-bugs 反馈回路）：
// 用 nsgotest.Report 注入带修饰键的 EventPress，验证「⌘ 点选 + ⇧ 连选」。

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	nsgotest "github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
)

// reportPress 向指定节点注入一次带修饰键的按压（等价平台送来的 PressEvent）。
func reportPress(app *nsgotest.App, selector string, mods core.Modifiers) {
	v := app.Find(selector)
	if v == nil {
		panic("no view " + selector)
	}
	app.Report(nsgotest.Event{Kind: nsgotest.EventPress, ID: v.ID, Count: 1, Modifiers: mods})
}

// TestShiftClickRangeSelect 复现用户操作：先 ⌘-点击第 1 行（追加选中），再按住 ⇧ 点击第 3 行，期望选中第 1..3 行。
func TestShiftClickRangeSelect(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{
			testItem(1, "条目一"),
			testItem(2, "条目二"),
			testItem(3, "条目三"),
			testItem(4, "条目四"),
		})
		filtered := core.NewMemoFunc(cx, func() []history.Item { return st.items.Get() }, nil)
		return st.buildList(cx, filtered)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)

	// 第一步：⌘-点击第 1 行（等价用户「⌘ 点选」）
	reportPress(app, "id:row-0", core.Modifiers{Platform: true})
	app.Settle()
	t.Logf("⌘-click row0 后 selection=%v cursor=%v anchor=%v", st.selector.Keys(), st.selector.Cursor(), st.selector.Anchor())

	// 第二步：⇧-点击第 3 行（等价用户「按住 shift 点击」）
	reportPress(app, "id:row-2", core.Modifiers{Shift: true})
	app.Settle()
	t.Logf("⇧-click row2 后 selection=%v cursor=%v anchor=%v", st.selector.Keys(), st.selector.Cursor(), st.selector.Anchor())

	if got := st.selector.Len(); got != 3 {
		t.Fatalf("⇧-click 应连选第 1..3 行，实际选中 %d 行：%v", got, st.selector.Keys())
	}
}

// TestControlBaseListShiftRange 对照组：同样的 ⌘+⇧ 操作打在「无内层 OnPress 的原生 base.List」上必须绿灯——
// 若红灯则说明框架/模拟路径有问题，而非本应用代码。
func TestControlBaseListShiftRange(t *testing.T) {
	var sel *base.Selection
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		sel = base.NewSelection(cx, true)
		keys := []string{"A", "B", "C", "D"}
		l := base.List{
			Count:     func() int { return len(keys) },
			Key:       func(i int) any { return keys[i] },
			Selection: sel,
			RowLabel:  func(i int) string { return keys[i] },
			Row: func(cx *core.Scope, row core.ListRow) core.Node {
				return core.Text{Content: keys[row.Index()]}
			},
		}
		return l
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	reportPress(app, "label:A", core.Modifiers{Platform: true})
	app.Settle()
	reportPress(app, "label:C", core.Modifiers{Shift: true})
	app.Settle()
	t.Logf("control selection=%v anchor=%v", sel.Keys(), sel.Anchor())
	if sel.Len() != 3 {
		t.Fatalf("对照组：原生 List 应连选 A..C，实际 %v", sel.Keys())
	}
}

// TestCmdClickToggleSelect ⌘-点击切换单行选中（r132 ③ 点选）：追加、取消。
func TestCmdClickToggleSelect(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{
			testItem(1, "条目一"),
			testItem(2, "条目二"),
			testItem(3, "条目三"),
		})
		filtered := core.NewMemoFunc(cx, func() []history.Item { return st.items.Get() }, nil)
		return st.buildList(cx, filtered)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)

	reportPress(app, "id:row-0", core.Modifiers{Platform: true})
	app.Settle()
	reportPress(app, "id:row-2", core.Modifiers{Platform: true})
	app.Settle()
	if got := st.selector.Keys(); len(got) != 2 || got[0] != int64(1) || got[1] != int64(3) {
		t.Fatalf("⌘-点击两行应选中 [1 3]，实际 %v", got)
	}
	reportPress(app, "id:row-0", core.Modifiers{Platform: true})
	app.Settle()
	if got := st.selector.Keys(); len(got) != 1 || got[0] != int64(3) {
		t.Fatalf("再次 ⌘-点击首行应取消选中，剩 [3]，实际 %v", got)
	}
}

// TestShiftClickReverseAndNoAnchor ⇧ 边界：无锚点首点只选本行；反向连选取锚点到目标行的整个区间。
func TestShiftClickReverseAndNoAnchor(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{
			testItem(1, "条目一"),
			testItem(2, "条目二"),
			testItem(3, "条目三"),
			testItem(4, "条目四"),
		})
		filtered := core.NewMemoFunc(cx, func() []history.Item { return st.items.Get() }, nil)
		return st.buildList(cx, filtered)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)

	// 无锚点：首个 ⇧-点击只选本行并建立锚点
	reportPress(app, "id:row-2", core.Modifiers{Shift: true})
	app.Settle()
	if got := st.selector.Keys(); len(got) != 1 || got[0] != int64(3) {
		t.Fatalf("无锚点 ⇧-点击应只选第 3 行，实际 %v", got)
	}
	// 反向连选：锚点 3 → 目标 1，区间 1..3 全选
	reportPress(app, "id:row-0", core.Modifiers{Shift: true})
	app.Settle()
	if got := st.selector.Keys(); len(got) != 3 || got[0] != int64(1) || got[2] != int64(3) {
		t.Fatalf("反向 ⇧-点击应连选 [1 2 3]，实际 %v", got)
	}
}

// TestShiftUpShrinksSelection 键盘路径：⇧↓ 扩到底部后 ⇧↑ 收缩一行。
func TestShiftUpShrinksSelection(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{
			testItem(1, "条目一"),
			testItem(2, "条目二"),
			testItem(3, "条目三"),
			testItem(4, "条目四"),
		})
		st.s.ShowFooter = false
		st.selector.SetCursor(st.firstItemID())
		st.bindKeys(cx)
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)

	app.KeyDown("shift")
	app.Key("down")
	app.Key("down")
	app.Key("down")
	app.Settle()
	if got := st.selector.Len(); got != 4 {
		t.Fatalf("⇧↓×3 应扩选全部 4 行，实际 %d 行 %v", got, st.selector.Keys())
	}
	app.Key("up")
	app.Settle()
	app.KeyUp("shift")
	if got := st.selector.Keys(); len(got) != 3 || got[0] != int64(1) || got[2] != int64(3) {
		t.Fatalf("⇧↑ 应收敛回 [1 2 3]，实际 %v", got)
	}
}

// TestPlainClickStillCopies 无修饰键单击仍走复制路径（防修复误伤单击复制）。
func TestPlainClickStillCopies(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目一"), testItem(2, "条目二")})
		st.search.Set("预置") // 单击复制会清空搜索词：以此证明复制路径真的执行了
		filtered := core.NewMemoFunc(cx, func() []history.Item { return st.items.Get() }, nil)
		return st.buildList(cx, filtered)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)

	reportPress(app, "id:row-1", core.Modifiers{})
	app.Settle()
	if st.search.Get() != "" {
		t.Fatal("单击复制后应清空搜索词（复制路径未执行）")
	}
	// 单击复制不应产生任何选中
	if st.selector.Len() != 0 {
		t.Fatalf("单击复制不应改变选择，实际 %v", st.selector.Keys())
	}
}

// TestShiftDownExtendsKeyboard 键盘路径探针：完整面板内容（搜索框聚焦）下，建立锚点后按住 ⇧ 按 ↓，期望选择从上条扩展到下一条。
func TestShiftDownExtendsKeyboard(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{
			testItem(1, "条目一"),
			testItem(2, "条目二"),
			testItem(3, "条目三"),
			testItem(4, "条目四"),
		})
		st.s.ShowFooter = false
		st.selector.SetCursor(st.firstItemID()) // 等价面板打开时的光标置顶
		st.bindKeys(cx)                          // 等价 NewPopupPanel 的快捷键注册（真实路径 bindKeys 只在建面板时执行）
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)

	app.KeyDown("shift")
	app.Key("down")
	app.Key("down")
	app.Settle()
	app.KeyUp("shift")
	t.Logf("shift+down ×2 后 selection=%v cursor=%v anchor=%v", st.selector.Keys(), st.selector.Cursor(), st.selector.Anchor())

	if st.selector.Len() != 3 {
		t.Fatalf("⇧↓ 应从首行扩展选中 3 行，实际 %d 行：%v", st.selector.Len(), st.selector.Keys())
	}
}
