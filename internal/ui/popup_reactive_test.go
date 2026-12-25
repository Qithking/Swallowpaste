package ui

// 弹窗响应式回归测试：列表 cell 复用后内容刷新、preview/settings 信号变化触发重建、悬停预览跟随、锚点反推对齐、拖动高度与搜索/编辑/剪贴板等状态交互。

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	nsgoui "github.com/nsgo-dev/nsgo/ui"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// newTestPopupState 构造仅含列表渲染所需字段的最小 PopupState。
func newTestPopupState(cx *core.Scope, items []history.Item) *PopupState {
	// settingsSig 为版本号信号：buildContent 跟踪读取该信号（设置保存后整体重建），测试环境无 reloadSettings 写入路径
	s := settings.Settings{ShowAppIcons: false, PopupWidth: 350}
	return &PopupState{
		cx:       cx,
		selector: base.NewSelection(cx, true), // 与生产一致开多选（r132 ③ 批量用例直接 Toggle 构造选择态）
		// PopupWidth 取真实默认值 350：主列固定宽依赖它（settings.Load 的默认）
		s:             s,
		settingsSig:   core.NewSignal(cx, 1),
		prefsSig:      core.NewSignal(cx, 1), // P7-8.1：设置页专用信号
		appearanceSig: core.NewSignal(cx, 1), // P7-8.1：外观信号
		// 面板最大高度信号：buildContent 内容根 MaxHeight 跟踪读；测试未配 PopupHeight，钳到下限 240（不影响布局断言）
		panelH: core.NewSignal(cx, clampPanelH(s.PopupHeight)),
		// 面板当前内容高：预览列 MaxHeight 与预览图片高度自适应的数据源（真实路径由根容器 OnLayout 回填）
		panelNowH:     core.NewSignal[float64](cx, 0),
		items:         core.NewSignalFunc(cx, items, nil),
		search:        core.NewSignal(cx, ""),
		hint:          core.NewSignal(cx, ""),
		preview:       core.NewSignal(cx, false),
		previewReveal: core.NewSignal(cx, false), // 生产在 NewPopupPanel 创建；测试态显式建立（preview.go 懒初始化已删）
		alignRight:    core.NewSignal(cx, false),
		panelSig:      core.NewSignal[*core.Window](cx, nil),                                             // watchShown 跟踪读：测试接线面板后须 Set 才会走真实显隐复位链
		menuRow:       core.NewSignal(cx, int64(-1)),                                                     // 右键菜单保持行高亮信号（生产在 NewPopupPanel 创建）
		timelineHover: core.NewSignal(cx, int64(-1)),                                                     // 时间轴行悬停 ID（生产在 NewPopupPanel 创建）
		iconReady:     core.NewSignal(cx, false),                                                         // sourceIcon 跟踪读取，缺省即未就绪
		iconBump:      core.NewSignal(cx, 0),                                                             // sourceIcon 跟踪读取（单应用图标异步加载）
		image:         popupImageState{bump: core.NewSignal(cx, 0), cache: newImageCache(imageCacheMax)}, // imageData 跟踪读取（懒加载）
		updResult:     core.NewSignal(cx, updateResult{}),                                                // 页脚「关于」badge Dynamic 跟踪读取
		update:        popupUpdateState{sig: core.NewSignal(cx, false)},                                  // 更新窗口状态建立/销毁信号
		queue:         popupQueueState{sig: core.NewSignal(cx, 0)},                                       // 序列粘贴队列徽标跟踪读取（r108 ⑧）
		pasteFn:       func() error { return nil },                                                       // 测试注入空操作：避免真实向前台发模拟粘贴键
		deps:          &mockPlatformDeps{},                                                               // P7-8.4：测试注入 mock 平台依赖
	}
}

func testItem(id int64, preview string) history.Item {
	return history.Item{ID: id, Kind: history.KindText, Preview: preview, Text: preview}
}

// TestListRowUpdatesOnInsert 验证：数据变化后列表各行内容跟随更新——条目数达上限后 count 恒定，新条目插入最前把末条挤出，所有 cell 按位置复用，行内容必须跟随当前数据刷新。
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

// TestPreloadStopSkipsLoads r103 H1：预载取消标记置位后 preloadImages 立即退出——不登记加载、不写缓存。
func TestPreloadStopSkipsLoads(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := newTestPopupState(cx, []history.Item{testItem(1, "图片条目")})
		st.preloadStop.Store(true) // 模拟面板隐藏时置位
		st.preloadImages(st.items.Get())
		if n := st.image.cache.size(); n != 0 {
			t.Errorf("stop 置位后预载不应写缓存，got %d 条", n)
		}
		items := st.items
		filtered := core.NewMemoFunc(cx, func() []history.Item { return items.Get() }, nil)
		return st.buildList(cx, filtered)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	if !app.Exists("text:图片条目") {
		t.Fatal("列表应正常渲染")
	}
}

// TestPreviewToggleReacts 验证：点击预览按钮后左侧预览面板出现。
func TestPreviewToggleReacts(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := newTestPopupState(cx, []history.Item{testItem(1, "预览条目")})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}), nsgotest.Size(1000, 900))

	if app.Exists("id:previewPanel") {
		t.Fatal("初始不应显示预览面板")
	}

	app.Press("id:previewToggle")
	app.Settle()

	if !app.Exists("id:previewPanel") {
		t.Fatal("点击预览按钮后应显示预览面板（Bug4：preview 信号变化未触发重建）")
	}
}

// TestPreviewFollowsHover 验证：预览面板打开时鼠标悬停某行后预览显示该行内容；预览正文文本与列表行预览不同，保证断言只命中预览正文。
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

	if !app.Exists("text:全文内容甲甲甲") {
		t.Fatal("初始预览应显示第一条全文")
	}

	app.Hover("id:row-1")
	app.Settle()

	if !app.Exists("text:全文内容乙乙乙") {
		t.Fatal("悬停第二行后预览应显示对应内容（问题3：缺少悬停跟随）")
	}
}

// TestLeftAlignedAnchor 验证左对齐锚点反推：平台 PlaceBottom 公式 panel.X = anchor.X + (anchor.W - panelW)/2，要使面板左缘等于图标左缘，锚点必须平移 icon.X + (panelW - iconW)/2。
func TestLeftAlignedAnchor(t *testing.T) {
	icon := core.Bounds{
		Origin: core.Point{X: 1800, Y: 10},
		Size:   core.Size{Width: 24, Height: 24},
	}
	a, place := alignedAnchor(icon, 450, 0, false, nil)
	if place != core.PlaceBottom {
		t.Fatalf("无显示器信息应默认 PlaceBottom，got %v", place)
	}

	panelX := a.Origin.X + (a.Size.Width-450)/2
	if panelX != icon.Origin.X {
		t.Fatalf("面板左缘应与图标左缘对齐 %v，got %v", icon.Origin.X, panelX)
	}
	// 锚点纵向与尺寸保持图标原值（沿边放置由 PlaceBottom 决定）
	if a.Origin.Y != 10 || a.Size.Height != 0 {
		t.Fatalf("锚点 Y 应为 icon.Y Height=0，got Y=%v H=%v", a.Origin.Y, a.Size.Height)
	}
}

// TestRightAlignedAnchor 验证右对齐锚点反推：面板右缘对齐图标右缘（图标在屏幕左半部分时用右对齐），预览关时 extend=0。
func TestRightAlignedAnchor(t *testing.T) {
	icon := core.Bounds{
		Origin: core.Point{X: 100, Y: 10},
		Size:   core.Size{Width: 24, Height: 24},
	}
	const panelW = 350.0
	a, place := alignedAnchor(icon, panelW, 0, true, nil)
	if place != core.PlaceBottom {
		t.Fatalf("无显示器信息应默认 PlaceBottom，got %v", place)
	}

	panelX := a.Origin.X + (a.Size.Width-panelW)/2
	iconRight := icon.Origin.X + core.Points(icon.Size.Width)
	panelRight := panelX + core.Points(panelW)
	if panelRight != iconRight {
		t.Fatalf("面板右缘应与图标右缘对齐 %v，got %v", iconRight, panelRight)
	}
	if a.Origin.Y != 10 || a.Size.Height != 0 {
		t.Fatalf("锚点 Y 应为 icon.Y Height=0，got Y=%v H=%v", a.Origin.Y, a.Size.Height)
	}
}

// TestAlignedAnchorPreviewExtendRight 验证右对齐预览展开：主列右缘保持与图标右缘重合（主界面不动），预览列向右扩展。
func TestAlignedAnchorPreviewExtendRight(t *testing.T) {
	icon := core.Bounds{
		Origin: core.Point{X: 100, Y: 10},
		Size:   core.Size{Width: 24, Height: 24},
	}
	const mainW, previewW = 350.0, 300.0
	// 右对齐预览展开：extend=previewW（面板右缘右移）
	a, place := alignedAnchor(icon, mainW+previewW, previewW, true, nil)
	if place != core.PlaceBottom {
		t.Fatalf("无显示器信息应默认 PlaceBottom，got %v", place)
	}

	panelX := a.Origin.X + (a.Size.Width-mainW-previewW)/2
	iconRight := icon.Origin.X + core.Points(icon.Size.Width)
	panelRight := panelX + core.Points(mainW+previewW)
	expectedRight := iconRight + core.Points(previewW)
	if panelRight != expectedRight {
		t.Fatalf("预览展开时面板右缘应在 %v（图标右缘 + 预览列宽），got %v", expectedRight, panelRight)
	}
	mainRight := panelX + core.Points(mainW)
	if mainRight != iconRight {
		t.Fatalf("预览展开时主列右缘应保持 %v，got %v", iconRight, mainRight)
	}
}

// TestFallbackAnchorBounds 验证：托盘位置未知时的回退锚点取主显示器可见区域右上角（贴菜单栏下缘）。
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

