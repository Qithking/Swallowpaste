package ui

// 第六轮 bug 回归测试（TDD 红灯）：
//
// Bug3（快捷键徽章重复）：base.List 的 cell 按位置复用且 Row 只在 cell
// 创建时执行一次（core/list.go newCell 的 t.within 无 renderEffect），
// 数据变化后行内容与徽章停留在创建时的快照，出现「前几行重复快捷键 /
// 新条目不显示」。
//
// Bug4（预览按钮无效）：窗口内容函数只挂载一次（core/element.go
// Func.Render 直接调用），buildContent 中 preview.Get() 是非响应读取，
// preview 信号变化不触发重建。
//
// Bug1（托盘对齐回退）：托盘 ClickBounds 首次原生点击前不可用
// （core/window.go），showAligned 回退到系统默认窗口位置（居中偏左），
// 应回退到主显示器可见区域右上角（贴菜单栏下缘，托盘图标所在侧）。

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// newTestPopupState 构造仅含列表渲染所需字段的最小 PopupState。
func newTestPopupState(cx *core.Scope, items []history.Item) *PopupState {
	// settingsSig 与 s 保持一致：buildContent 跟踪读取该信号（第九轮：
	// 设置保存后整体重建），测试环境无 reloadSettings 写入路径
	s := settings.Settings{ShowAppIcons: false, PopupWidth: 350}
	return &PopupState{
		cx:       cx,
		selector: base.NewSelection(cx, false),
		// PopupWidth 取真实默认值 350：主列固定宽依赖它（settings.Load 的默认）
		s:           s,
		settingsSig: core.NewSignal(cx, s),
		// 面板最大高度信号（第十七轮）：buildContent 内容根 MaxHeight 跟踪读，
		// 测试设置未配 PopupHeight，钳到下限 240（不影响内容布局断言）
		panelH:    core.NewSignal(cx, clampPanelH(s.PopupHeight)),
		dark:      cx.Dark(),
		items:     core.NewSignalFunc(cx, items, nil),
		search:    core.NewSignal(cx, ""),
		preview:   core.NewSignal(cx, false),
		alignRight: core.NewSignal(cx, false),
		iconReady: core.NewSignal(cx, false), // sourceIcon 跟踪读取，缺省即未就绪
		thumbBump: core.NewSignal(cx, 0),     // filePreviewNode 跟踪读取
		imgBump:   core.NewSignal(cx, 0),     // imageData 跟踪读取（第十二轮懒加载）
		imgCache:  newImageCache(imageCacheMax),
	}
}

func testItem(id int64, preview string) history.Item {
	return history.Item{ID: id, Kind: history.KindText, Preview: preview, Text: preview}
}

// TestListRowUpdatesOnInsert 验证（Bug3）：数据变化后列表各行内容跟随更新。
// 场景贴近真实：条目数达到上限后 count 恒定，新条目插入到最前并把末条
// 挤出 → 所有 cell 按位置复用，行内容必须跟随当前数据刷新。
func TestListRowUpdatesOnInsert(t *testing.T) {
	var items *core.Signal[[]history.Item]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := newTestPopupState(cx, []history.Item{
			testItem(1, "旧条目甲"),
			testItem(2, "旧条目乙"),
		})
		items = st.items
		filtered := core.NewMemoFunc(cx, func() []history.Item { return items.Get() }, nil)
		return st.buildList(cx, filtered)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	if !app.Exists("text:旧条目甲") || !app.Exists("text:旧条目乙") {
		t.Fatal("初始列表应显示旧条目甲/乙")
	}

	// 复制新内容：history 全量刷新，count 不变（新条目丙挤掉旧条目乙）
	app.Post(func() {
		items.Set([]history.Item{
			testItem(3, "新条目丙"),
			testItem(1, "旧条目甲"),
		})
	})
	app.Settle()

	if !app.Exists("text:新条目丙") {
		t.Fatal("数据变化后第一行应显示新条目丙（Bug3：cell 复用后内容停留在旧值）")
	}
}

// TestPreviewToggleReacts 验证（Bug4）：点击预览按钮后左侧预览面板出现。
func TestPreviewToggleReacts(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := newTestPopupState(cx, []history.Item{testItem(1, "预览条目")})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	if app.Exists("id:previewPanel") {
		t.Fatal("初始不应显示预览面板")
	}

	app.Press("id:previewToggle")
	app.Settle()

	if !app.Exists("id:previewPanel") {
		t.Fatal("点击预览按钮后应显示预览面板（Bug4：preview 信号变化未触发重建）")
	}
}

// TestPreviewFollowsHover 验证（第七轮问题3）：预览面板打开时，鼠标悬停
// 复制列表某行后预览应显示该行内容；且预览正文文本与列表行预览不同，
// 保证断言只命中预览正文。
func TestPreviewFollowsHover(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := newTestPopupState(cx, []history.Item{
			{ID: 1, Kind: history.KindText, Preview: "第一条甲", Text: "全文内容甲甲甲"},
			{ID: 2, Kind: history.KindText, Preview: "第二条乙", Text: "全文内容乙乙乙"},
		})
		st.s.ShowFooter = false
		st.preview.Set(true)
		st.selector.SetCursor(st.firstItemID())
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600) // 预览开总宽 650，需足够视口（真实面板经 FitContent 恒为 650）

	// 初始：光标在第一条，预览正文为第一条全文
	if !app.Exists("text:全文内容甲甲甲") {
		t.Fatal("初始预览应显示第一条全文")
	}

	// 悬停第二行：预览应跟随显示第二条全文
	app.Hover("id:row-1")
	app.Settle()

	if !app.Exists("text:全文内容乙乙乙") {
		t.Fatal("悬停第二行后预览应显示对应内容（问题3：缺少悬停跟随）")
	}
}

// TestLeftAlignedAnchor 验证（第七轮问题1）：左对齐锚点反推。
// 平台 PlaceBottom 公式 panel.X = anchor.X + (anchor.W - panelW)/2，
// 要使面板左缘等于图标左缘，锚点必须平移 icon.X + (panelW - iconW)/2。
func TestLeftAlignedAnchor(t *testing.T) {
	icon := core.Bounds{
		Origin: core.Point{X: 1800, Y: 10},
		Size:   core.Size{Width: 24, Height: 24},
	}
	a := leftAlignedAnchor(icon, 450, 0)

	// 用平台公式反算面板左缘（Points 类型），应落在图标左缘上
	panelX := a.Origin.X + (a.Size.Width-450)/2
	if panelX != icon.Origin.X {
		t.Fatalf("面板左缘应与图标左缘对齐 %v，got %v", icon.Origin.X, panelX)
	}
	// 锚点纵向与尺寸保持图标原值（沿边放置由 PlaceBottom 决定）
	if a.Origin.Y != 10 || a.Size.Height != 0 {
		t.Fatalf("锚点 Y 应为 icon.Y Height=0，got Y=%v H=%v", a.Origin.Y, a.Size.Height)
	}
}

