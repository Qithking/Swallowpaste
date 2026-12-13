package ui

// 第三十一轮（r31）回归测试：
//
// 1. 主面板透明度：衬底不透明度 0.55 → 0.35（用户要求「透明度再高一些」，
//    澄清为「更透，能看到壁纸」）。
// 2. 鼠标在复制列表项上左右移动：移动方向与菜单/主面板对齐方向一致时
//    （即推向预览将要出现的那一侧），自动展开预览面板。
//
// 第三十二轮（r32）优化：原判定用「累计位移 + 20pt 阈值」，鼠标随便在
// 列表上晃一下就会展开。改为：
//   - 净位移（以进入该行时的位置为锚点，来回移动互相抵消）
//   - 阈值提高到 60pt（主列宽 350pt 的 1/6，明确的推动意图）
//   - 垂直偏移超过 20pt 视为纵向浏览列表 → 重新锚定
//   - 换行（进入另一行）重新锚定

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
)

// colorAlpha 取颜色的 alpha 分量（core.Color 为 0xRRGGBBAA 打包值）。
func colorAlpha(c core.Color) float64 {
	return float64(uint32(c)&0xff) / 255
}

// TestPanelTintMoreTransparent 验证：主面板衬底不透明度约 0.88
// （上一轮「调整弹窗组件的样式和布局对齐」将 0.85 上调至 0.88）。
func TestPanelTintMoreTransparent(t *testing.T) {
	if a := colorAlpha(panelTintLight); a < 0.87 || a > 0.89 {
		t.Fatalf("亮色衬底透明度应约 0.88，got %.3f", a)
	}
	if a := colorAlpha(panelTintDark); a < 0.87 || a > 0.89 {
		t.Fatalf("暗色衬底透明度应约 0.88，got %.3f", a)
	}
}

// newMouseTestPopup 构造仅用于鼠标推动判定的测试状态。
func newMouseTestPopup(t *testing.T) (*PopupState, *nsgotest.App) {
	t.Helper()
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目甲")})
		st.s.ShowFooter = false
		return st.buildContent(cx)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	return st, app
}

// TestMousePushExpandsPreview 验证（r31 需求2 / r32 优化）：鼠标在列表项上
// 朝预览将要出现的一侧**推动足够距离**时，自动展开预览面板。
//
// 方向规则：alignRight=false（左对齐，预览列在主列左侧）→ 向左推动触发；
// alignRight=true（右对齐，预览列在主列右侧）→ 向右推动触发。
func TestMousePushExpandsPreview(t *testing.T) {
	st, app := newMouseTestPopup(t)
	item := testItem(1, "条目甲")

	// 左对齐（预览列在主列左侧）：向左推动 60pt 以上 → 自动展开
	app.Post(func() {
		st.alignRight.Set(false)
		move := st.trackRowMouseMove(item)
		move(core.MouseEvent{PagePosition: core.Point{X: 200, Y: 100}})
		move(core.MouseEvent{PagePosition: core.Point{X: 130, Y: 100}})
	})
	app.Settle()

	if !st.preview.Get() {
		t.Fatalf("左对齐时鼠标向左推动 %v 应自动展开预览面板", mouseMoveExpandDistance)
	}
}

// TestMouseSmallMoveDoesNotExpand 验证（r32 优化）：随手在列表项上移动
// 一点点（远小于 60pt 阈值）不应展开预览。
func TestMouseSmallMoveDoesNotExpand(t *testing.T) {
	st, app := newMouseTestPopup(t)
	item := testItem(1, "条目甲")

	app.Post(func() {
		st.alignRight.Set(false)
		move := st.trackRowMouseMove(item)
		move(core.MouseEvent{PagePosition: core.Point{X: 200, Y: 100}})
		move(core.MouseEvent{PagePosition: core.Point{X: 180, Y: 100}})
		move(core.MouseEvent{PagePosition: core.Point{X: 195, Y: 100}})
	})
	app.Settle()

	if st.preview.Get() {
		t.Fatal("小幅移动不应展开预览（r32 优化点：随手晃动即展开）")
	}
}