// TestAlignedAnchorTrayAtBottomEdge 验证 Windows 任务栏在底部（图标贴可见区底缘）→ PlaceTop，锚点保持图标矩形（Y=icon.Y、H=icon.H），X 对齐不受放置方向影响。
func TestAlignedAnchorTrayAtBottomEdge(t *testing.T) {
	displays := []core.DisplayInfo{
		{
			Main:         true,
			Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1920, Height: 1080}},
			VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1920, Height: 1040}},
		},
	}
	icon := core.Bounds{
		Origin: core.Point{X: 1800, Y: 1010},
		Size:   core.Size{Width: 24, Height: 24},
	}
	a, place := alignedAnchor(icon, 450, 0, false, displays)
	if place != core.PlaceTop {
		t.Fatalf("图标贴可见区底缘应返回 PlaceTop（面板放图标上方），got %v", place)
	}
	// 锚点保持图标矩形：翻转回 PlaceBottom 时 panel.Y = icon.Y + iconH + 6 同样紧贴（对称）
	if a.Origin.Y != 1010 || a.Size.Height != 24 {
		t.Fatalf("PlaceTop 锚点应保持图标矩形 Y=1010 H=24，got Y=%v H=%v", a.Origin.Y, a.Size.Height)
	}
	// X 对齐与放置方向无关：面板左缘仍对齐图标左缘
	panelX := a.Origin.X + (a.Size.Width-450)/2
	if panelX != icon.Origin.X {
		t.Fatalf("面板左缘应与图标左缘对齐 %v，got %v", icon.Origin.X, panelX)
	}
}

// TestAlignedAnchorTrayAtTopEdge 验证 macOS 菜单栏场景（图标贴可见区顶缘）→ PlaceBottom，锚点 Y=vf.Origin.Y-6、H=0 使面板顶紧贴菜单栏下缘。
func TestAlignedAnchorTrayAtTopEdge(t *testing.T) {
	displays := []core.DisplayInfo{
		{
			Main:         true,
			Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1440, Height: 900}},
			VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 25}, Size: core.Size{Width: 1440, Height: 875}},
		},
	}
	icon := core.Bounds{
		Origin: core.Point{X: 1400, Y: 2},
		Size:   core.Size{Width: 24, Height: 24},
	}
	a, place := alignedAnchor(icon, 450, 0, false, displays)
	if place != core.PlaceBottom {
		t.Fatalf("图标贴可见区顶缘应返回 PlaceBottom，got %v", place)
	}
	if a.Origin.Y != 19 || a.Size.Height != 0 {
		t.Fatalf("锚点 Y 应为 vf.Origin.Y-6=19、H=0，got Y=%v H=%v", a.Origin.Y, a.Size.Height)
	}
}

// TestSetAlignRightDynamicAlignment 验证 setAlignRight 按图标位置与屏幕可见区动态判定对齐方向（r76 需求2）：双向放得下优先左对齐，放不下取溢出较小一侧，预览展开按含预览列总宽判定。
func TestSetAlignRightDynamicAlignment(t *testing.T) {
	mainDisplay := core.DisplayInfo{
		Main:         true,
		Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 1920, Height: 1117}},
		VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 25}, Size: core.Size{Width: 1920, Height: 1092}},
	}
	// 窄屏（可见区宽 300 < 面板宽 350）：任一方向都无法完整显示
	narrowDisplay := core.DisplayInfo{
		Main:         true,
		Frame:        core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 300, Height: 325}},
		VisibleFrame: core.Bounds{Origin: core.Point{X: 0, Y: 25}, Size: core.Size{Width: 300, Height: 275}},
	}

	cases := []struct {
		name     string
		displays []core.DisplayInfo
		iconX    int
		preview  bool
		want     bool
	}{
		{"贴右缘_左对齐放不下改右对齐", []core.DisplayInfo{mainDisplay}, 1870, false, true},
		{"居中_双向放得下优先左对齐", []core.DisplayInfo{mainDisplay}, 800, false, false},
		{"贴左缘_左对齐放得下保持左对齐", []core.DisplayInfo{mainDisplay}, 10, false, false},
		{"窄屏偏左_右侧溢出更多保持左对齐", []core.DisplayInfo{narrowDisplay}, 100, false, false},
		{"窄屏偏右_左侧溢出更多改右对齐", []core.DisplayInfo{narrowDisplay}, 250, false, true},
		{"预览展开贴右缘_含预览总宽判定改右对齐", []core.DisplayInfo{mainDisplay}, 1870, true, true},
		{"预览展开居中_左对齐放得下保持左对齐", []core.DisplayInfo{mainDisplay}, 800, true, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var st *PopupState
			nsgotest.Start(t, func(cx *core.Scope) core.Node {
				st = newTestPopupState(cx, nil)
				if c.preview {
					st.preview.Set(true) // 先设预览：panelMetrics 按预览开关计算面板总宽与扩展偏移
				}
				st.setAlignRight(core.Bounds{
					Origin: core.Point{X: core.Points(c.iconX), Y: 2},
					Size:   core.Size{Width: 24, Height: 24},
				})
				return st.buildList(cx, core.NewMemoFunc(cx, func() []history.Item { return nil }, nil))
			}, nsgotest.Environment(core.Environment{
				OS:       core.OSMacOS,
				Idiom:    core.IdiomDesktop,
				Displays: c.displays,
			}))

			if got := st.alignRight.Get(); got != c.want {
				t.Fatalf("图标 X=%d 预览=%v 应 alignRight=%v，got %v", c.iconX, c.preview, c.want, got)
			}
		})
	}
}

// TestHoverSameRowSkipsCursorUpdate 验证：悬停当前高亮行不得重复 SetCursor——SetCursor 同值也 bump version，静止悬停反复触发会全列表重渲染闪动；probe 计数重渲染次数。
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

	app.Post(func() { st.selector.SetCursor(st.firstItemID()) })
	app.Settle()
	base := probeCount

	app.Hover("id:row-0")
	app.Settle()

	if probeCount != base {
		t.Fatalf("同值悬停不应触发重渲染：基线 %d 次，悬停后 %d 次（问题1：SetCursor 同值 bump version 导致全列表重渲染闪动）", base, probeCount)
	}
}

// TestLeftAlignedAnchorPreviewExtend 验证：预览展开时主界面不动、预览列向左扩展（面板左缘 = icon.X - 预览列宽，主列左缘仍与图标左缘重合）。
func TestLeftAlignedAnchorPreviewExtend(t *testing.T) {
	icon := core.Bounds{
		Origin: core.Point{X: 1800, Y: 10},
		Size:   core.Size{Width: 24, Height: 24},
	}
	const mainW, previewW = 350.0, 300.0
	a, place := alignedAnchor(icon, mainW+previewW, previewW, false, nil)
	if place != core.PlaceBottom {
		t.Fatalf("无显示器信息应默认 PlaceBottom，got %v", place)
	}

	panelX := a.Origin.X + (a.Size.Width-mainW-previewW)/2
	if panelX != icon.Origin.X-previewW {
		t.Fatalf("预览展开时面板左缘应在 %v（图标左缘 - 预览列宽），got %v", icon.Origin.X-previewW, panelX)
	}
	if panelX+previewW != icon.Origin.X {
		t.Fatalf("预览展开时主列左缘应保持 %v，got %v", icon.Origin.X, panelX+previewW)
	}
	if a.Origin.Y != 10 || a.Size.Height != 0 {
		t.Fatalf("锚点 Y 应为 icon.Y Height=0，got Y=%v H=%v", a.Origin.Y, a.Size.Height)
	}
}

// TestPreviewColumnWidth 验证：预览列宽 280。
func TestPreviewColumnWidth(t *testing.T) {
	if previewWidthPt != 280 {
		t.Fatalf("预览面板宽度应为 280，got %v", previewWidthPt)
	}
}

// TestHoverAcrossRowsKeepsRowNodes 验证：鼠标跨行移动时未选中行的文字节点不得重建（NodeID 不变）——行内容 Dynamic 读光标会导致全列表行重建闪动，修复后选中色由 base.List 原生 Selected 子样式提供。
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

// TestMainColumnFixedWidth 验证：主列宽度任何时候不变——预览关恒 350，预览开预览列向左扩展、主列仍 350。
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

// TestPreviewPanelStructure 验证：预览面板不显示标题（标题与列表行同文本，按节点计数区分）、直接显示内容、无编辑按钮、有复制/删除按钮。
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

// TestPreviewTextSelectable 验证：预览面板文本设置 SelectableOn，支持用户选择复制。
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

	textNode := app.Find("text:可复制的全文内容")
	if textNode == nil {
		t.Fatal("预览面板应显示文本内容")
	}
	if textNode.Props.Selectable != core.SelectableOn {
		t.Fatalf("预览面板文本应可选择（SelectableOn），got %v", textNode.Props.Selectable)
	}
}

// TestPanelHeightChangeDoesNotRefireShow 验证：拖动把手的 panelH.Set 不应触发 onPanelShown——panelH 只在 StyleFunc（renderEffect）中读取，不触发 buildContent 重建，否则 showAligned 反复重摆面板导致闪烁。
func TestPanelHeightChangeDoesNotRefireShow(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "甲")})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Post(func() { st.shownFired = true })
	app.Settle()

	app.Post(func() { st.panelH.Set(600) })
	app.Settle()

	if !st.shownFired {
		t.Fatal("panelH 变化不应重置 shownFired（否则 onPanelShown 反复触发导致面板闪烁）")
	}
}

// TestPreviewToggleNotClosedByWatchShown 验证：面板显示期间点击预览按钮预览必须保持展开（外层 Dynamic 不读 preview 信号，preview.Set 不会引发树重建而误触发 watchShown → onPanelShown 收起预览）。
func TestPreviewToggleNotClosedByWatchShown(t *testing.T) {
	isolateUserConfigDir(t)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目甲")})
		st.s.ShowFooter = false
		st.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 20)
		t.Cleanup(func() { st.store.Close() }) // Windows 上须关闭 db 句柄释放文件锁
		// 真实面板窗口：watchShown 只读 Visible()，窗口类型无关
		st.panel = cx.OpenWindow(core.WindowOptions{Title: "popup"}, func(c *core.Scope) core.Node {
			return st.buildContent(c)
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()

	app.Post(func() { st.togglePreview() })
	app.Settle()
	app.Advance(time.Millisecond)
	app.Settle()

	if !st.preview.Get() {
		t.Fatal("点击预览按钮后预览应展开（第三十四轮根治：preview.Set 不再触发外层 Dynamic 重建，watchShown 不可能误触发 onPanelShown 关闭预览）")
	}

	app.Post(func() { st.togglePreview() })
	app.Settle()
	app.Advance(time.Millisecond)
	app.Settle()

	if st.preview.Get() {
		t.Fatal("再次点击预览按钮应收起")
	}
}

// TestResetForShow 验证：面板每次显示时展开状态重置为初始态——搜索词清空、预览收起、编辑器关闭。
func TestResetForShow(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目甲")})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)

	app.Post(func() {
		st.preview.Set(true)
		st.search.Set("甲")
	})
	app.Settle()
	if !st.preview.Get() || st.search.Get() != "甲" {
		t.Fatal("前置：预览应展开、搜索词应为甲")
	}

	app.Post(func() { st.resetForShow() })
	app.Settle()

	if st.preview.Get() {
		t.Fatal("重开后预览应收起（问题1：展开状态未重置）")
	}
	if st.search.Get() != "" {
		t.Fatalf("重开后搜索词应清空，got %q", st.search.Get())
	}
}

// TestResetForShowClearsSelection 验证：多选后操作并关闭主界面，再次打开不应残留之前的多选选中（重开复位须清空选择集合）。
func TestResetForShowClearsSelection(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "甲"), testItem(2, "乙")})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)

	app.Post(func() {
		st.selector.Toggle(int64(1))
		st.selector.Toggle(int64(2))
	})
	app.Settle()
	if st.selector.Len() != 2 {
		t.Fatalf("前置：应多选 2 条，got %d", st.selector.Len())
	}

	app.Post(func() { st.resetForShow() })
	app.Settle()

	if st.selector.Len() != 0 {
		t.Fatalf("重开后不应残留多选选中，got Len=%d", st.selector.Len())
	}
	if st.selector.Has(int64(1)) || st.selector.Has(int64(2)) {
		t.Fatal("重开后条目不应处于选中态")
	}
	if st.selector.Anchor() != nil {
		t.Fatalf("重开后连选锚点应重置，got %v", st.selector.Anchor())
	}
}

