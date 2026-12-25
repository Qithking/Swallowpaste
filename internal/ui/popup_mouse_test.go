package ui

// 鼠标推动预览与面板透明度回归测试：鼠标在列表项上朝预览侧推动足够距离自动展开预览（净位移判定：以进入该行为锚点、阈值 60pt、纵向偏移超容差重新锚定、换行重新锚定），已展开时反方向推动关闭；面板「主界面透明度」默认值约 0.35。

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	nsgoui "github.com/nsgo-dev/nsgo/ui"

	"github.com/thking/swallowpaste/internal/history"
)

// colorAlpha 取颜色的 alpha 分量（core.Color 为 0xRRGGBBAA 打包值）。
func colorAlpha(c core.Color) float64 {
	return float64(uint32(c)&0xff) / 255
}

// TestPanelOpacityDefault 验证默认「主界面透明度」约 0.35（平台无关的设置值本身）。
func TestPanelOpacityDefault(t *testing.T) {
	st, _ := newMouseTestPopup(t)
	if a := st.panelOpacity(); a < 0.33 || a > 0.37 {
		t.Fatalf("默认透明度应约 0.35，got %.3f", a)
	}
}

// TestPanelOpacityOutOfRange 验证越界值（<0.30 或 >1.00）回退默认 0.35（UI 保存已钳制，此处兜底配置文件手改）。
func TestPanelOpacityOutOfRange(t *testing.T) {
	st, _ := newMouseTestPopup(t)
	for _, v := range []float64{0.1, 1.5} {
		st.s.PanelOpacity = v
		if a := st.panelOpacity(); a < 0.33 || a > 0.37 {
			t.Fatalf("越界 %.2f 应回退默认约 0.35，got %.3f", v, a)
		}
	}
}

// TestPanelTintFollowsOpacity 验证衬底 alpha 随「主界面透明度」设置单调不减、且不低于设置值。
// 衬底 alpha 叠加平台系数（macOS 1.0 / Windows 1.0 / Linux 2.2），且无透明能力时强制不透明，
// 故只断言区间与单调性，不写死具体值，保证三平台 CI 一致。
func TestPanelTintFollowsOpacity(t *testing.T) {
	st, _ := newMouseTestPopup(t)

	st.s.PanelOpacity = 0.35
	low := colorAlpha(st.panelTint())
	st.s.PanelOpacity = 0.7
	high := colorAlpha(st.panelTint())

	if high < low {
		t.Fatalf("透明度提高后衬底 alpha 不应下降: %.3f → %.3f", low, high)
	}
	for _, c := range []struct{ setting, alpha float64 }{{0.35, low}, {0.7, high}} {
		if c.alpha < c.setting-0.02 {
			t.Fatalf("设置 %.2f 时衬底 alpha 不应低于设置值，got %.3f", c.setting, c.alpha)
		}
		if c.alpha > 1 {
			t.Fatalf("衬底 alpha 不得超过 1，got %.3f", c.alpha)
		}
	}

	st.cx.SetAppearance(core.AppearanceDark)
	if a := colorAlpha(st.panelTint()); math.Abs(a-high) > 0.02 {
		t.Fatalf("暗色衬底 alpha 应与亮色一致，got %.3f want %.3f", a, high)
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

// TestMousePushExpandsPreview 验证：鼠标在列表项上朝预览将要出现的一侧推动足够距离时自动展开预览面板。方向规则：左对齐（预览列在主列左侧）向左推动触发，右对齐（预览列在主列右侧）向右推动触发。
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

// TestMouseSmallMoveDoesNotExpand 验证：随手在列表项上小幅移动（远小于 60pt 阈值）不应展开预览。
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

// TestMouseWrongDirectionDoesNotExpand 验证：推动方向与预览将要出现的一侧相反时，不展开预览。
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

// TestMousePushRightAlignedExpandsPreview 验证：右对齐时（图标在屏幕左半区，预览列在主列右侧）向右推动才展开预览。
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

// TestMouseBackAndForthDoesNotExpand 验证净位移判定：来回推动总距离够但净位移不够，不应展开（累计位移判定会误触发）。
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

// TestMouseVerticalBrowsingDoesNotExpand 验证：纵向浏览列表（垂直偏移超过容差）视为浏览而非推动，重新锚定，不展开预览。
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

// TestMouseEnterResetsAnchor 验证：进入新行时锚点重置——换行浏览不会被当成一次连续推动。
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

// TestRowViewsHaveMouseMoveHandler 验证：文本行、文件行与图片行都挂上鼠标移动回调，否则横向移动不会触发自动展开。
func TestRowViewsHaveMouseMoveHandler(t *testing.T) {
	// 图片行会异步取图片二进制：需要真实 store（HOME 指向临时目录隔离）
	isolateUserConfigDir(t)
	var st *PopupState
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{testItem(1, "条目甲")})
		st.s.ShowFooter = false
		st.store = history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 20)
		t.Cleanup(func() { st.store.Close() }) // Windows 上须关闭 db 句柄释放文件锁
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	textRow := st.buildRow(st.cx, testItem(1, "条目甲"), 0, nil, false)
	// r132 ①：buildRow 经 ContextMenu 包装，行 View 在 Trigger 内
	if m, ok := textRow.(nsgoui.ContextMenu); ok {
		textRow = m.Trigger
	}
	if v, ok := textRow.(core.View); !ok || v.OnMouseMove == nil {
		t.Fatal("文本行应挂 OnMouseMove 回调")
	}
	fileRow := st.buildFileRow(testItem(2, "条目乙"), 1, false)
	if v, ok := fileRow.(core.View); !ok || v.OnMouseMove == nil {
		t.Fatal("文件行应挂 OnMouseMove 回调")
	}
	imgRow := st.buildImageRow(history.Item{ID: 3, Kind: history.KindImage, ImageW: 2, ImageH: 2}, 2, false)
	if v, ok := imgRow.(core.View); !ok || v.OnMouseMove == nil {
		t.Fatal("图片行应挂 OnMouseMove 回调")
	}
}

// ─── 预览展开后反方向推动关闭预览 ───

// TestMousePushOppositeDirectionClosesPreview 验证：预览已展开时，朝反方向（远离预览列）推动足够距离 → 关闭；左对齐时预览在主列左侧，向右推动关闭。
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

// TestMousePushOppositeDirectionClosesRightAligned 验证：右对齐时预览在主列右侧，向左推动（反方向）关闭。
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

// TestMouseSmallMoveDoesNotClosePreview 验证：预览已展开时，小幅移动（远小于阈值）不应关闭。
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