// TestRightAlignedAnchor 验证右对齐锚点反推：面板右缘对齐图标右缘。
// 图标在屏幕左半部分时使用右对齐。预览关时 extend=0。
func TestRightAlignedAnchor(t *testing.T) {
	icon := core.Bounds{
		Origin: core.Point{X: 100, Y: 10},
		Size:   core.Size{Width: 24, Height: 24},
	}
	const panelW = 350.0
	a := alignedAnchor(icon, panelW, 0, true, nil)

	// 用平台公式反算面板左缘
	panelX := a.Origin.X + (a.Size.Width-panelW)/2
	// 面板右缘 = panelX + panelW 应等于图标右缘 icon.X + iconW
	iconRight := icon.Origin.X + core.Points(icon.Size.Width)
	panelRight := panelX + core.Points(panelW)
	if panelRight != iconRight {
		t.Fatalf("面板右缘应与图标右缘对齐 %v，got %v", iconRight, panelRight)
	}
	if a.Origin.Y != 10 || a.Size.Height != 0 {
		t.Fatalf("锚点 Y 应为 icon.Y Height=0，got Y=%v H=%v", a.Origin.Y, a.Size.Height)
	}
}

// TestAlignedAnchorPreviewExtendRight 验证右对齐预览展开：预览在主列右侧扩展，
// 主列右缘保持与图标右缘重合（主界面不动）。面板右缘 = 图标右缘 + 预览列宽。
func TestAlignedAnchorPreviewExtendRight(t *testing.T) {
	icon := core.Bounds{
		Origin: core.Point{X: 100, Y: 10},
		Size:   core.Size{Width: 24, Height: 24},
	}
	const mainW, previewW = 350.0, 300.0
	// 右对齐预览展开：extend=previewW（面板右缘右移）
	a := alignedAnchor(icon, mainW+previewW, previewW, true, nil)

	// 平台公式反算面板左缘
	panelX := a.Origin.X + (a.Size.Width-mainW-previewW)/2
	// 面板右缘 = panelX + mainW + previewW 应等于图标右缘 + previewW
	iconRight := icon.Origin.X + core.Points(icon.Size.Width)
	panelRight := panelX + core.Points(mainW+previewW)
	expectedRight := iconRight + core.Points(previewW)
	if panelRight != expectedRight {
		t.Fatalf("预览展开时面板右缘应在 %v（图标右缘 + 预览列宽），got %v", expectedRight, panelRight)
	}
	// 主列右缘 = 面板左缘 + 主列宽，应与图标右缘重合（主界面不动）
	mainRight := panelX + core.Points(mainW)
	if mainRight != iconRight {
		t.Fatalf("预览展开时主列右缘应保持 %v，got %v", iconRight, mainRight)
	}
}

// TestFallbackAnchorBounds 验证（Bug1）：托盘位置未知时的回退锚点取主显示器
// 可见区域右上角（贴菜单栏下缘），与菜单栏托盘图标的所在位置一致。
func TestFallbackAnchorBounds(t *testing.T) {
	displays := []core.DisplayInfo{
		{
			ID:           "2",
			Frame:        core.Bounds{Origin: core.Point{X: 1920, Y: 0}, Size: core.Size{Width: 1080, Height: 1800}},
			VisibleFrame: core.Bounds{Origin: core.Point{X: 1920, Y: 0}, Size: core.Size{Width: 1080, Height: 1775}},
		},
		{
			ID:           "1",
			Main:         true,
			Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1920, Height: 1117}},
			VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 25}, Size: core.Size{Width: 1920, Height: 1092}},
		},
	}

	b := fallbackAnchorBounds(displays)
	// 贴主屏右缘
	if got := b.Origin.X + b.Size.Width; got != 1920 {
		t.Fatalf("锚点应贴主屏右缘 1920：got %v", got)
	}
	// 菜单栏下缘（主屏 VisibleFrame 顶部 y=25）
	if b.Origin.Y != 25 {
		t.Fatalf("锚点应在菜单栏下缘 y=25：got %v", b.Origin.Y)
	}

	// 无 Main 标记：回退第一块显示器
	b2 := fallbackAnchorBounds(displays[:1])
	if got := b2.Origin.X + b2.Size.Width; got != 3000 {
		t.Fatalf("无主屏标记时回退第一块显示器：右缘应为 3000，got %v", got)
	}

	// 空列表不 panic
	fallbackAnchorBounds(nil)
}

// ─── 第八轮（TDD 红灯）───

// TestHoverSameRowSkipsCursorUpdate 验证（第八轮问题1）：鼠标悬停在当前
// 高亮行上时不得重复 SetCursor。base.Selection.SetCursor 无条件 bump
// version（同值也通知），而行选中态/预览内容都是 tracked 读——静止悬停
// 反复触发 mouseEntered 时全列表重渲染，表现为内容闪动。
// probe：Dynamic 跟踪读光标 version，重渲染一次计数一次。
func TestHoverSameRowSkipsCursorUpdate(t *testing.T) {
	probeCount := 0
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{
			testItem(1, "第一条甲"),
			testItem(2, "第二条乙"),
		})
		st.s.ShowFooter = false
		probe := core.Dynamic(func(cx *core.Scope) core.Node {
			probeCount++
			st.selector.Cursor() // 跟踪：version 变化（含同值 SetCursor）即重跑
			return core.View{Style: core.Style{Width: core.Pt(0), Height: core.Pt(0)}}
		})
		return core.View{Children: []core.Node{st.buildContent(cx), probe}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// 模拟打开面板：光标置顶第一行
	app.Post(func() { st.selector.SetCursor(st.firstItemID()) })
	app.Settle()
	base := probeCount

	// 静止悬停同一行：同值悬停不应触发任何重渲染
	app.Hover("id:row-0")
	app.Settle()

	if probeCount != base {
		t.Fatalf("同值悬停不应触发重渲染：基线 %d 次，悬停后 %d 次（问题1：SetCursor 同值 bump version 导致全列表重渲染闪动）", base, probeCount)
	}
}