// TestReopenShiftRangeUsesFreshAnchor 验证：多选→关闭→重开（光标置顶）后 ⇧ 连选起点是本次光标而非上次残留锚点（选择态跨会话彻底重置）。
func TestReopenShiftRangeUsesFreshAnchor(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "甲"), testItem(2, "乙"), testItem(3, "丙"), testItem(4, "丁")})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)

	app.Post(func() {
		st.selector.Toggle(int64(3))
		st.selector.Toggle(int64(4))
	})
	app.Settle()
	app.Post(func() {
		st.resetForShow()
		st.selector.SetCursor(st.firstItemID())
	})
	app.Settle()

	app.Post(func() { st.extendSelection(st.items.Get(), 1) })
	app.Settle()

	if st.selector.Has(int64(4)) {
		t.Fatalf("⇧ 连选不应从上次残留锚点扩展，selection=%v", st.selector.Keys())
	}
	if st.selector.Len() != 2 {
		t.Fatalf("⇧ 连选应选中首行到第 2 行共 2 条，got %v", st.selector.Keys())
	}
}

// TestPanelHiddenResetsPreview 验证：关闭主界面时预览面板必须自动收起（否则展开态跨关闭保留，再次打开先按展开态渲染再被 resetForShow 收起，出现闪关）。
func TestPanelHiddenResetsPreview(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "甲")})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Post(func() { st.preview.Set(true) })
	app.Settle()
	if !st.preview.Get() {
		t.Fatal("前置：预览应展开")
	}

	app.Post(func() { st.onPanelHidden() })
	app.Settle()

	if st.preview.Get() {
		t.Fatal("关闭主界面时预览面板应自动收起（否则再次打开会闪关）")
	}
}

// TestPanelHiddenClearsSelection 验证：多选后不做任何操作直接关闭面板，选择集合与锚点在关闭瞬间即复位（不依赖重开时补救）。
func TestPanelHiddenClearsSelection(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "甲"), testItem(2, "乙"), testItem(3, "丙")})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)

	app.Post(func() {
		st.selector.Toggle(int64(1))
		st.selector.Toggle(int64(3))
	})
	app.Settle()
	if st.selector.Len() != 2 {
		t.Fatalf("前置：应多选 2 条，got %d", st.selector.Len())
	}

	// 关闭面板（测试环境 panel 为 nil，等价「已不可见」）：隐藏钩子应即刻重置选择状态
	app.Post(func() { st.onPanelHidden() })
	app.Settle()

	if st.selector.Len() != 0 || st.selector.Anchor() != nil || st.selector.Cursor() != nil {
		t.Fatalf("关闭时即应复位选中状态，got Len=%d anchor=%v cursor=%v", st.selector.Len(), st.selector.Anchor(), st.selector.Cursor())
	}
}

// TestDigitShortcutsFireWhileSearchFocused 验证：搜索框聚焦时按 ⌘1 应选中第 1 条；平台级派发（ItemKeymap）nsgotest 不模拟，真机验收把关。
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

	// 显式聚焦搜索框（真实面板中 AutoFocus 始终聚焦；nsgotest 不模拟平台的编辑键让位机制，本测试守卫 ⌘1 绑定与选中接线的正确性）
	app.Focus("id:popup-search")
	app.Settle()

	app.Key("mod+1")
	app.Settle()

	want := st.items.Get()[0].ID
	if st.selector.Cursor() != want {
		t.Fatalf("搜索框聚焦时按 ⌘1 应选中第 1 条（cursor=%v want=%v）", st.selector.Cursor(), want)
	}
}

// TestPanelShownSkipsWhenHidden 验证：面板已关闭时调度到的 onPanelShown 不应再执行 showAligned（否则会把刚关闭的面板重新弹出）。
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

	app.Post(func() {
		st.panel.Hide()
		st.preview.Set(true)
		st.onPanelShown(nil) // nil 作用域：面板隐藏路径不会走到滚顶/AfterFunc 分支
	})
	app.Settle()

	if !st.preview.Get() {
		t.Fatal("面板已隐藏时 onPanelShown 不应重置状态（否则会把刚展开的预览关掉）")
	}
}

// TestMultiFileRowShowsAllPaths 验证：多文件条目在列表行合并为一行、以「，」连接 file:/// 全路径，超长时中间省略且行宽不超过面板宽。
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

// TestClickFileItemCopiesFiles 验证：点击文件条目复制全部文件本身（已删除的源文件跳过），点击文本条目复制文本；条目类型按 history.Item.Kind 判定。
func TestClickFileItemCopiesFiles(t *testing.T) {
	var st *PopupState
	var cx *core.Scope
	// 真实临时文件（文件不存在则跳过，故需真实存在）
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

	app.Post(func() {
		st.selector.SetCursor(fileItem.ID)
		st.performAction(cx, &fileItem, actionCopy)
	})
	app.Settle()

	if len(app.ClipboardFiles) != 3 {
		t.Fatalf("点击文件条目应复制全部 3 个文件，got %v（问题3：文件条目点击无动作）", app.ClipboardFiles)
	}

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

// TestPanelHeightChangeKeepsRowNodes 验证：拖动把手的 panelH.Set 只做样式级更新（MaxHeight 经 StyleFunc 在 renderEffect 中读取），不得重建列表行节点——若在 buildContent Dynamic 内直接读会整树重建导致拖动卡顿。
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

// TestPreviewImageMaxHAdaptsToPanelHeight 验证：预览图片高度上限自适应 panelNowH——未实测回退固定 400，实测后 = 面板高 − 预览列固定占高，极矮面板保底 60。
func TestPreviewImageMaxHAdaptsToPanelHeight(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		st = newTestPopupState(c, []history.Item{
			{ID: 1, Kind: history.KindImage, Preview: "截图.png", ImageW: 600, ImageH: 800},
		})
		st.image.cache.put(st.image.cache.generation(), 1, pngFixture(t)) // 预热缓存（测试环境无 store，避免 imageData 懒加载取图）
		return st.buildList(c, core.NewMemoFunc(c, func() []history.Item { return st.items.Get() }, nil))
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	_ = app

	if got := st.previewImageMaxH(); got != 400 {
		t.Fatalf("panelNowH 未实测时图片高度上限应为 400，got %v", got)
	}
	if st.previewColStyle().MaxHeight != (core.Length{}) {
		t.Fatalf("panelNowH 未实测时预览列不应设 MaxHeight")
	}

	// 实测后：上限 = 面板高 − 预览列固定占高；预览列 MaxHeight = 面板当前内容高（FitContent 测量高不被预览撑高的钳制点）
	app.Post(func() { st.panelNowH.Set(500) })
	app.Settle()
	if got := st.previewImageMaxH(); got != 500-previewChromeH {
		t.Fatalf("panelNowH=500 时图片高度上限应为 %v，got %v", 500-previewChromeH, got)
	}
	if got := st.previewColStyle().MaxHeight; got != core.Pt(core.Points(500)) {
		t.Fatalf("panelNowH=500 时预览列 MaxHeight 应为 500，got %v", got)
	}

	app.Post(func() { st.panelNowH.Set(150) })
	app.Settle()
	if got := st.previewImageMaxH(); got != 60 {
		t.Fatalf("panelNowH=150 时图片高度上限应保底 60，got %v", got)
	}
}

// TestPanelNowHChangeKeepsPreviewNodes 验证：panelNowH 变化只做样式级更新、不重建预览列与列表行（重建则面板高度每次变化都闪动一次）。
func TestPanelNowHChangeKeepsPreviewNodes(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		st = newTestPopupState(c, []history.Item{
			{ID: 1, Kind: history.KindImage, Preview: "截图.png", ImageW: 600, ImageH: 800},
			testItem(2, "第二条乙"),
		})
		st.image.cache.put(st.image.cache.generation(), 1, pngFixture(t)) // 预热缓存（测试环境无 store，避免 imageData 懒加载取图）
		st.s.ShowFooter = false
		return st.buildContent(c)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}), nsgotest.Size(1000, 900))

	app.Post(func() {
		st.panelNowH.Set(500)
		st.preview.Set(true)
	})
	app.Settle()

	beforeBtn := app.Find("id:previewCopy")
	beforeRow := app.Find("text:第二条乙")
	if beforeBtn == nil {
		t.Fatal("预览展开后应有复制按钮")
	}
	if beforeRow == nil {
		t.Fatal("预览展开后列表行应仍存在")
	}

	app.Post(func() { st.panelNowH.Set(700) })
	app.Settle()

	afterBtn := app.Find("id:previewCopy")
	afterRow := app.Find("text:第二条乙")
	if afterBtn == nil || beforeBtn.ID != afterBtn.ID {
		t.Fatal("panelNowH 变化重建了预览列节点（应 previewColStyle/图片 StyleFunc restyle 不重建）")
	}
	if afterRow == nil || beforeRow.ID != afterRow.ID {
		t.Fatal("panelNowH 变化重建了列表行节点（panelNowH 只允许被 StyleFunc 跟踪读取）")
	}
}