// TestMouseWrongDirectionDoesNotExpand 验证（r31 需求2）：推动方向与预览
// 将要出现的一侧相反时，不展开预览。
func TestMouseWrongDirectionDoesNotExpand(t *testing.T) {
	st, app := newMouseTestPopup(t)
	item := testItem(1, "条目甲")

	// 左对齐时向右推动：不触发
	app.Post(func() {
		st.alignRight.Set(false)
		move := st.trackRowMouseMove(item)
		move(core.MouseEvent{PagePosition: core.Point{X: 100, Y: 100}})
		move(core.MouseEvent{PagePosition: core.Point{X: 200, Y: 100}})
	})
	app.Settle()

	if st.preview.Get() {
		t.Fatal("推动方向与预览出现方向相反时不应展开预览")
	}
}

// TestMousePushRightAlignedExpandsPreview 验证（r31 需求2）：右对齐时
// （图标在屏幕左半区，预览列在主列右侧）向右推动才展开预览。
func TestMousePushRightAlignedExpandsPreview(t *testing.T) {
	st, app := newMouseTestPopup(t)
	item := testItem(1, "条目甲")

	app.Post(func() {
		st.alignRight.Set(true)
		move := st.trackRowMouseMove(item)
		move(core.MouseEvent{PagePosition: core.Point{X: 100, Y: 100}})
		move(core.MouseEvent{PagePosition: core.Point{X: 180, Y: 100}})
	})
	app.Settle()

	if !st.preview.Get() {
		t.Fatalf("右对齐时鼠标向右推动 %v 应自动展开预览面板", mouseMoveExpandDistance)
	}
}

// TestMouseBackAndForthDoesNotExpand 验证（r32 优化）：净位移判定——来回
// 推动总距离够但净位移不够，不应展开（累计位移会误触发）。
func TestMouseBackAndForthDoesNotExpand(t *testing.T) {
	st, app := newMouseTestPopup(t)
	item := testItem(1, "条目甲")

	// 左对齐：向左 40pt → 向右 40pt → 净位移回到 0
	app.Post(func() {
		st.alignRight.Set(false)
		move := st.trackRowMouseMove(item)
		move(core.MouseEvent{PagePosition: core.Point{X: 200, Y: 100}})
		move(core.MouseEvent{PagePosition: core.Point{X: 160, Y: 100}})
		move(core.MouseEvent{PagePosition: core.Point{X: 200, Y: 100}})
	})
	app.Settle()

	if st.preview.Get() {
		t.Fatal("来回移动净位移为零，不应展开预览（应按净位移而非累计位移判定）")
	}
}

// TestMouseVerticalBrowsingDoesNotExpand 验证（r32 优化）：纵向浏览列表
// （垂直偏移超过容差）视为浏览而非推动，重新锚定，不展开预览。
func TestMouseVerticalBrowsingDoesNotExpand(t *testing.T) {
	st, app := newMouseTestPopup(t)
	item := testItem(1, "条目甲")

	// 左对齐：横向 -30pt 但纵向 +40pt（超容差）→ 重新锚定，不触发
	app.Post(func() {
		st.alignRight.Set(false)
		move := st.trackRowMouseMove(item)
		move(core.MouseEvent{PagePosition: core.Point{X: 200, Y: 100}})
		move(core.MouseEvent{PagePosition: core.Point{X: 170, Y: 140}})
	})
	app.Settle()

	if st.preview.Get() {
		t.Fatalf("纵向偏移超过 %v 视为浏览列表，不应展开预览", mouseMoveVerticalTolerance)
	}
}

// TestMouseEnterResetsAnchor 验证（r32 优化）：进入新行时锚点重置——换行
// 浏览不会被当成一次连续推动。
func TestMouseEnterResetsAnchor(t *testing.T) {
	st, app := newMouseTestPopup(t)
	item := testItem(1, "条目甲")

	app.Post(func() {
		st.alignRight.Set(false)
		move := st.trackRowMouseMove(item)
		move(core.MouseEvent{PagePosition: core.Point{X: 200, Y: 100}})
		// 进入另一行（hoverFollow 重置锚点）
		st.hoverFollow(testItem(2, "条目乙"))(core.MouseEvent{PagePosition: core.Point{X: 190, Y: 130}})
		// 回到原行附近继续移动：净位移从新锚点算，不足阈值
		move(core.MouseEvent{PagePosition: core.Point{X: 150, Y: 130}})
	})
	app.Settle()

	if st.preview.Get() {
		t.Fatal("换行后应重新锚定，不应触发展开")
	}
}

