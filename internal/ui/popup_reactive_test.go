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
	return &PopupState{
		cx:        cx,
		selector:  base.NewSelection(cx, false),
		s:         settings.Settings{ShowAppIcons: false},
		dark:      cx.Dark(),
		items:     core.NewSignalFunc(cx, items, nil),
		search:    core.NewSignal(cx, ""),
		preview:   core.NewSignal(cx, false),
		iconReady: core.NewSignal(cx, false), // sourceIcon 跟踪读取，缺省即未就绪
		thumbBump: core.NewSignal(cx, 0),     // filePreviewNode 跟踪读取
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
	a := leftAlignedAnchor(icon, 450)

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