// TestRowMarginsTightened 验证：列表边距三层收紧——列表容器内边距 (4,4)、行 cell (0,2)、行内容 (0,4)。
func TestRowMarginsTightened(t *testing.T) {
	var st *PopupState
	var list base.List
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		st = newTestPopupState(c, []history.Item{testItem(1, "甲")})
		// r92：buildList 返回包裹容器（叠上下渐变阴影条），List 本体在 Children[0]
		wrap := st.buildList(c, core.NewMemoFunc(c, func() []history.Item { return st.items.Get() }, nil)).(core.View)
		list = wrap.Children[0].(base.List)
		return wrap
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

// TestRowHoverShowsAccentBackground 验证：蓝色选中背景样式（accentBg）应用在 hover 状态——样式级状态切换与 Selected 同机制，不重建行。
func TestRowHoverShowsAccentBackground(t *testing.T) {
	var st *PopupState
	var list base.List
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		st = newTestPopupState(c, []history.Item{testItem(1, "甲")})
		// r92：buildList 返回包裹容器（叠上下渐变阴影条），List 本体在 Children[0]
		wrap := st.buildList(c, core.NewMemoFunc(c, func() []history.Item { return st.items.Get() }, nil)).(core.View)
		list = wrap.Children[0].(base.List)
		return wrap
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

// TestClickRowCopiesAndCloses 验证：单击列表行直接复制该条目内容并清空搜索词（base.List 桌面语义单击仅选中，行 View 的 OnPress 补上单击复制；测试环境 panel 为 nil 时跳过 Hide）。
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

// TestDragThrottleFiresOnInterval 验证拖动节流器纯逻辑：间隔内 fire 拦截（单轮 frame 变化触发同步等待+全画布重绘成本超帧预算，拖动掉帧），到达间隔放行并记录时间。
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

// TestDragPanThrottlesUpdatesButEndsExactly 验证：把手 OnPan 用 PagePosition.Y 起点快照增量驱动高度（PlaceBottom 顶边固定、参照稳定）；GestureChanged 节流间隔内不 Set、间隔到达放行，GestureEnded 无条件 Set 最终值并存盘。
func TestDragPanThrottlesUpdatesButEndsExactly(t *testing.T) {
	// GestureEnded 会 settings.Save，HOME 指向临时目录避免碰真实配置
	isolateUserConfigDir(t)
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

	// 会话首个 Changed：立即生效（Began 重置节流，dragStartPage 记录起点）
	pan(core.PanEvent{Phase: core.GestureBegan, PagePosition: core.Point{Y: 0}})
	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: 60}})
	app.Settle()
	if got := st.panelH.Get(); got != 300 {
		t.Fatalf("首个 Changed 应立即 Set：起始 240+60=300，got %v", got)
	}

	// 间隔内的第二个 Changed：节流拦截，panelH 保持 300（显式拨 last 为当前时刻：Settle 真实耗时可能超过间隔，拨回保证本次断言只考察「间隔内拦截」）
	st.drag.throttle.last = time.Now()
	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: 120}})
	app.Settle()
	if got := st.panelH.Get(); got != 300 {
		t.Fatalf("节流间隔内的 Changed 不应 Set（保持 300），got %v", got)
	}

	// 拨动节流时间到间隔之外放行：dragStartPage 仍为 0（起点快照），deltaY = 180-0 = 180，h = 240+180 = 420
	st.drag.throttle.last = time.Now().Add(-2 * dragThrottleInterval)
	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: 180}})
	app.Settle()
	if got := st.panelH.Get(); got != 420 {
		t.Fatalf("间隔到达后的 Changed 应放行：300+(180-60)=420，got %v", got)
	}

	pan(core.PanEvent{Phase: core.GestureEnded, PagePosition: core.Point{Y: 240}})
	app.Settle()
	if got := st.panelH.Get(); got != 480 {
		t.Fatalf("GestureEnded 应无条件 Set 最终值：420+(240-180)=480，got %v", got)
	}
	if st.s.PopupHeight != 480 {
		t.Fatalf("GestureEnded 应存盘 PopupHeight，got %v", st.s.PopupHeight)
	}
}

// pngFixture 生成一张最小 PNG，用于图片条目复制测试。
func pngFixture(t *testing.T) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestClickImageRowCopiesImageData 验证：点击图片条目（单击复制）应把图片数据写入剪贴板。
func TestClickImageRowCopiesImageData(t *testing.T) {
	isolateUserConfigDir(t)
	data := pngFixture(t)
	var st *PopupState
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		st = newTestPopupState(c, []history.Item{
			{ID: 7, Kind: history.KindImage, Preview: "截图.png", ImageW: 2, ImageH: 2},
		})
		st.image.cache.put(st.image.cache.generation(), 7, data) // 预热缓存（测试环境无 store）
		return st.buildList(c, core.NewMemoFunc(c, func() []history.Item { return st.items.Get() }, nil))
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Press("id:row-0")
	app.Settle()
	if len(app.ClipboardImage) == 0 {
		t.Fatalf("点击图片条目后剪贴板应为图片数据，got text=%q image=%d bytes", app.Clipboard, len(app.ClipboardImage))
	}
}

// TestDragPagePositionDeltaNoOscillation 验证：模拟真实拖动序列（窗口高度增加使 Translation 因坐标系原点下移而补偿、PagePosition 不变），PagePosition 起点快照增量驱动 panelH 不振荡，Translation 绝对值驱动会振荡。
func TestDragPagePositionDeltaNoOscillation(t *testing.T) {
	isolateUserConfigDir(t)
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

	pan(core.PanEvent{Phase: core.GestureBegan, PagePosition: core.Point{Y: 0}})
	app.Settle()

	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: 60}})
	app.Settle()
	if got := st.panelH.Get(); got != 300 {
		t.Fatalf("鼠标下移 60 后 panelH 应为 300，got %v", got)
	}

	// 窗口高度增加 60：Translation.Y 补偿为 0（坐标系原点下移抵消鼠标位移）、PagePosition.Y 不变；PagePosition 增量驱动 panelH 保持 300（不振荡）
	st.drag.throttle.last = time.Now().Add(-2 * dragThrottleInterval) // 确保放行
	pan(core.PanEvent{Phase: core.GestureChanged, Translation: core.Point{Y: 0}, PagePosition: core.Point{Y: 60}})
	app.Settle()
	if got := st.panelH.Get(); got != 300 {
		t.Fatalf("窗口高度增加后 PagePosition 不变，panelH 应保持 300（不振荡），got %v（振荡根因：Translation 窗口坐标系原点移动）", got)
	}

	st.drag.throttle.last = time.Now().Add(-2 * dragThrottleInterval)
	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: 120}})
	app.Settle()
	if got := st.panelH.Get(); got != 360 {
		t.Fatalf("鼠标再下移 60 后 panelH 应为 360，got %v", got)
	}
}

// TestResizeHandleFollowsExpandDirection 验证（r88）：把手按展开方向放到拉伸边（PlaceBottom 在尾、PlaceTop 在头），且 PlaceTop 跟手重摆时 dragY 扣除原点漂移增量后不振荡。
func TestResizeHandleFollowsExpandDirection(t *testing.T) {
	isolateUserConfigDir(t)
	var st *PopupState
	app := nsgotest.Start(t, func(c *core.Scope) core.Node {
		st = newTestPopupState(c, []history.Item{testItem(1, "甲")})
		st.expandTop = core.NewSignal(c, false) // 真实路径在 NewPopupState 创建、showAligned 更新
		return st.buildContent(c)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	handlePos := func() string {
		h := app.Find("id:resizeHandle")
		if h == nil {
			t.Fatal("未找到 resizeHandle")
		}
		main := app.Find("id:mainColumn")
		if main == nil {
			t.Fatal("未找到 mainColumn")
		}
		if len(main.Children) == 0 {
			t.Fatal("mainColumn 无子节点")
		}
		if main.Children[0].ID == h.ID {
			return "head"
		}
		if main.Children[len(main.Children)-1].ID == h.ID {
			return "tail"
		}
		return "middle"
	}

	if got := handlePos(); got != "tail" {
		t.Fatalf("PlaceBottom 把手应在 mainColumn 尾部，got %s", got)
	}

	// 方向翻转（真实路径 showAligned：托盘图标移动到下半屏）
	app.Post(func() { st.expandTop.Set(true) })
	app.Settle()
	if got := handlePos(); got != "head" {
		t.Fatalf("PlaceTop 把手应在 mainColumn 头部，got %s", got)
	}

	pan := st.buildResizeHandle().(core.View).OnPan
	if pan == nil {
		t.Fatal("把手应配置 OnPan 回调")
	}
	pan(core.PanEvent{Phase: core.GestureBegan, PagePosition: core.Point{Y: 0}})
	app.Settle()

	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: -60}})
	app.Settle()
	if got := st.panelH.Get(); got != 300 {
		t.Fatalf("PlaceTop 上拖 60 后 panelH 应为 300，got %v", got)
	}

	// 重摆后手指静止：窗口顶边上移 60 使 Page 原点漂移回读 0；dragY 扣除已应用增量后参照不变 → panelH 保持 300（不振荡）
	st.drag.throttle.last = time.Now().Add(-2 * dragThrottleInterval)
	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: 0}})
	app.Settle()
	if got := st.panelH.Get(); got != 300 {
		t.Fatalf("跟手重摆后手指静止 panelH 应保持 300（原点漂移已补偿，不振荡），got %v", got)
	}

	st.drag.throttle.last = time.Now().Add(-2 * dragThrottleInterval)
	pan(core.PanEvent{Phase: core.GestureChanged, PagePosition: core.Point{Y: -60}})
	app.Settle()
	if got := st.panelH.Get(); got != 360 {
		t.Fatalf("再上拖 60 后 panelH 应为 360，got %v", got)
	}

	// Ended：无条件落位并存盘（重摆后手指静止 Page 回读 0：原点累计漂移 120 抵消手指累计位移 → 仍 360）
	pan(core.PanEvent{Phase: core.GestureEnded, PagePosition: core.Point{Y: 0}})
	app.Settle()
	if got := st.panelH.Get(); got != 360 || st.s.PopupHeight != 360 {
		t.Fatalf("GestureEnded 应落位 360 并存盘，got h=%v saved=%v", got, st.s.PopupHeight)
	}
}