// TestLeftAlignedAnchorPreviewExtend 验证（第八轮问题2）：预览展开时保持
// 主界面不动、预览列向左扩展。面板实际宽 = 主列宽 + 预览列宽（350+300），
// 面板左缘应落在 icon.X - 预览列宽，使主列左缘仍与图标左缘重合。
func TestLeftAlignedAnchorPreviewExtend(t *testing.T) {
	icon := core.Bounds{
		Origin: core.Point{X: 1800, Y: 10},
		Size:   core.Size{Width: 24, Height: 24},
	}
	const mainW, previewW = 350.0, 300.0
	a := leftAlignedAnchor(icon, mainW+previewW, previewW)

	// 平台 PlaceBottom 公式（nsgo internal/driver/geometry.go）反算面板左缘
	panelX := a.Origin.X + (a.Size.Width-mainW-previewW)/2
	if panelX != icon.Origin.X-previewW {
		t.Fatalf("预览展开时面板左缘应在 %v（图标左缘 - 预览列宽），got %v", icon.Origin.X-previewW, panelX)
	}
	// 主列左缘 = 面板左缘 + 预览列宽，应与图标左缘重合（主界面不动）
	if panelX+previewW != icon.Origin.X {
		t.Fatalf("预览展开时主列左缘应保持 %v，got %v", icon.Origin.X, panelX+previewW)
	}
	if a.Origin.Y != 10 || a.Size.Height != 0 {
		t.Fatalf("锚点 Y 应为 icon.Y Height=0，got Y=%v H=%v", a.Origin.Y, a.Size.Height)
	}
}

// TestPreviewColumnWidth 验证（第八轮问题3）：预览列宽 280。
func TestPreviewColumnWidth(t *testing.T) {
	if previewWidthPt != 280 {
		t.Fatalf("预览面板宽度应为 280，got %v", previewWidthPt)
	}
}

// ─── 第九轮回归测试 ───

// TestHoverAcrossRowsKeepsRowNodes 验证（第九轮问题1）：鼠标跨行移动时，
// 未选中行的文字节点不得重建（NodeID 保持不变）。根因：行内容 Dynamic
// 反应式读取 selector.Cursor()，光标一动全列表行内容重建（肉眼闪动）。
// 修复后文字颜色由 base.List 原生 Selected 子样式提供（样式切换不重建节点）。
func TestHoverAcrossRowsKeepsRowNodes(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := newTestPopupState(cx, []history.Item{
			testItem(1, "第一条甲"),
			testItem(2, "第二条乙"),
		})
		st.s.ShowFooter = false
		st.selector.SetCursor(st.firstItemID())
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// 悬停第二行前，记录第一行文字节点 ID
	before := app.Find("text:第一条甲")
	if before == nil {
		t.Fatal("初始应渲染第一行文字")
	}

	app.Hover("id:row-1")
	app.Settle()

	after := app.Find("text:第一条甲")
	if after == nil {
		t.Fatal("悬停第二行后第一行文字应仍存在")
	}
	if before.ID != after.ID {
		t.Fatal("跨行悬停后未选中行的文字节点被重建（问题1：行内容 Dynamic 读取光标导致全列表重建闪动）")
	}
}

// TestMainColumnFixedWidth 验证（第九轮问题2+3）：主列宽度任何时候不变。
// 预览关：主列恒 350；预览开：预览列 300 在左、主列仍 350（向左扩展，
// 不改变主列宽度）。
func TestMainColumnFixedWidth(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := newTestPopupState(cx, []history.Item{
			testItem(1, "第一条甲"),
			testItem(2, "第二条乙"),
		})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600) // 保证 650 宽布局放得下

	main := app.Find("id:mainColumn")
	if main == nil {
		t.Fatal("应存在主列容器（id:mainColumn）")
	}
	if main.Frame.Size.Width != 350 {
		t.Fatalf("预览关闭时主列宽度应恒为 350，got %v", main.Frame.Size.Width)
	}

	// 预览展开：主列宽度不得变化，预览列固定 300 在主列左侧
	app.Press("id:previewToggle")
	app.Settle()

	main = app.Find("id:mainColumn")
	if main == nil {
		t.Fatal("预览展开后主列容器应仍存在")
	}
	if main.Frame.Size.Width != 350 {
		t.Fatalf("预览展开后主列宽度应仍为 350（不改变主列宽度），got %v", main.Frame.Size.Width)
	}
	prev := app.Find("id:previewPanel")
	if prev == nil {
		t.Fatal("预览展开后应有预览列")
	}
	if prev.Frame.Size.Width != 280 {
		t.Fatalf("预览列宽度应恒为 280，got %v", prev.Frame.Size.Width)
	}
}

// TestPreviewPanelStructure 验证（第九轮问题4）：预览面板不显示标题、
// 直接显示内容；无编辑按钮；放复制按钮和删除按钮。
// 标题与列表行同文本，用节点计数区分：修复前标题+列表行=2，修复后仅列表行=1。
func TestPreviewPanelStructure(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := newTestPopupState(cx, []history.Item{
			{ID: 1, Kind: history.KindText, Preview: "列表摘要甲", Text: "全文正文甲甲甲甲"},
		})
		st.s.ShowFooter = false
		st.preview.Set(true)
		st.selector.SetCursor(st.firstItemID())
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600) // 预览开总宽 650，需足够视口（真实面板经 FitContent 恒为 650）

	if !app.Exists("text:全文正文甲甲甲甲") {
		t.Fatal("预览面板应直接显示条目全文内容")
	}
	if n := len(app.Query("text:列表摘要甲")); n != 1 {
		t.Fatalf("预览面板不应显示标题（仅列表行一处摘要文本），got %d 处", n)
	}
	if app.Find("id:previewCopy") == nil {
		t.Fatal("预览面板应有复制按钮（id:previewCopy）")
	}
	if app.Find("id:previewDelete") == nil {
		t.Fatal("预览面板应有删除按钮（id:previewDelete）")
	}
}

// ─── 第二十轮回归测试 ───

