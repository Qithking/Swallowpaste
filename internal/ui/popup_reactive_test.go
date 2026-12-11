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
	"testing"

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
		cx:          cx,
		selector:    base.NewSelection(cx, false),
		// PopupWidth 取真实默认值 350：主列固定宽依赖它（settings.Load 的默认）
		s:           s,
		settingsSig: core.NewSignal(cx, s),
		dark:        cx.Dark(),
		items:       core.NewSignalFunc(cx, items, nil),
		search:      core.NewSignal(cx, ""),
		preview:     core.NewSignal(cx, false),
		iconReady:   core.NewSignal(cx, false), // sourceIcon 跟踪读取，缺省即未就绪
		thumbBump:   core.NewSignal(cx, 0),     // filePreviewNode 跟踪读取
		imgBump:     core.NewSignal(cx, 0),     // imageData 跟踪读取（第十二轮懒加载）
		imgCache:    newImageCache(imageCacheMax),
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
	if a.Origin.Y != 10 || a.Size.Height != 24 {
		t.Fatalf("锚点应保留图标 Y/高度，got Y=%v H=%v", a.Origin.Y, a.Size.Height)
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
	if a.Origin.Y != 10 || a.Size.Height != 24 {
		t.Fatalf("锚点应保留图标 Y/高度，got Y=%v H=%v", a.Origin.Y, a.Size.Height)
	}
}

// TestPreviewColumnWidth 验证（第八轮问题3）：预览列宽 300。
func TestPreviewColumnWidth(t *testing.T) {
	if previewWidthPt != 300 {
		t.Fatalf("预览面板宽度应为 300，got %v", previewWidthPt)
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
	if prev.Frame.Size.Width != 300 {
		t.Fatalf("预览列宽度应恒为 300，got %v", prev.Frame.Size.Width)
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

// TestMultiFileRowShowsAllPaths 验证（第十轮问题2）：多文件条目在列表行
// 显示每个文件的完整 file:/// 全路径（每行一条，不省略）。
func TestMultiFileRowShowsAllPaths(t *testing.T) {
	item := history.Item{
		ID:   1,
		Kind: history.KindFile,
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

	for _, p := range item.Files {
		if !app.Exists("text:file://" + p) {
			t.Fatalf("列表行应显示文件全路径 file://%s（问题2：多文件路径未逐行显示）", p)
		}
	}
}

// TestClickFileItemCopiesFiles 验证（第十轮问题3 + 第十一轮幂等确认）：点击
// 文件条目复制全部文件本身（含 3 个文件时复制这 3 个），点击文本条目复制
// 文本。内部标识：history.Item.Kind（非内容猜测）。
func TestClickFileItemCopiesFiles(t *testing.T) {
	var st *PopupState
	var cx *core.Scope
	fileItem := history.Item{
		ID:       1,
		Kind:     history.KindFile,
		FilePath: "/tmp/swallow-a.svg",
		Files:    []string{"/tmp/swallow-a.svg", "/tmp/swallow-b.png", "/tmp/swallow-c.txt"},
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