// TestPanelHChangeKeepsContentWidth 验证：连续改变 panelH 时内容根宽度必须恒定——若宽度波动，fitPanel 重算 panelOrigin 会左右跳，表现为拖动闪动。
func TestPanelHChangeKeepsContentWidth(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		// 条目量足够撑高（天然高 >600），卡片高度才会被 MaxHeight=panelH 夹住随动
		items := make([]history.Item, 0, 30)
		for i := range 30 {
			items = append(items, testItem(int64(i+1), "内容条目填充项，编号"))
		}
		st = newTestPopupState(cx, items)
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}), nsgotest.Size(1000, 900))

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

// TestSkipNextPollRace 验证：skipNextPoll 跨 goroutine（UI 写 / poller 经 ConsumeIgnoreNext 读并清除），必须无数据竞争（裸 bool 会让 poller 记录应用自己写入的内容）；-race 下零竞争。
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
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 5000; i++ {
			st.skipNextPoll.Store(time.Now().UnixMilli())
		}
		close(stop)
	}()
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

// TestClickImageFileItemCopiesImage 验证：点击图片文件条目应把图片内容（public.png 等）写进剪贴板——含 '/' 的类型名会被 nsgo 当 MIME 查 UTType 失败，导致整个写入在 clearContents 前报错。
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

// TestClickMixedItemCopiesTextAndFile 验证：点击「文本 + 文件」混合条目应把两者一起写进剪贴板——一个 item 同时携带 public.utf8-plain-text 与 public.file-url 表示。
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
				// Windows 上 FileURL 把反斜杠转为正斜杠，断言时统一格式比较
				wantPath := filepath.ToSlash(path)
				if !strings.Contains(string(rep.Data), wantPath) {
					t.Fatalf("文件表示应含路径 %q，got %q", wantPath, string(rep.Data))
				}
				hasFile = true
			}
		}
	}
	if !hasText || !hasFile {
		t.Fatalf("剪贴板应同时含文本表示与文件表示，got %+v", app.ClipboardItems)
	}
}

// TestSkipNextPollWindow 验证跳过标记按时间窗口判定：窗口内生效（poller 跳过本次记录）、消费后不重复生效、窗口外失效（滞留标记不吞掉后续外部复制）。
func TestSkipNextPollWindow(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, nil)
		st.ignoreNext = core.NewSignal(cx, false)
		filtered := core.NewMemoFunc(cx, func() []history.Item { return st.items.Get() }, nil)
		return st.buildList(cx, filtered)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	_ = app

	st.skipNextPoll.Store(time.Now().UnixMilli())
	if !st.ConsumeIgnoreNext() {
		t.Fatal("窗口内的跳过标记应生效")
	}
	if st.ConsumeIgnoreNext() {
		t.Fatal("标记消费后不应再次生效")
	}
	st.skipNextPoll.Store(time.Now().Add(-2 * skipNextPollWindow).UnixMilli())
	if st.ConsumeIgnoreNext() {
		t.Fatal("过期标记不应跳过记录")
	}
}

// clearTestApp 启动含页脚与内存历史库的测试面板，预置 count 条未置顶条目；suppress 控制 SuppressClearAlert。
func clearTestApp(t *testing.T, suppress bool, count int) (*nsgotest.App, *PopupState) {
	t.Helper()
	isolateUserConfigDir(t)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, nil)
		st.s.ShowFooter = true
		st.s.SuppressClearAlert = suppress
		st.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 20)
		t.Cleanup(func() { st.store.Close() }) // Windows 上须关闭 db 句柄释放文件锁
		for i := 0; i < count; i++ {
			st.store.Record(&history.Item{Kind: history.KindText, Text: "条目", Preview: "条目", Hash: "h" + strconv.Itoa(i)})
		}
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	return app, st
}

// TestClearFooterAlertConfirmClears 验证：点页脚「清除」先弹确认对话框、确认后清空未置顶条目——base.ShowAlertDialog 异步回调，confirmClear 不得同步等返回值（旧实现 confirmed 恒 false，点击无效）。
func TestClearFooterAlertConfirmClears(t *testing.T) {
	app, st := clearTestApp(t, false, 2)

	app.Press("text:清除")
	app.Settle()
	if len(app.Alerts()) != 1 {
		t.Fatalf("点击清除应弹出 1 个确认对话框，got %d", len(app.Alerts()))
	}

	app.Answer(1) // Actions[1] = 清除
	app.Settle()
	if left := len(st.store.ListMeta(10)); left != 0 {
		t.Fatalf("确认清除后未置顶条目应为 0，got %d", left)
	}
}

// TestClearFooterAlertCancelKeepsItems 验证：确认对话框点「取消」不清除任何条目。
func TestClearFooterAlertCancelKeepsItems(t *testing.T) {
	app, st := clearTestApp(t, false, 2)

	app.Press("text:清除")
	app.Settle()
	app.Answer(0) // Actions[0] = 取消
	app.Settle()
	if left := len(st.store.ListMeta(10)); left != 2 {
		t.Fatalf("取消后条目应保留 2 条，got %d", left)
	}
}

// TestClearFooterSuppressedSkipsAlert 验证：SuppressClearAlert 开启时不弹对话框直接清除。
func TestClearFooterSuppressedSkipsAlert(t *testing.T) {
	app, st := clearTestApp(t, true, 2)

	app.Press("text:清除")
	app.Settle()
	if len(app.Alerts()) != 0 {
		t.Fatalf("抑制确认时不应弹对话框，got %d 个", len(app.Alerts()))
	}
	if left := len(st.store.ListMeta(10)); left != 0 {
		t.Fatalf("抑制确认时应直接清空，got %d 条未清", left)
	}
}

// TestImageBumpDebounced r100 H2：100ms 窗口内多次图片就绪合并为一次 image.bump 递增，避免逐张触发全列表重建风暴。
func TestImageBumpDebounced(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, nil)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Post(func() {
		st.scheduleImageBump()
		st.scheduleImageBump()
		st.scheduleImageBump()
	})
	app.Settle()
	if st.image.pendingBump != 3 {
		t.Fatalf("累计 image.pendingBump = %d, want 3", st.image.pendingBump)
	}

	time.Sleep(200 * time.Millisecond)
	app.Settle()
	if got := st.image.bump.Get(); got != 1 {
		t.Fatalf("3 次就绪应合并为 1 次 bump: image.bump = %d, want 1", got)
	}
	if st.image.pendingBump != 0 {
		t.Fatalf("触发后 image.pendingBump = %d, want 0", st.image.pendingBump)
	}
}

// deleteKeysTestApp 启动带按键绑定与两条文本条目的测试面板（裸 ⌫ 与清空历史入口用例）。
func deleteKeysTestApp(t *testing.T) (*nsgotest.App, *PopupState) {
	t.Helper()
	isolateUserConfigDir(t)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, nil)
		st.s.ShowFooter = false
		st.s.MaxItems = 50 // refresh 按 MaxItems 拉列表，零值会导致 LIMIT 0 空列表
		st.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 20)
		t.Cleanup(func() { st.store.Close() }) // Windows 上须关闭 db 句柄释放文件锁
		st.store.Record(&history.Item{Kind: history.KindText, Text: "条目甲", Preview: "条目甲", Hash: "a", SourceApp: "com.example.editor"})
		st.store.Record(&history.Item{Kind: history.KindText, Text: "条目乙", Preview: "条目乙", Hash: "b", SourceApp: "com.example.editor"})
		st.bindKeys(cx)
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() { st.refresh() })
	app.Settle()
	return app, st
}

// TestDeleteSelectedDeletesHighlighted 验证裸 ⌫/⌥⌫ 绑定动作（r132 ②）删除高亮条目：不走 app.Key（headless 下聚焦 Input 先于 keymap 消费退格），绑定理据由 core KeyNotEditing 保证。
func TestDeleteSelectedDeletesHighlighted(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	app.Post(func() { st.deleteSelected() })
	app.Settle()

	if left := len(st.store.ListMeta(10)); left != 1 {
		t.Fatalf("删除动作应移除高亮条目，剩 %d 条", left)
	}
}

// TestBackspaceYieldsToFocusedInput 裸 ⌫ 仅非编辑态生效（r132 ②）：搜索框聚焦时退格由 Input 消费，不删条目。
func TestBackspaceYieldsToFocusedInput(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	app.Focus("id:popup-search")
	app.Key("backspace")
	app.Settle()

	if left := len(st.store.ListMeta(10)); left != 2 {
		t.Fatalf("搜索框聚焦时 ⌫ 不应删条目，剩 %d 条", left)
	}
}

// TestHeaderHasNoClearButton 搜索区不再提供清空历史入口，清除只走页脚「清除」。
func TestHeaderHasNoClearButton(t *testing.T) {
	app, _ := deleteKeysTestApp(t)

	if app.Exists("id:clearHistory") {
		t.Fatal("搜索区不应存在清空历史按钮")
	}
	if !app.Exists("id:popup-search") || !app.Exists("id:previewToggle") {
		t.Fatal("搜索框与预览开关不应被一并删除")
	}
}

// TestFooterHiddenWhenShowFooterOff 「显示底部菜单」关闭：页脚四项与版本标签整块隐藏，开启后恢复。
func TestFooterHiddenWhenShowFooterOff(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目甲")})
		st.s.ShowFooter = false
		st.panelH.Set(600) // 足够高度：避免页脚后两行被 MaxHeight 裁掉造成误判
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()

	for _, gone := range []string{"text:关于", "text:退出", "text:偏好设置...", "text:清除"} {
		if app.Exists(gone) {
			t.Fatalf("关闭底部菜单后不应显示 %s，实际 %s", gone, app.Texts())
		}
	}
	if !app.Exists("text:条目甲") {
		t.Fatal("隐藏页脚不应影响历史列表")
	}

	app.Post(func() {
		st.s.ShowFooter = true
		st.settingsSig.Set(st.settingsSig.Get() + 1)
	})
	app.Settle()
	for _, shown := range []string{"text:关于", "text:退出", "text:偏好设置...", "text:清除"} {
		if !app.Exists(shown) {
			t.Fatalf("开启底部菜单后应显示 %s，实际 %s", shown, app.Texts())
		}
	}
}