// TestPreviewTextSelectable 验证（第二十轮问题2）：预览面板中间部分的
// 文本内容支持用户选择复制——core.Text 设置 Selectable: SelectableOn，
// 用户可鼠标选择文本并 ⌘C 复制。
func TestPreviewTextSelectable(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := newTestPopupState(cx, []history.Item{
			{ID: 1, Kind: history.KindText, Preview: "摘要", Text: "可复制的全文内容"},
		})
		st.s.ShowFooter = false
		st.preview.Set(true)
		st.selector.SetCursor(st.firstItemID())
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)

	// 找到预览面板中的文本节点
	textNode := app.Find("text:可复制的全文内容")
	if textNode == nil {
		t.Fatal("预览面板应显示文本内容")
	}
	// 验证文本节点可选择（SelectableOn）
	if textNode.Props.Selectable != core.SelectableOn {
		t.Fatalf("预览面板文本应可选择（SelectableOn），got %v", textNode.Props.Selectable)
	}
}

// TestPanelHeightChangeDoesNotRefireShow 验证（第二十轮问题1）：拖动把手
// panelH.Set 不应触发 onPanelShown（否则 showAligned 反复重摆面板 → 闪烁）。
// panelH 只在 StyleFunc（renderEffect）中读取，不触发 buildContent Dynamic
// 重建，也不会让 watchShown 重新执行。
func TestPanelHeightChangeDoesNotRefireShow(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "甲")})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// 模拟面板已显示（shownFired 置位）
	app.Post(func() { st.shownFired = true })
	app.Settle()

	// 模拟拖动：panelH 变化
	app.Post(func() { st.panelH.Set(600) })
	app.Settle()

	// panelH 变化不应重置 shownFired（即不应重新触发 onPanelShown）
	if !st.shownFired {
		t.Fatal("panelH 变化不应重置 shownFired（否则 onPanelShown 反复触发导致面板闪烁）")
	}
}

// ─── 第十三轮回归测试 ───

// TestPreviewToggleNotClosedByWatchShown 验证（第十三轮回归 + 第三十四轮根治）：
// 面板显示期间点击预览按钮，预览必须保持展开。
//
// 第十三轮原始回归链条：togglePreview → preview.Set(true) 触发外层 buildContent
// 全量重建（nsgo mountDynamic 每次 clear+mount），watchShown 哨兵随树重建重新
// 执行，此时 panel.Visible() 为 true 又误触发 onPanelShown → resetForShow
// 把刚展开的预览关闭。
//
// 第三十四轮根治：外层 Dynamic 不再读 preview/alignRight（只读 settingsSig），
// preview.Set 不会触发外层重建，watchShown 不可能被误执行。本测试直接验证
// togglePreview 的行为——展开后 preview.Get() 为 true，不会被 onPanelShown 干扰。
func TestPreviewToggleNotClosedByWatchShown(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目甲")})
		st.s.ShowFooter = false
		st.store = history.OpenStore(20)
		// 真实面板窗口：watchShown 只读 Visible()，窗口类型无关
		st.panel = cx.OpenWindow(core.WindowOptions{Title: "popup"}, func(c *core.Scope) core.Node {
			return st.buildContent(c)
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()

	// 直接切换预览：togglePreview → preview.Set(!preview.Get())，展开后保持 true
	app.Post(func() { st.togglePreview() })
	app.Settle()
	app.Advance(time.Millisecond)
	app.Settle()

	if !st.preview.Get() {
		t.Fatal("点击预览按钮后预览应展开（第三十四轮根治：preview.Set 不再触发外层 Dynamic 重建，watchShown 不可能误触发 onPanelShown 关闭预览）")
	}

	// 再切换一次应该关闭
	app.Post(func() { st.togglePreview() })
	app.Settle()
	app.Advance(time.Millisecond)
	app.Settle()

	if st.preview.Get() {
		t.Fatal("再次点击预览按钮应收起")
	}
}

// ─── 第十轮回归测试 ───

// TestResetForShow 验证（第十轮问题1）：面板每次显示时展开状态重置为初始
// 状态——搜索词清空、预览收起、编辑器关闭。
func TestResetForShow(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目甲")})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)

	// 用户展开预览并输入搜索词（面板打开期间的状态）
	app.Post(func() {
		st.preview.Set(true)
		st.search.Set("甲")
	})
	app.Settle()
	if !st.preview.Get() || st.search.Get() != "甲" {
		t.Fatal("前置：预览应展开、搜索词应为甲")
	}

	// 面板关闭再打开：onPanelShown 统一钩子重置状态
	app.Post(func() { st.resetForShow() })
	app.Settle()

	if st.preview.Get() {
		t.Fatal("重开后预览应收起（问题1：展开状态未重置）")
	}
	if st.search.Get() != "" {
		t.Fatalf("重开后搜索词应清空，got %q", st.search.Get())
	}
}

// TestPanelHiddenResetsPreview 第三十轮：关闭主界面时预览面板必须自动收起。
//
// 回归链条（用户报告的「再次打开时预览面板闪关」）：预览展开状态跨
// 「关闭→再打开」保留 → 再次打开时面板先按展开态渲染出预览列 → 紧接着
// onPanelShown 的 resetForShow 才把预览收起 → 用户看到预览闪一下又消失。
// 修复：面板隐藏（onPanelHidden）时即收起预览，下次打开是初始态。
func TestPanelHiddenResetsPreview(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "甲")})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// 用户展开预览
	app.Post(func() { st.preview.Set(true) })
	app.Settle()
	if !st.preview.Get() {
		t.Fatal("前置：预览应展开")
	}

	// 面板关闭 → onPanelHidden：预览应收起
	app.Post(func() { st.onPanelHidden() })
	app.Settle()

	if st.preview.Get() {
		t.Fatal("关闭主界面时预览面板应自动收起（否则再次打开会闪关）")
	}
}

// TestDigitShortcutsFireWhileSearchFocused 第四十二轮：搜索框聚焦时 ⌘1-9 无效。
//
// 用户报告「复制列表前 9 项对应的快捷键无效」。真正根因（r44 真机取证 +
// 框架源码实锤）：绑定注册在托盘应用的应用根作用域，根不属于任何
// surface，不带 AllSurfaces 的绑定进不了任何 keymap——所有面板快捷键
// 全灭（r42 的「KeyAuto 编辑键让位」与 r43 的「UIKeyCommand 需 Title」
// 均为误诊：mod+1 不是编辑键，macOS 派发走 KeyMatcher 与 Title 无关）。
// 最终修复（r44 审查拍板）：绑定改挂面板内容作用域（仅面板聚焦时生效，
// §12.2），mod+1..9 用 KeyAuto 零值。nsgotest 单 surface 不模拟平台
// ItemKeymap 派发，本测试只守卫绑定与选中接线；平台级派发靠真机验收。
func TestDigitShortcutsFireWhileSearchFocused(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "甲"), testItem(2, "乙")})
		st.s.ShowFooter = false
		st.bindKeys(cx)
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)
	app.Settle()

	// 显式聚焦搜索框（真实面板中 AutoFocus 始终聚焦；nsgotest 不模拟
	// 平台的编辑键让位机制，本测试守卫 ⌘1 绑定与选中接线的正确性）
	app.Focus("id:popup-search")
	app.Settle()

	// 搜索框聚焦时按 ⌘1
	app.Key("mod+1")
	app.Settle()

	want := st.items.Get()[0].ID
	if st.selector.Cursor() != want {
		t.Fatalf("搜索框聚焦时按 ⌘1 应选中第 1 条（cursor=%v want=%v）", st.selector.Cursor(), want)
	}
}