// TestRowViewsHaveMouseMoveHandler 验证（r31 需求2）：文本行与图片行都挂上
// 鼠标移动回调——否则横向移动不会触发自动展开。
func TestRowViewsHaveMouseMoveHandler(t *testing.T) {
	// 图片行会异步取图片二进制：需要真实 store（HOME 指向临时目录隔离）
	t.Setenv("HOME", t.TempDir())
	var st *PopupState
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目甲")})
		st.s.ShowFooter = false
		st.store = history.OpenStore(20)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	textRow := st.buildRow(st.cx, testItem(1, "条目甲"), 0)
	if v, ok := textRow.(core.View); !ok || v.OnMouseMove == nil {
		t.Fatal("文本行应挂 OnMouseMove 回调")
	}
	fileRow := st.buildFileRow(testItem(2, "条目乙"), 1)
	if v, ok := fileRow.(core.View); !ok || v.OnMouseMove == nil {
		t.Fatal("文件行应挂 OnMouseMove 回调")
	}
	imgRow := st.buildImageRow(history.Item{ID: 3, Kind: history.KindImage, ImageW: 2, ImageH: 2}, 2)
	if v, ok := imgRow.(core.View); !ok || v.OnMouseMove == nil {
		t.Fatal("图片行应挂 OnMouseMove 回调")
	}
}

// ─── 需求第5条完善：预览展开后反方向推动关闭预览 ───

// TestMousePushOppositeDirectionClosesPreview 验证（需求第5条完善）：
// 预览已展开时，朝**反方向**（远离预览列）推动足够距离 → 关闭预览。
// 左对齐时预览在主列左侧，向右推动 → 关闭。
func TestMousePushOppositeDirectionClosesPreview(t *testing.T) {
	st, app := newMouseTestPopup(t)
	item := testItem(1, "条目甲")

	// 先手动展开预览
	app.Post(func() {
		st.preview.Set(true)
		move := st.trackRowMouseMove(item)
		// 左对齐（预览列在主列左侧）：向右推动（反方向）足够距离 → 关闭
		move(core.MouseEvent{PagePosition: core.Point{X: 200, Y: 100}})
		move(core.MouseEvent{PagePosition: core.Point{X: 270, Y: 100}})
	})
	app.Settle()

	if st.preview.Get() {
		t.Fatalf("预览已展开时朝反方向（向右）推动 %v 应关闭预览", mouseMoveExpandDistance)
	}
}

// TestMousePushOppositeDirectionClosesRightAligned 验证（需求第5条完善）：
// 右对齐时预览在主列右侧，向左推动（反方向）→ 关闭。
func TestMousePushOppositeDirectionClosesRightAligned(t *testing.T) {
	st, app := newMouseTestPopup(t)
	item := testItem(1, "条目甲")

	app.Post(func() {
		st.alignRight.Set(true)
		st.preview.Set(true)
		move := st.trackRowMouseMove(item)
		// 右对齐（预览列在主列右侧）：向左推动（反方向）足够距离 → 关闭
		move(core.MouseEvent{PagePosition: core.Point{X: 200, Y: 100}})
		move(core.MouseEvent{PagePosition: core.Point{X: 130, Y: 100}})
	})
	app.Settle()

	if st.preview.Get() {
		t.Fatalf("右对齐时预览已展开，朝反方向（向左）推动 %v 应关闭预览", mouseMoveExpandDistance)
	}
}

// TestMouseSmallMoveDoesNotClosePreview 验证（需求第5条完善）：
// 预览已展开时，小幅移动（远小于阈值）不应关闭。
func TestMouseSmallMoveDoesNotClosePreview(t *testing.T) {
	st, app := newMouseTestPopup(t)
	item := testItem(1, "条目甲")

	app.Post(func() {
		st.preview.Set(true)
		move := st.trackRowMouseMove(item)
		// 左对齐：向右小幅移动（20pt，远小于 60pt 阈值）
		move(core.MouseEvent{PagePosition: core.Point{X: 200, Y: 100}})
		move(core.MouseEvent{PagePosition: core.Point{X: 220, Y: 100}})
	})
	app.Settle()

	if !st.preview.Get() {
		t.Fatal("预览已展开时小幅移动不应关闭")
	}
}