// TestIgnoredSourceAddRemove 忽略名单（r132 ①）：加入即命中去重、移除恢复，且持久化到磁盘。
func TestIgnoredSourceAddRemove(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	app.Post(func() { st.addIgnoredSourceApp("com.example.app") })
	app.Settle()
	if !st.IgnoredSource("com.example.app") {
		t.Fatal("加入后应命中忽略名单")
	}
	if loaded := settings.Load(); len(loaded.IgnoredSourceApps) != 1 || loaded.IgnoredSourceApps[0] != "com.example.app" {
		t.Fatalf("加入应持久化到磁盘，got %+v", loaded.IgnoredSourceApps)
	}

	app.Post(func() { st.addIgnoredSourceApp("com.example.app") })
	app.Settle()
	if loaded := settings.Load(); len(loaded.IgnoredSourceApps) != 1 {
		t.Fatalf("重复加入不应产生重复条目，got %+v", loaded.IgnoredSourceApps)
	}

	app.Post(func() { st.removeIgnoredSourceApp("com.example.app") })
	app.Settle()
	if st.IgnoredSource("com.example.app") {
		t.Fatal("移除后不应命中忽略名单")
	}
}

// TestSettingsBumpScope（P7-8.1）：UI 结构/内容字段变化才 bump settingsSig 整树重建；后端行为字段仅 bump prefsSig。
func TestSettingsBumpScope(t *testing.T) {
	app, st := deleteKeysTestApp(t)
	app.Post(func() { st.addIgnoredSourceApp("com.example.app") })
	app.Settle()
	if st.prefsSig.Get() != 2 {
		t.Fatalf("后端字段落盘应 bump prefsSig 重建设置页, got %d", st.prefsSig.Get())
	}
	if st.settingsSig.Get() != 1 {
		t.Fatalf("后端字段落盘不应触发主面板整树重建（settingsSig=%d）", st.settingsSig.Get())
	}
	// UI 结构字段（ShowFooter）：模拟生产 persistSettings 时序——盘上改值（内存 p.s 保持旧值）后 reloadSettings 比对出差异
	app.Post(func() {
		cur := settings.Load()
		cur.ShowFooter = !cur.ShowFooter
		if err := settings.Save(cur); err != nil {
			t.Errorf("写盘失败: %v", err)
		}
		st.reloadSettings()
	})
	app.Settle()
	if st.settingsSig.Get() != 2 {
		t.Fatalf("UI 结构字段变化应触发主面板整树重建（settingsSig=%d）", st.settingsSig.Get())
	}
	if st.prefsSig.Get() != 3 {
		t.Fatalf("reloadSettings 应同步 bump prefsSig, got %d", st.prefsSig.Get())
	}
}

// TestMarkCopiedLightUpdate（P5-6.2）：markCopied 轻量更新——last_copy 移段头、copy_count 内存重排、first_copy 位置不变、置顶段内升段头。
func TestMarkCopiedLightUpdate(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, nil)
		st.s.SortBy = "last_copy"
		st.s.MaxItems = 50
		// 隔离库：OpenStore 会打开用户真实历史库，内容断言须用 TempDir 隔离库
		st.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 20)
		t.Cleanup(func() { st.store.Close() }) // Windows 上须关闭 db 句柄释放文件锁
		st.store.Record(&history.Item{Kind: history.KindText, Text: "甲", Preview: "甲", Hash: "c1", CreatedAt: 1000, UpdatedAt: 1000})
		st.store.Record(&history.Item{Kind: history.KindText, Text: "乙", Preview: "乙", Hash: "c2", CreatedAt: 2000, UpdatedAt: 2000})
		st.store.Record(&history.Item{Kind: history.KindText, Text: "丙", Preview: "丙", Hash: "c3", CreatedAt: 3000, UpdatedAt: 3000})
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() { st.refresh() })
	app.Settle()

	app.Post(func() {
		second := st.items.Get()[1]
		st.markCopied(second.ID)
	})
	app.Settle()
	got := st.items.Get()
	if got[0].Text != "乙" || got[1].Text != "丙" || got[2].Text != "甲" {
		t.Fatalf("last_copy 应将复制条目移到头部: %s %s %s", got[0].Text, got[1].Text, got[2].Text)
	}
	if got[0].CopyCount != 2 {
		t.Fatalf("复制次数应加一: %d", got[0].CopyCount)
	}

	// copy_count：切换模式后连点甲两次（cc=3 > 乙的 2）→ 内存重排把甲提到段头；不用同值靠 UpdatedAt 兜底，Touch 取毫秒，同毫秒并列时顺序不确定
	app.Post(func() {
		st.s.SortBy = "copy_count"
		st.markCopied(got[2].ID)
		st.markCopied(got[2].ID)
	})
	app.Settle()
	got = st.items.Get()
	if got[0].Text != "甲" || got[1].Text != "乙" || got[2].Text != "丙" {
		t.Fatalf("copy_count 模式应内存重排: %s %s %s", got[0].Text, got[1].Text, got[2].Text)
	}

	app.Post(func() {
		st.s.SortBy = "first_copy"
		st.markCopied(got[1].ID)
	})
	app.Settle()
	got = st.items.Get()
	if got[0].Text != "丙" || got[1].Text != "乙" || got[2].Text != "甲" {
		t.Fatalf("first_copy 模式应按创建时间排序: %s %s %s", got[0].Text, got[1].Text, got[2].Text)
	}
	if got[1].CopyCount != 3 {
		t.Fatalf("first_copy 模式应更新复制次数: %d", got[1].CopyCount)
	}

	app.Post(func() {
		st.s.SortBy = "last_copy"
		_ = st.store.TogglePin(st.items.Get()[1].ID) // 置顶丙
		_ = st.store.TogglePin(st.items.Get()[0].ID) // 置顶乙
		st.refresh()
	})
	app.Settle()
	app.Post(func() { st.markCopied(st.items.Get()[1].ID) }) // 复制丙（置顶段第二位）
	app.Settle()
	got = st.items.Get()
	if got[0].Text != "丙" || got[1].Text != "乙" || got[2].Text != "甲" {
		t.Fatalf("置顶条目复制后应升到置顶段头部: %s %s %s", got[0].Text, got[1].Text, got[2].Text)
	}
}

// revealTestApp 构造带一条文件条目的面板（右键菜单「在 Finder 中显示」用例）。
func revealTestApp(t *testing.T) (*nsgotest.App, *PopupState) {
	t.Helper()
	isolateUserConfigDir(t)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, nil)
		st.s.ShowFooter = false
		st.s.MaxItems = 50
		st.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 20)
		t.Cleanup(func() { st.store.Close() }) // Windows 上须关闭 db 句柄释放文件锁
		st.store.Record(&history.Item{Kind: history.KindFile, Text: "/tmp/报告.txt", Files: []string{"/tmp/报告.txt"}, Preview: "报告.txt", Hash: "f1"})
		st.bindKeys(cx)
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Post(func() { st.refresh() })
	app.Settle()
	return app, st
}

// selectTwoPost 多选前两条（批量菜单用例：多选交互由 List 原生提供，此处直接构造选择态）。
func selectTwoPost(app *nsgotest.App, st *PopupState) {
	app.Post(func() {
		items := st.items.Get()
		st.selector.Toggle(items[0].ID)
		st.selector.Toggle(items[1].ID)
	})
	app.Settle()
}

// TestRowContextMenuDelete 右键行弹上下文菜单，「删除」移除该条目。
func TestRowContextMenuDelete(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	app.RightClick("id:row-0")
	app.Settle()
	if !app.Exists("id:ctxDelete") {
		t.Fatal("右键行应弹出上下文菜单（缺 id:ctxDelete）")
	}

	app.Press("id:ctxDelete")
	app.Settle()

	if left := len(st.store.ListMeta(10)); left != 1 {
		t.Fatalf("右键菜单「删除」应移除该条目，剩 %d 条", left)
	}
}

// TestRowContextMenuIgnoreSource 右键菜单「忽略来源应用」：把该条目来源加入名单并持久化。
func TestRowContextMenuIgnoreSource(t *testing.T) {
	app, _ := deleteKeysTestApp(t)

	app.RightClick("id:row-0")
	app.Settle()
	if !app.Exists("id:ctxIgnoreSource") {
		t.Fatal("带来源条目的右键菜单应含「忽略来源应用」")
	}

	app.Press("id:ctxIgnoreSource")
	app.Settle()

	if loaded := settings.Load(); len(loaded.IgnoredSourceApps) != 1 || loaded.IgnoredSourceApps[0] != "com.example.editor" {
		t.Fatalf("「忽略来源应用」应加入名单，got %+v", loaded.IgnoredSourceApps)
	}
}

// TestRowContextMenuRevealForFile 右键文件条目：「在 Finder 中显示」项存在（不点击，避免拉起进程）。
func TestRowContextMenuRevealForFile(t *testing.T) {
	app, _ := revealTestApp(t)

	app.RightClick("id:row-0")
	app.Settle()
	if !app.Exists("id:ctxReveal") {
		t.Fatal("文件条目右键菜单应含「在 Finder 中显示」")
	}
}

// TestRowContextMenuBatchDelete 多选批量（r132 ③）：选中两行后右键，菜单切批量项，「删除 N 条」删除全部选中。
func TestRowContextMenuBatchDelete(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	selectTwoPost(app, st)

	app.RightClick("id:row-0")
	app.Settle()
	if !app.Exists("id:ctxBatchDelete") {
		t.Fatal("多选后右键应切换批量菜单（缺 id:ctxBatchDelete）")
	}

	app.Press("id:ctxBatchDelete")
	app.Settle()
	// Windows CI 上 Settle 可能不够（refresh 的 Post 回调时序），补一次确保 store 缓存刷新
	app.Settle()

	if left := len(st.store.ListMeta(10)); left != 0 {
		t.Fatalf("批量删除应清空两条选中条目，剩 %d 条", left)
	}
}

// TestRowContextMenuBatchPin 多选批量置顶（r132 ③）：「置顶 N 条」一次置顶全部选中。
func TestRowContextMenuBatchPin(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	selectTwoPost(app, st)

	app.RightClick("id:row-0")
	app.Settle()
	app.Press("id:ctxBatchPin")
	app.Settle()
	app.Settle() // Windows CI 时序兜底

	for _, it := range st.store.ListMeta(10) {
		if !it.Pinned {
			t.Fatalf("批量置顶后条目 %s 应置顶", it.Preview)
		}
	}
}