// TestPanelShownSkipsWhenHidden 第三十轮：面板已关闭时调度到的
// onPanelShown 不应再执行 showAligned（否则会把刚关闭的面板重新弹出）。
func TestPanelShownSkipsWhenHidden(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "甲")})
		st.s.ShowFooter = false
		st.panel = cx.OpenWindow(core.WindowOptions{Title: "popup"}, func(c *core.Scope) core.Node {
			return st.buildContent(c)
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()

	// 面板处于隐藏状态时调用 onPanelShown：应直接返回（不重置、不重摆）
	app.Post(func() {
		st.panel.Hide()
		st.preview.Set(true)
		st.onPanelShown()
	})
	app.Settle()

	if !st.preview.Get() {
		t.Fatal("面板已隐藏时 onPanelShown 不应重置状态（否则会把刚展开的预览关掉）")
	}
}

// TestMultiFileRowShowsAllPaths 验证：多文件条目在列表行每文件一行显示
// file:/// 全路径；超长路径中间省略，多行都渲染出来（不只第一行）。
func TestMultiFileRowShowsAllPaths(t *testing.T) {
	item := history.Item{
		ID:       1,
		Kind:     history.KindFile,
		FilePath: "/Users/thking/assets/clipboard-swallow-icon.svg",
		Files: []string{
			"/Users/thking/assets/clipboard-swallow-icon.svg",
			"/Users/thking/assets/tray-icon-dark.png",
			"/Users/thking/assets/tray-icon-light.png",
		},
		Preview: "3 个文件",
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := newTestPopupState(cx, []history.Item{item})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// 多文件合并成一行（需求4）：路径用「，」连接成一行，整串超长时中间省略
	line := fileRowLines(item.Files)
	if strings.Contains(line, "\n") {
		t.Fatalf("多文件应显示为一行，got %q", line)
	}
	if !strings.HasPrefix(line, "file:///") {
		t.Fatalf("路径应以 file:/// 开头，got %q", line)
	}
	if w := displayWidth(line); w > fileRowMaxWidth {
		t.Fatalf("行宽 %d 超上限 %d：%q", w, fileRowMaxWidth, line)
	}
	if !app.Exists("text:" + line) {
		t.Fatalf("路径行应完整渲染：%q", line)
	}
}

// TestClickFileItemCopiesFiles 验证（第十轮问题3 + 第十一轮幂等确认）：点击
// 文件条目复制全部文件本身（含 3 个文件时复制这 3 个），点击文本条目复制
// 文本。内部标识：history.Item.Kind（非内容猜测）。
func TestClickFileItemCopiesFiles(t *testing.T) {
	var st *PopupState
	var cx *core.Scope
	// 真实临时文件（需求4：文件不存在则跳过，故需真实存在）
	dir := t.TempDir()
	var paths []string
	for _, name := range []string{"a.svg", "b.png", "c.txt"} {
		fp := filepath.Join(dir, name)
		if err := os.WriteFile(fp, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, fp)
	}
	fileItem := history.Item{
		ID:       1,
		Kind:     history.KindFile,
		FilePath: paths[0],
		Files:    paths,
		Preview:  "3 个文件",
	}
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		cx = c
		st = newTestPopupState(c, []history.Item{fileItem, testItem(2, "文本条目乙")})
		st.s.ShowFooter = false
		return st.buildContent(c)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// 点击文件条目（选中后执行复制动作）
	app.Post(func() {
		st.selector.SetCursor(fileItem.ID)
		st.performAction(cx, &fileItem, actionCopy)
	})
	app.Settle()

	if len(app.ClipboardFiles) != 3 {
		t.Fatalf("点击文件条目应复制全部 3 个文件，got %v（问题3：文件条目点击无动作）", app.ClipboardFiles)
	}

	// 源文件已删除的条目跳过，其余仍复制（需求4）
	missing := history.Item{
		ID:       3,
		Kind:     history.KindFile,
		FilePath: paths[0],
		Files:    []string{paths[0], filepath.Join(dir, "gone.svg")},
		Preview:  "2 个文件",
	}
	app.Post(func() {
		st.performAction(cx, &missing, actionCopy)
	})
	app.Settle()
	if len(app.ClipboardFiles) != 1 {
		t.Fatalf("已删除的文件应跳过，只复制存在的 1 个，got %v", app.ClipboardFiles)
	}

	// 点击文本条目：复制文本内容
	textItem := testItem(2, "文本条目乙")
	app.Post(func() {
		st.selector.SetCursor(textItem.ID)
		st.performAction(cx, &textItem, actionCopy)
	})
	app.Settle()

	if app.Clipboard != "文本条目乙" {
		t.Fatalf("点击文本条目应复制其文本内容，got %q", app.Clipboard)
	}
}

// ─── 第十八轮（TDD 红灯）───

// TestPanelHeightChangeKeepsRowNodes 验证（第十八轮问题1）：拖动把手
// panelH.Set 只做样式级更新（MaxHeight 经 StyleFunc 在 renderEffect 中读取），
// 不得重建列表行节点。r17 实现 MaxHeight 在 buildContent Dynamic 内直接读，
// 每次 GestureChanged 的 Set 触发 mountDynamic 全量 clear+mount（整树重建）
// ——拖动卡顿的根因。
func TestPanelHeightChangeKeepsRowNodes(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{
			testItem(1, "第一条甲"),
			testItem(2, "第二条乙"),
		})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	before := app.Find("text:第一条甲")
	if before == nil {
		t.Fatal("初始应渲染第一行文字")
	}

	// 模拟拖动把手：panelH 变化（真实路径为 OnPan GestureChanged 实时 Set）
	app.Post(func() { st.panelH.Set(600) })
	app.Settle()

	after := app.Find("text:第一条甲")
	if after == nil {
		t.Fatal("panelH 变化后第一行文字应仍存在")
	}
	if before.ID != after.ID {
		t.Fatal("panelH 变化重建了列表行节点（问题1：MaxHeight 在 Dynamic 内直接读导致整树重建，拖动卡顿；应改为 StyleFunc 样式级更新）")
	}
}

// TestRowMarginsTightened 验证（第十八轮问题2）：列表边距三层收紧——
// 列表容器 (6,6)→(4,4)、行 cell (0,5)→(0,2)、行内容 (0,8)→(0,4)，
// 每侧总边距 19pt→10pt。
func TestRowMarginsTightened(t *testing.T) {
	var st *PopupState
	var list base.List
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		st = newTestPopupState(c, []history.Item{testItem(1, "甲")})
		list = st.buildList(c, core.NewMemoFunc(c, func() []history.Item { return st.items.Get() }, nil)).(base.List)
		return list
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	_ = app

	if list.ListStyle.Padding != core.Symmetric(4, 4) {
		t.Fatalf("列表容器内边距应为 (4,4)，got %v", list.ListStyle.Padding)
	}
	if list.ItemStyleFunc == nil {
		t.Fatal("列表应配置 ItemStyleFunc")
	}
	if got := list.ItemStyleFunc().Padding; got != core.Symmetric(0, 2) {
		t.Fatalf("行 cell 内边距应为 (0,2)，got %v", got)
	}
	row := st.rowView(nil, nil, 1)
	if row.Style.Padding != core.Symmetric(0, 4) {
		t.Fatalf("行内容内边距应为 (0,4)，got %v", row.Style.Padding)
	}
}

// TestRowHoverShowsAccentBackground 验证（第十八轮问题3）：蓝色选中背景
// 样式（accentBg）应用在 hover 状态上——鼠标悬停行显示同款蓝背景（用户
// 澄清：「状态」=蓝色背景样式，改为 hover 时显示）。样式级状态切换，
// 与 Selected 同机制，不重建行。
func TestRowHoverShowsAccentBackground(t *testing.T) {
	var st *PopupState
	var list base.List
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		st = newTestPopupState(c, []history.Item{testItem(1, "甲")})
		list = st.buildList(c, core.NewMemoFunc(c, func() []history.Item { return st.items.Get() }, nil)).(base.List)
		return list
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	_ = app

	hover := list.ItemStyleFunc().Hover
	if hover == nil {
		t.Fatal("行样式应配置 Hover 子样式（蓝色背景改为 hover 时显示）")
	}
	if hover.Background != accentBg {
		t.Fatalf("Hover 背景应为 accentBg（蓝色选中样式），got %v", hover.Background)
	}
	if hover.Color != accentText {
		t.Fatalf("Hover 前景应为 accentText，got %v", hover.Color)
	}
}

// TestClickRowCopiesAndCloses 验证（第十八轮问题2）：单击列表行直接复制
// 该条目内容并清空搜索词（面板关闭逻辑与 activateWith 尾部一致，测试环境
// panel 为 nil 时跳过 Hide）。base.List 桌面语义单击仅选中，行 View 的
// OnPress 补上单击复制。
func TestClickRowCopiesAndCloses(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{
			testItem(1, "第一条甲"),
			testItem(2, "第二条乙"),
		})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	// 先输入搜索词（模拟使用中状态），再单击第一行
	app.Post(func() { st.search.Set("甲") })
	app.Settle()

	app.Press("id:row-0")
	app.Settle()

	if app.Clipboard != "第一条甲" {
		t.Fatalf("单击列表行应直接复制该条目内容，got %q（问题2：单击只选中不复制）", app.Clipboard)
	}
	if st.search.Get() != "" {
		t.Fatalf("单击复制后搜索词应清空（与激活动作一致），got %q", st.search.Get())
	}
}

