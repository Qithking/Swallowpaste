package ui

import (
	"bytes"
	"image"
	"image/png"
	"regexp"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
)

// TestCircularCropMakesRoundAlpha 验证像素裁圆：模拟真实 macOS 图标（中心图案+四周透明留白）裁圆后
// 四角透明、中心不透明，且圆周边界处（上边中点）已放大切进图案——仅内切裁剪不放大时该点落在留白会失败。
func TestCircularCropMakesRoundAlpha(t *testing.T) {
	const s = 40
	src := image.NewNRGBA(image.Rect(0, 0, s, s))
	for y := 2; y < s-2; y++ { // 中心图案区，四周 2px 透明留白
		for x := 2; x < s-2; x++ {
			i := y*src.Stride + x*4
			src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 0x20, 0x20, 0x20, 0xff
		}
	}
	var in bytes.Buffer
	if err := png.Encode(&in, src); err != nil {
		t.Fatalf("编码源图失败: %v", err)
	}
	img, _, err := image.Decode(bytes.NewReader(circularCrop(in.Bytes())))
	if err != nil {
		t.Fatalf("解码裁圆结果失败: %v", err)
	}
	ob := img.Bounds().Dx() // 输出固定 96px 超采样画布
	cx, cy := ob/2, ob/2
	if _, _, _, a := img.At(cx, cy).RGBA(); a == 0 {
		t.Errorf("中心应不透明, got alpha=%d", a>>8)
	}
	// 上边圆周中点：放大后应切进图案(不透明)，仅内切裁剪会落在四周透明留白而失败
	if _, _, _, a := img.At(cx, 1).RGBA(); a < 0x8000 {
		t.Errorf("上边圆周点应被放大切进图案(不透明), got alpha=%d", a>>8)
	}
	// 四角应被圆罩裁掉(透明)
	for _, c := range [][2]int{{1, 1}, {ob - 2, 1}, {1, ob - 2}, {ob - 2, ob - 2}} {
		if _, _, _, a := img.At(c[0], c[1]).RGBA(); a > 0x2000 {
			t.Errorf("角点 %v 应透明, got alpha=%d", c, a>>8)
		}
	}
}

var datePrefixRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} 12:30$`)

// TestRelativeTimeLabel 验证相对时间文案：今天/昨天/N天前/完整日期四分支与跨自然日边界。
func TestRelativeTimeLabel(t *testing.T) {
	noon := func(d time.Time) int64 {
		y, m, day := d.Date()
		return time.Date(y, m, day, 12, 30, 0, 0, time.Local).UnixMilli()
	}
	now := time.Now()
	cases := []struct {
		name string
		ms   int64
		want string
	}{
		{"今天", noon(now), "今天 12:30"},
		{"昨天", noon(now.AddDate(0, 0, -1)), "昨天 12:30"},
		{"3天前", noon(now.AddDate(0, 0, -3)), "3天前 12:30"},
		{"6天前", noon(now.AddDate(0, 0, -6)), "6天前 12:30"},
		{"未来时间按今天", noon(now.AddDate(0, 0, 1)), "今天 12:30"},
	}
	for _, c := range cases {
		if got := relativeTimeLabel(c.ms); got != c.want {
			t.Errorf("%s: relativeTimeLabel = %q, want %q", c.name, got, c.want)
		}
	}
	// 7 天及以上回退完整日期格式 YYYY-MM-DD HH:mm
	if got := relativeTimeLabel(noon(now.AddDate(0, 0, -7))); !datePrefixRe.MatchString(got) {
		t.Errorf("7天前应回退完整日期, got %q", got)
	}
}

// TestTimelineRowHoverHighlights 验证时间轴模式悬停列表行时行级包裹层出现 accentBg 高亮。
func TestTimelineRowHoverHighlights(t *testing.T) {
	var st *PopupState
	items := []history.Item{
		{ID: 1, Kind: history.KindText, Text: "甲", Preview: "甲"},
		{ID: 2, Kind: history.KindText, Text: "乙", Preview: "乙"},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, items)
		st.s.PanelLayout = "timeline"
		filtered := core.NewMemoFunc(cx, func() []history.Item { return items }, nil)
		return st.buildList(cx, filtered)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Hover("id:row-1") // 悬停内层行触发 hoverFollow 移光标，与真实交互一致
	app.Settle()

	if st.selector.Cursor() != int64(2) {
		t.Fatalf("悬停应把光标移到条目2，got %v", st.selector.Cursor())
	}
	if bg := app.Animated("id:timeline-wrap-1").Background; bg != accentBg {
		t.Fatalf("时间轴悬停行包裹层应为 accentBg 高亮，got %v", bg)
	}
}

// TestTimelinePinnedRowHighlight 验证时间轴模式置顶行有包裹层承接悬停与多选高亮。
func TestTimelinePinnedRowHighlight(t *testing.T) {
	var st *PopupState
	items := []history.Item{
		{ID: 1, Kind: history.KindText, Text: "置顶", Preview: "置顶", Pinned: true},
		{ID: 2, Kind: history.KindText, Text: "普通", Preview: "普通"},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, items)
		st.s.PanelLayout = "timeline"
		filtered := core.NewMemoFunc(cx, func() []history.Item { return items }, nil)
		return st.buildList(cx, filtered)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Hover("id:row-0")
	app.Settle()
	if bg := app.Animated("id:timeline-wrap-0").Background; bg != accentBg {
		t.Fatalf("时间轴置顶行悬停应出现 accentBg 高亮，got %v", bg)
	}
	st.selector.Toggle(int64(2)) // 多选命中应与列表模式 Selected 子样式一样出现蓝底
	app.Settle()
	if bg := app.Animated("id:timeline-wrap-1").Background; bg != accentBg {
		t.Fatalf("多选命中行包裹层应为 accentBg，got %v", bg)
	}
}

// TestTimelineNodeRespectsShowAppIcons 验证关闭「显示应用图标」后时间轴节点退化为 8pt 圆点占位。
func TestTimelineNodeRespectsShowAppIcons(t *testing.T) {
	var st *PopupState
	items := []history.Item{{ID: 1, Kind: history.KindText, Text: "甲", Preview: "甲", SourceApp: "com.test"}}
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, items)
		st.s.ShowAppIcons = false
		st.s.PanelLayout = "timeline"
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	v, ok := st.timelineNode(items[0], core.Points(10)).(core.View)
	if !ok || v.Style.Width != core.Pt(8) || len(v.Children) != 0 {
		t.Fatalf("关闭应用图标后节点应为无子节点的 8pt 圆点, got ok=%v style=%v", ok, v.Style)
	}
}

// TestTimelineHoverSurvivesRowRebuild 验证悬停态存常驻信号：条目变化触发行重建后高亮不丢。
func TestTimelineHoverSurvivesRowRebuild(t *testing.T) {
	var st *PopupState
	items := []history.Item{
		{ID: 1, Kind: history.KindText, Text: "甲", Preview: "甲"},
		{ID: 2, Kind: history.KindText, Text: "乙", Preview: "乙"},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, items)
		st.s.PanelLayout = "timeline"
		filtered := core.NewMemoFunc(cx, func() []history.Item { return st.items.Get() }, nil)
		return st.buildList(cx, filtered)
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))

	app.Hover("id:row-1")
	app.Settle()
	if bg := app.Animated("id:timeline-wrap-1").Background; bg != accentBg {
		t.Fatalf("悬停后包裹层应为 accentBg，got %v", bg)
	}
	app.Post(func() {
		st.items.Set([]history.Item{items[0], {ID: 2, Kind: history.KindText, Text: "乙改", Preview: "乙改"}})
	})
	app.Settle()
	if bg := app.Animated("id:timeline-wrap-1").Background; bg != accentBg {
		t.Fatalf("行重建后悬停高亮应保留，got %v", bg)
	}
}

// TestCircularCropFailureCached 验证解码失败回退原始字节且结果入缓存，杜绝渲染路径每帧重算。
func TestCircularCropFailureCached(t *testing.T) {
	bad := []byte("not-an-image-payload")
	if out := circularCrop(bad); !bytes.Equal(out, bad) {
		t.Fatalf("失败应回退原始字节")
	}
	if _, ok := cropCacheGet(bad); !ok {
		t.Fatalf("失败结果应入缓存避免每帧重算")
	}
}