// TestRowContextMenuBatchCopy 多选批量复制（r132 ③，决策：拼接且入库）：按列表顺序换行拼接为新文本条目入库。
func TestRowContextMenuBatchCopy(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	selectTwoPost(app, st)

	app.RightClick("id:row-0")
	app.Settle()
	app.Press("id:ctxBatchCopy")
	app.Settle()
	app.Settle() // Windows CI 时序兜底

	items := st.store.ListMeta(10)
	if len(items) != 3 {
		t.Fatalf("批量复制应拼接入库新条目（2 原条目 + 1 新条目），got %d", len(items))
	}
	if !strings.Contains(items[0].Text, "条目甲") || !strings.Contains(items[0].Text, "条目乙") {
		t.Fatalf("拼接条目应含两条内容，got %q", items[0].Text)
	}
}

// TestRowContextMenuBatchCopySkipsNonText 批量复制混合选区（r132 决策 b 补充）：文件条目跳过不拼接，底部提示跳过数量。
func TestRowContextMenuBatchCopySkipsNonText(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	app.Post(func() {
		// 文件条目带 Text（文件名）：验证跳过按 Kind 判断而非 Text 是否为空
		st.store.Record(&history.Item{Kind: history.KindFile, FilePath: "/tmp/设计稿.png", Text: "设计稿.png", Hash: "f"})
		st.refresh()
	})
	app.Settle()
	// 分两步：先刷新列表，再选择（确保 items.Get() 含新条目）
	app.Post(func() {
		sel := st.items.Get()
		st.selector.Toggle(sel[0].ID)
		st.selector.Toggle(sel[1].ID)
		st.selector.Toggle(sel[2].ID)
	})
	app.Settle()

	app.RightClick("id:row-0")
	app.Settle()
	app.Press("id:ctxBatchCopy")
	app.Settle()
	app.Settle() // Windows CI 时序兜底

	items := st.store.ListMeta(10)
	if len(items) != 4 {
		t.Fatalf("批量复制应拼接入库 1 条新条目（3 原条目 + 1 新条目），got %d", len(items))
	}
	if !strings.Contains(items[0].Text, "条目甲") || !strings.Contains(items[0].Text, "条目乙") || strings.Contains(items[0].Text, "设计稿") {
		t.Fatalf("拼接条目只应含两条文本，文件名不拼入，got %q", items[0].Text)
	}
	if got := st.hint.Get(); !strings.Contains(got, "跳过 1 条非文本") {
		t.Fatalf("混合选区应提示跳过非文本条目，got %q", got)
	}
}

// TestRowContextMenuQueueAdd 序列入队入口（r132 决策 a）：PasteQueue 开启时右键菜单提供「加入序列队列」，替代原 ⇧+单击。
func TestRowContextMenuQueueAdd(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	app.Post(func() { st.s.PasteQueue = true })
	app.Settle()

	app.RightClick("id:row-0")
	app.Settle()
	if !app.Exists("id:ctxQueueAdd") {
		t.Fatal("PasteQueue 开启时右键菜单应含「加入序列队列」")
	}

	app.Press("id:ctxQueueAdd")
	app.Settle()
	if len(st.queue.items) != 1 {
		t.Fatalf("「加入序列队列」应入队 1 条，got %d", len(st.queue.items))
	}
}

// TestContextMenuKeepsRowHighlight 验证右键菜单打开期间行保持蓝底高亮：OnOpenChange 驱动 menuRow，行 StyleFunc 据此叠回 accentBg/accentText，关闭后复位（Open 由 menuRow 派生）。
func TestContextMenuKeepsRowHighlight(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, nil)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	var fail string
	app.Post(func() {
		it := testItem(7, "高亮行")
		cm, ok := st.withContextMenu(st.cx, it, st.rowView(nil, nil, it.ID)).(nsgoui.ContextMenu)
		if !ok {
			fail = "withContextMenu 应返回 nsgoui.ContextMenu"
			return
		}
		if cm.OnOpenChange == nil {
			fail = "ContextMenu 应挂 OnOpenChange 跟踪菜单开合"
			return
		}
		if cm.Open == nil {
			fail = "ContextMenu 应传受控 Open（menuRow 为菜单开合唯一真值源）"
			return
		}
		row, ok := cm.Trigger.(core.View)
		if !ok || row.StyleFunc == nil {
			fail = "行应挂 StyleFunc 以在菜单打开时叠回高亮样式"
			return
		}
		if st.menuRow.Get() != -1 || row.StyleFunc().Background == accentBg || cm.Open() {
			fail = "菜单未打开时 menuRow 应为 -1、行不叠加高亮背景、Open 应为 false"
			return
		}

		cm.OnOpenChange(true, base.ReasonContextMenu)
		if st.menuRow.Get() != it.ID || !cm.Open() {
			fail = "菜单打开后 menuRow 应为条目 ID 且 Open 派生为 true"
			return
		}
		if s := row.StyleFunc(); s.Background != accentBg || s.Color != accentText {
			fail = "菜单打开期间行应保持 accentBg/accentText 高亮"
			return
		}

		itB := testItem(8, "另一行")
		cmB, okB := st.withContextMenu(st.cx, itB, st.rowView(nil, nil, itB.ID)).(nsgoui.ContextMenu)
		if !okB {
			fail = "第二个行菜单亦应为 nsgoui.ContextMenu"
			return
		}
		cmB.OnOpenChange(true, base.ReasonContextMenu)
		cm.OnOpenChange(false, base.ReasonContextMenu)
		if st.menuRow.Get() != itB.ID || cm.Open() || !cmB.Open() {
			fail = "A 关闭不应误清 B 的高亮（menuRow 仍属 B，B 的 Open 应为 true）"
			return
		}
		// 受控真值源：不经关闭回调直接复位信号（refresh/hideCleanup 的路径），两行 Open 均必须转 false
		st.menuRow.Set(-1)
		if cm.Open() || cmB.Open() || row.StyleFunc().Background == accentBg {
			fail = "menuRow 复位后 Open 与高亮应同时失效，不留存活的弹层"
			return
		}
		cmB.OnOpenChange(false, base.ReasonContextMenu)
		if st.menuRow.Get() != -1 || row.StyleFunc().Background == accentBg {
			fail = "菜单关闭后 menuRow 应复位 -1 且行不残留高亮背景"
		}
	})
	app.Settle()
	if fail != "" {
		t.Fatal(fail)
	}
}

// TestRightClickRowTracksMenuRow 端到端：真实右键弹出菜单后 menuRow 跟踪该行条目，选菜单项关闭后复位。
func TestRightClickRowTracksMenuRow(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	var firstID int64
	app.Post(func() { firstID = st.items.Get()[0].ID })
	app.Settle()

	app.RightClick("id:row-0")
	app.Settle()
	if st.menuRow.Get() != firstID {
		t.Fatalf("右键 row-0 后 menuRow 应为该条目 ID %d，got %d", firstID, st.menuRow.Get())
	}

	app.Press("id:ctxDelete")
	app.Settle()
	app.Settle() // Windows CI 时序兜底
	if st.menuRow.Get() != -1 {
		t.Fatalf("菜单关闭后 menuRow 应复位 -1，got %d", st.menuRow.Get())
	}
}

// TestRefreshClearsMenuRow 验证菜单受控于 menuRow 唯一真值源：菜单开着时列表刷新，复位须同时去高亮与卸载弹层（不留「有菜单无高亮」或「有高亮无菜单」）。
func TestRefreshClearsMenuRow(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	app.RightClick("id:row-0")
	app.Settle()
	if st.menuRow.Get() == -1 {
		t.Fatal("前置条件：右键后 menuRow 应为 row-0 条目 ID")
	}
	if !app.Exists("id:ctxDelete") {
		t.Fatal("前置条件：右键后菜单应已弹出")
	}

	app.Post(func() { st.refresh() })
	app.Settle()
	app.Settle() // Windows CI 时序兜底
	if st.menuRow.Get() != -1 {
		t.Fatalf("列表刷新后 menuRow 应复位 -1，got %d", st.menuRow.Get())
	}
	if app.Exists("id:ctxDelete") {
		t.Fatal("受控 Open 下刷新复位 menuRow 后菜单弹层应卸载，否则残留有菜单无高亮")
	}
}

// TestSearchChangeClearsMenuRow 验证搜索路径复位受控菜单：右键后改搜索词重建行（不触发 OnOpenChange），menuRow 不复位则重建行 Open()=true，未经右键自动弹菜单或跨过滤残留高亮。
func TestSearchChangeClearsMenuRow(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	app.RightClick("id:row-0")
	app.Settle()
	if st.menuRow.Get() == -1 {
		t.Fatal("前置条件：右键后 menuRow 应为 row-0 条目 ID")
	}

	app.Post(func() { st.search.Set("绝无匹配词") })
	app.Settle()
	if st.menuRow.Get() != -1 {
		t.Fatalf("搜索词变化重建列表后 menuRow 应复位 -1，got %d", st.menuRow.Get())
	}
	if app.Exists("id:ctxDelete") {
		t.Fatal("搜索词变化后菜单弹层应卸载，否则过滤结果里存留行会未经右键自动弹出")
	}
}

// TestMenuDoesNotReopenOnRowRebuild 验证行实例重建防护（settingsSig 变更，同滚动虚拟化回收）：残留 menuRow 既不得让新实例自动弹出，也不得因框架 request 早退使该行右键再也打不开菜单。
func TestMenuDoesNotReopenOnRowRebuild(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	app.RightClick("id:row-0")
	app.Settle()
	if !app.Exists("id:ctxDelete") {
		t.Fatal("前置条件：右键后菜单弹层应已打开")
	}

	// filtered 不变（Effect 不触发）但行实例重建：等价滚动回收 cell 重建路径
	app.Post(func() { st.settingsSig.Update(func(n int) int { return n + 1 }) })
	app.Settle()

	app.RightClick("id:row-0")
	app.Settle()
	if !app.Exists("id:ctxDelete") {
		t.Fatal("行重建后再次右键应能弹出菜单（残留 menuRow 使 request 早退则打不开）")
	}
}

// TestUpdateAfterCopyClearsMenuRow 验证复制轻量更新重排的回归保护：updateAfterCopy 内存重排等同重建行列表，menuRow 须先行复位，否则残留无菜单蓝底行且该行后再无法右键打开菜单。
func TestUpdateAfterCopyClearsMenuRow(t *testing.T) {
	app, st := deleteKeysTestApp(t)

	app.RightClick("id:row-0")
	app.Settle()
	if !app.Exists("id:ctxDelete") {
		t.Fatal("前置条件：右键后菜单弹层应已打开")
	}
	var id int64
	app.Post(func() { id = st.items.Get()[0].ID })
	app.Settle()

	app.Post(func() { st.updateAfterCopy(id) })
	app.Settle()
	if st.menuRow.Get() != -1 {
		t.Fatalf("updateAfterCopy 重排后 menuRow 应复位 -1，got %d", st.menuRow.Get())
	}
	if app.Exists("id:ctxDelete") {
		t.Fatal("updateAfterCopy 重排后菜单弹层应卸载")
	}
}