// ─── 第十九轮（TDD 红灯）───

// TestDragThrottleFiresOnInterval 验证（第十九轮）：拖动节流器纯逻辑——
// 间隔内 fire 拦截（吞掉高频手势事件，降低 frame 变化频率：每次面板 frame
// 变化都触发主线程同步等待引擎 ≤16ms + 全画布毛玻璃重绘 + 系统 hit test，
// 单轮成本超过帧预算导致拖动掉帧），到达间隔放行并记录时间。
func TestDragThrottleFiresOnInterval(t *testing.T) {
	var th dragThrottle
	if dragThrottleInterval < 20*time.Millisecond {
		t.Fatalf("节流间隔应 ≥20ms（覆盖单轮 resize 等待+重绘成本），got %v", dragThrottleInterval)
	}

	base := time.Now()
	if !th.fire(base) {
		t.Fatal("零值 last 的首次 fire 应放行（GestureBegan 重置后首个 Changed 立即生效）")
	}
	if th.fire(base.Add(dragThrottleInterval - time.Millisecond)) {
		t.Fatal("间隔内 fire 应拦截（节流降低高度更新频率）")
	}
	if !th.fire(base.Add(dragThrottleInterval)) {
		t.Fatal("到达间隔应放行")
	}
}

// TestDragPanThrottlesUpdatesButEndsExactly 验证（第十九轮 + 第二十轮闪动修复）：
// 把手 OnPan 用 PagePosition.Y（surface 坐标系，相对内容顶边）的增量驱动
// 高度——避免 Translation 的窗口坐标系原点移动误差（闪动根因）。
// GestureChanged 在节流间隔内不 Set；间隔到达后放行；GestureEnded 无条件
// Set 最终值并存盘。
func TestDragPanThrottlesUpdatesButEndsExactly(t *testing.T) {
	// GestureEnded 会 settings.Save，HOME 指向临时目录避免碰真实配置
	t.Setenv("HOME", t.TempDir())
	var st *PopupState
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		st = newTestPopupState(c, []history.Item{testItem(1, "甲")})
		return st.buildResizeHandle()
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	_ = app

	pan := st.buildResizeHandle().(core.View).OnPan
	if pan == nil {
		t.Fatal("把手应配置 OnPan 回调")
	}

	// 会话首个 Changed：立即生效（Began 重置节流，lastPageY 记录起点）
	pan(core.PanEvent{Phase: core.GestureBegan, PagePosition: core.Point{Y: 0}})
	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: 60}})
	app.Settle()
	if got := st.panelH.Get(); got != 300 {
		t.Fatalf("首个 Changed 应立即 Set：起始 240+60=300，got %v", got)
	}

	// 间隔内的第二个 Changed：节流拦截，panelH 保持 300，lastPageY 不更新。
	// （显式拨 last 为当前时刻：Settle 真实耗时不可控可能超过间隔，
	// 拨回保证本次断言只考察「间隔内拦截」这一行为）
	st.drag.last = time.Now()
	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: 120}})
	app.Settle()
	if got := st.panelH.Get(); got != 300 {
		t.Fatalf("节流间隔内的 Changed 不应 Set（保持 300），got %v", got)
	}

	// 拨动节流时间到间隔之外：放行。lastPageY 仍为 60（上次放行时），
	// deltaY = 180-60 = 120，h = 300+120 = 420
	st.drag.last = time.Now().Add(-2 * dragThrottleInterval)
	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: 180}})
	app.Settle()
	if got := st.panelH.Get(); got != 420 {
		t.Fatalf("间隔到达后的 Changed 应放行：300+(180-60)=420，got %v", got)
	}

	// Ended：无条件落位最终值。deltaY = 240-180 = 60，h = 420+60 = 480
	pan(core.PanEvent{Phase: core.GestureEnded, PagePosition: core.Point{Y: 240}})
	app.Settle()
	if got := st.panelH.Get(); got != 480 {
		t.Fatalf("GestureEnded 应无条件 Set 最终值：420+(240-180)=480，got %v", got)
	}
	if st.s.PopupHeight != 480 {
		t.Fatalf("GestureEnded 应存盘 PopupHeight，got %v", st.s.PopupHeight)
	}
}

// ─── 第二十轮（r20）───

// pngFixture 生成一张最小 PNG，用于图片条目复制测试。
func pngFixture(t *testing.T) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestClickImageRowCopiesImageData 验证（第二十轮问题 2）：点击图片条目
// （单击复制）应把图片数据写入剪贴板。用户报告点击复制图片类条目无效。
func TestClickImageRowCopiesImageData(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	data := pngFixture(t)
	var st *PopupState
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		st = newTestPopupState(c, []history.Item{
			{ID: 7, Kind: history.KindImage, Preview: "截图.png", ImageW: 2, ImageH: 2},
		})
		st.imgCache.put(7, data) // 预热缓存（测试环境无 store）
		return st.buildList(c, core.NewMemoFunc(c, func() []history.Item { return st.items.Get() }, nil))
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Press("id:row-0")
	app.Settle()
	if len(app.ClipboardImage) == 0 {
		t.Fatalf("点击图片条目后剪贴板应为图片数据，got text=%q image=%d bytes", app.Clipboard, len(app.ClipboardImage))
	}
}

// ─── 第二十轮回归：PagePosition 增量驱动不振荡 ───

// TestDragPagePositionDeltaNoOscillation 回归（第二十轮闪动根因）：
// 模拟真实拖动序列——鼠标下移后窗口高度增加，此时 Translation 因窗口
// 坐标系原点下移而补偿（减小），但 PagePosition（surface 坐标系，相对
// 内容顶边）不变。用 PagePosition 增量驱动时 panelH 不振荡；用 Translation
// 绝对值（dragStartH+Translation）会振荡（回到 dragStartH）。
func TestDragPagePositionDeltaNoOscillation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var st *PopupState
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		st = newTestPopupState(c, []history.Item{testItem(1, "甲")})
		return st.buildResizeHandle()
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	_ = app

	pan := st.buildResizeHandle().(core.View).OnPan
	if pan == nil {
		t.Fatal("把手应配置 OnPan 回调")
	}

	// Began：起点 PagePosition.Y=0，panelH=240
	pan(core.PanEvent{Phase: core.GestureBegan, PagePosition: core.Point{Y: 0}})
	app.Settle()

	// 鼠标下移 60：PagePosition.Y=60 → panelH=300
	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: 60}})
	app.Settle()
	if got := st.panelH.Get(); got != 300 {
		t.Fatalf("鼠标下移 60 后 panelH 应为 300，got %v", got)
	}

	// 窗口高度增加 60（PlaceBottom 顶边固定，底边下移）：
	// Translation.Y 补偿为 0（窗口坐标系原点下移抵消鼠标位移），
	// 但 PagePosition.Y 不变（相对内容顶边）。
	// 用 PagePosition 增量驱动：deltaY=0 → panelH 保持 300（不振荡）。
	// 用 Translation 绝对值会振荡回 240。
	st.drag.last = time.Now().Add(-2 * dragThrottleInterval) // 确保放行
	pan(core.PanEvent{Phase: core.GestureChanged, Translation: core.Point{Y: 0}, PagePosition: core.Point{Y: 60}})
	app.Settle()
	if got := st.panelH.Get(); got != 300 {
		t.Fatalf("窗口高度增加后 PagePosition 不变，panelH 应保持 300（不振荡），got %v（振荡根因：Translation 窗口坐标系原点移动）", got)
	}

	// 鼠标再下移 60：PagePosition.Y=120 → panelH=360
	st.drag.last = time.Now().Add(-2 * dragThrottleInterval)
	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: 120}})
	app.Settle()
	if got := st.panelH.Get(); got != 360 {
		t.Fatalf("鼠标再下移 60 后 panelH 应为 360，got %v", got)
	}
}

// ─── 第二十轮回归：拖动时内容根宽度稳定 ───

// TestPanelHChangeKeepsContentWidth 回归（第二十轮问题3）：连续改变 panelH
// 时内容根宽度必须恒定（350pt）。若宽度波动，fitPanel 重算 panelOrigin 时
// X = anchor.X + (anchor.W - size.W)/2 会左右跳，表现为拖动闪动。
func TestPanelHChangeKeepsContentWidth(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{
			testItem(1, "第一条甲甲甲甲甲甲甲甲甲甲甲甲甲甲甲甲甲甲甲甲"),
			testItem(2, "第二条乙乙乙乙乙乙乙乙乙乙乙乙乙乙乙乙乙乙乙乙"),
			testItem(3, "第三条丙丙丙丙丙丙丙丙丙丙丙丙丙丙丙丙丙丙丙丙"),
		})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	main := app.Find("id:mainColumn")
	if main == nil {
		t.Fatal("未找到 mainColumn")
	}
	root := main.Parent
	if root == nil {
		t.Fatal("mainColumn 无父节点")
	}
	wantW := root.Frame.Size.Width
	for _, h := range []float64{300, 400, 500, 600, 240} {
		app.Post(func() { st.panelH.Set(h) })
		app.Settle()
		if got := root.Frame.Size.Width; got != wantW {
			t.Fatalf("panelH=%v 内容根宽度波动：%v → %v（闪动根因）", h, wantW, got)
		}
		if got := float64(root.Frame.Size.Height); got != h {
			t.Fatalf("panelH=%v 内容根高度应随动：got %v", h, got)
		}
	}
}