// TestHideCleanupKeepsMenuRowWhenPanelVisible 验证 hideCleanup 竞态守卫：钩子经 AfterFunc(0) 异步调度，「关闭→立刻重开→右键」后到时不得清掉新菜单（对齐预览复位的 !Visible 守卫），面板确已隐藏才复位。
func TestHideCleanupKeepsMenuRowWhenPanelVisible(t *testing.T) {
	isolateUserConfigDir(t)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目甲")})
		// 真实面板窗口：hideCleanup 守卫只读 Visible()
		st.panel = cx.OpenWindow(core.WindowOptions{Title: "popup"}, func(c *core.Scope) core.Node {
			return core.View{}
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()

	app.Post(func() {
		st.menuRow.Set(1)
		st.hideCleanup() // 面板此刻仍可见：异步 hideCleanup 后到不应清掉新菜单
	})
	app.Settle()
	if st.menuRow.Get() != 1 {
		t.Fatalf("面板可见时 hideCleanup 不应复位 menuRow，got %d", st.menuRow.Get())
	}

	app.Post(func() {
		st.panel.Hide()
		st.hideCleanup() // 面板已隐藏：应复位防跨会话残留
	})
	app.Settle()
	if st.menuRow.Get() != -1 {
		t.Fatalf("面板隐藏后 hideCleanup 应复位 menuRow，got %d", st.menuRow.Get())
	}
}

// TestPreviewImageBumpKeepsNodes 验证：image.bump 与图标信号到账时预览大图节点不重建（NodeID 不变）——构建期读取这些信号会让预览整列子树重建、图片视图销毁重挂，鼠标滑过图片行时预览大图闪动。
func TestPreviewImageBumpKeepsNodes(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{
			{ID: 1, Kind: history.KindImage, Preview: "截图.png", ImageW: 600, ImageH: 800},
			testItem(2, "第二条乙"),
		})
		st.image.cache.put(st.image.cache.generation(), 1, pngFixture(t)) // 预热缓存，走 imageData 命中路径
		st.s.ShowFooter = false
		st.preview.Set(true)
		st.selector.SetCursor(st.firstItemID())
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Resize(800, 600)
	app.Settle()

	before := app.Find("id:previewImage")
	if before == nil {
		t.Fatal("预览展开后应挂出大图节点（id:previewImage）")
	}

	// 图片懒加载/预载完成 bump：只允许 Image 节点就地换源，不允许重建子树
	app.Post(func() { st.image.bump.Set(st.image.bump.Get() + 1) })
	app.Settle()
	after := app.Find("id:previewImage")
	if after == nil || before.ID != after.ID {
		t.Fatal("image.bump 到账重建了预览大图节点（闪动根因：构建期经 imageData 跟踪读 bump）")
	}

	// 图标表就绪/单应用图标加载完成：同理由图标节点自身吸收，不得波及预览大图
	app.Post(func() {
		st.iconReady.Set(true)
		st.iconBump.Set(st.iconBump.Get() + 1)
	})
	app.Settle()
	after = app.Find("id:previewImage")
	if after == nil || before.ID != after.ID {
		t.Fatal("图标信号到账重建了预览大图节点（闪动根因：sourceIcon 构建期无条件跟踪读图标信号）")
	}
}

// TestIconBumpStormKeepsIconNode 验证：iconBump 每次到账但图标可用性结论未变时，占位图标节点不重挂（NodeID 不变）——图标节点若用 Dynamic 吸收信号，首启 warm 期每个 bump 会把全部可见图标节点反复销毁重挂，预览与列表闪动多次（用户主诉时机）。
func TestIconBumpStormKeepsIconNode(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{{ID: 1, Kind: history.KindText, Preview: "甲", Text: "甲", SourceApp: "com.test.definitely-missing"}})
		st.s.ShowAppIcons = true
		return st.buildList(cx, core.NewMemoFunc(cx, func() []history.Item { return st.items.Get() }, nil))
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()

	before := app.Find("id:sourceIcon")
	if before == nil {
		t.Fatal("测试环境图标表未就绪，应挂出占位图标（id:sourceIcon）")
	}

	for i := 0; i < 3; i++ {
		app.Post(func() { st.iconBump.Set(st.iconBump.Get() + 1) })
		app.Settle()
	}
	after := app.Find("id:sourceIcon")
	if after == nil {
		t.Fatal("bump 后占位图标应仍存在")
	}
	if before.ID != after.ID {
		t.Fatal("iconBump 到账重挂了结论未变的图标节点（图标 warm 风暴致多次闪动，应 Show 分支仅在翻转时重建）")
	}
}

// TestPanelReopenCollapsesPreview 验证：预览展开中关闭面板再重开，预览必须收起（watchShown→onPanelShown/onPanelHidden 复位链生效）。
func TestPanelReopenCollapsesPreview(t *testing.T) {
	isolateUserConfigDir(t)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "甲")})
		st.s.ShowFooter = false
		st.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "h.db"), 20)
		t.Cleanup(func() { st.store.Close() })
		st.panel = cx.OpenWindow(core.WindowOptions{Title: "popup"}, func(c *core.Scope) core.Node {
			return st.buildContent(c)
		})
		st.panelSig.Set(st.panel) // 与生产 NewPopupPanel 同序：建窗后回填引用唤醒 watchShown
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()
	app.Advance(time.Millisecond)
	app.Settle()

	app.Post(func() { st.togglePreview() })
	app.Settle()
	if !st.preview.Get() {
		t.Fatal("前置：预览应展开")
	}

	app.Post(func() { st.panel.Hide() })
	app.Settle()
	app.Advance(time.Millisecond)
	app.Settle()

	app.Post(func() { st.panel.Show() })
	app.Settle()
	app.Advance(time.Millisecond)
	app.Settle()

	if st.preview.Get() {
		t.Fatal("隐藏→重开后预览应收起（复位链失效即用户主诉「重开面板预览没收起」）")
	}
}

// TestPanelChurnWithSignalsNoPanic 复现用户「使用期间自动退出」：预览展开态下来回快速显隐面板叠加图片 bump/图标 bump/settingsSig 重建风暴，watchShown 复位链（含 AfterFunc(0) onPanelShown/onPanelHidden 与 FreeOSMemory）不得 panic 退出。
func TestPanelChurnWithSignalsNoPanic(t *testing.T) {
	isolateUserConfigDir(t)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{
			{ID: 1, Kind: history.KindImage, Preview: "图一", ImageW: 600, ImageH: 800, SourceApp: "com.test.definitely-missing"},
			testItem(2, "乙"),
		})
		st.image.cache.put(st.image.cache.generation(), 1, pngFixture(t))
		st.s.ShowFooter = false
		st.s.ShowAppIcons = true
		st.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "h.db"), 20)
		t.Cleanup(func() { st.store.Close() })
		st.panel = cx.OpenWindow(core.WindowOptions{Title: "popup"}, func(c *core.Scope) core.Node {
			return st.buildContent(c)
		})
		st.panelSig.Set(st.panel)
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()
	app.Advance(time.Millisecond)
	app.Settle()

	app.Post(func() { st.togglePreview() })
	app.Settle()

	for i := 0; i < 6; i++ {
		app.Post(func() {
			st.panel.Show()
			st.image.bump.Set(st.image.bump.Get() + 1)
			st.iconBump.Set(st.iconBump.Get() + 1)
			st.settingsSig.Set(st.settingsSig.Get() + 1)
		})
		app.Advance(time.Millisecond)
		app.Settle()
		app.Post(func() {
			st.panel.Hide()
			st.image.bump.Set(st.image.bump.Get() + 1)
			st.iconBump.Set(st.iconBump.Get() + 1)
		})
		app.Advance(time.Millisecond)
		app.Settle()
	}
	// 末尾再开一次并静置：复位链在风暴后仍能正常跑完（d=0 timer 需两轮 Advance+Settle 泵送到账）
	app.Post(func() { st.panel.Show() })
	app.Advance(2 * time.Millisecond)
	app.Settle()
	app.Advance(2 * time.Millisecond)
	app.Settle()
	if st.preview.Get() {
		t.Fatal("风暴后重开预览应收起")
	}
}

// TestPanelShapeSurvivesLateHandle 复现「应用初始时主界面外有直角面板包裹，重开恢复正常」：首开瞬间 nativeWindow 未回填/材质 layer 未建立时，补设环不得终止，须在句柄与 layer 就绪后把圆角真正补上。
func TestPanelShapeSurvivesLateHandle(t *testing.T) {
	var st *PopupState
	orig := panelShapeApply
	applied := 0
	panelShapeApply = func(h panelWindowHandle) bool {
		if h == 0 {
			return false
		}
		applied++
		return true
	}
	t.Cleanup(func() { panelShapeApply = orig })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "甲")})
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()

	st.nativeWindow = 0
	app.Post(func() { st.ensurePanelWindowShape(0) }) // 首开：句柄未就绪
	app.Advance(time.Millisecond)
	app.Settle()
	app.Post(func() { st.nativeWindow = panelWindowHandle(1) }) // 句柄稍后才回填
	app.Advance(6 * panelShapeRetryDelay)
	app.Settle()

	if applied == 0 {
		t.Fatalf("句柄迟到后补设环已终止，圆角永远不会被补上（直角包裹残留根因）")
	}
}

// TestPanelFitsShortContent 验证 FitContent 语义假设：内容（单行历史）远小于 panelH 时，面板根测量高应收敛到内容高而非撑满 panelH——若 harness 仍给出 panelH 全高，则「窗口比卡片大一圈、材质铺满直角」假设不成立，需转向实机层排查。
func TestPanelFitsShortContent(t *testing.T) {
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "仅一条")})
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()
	root := app.Find("id:mainColumn")
	if root == nil {
		t.Fatal("未找到面板主列")
	}
	t.Logf("mainColumn frame=%+v panelH=%v", root.Frame, st.panelH.Get())
	if h := float64(root.Frame.Size.Height); h > float64(st.panelH.Get()) || h == 0 {
		t.Fatalf("主列内容高应收敛于 (0, panelH]：实测 %v panelH %v", h, st.panelH.Get())
	}
}