// TestSkipNextPollRace 第二十轮问题1回归：skipNextPoll 由 UI goroutine 在
// performAction 中写入、poller goroutine 经 ConsumeIgnoreNext 读取并清除，
// 裸 bool 无同步（Go 内存模型下读侧可见旧值 → poller 记录应用自己写入的
// 内容 → 列表出现来源错误的新条目）。-race 下本测试必须零数据竞争。
func TestSkipNextPollRace(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, nil)
		// 真实装配中 ignoreNext 由 app 层初始化；并发消费会走到 Get()，补上
		st.ignoreNext = core.NewSignal(cx, false)
		filtered := core.NewMemoFunc(cx, func() []history.Item { return st.items.Get() }, nil)
		return st.buildList(cx, filtered)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	_ = app
	var wg sync.WaitGroup
	stop := make(chan struct{})
	// 写侧：模拟 performAction（UI goroutine）设置跳过标记
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 5000; i++ {
			st.skipNextPoll.Store(time.Now().UnixMilli())
		}
		close(stop)
	}()
	// 读侧：模拟 poller goroutine 消费标记
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				st.ConsumeIgnoreNext()
			}
		}
	}()
	wg.Wait()
}

// TestClickImageFileItemCopiesImage 第二十四轮回归：点击图片文件条目应把
// 图片内容（public.png 等）写进剪贴板——粘贴到聊天/文档得到图片本身。
// 之前的实现写 public.file-url 表示：nsgo 把含 '/' 的类型名当 MIME 查
// UTType，查不到就在 clearContents 之前返回错误，剪贴板原封不动，粘贴
// 得到的仍是旧内容（本轮问题2「点击复制无法使用」的根因）。
func TestClickImageFileItemCopiesImage(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "shot.png")
	png := []byte("\x89PNG\r\n\x1a\n0123456789abcdef")
	if err := os.WriteFile(pngPath, png, 0o644); err != nil {
		t.Fatal(err)
	}
	var st *PopupState
	var cx *core.Scope
	item := history.Item{
		ID:       9,
		Kind:     history.KindFile,
		FilePath: pngPath,
		Files:    []string{pngPath},
		Preview:  "shot.png",
	}
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		cx = c
		st = newTestPopupState(c, []history.Item{item})
		st.s.ShowFooter = false
		return st.buildContent(c)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Post(func() {
		st.selector.SetCursor(item.ID)
		st.performAction(cx, &item, actionCopy)
	})
	app.Settle()

	if len(app.ClipboardItems) == 0 {
		t.Fatal("点击图片文件条目应把图片内容写入剪贴板")
	}
	found := false
	for _, it := range app.ClipboardItems {
		for _, rep := range it.Representations {
			if strings.Contains(rep.Type, "/") {
				t.Fatalf("表示类型 %q 含 '/', nsgo 会当 MIME 查 UTType 导致写入整体失败", rep.Type)
			}
			if rep.Type == "public.png" && len(rep.Data) == len(png) {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("剪贴板应含 public.png 图片内容，got %+v", app.ClipboardItems)
	}
}

// TestClickMixedItemCopiesTextAndFile 第二十八轮：点击「文本 + 文件」混合
// 条目应把文本与文件**一起**写进剪贴板——一个 item 同时携带
// public.utf8-plain-text 与 public.file-url，粘贴到文本框得到文本、粘贴到
// 访达得到文件（后端只存一条数据，复制时再一起取出）。
func TestClickMixedItemCopiesTextAndFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var st *PopupState
	var cx *core.Scope
	item := history.Item{
		ID:       11,
		Kind:     history.KindFile,
		Text:     "项目说明文档",
		FilePath: path,
		Files:    []string{path},
		Preview:  "项目说明文档 note.txt",
	}
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		cx = c
		st = newTestPopupState(c, []history.Item{item})
		st.s.ShowFooter = false
		return st.buildContent(c)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Post(func() {
		st.selector.SetCursor(item.ID)
		st.performAction(cx, &item, actionCopy)
	})
	app.Settle()

	if len(app.ClipboardItems) == 0 {
		t.Fatal("点击混合条目应把文本与文件一起写入剪贴板")
	}
	hasText, hasFile := false, false
	for _, it := range app.ClipboardItems {
		for _, rep := range it.Representations {
			if strings.Contains(rep.Type, "/") {
				t.Fatalf("表示类型 %q 含 '/', nsgo 会当 MIME 查 UTType 导致写入整体失败", rep.Type)
			}
			switch rep.Type {
			case "public.utf8-plain-text":
				if string(rep.Data) != "项目说明文档" {
					t.Fatalf("文本内容 = %q", string(rep.Data))
				}
				hasText = true
			case "public.file-url":
				if !strings.Contains(string(rep.Data), path) {
					t.Fatalf("文件表示应含路径 %q，got %q", path, string(rep.Data))
				}
				hasFile = true
			}
		}
	}
	if !hasText || !hasFile {
		t.Fatalf("剪贴板应同时含文本表示与文件表示，got %+v", app.ClipboardItems)
	}
}

// TestSkipNextPollWindow 验证「点击复制自写内容」的跳过标记按时间窗口判定：
// 窗口内生效（poller 跳过本次记录 → 原条目来源保持一致、不产生新条目）；
// 消费后不重复生效；窗口外失效（写入内容未变化时滞留的标记不会吞掉后续
// 外部复制）。
func TestSkipNextPollWindow(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, nil)
		st.ignoreNext = core.NewSignal(cx, false)
		filtered := core.NewMemoFunc(cx, func() []history.Item { return st.items.Get() }, nil)
		return st.buildList(cx, filtered)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	_ = app

	// 窗口内：标记有效，poller 应跳过本次记录
	st.skipNextPoll.Store(time.Now().UnixMilli())
	if !st.ConsumeIgnoreNext() {
		t.Fatal("窗口内的跳过标记应生效")
	}
	// 已消费：后续外部复制必须正常记录
	if st.ConsumeIgnoreNext() {
		t.Fatal("标记消费后不应再次生效")
	}
	// 窗口外：过期标记失效
	st.skipNextPoll.Store(time.Now().Add(-2 * skipNextPollWindow).UnixMilli())
	if st.ConsumeIgnoreNext() {
		t.Fatal("过期标记不应跳过记录")
	}
}
