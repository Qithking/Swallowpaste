// Package ui 时间轴模式行渲染：左侧竖直轴线 + 来源图标节点（骑轴）+ 相对时间行 + 下方普通列表行；置顶条目脱离轴保持普通行。
package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	xdraw "golang.org/x/image/draw"

	"github.com/thking/swallowpaste/internal/appicon"
	"github.com/thking/swallowpaste/internal/history"
)

// 时间轴布局常量（pt，按原型 v3 对 350pt 面板校准）
const (
	timelineRailW    = 26.0 // 左栏总宽
	timelineAxisX    = 12.0 // 轴线左缘
	timelineAxisW    = 2.0  // 轴线宽
	timelineNodeSize = 18.0 // 节点直径（来源图标像素级裁圆后显示）
	timelineTimeH    = 20.0 // 时间行高
)

// circularCrop 裁真圆：CatmullRom 超采样至 96px 画布、取中心 1/1.22 放大让圆周切进图案平边、套 3px 抗锯齿圆罩；成败结果均按原始字节缓存（失败回退原图），避免渲染路径每帧重算。
func circularCrop(data []byte) []byte {
	if out, ok := cropCacheGet(data); ok {
		return out
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		cropCachePut(data, data)
		return data
	}
	b := src.Bounds()
	size := b.Dx()
	if b.Dy() < size {
		size = b.Dy()
	}
	const zoom = 1.22
	side := int(float64(size)/zoom + 0.5)
	if side < 2 {
		side = size
	}
	x0 := b.Min.X + (b.Dx()-side)/2
	y0 := b.Min.Y + (b.Dy()-side)/2
	scaled := image.NewNRGBA(image.Rect(0, 0, cropCanvas, cropCanvas))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), src, image.Rect(x0, y0, x0+side, y0+side), xdraw.Over, nil)
	mask := image.NewAlpha(image.Rect(0, 0, cropCanvas, cropCanvas))
	c := float64(cropCanvas) / 2
	r := c - 1
	for y := 0; y < cropCanvas; y++ {
		for x := 0; x < cropCanvas; x++ {
			d := math.Hypot(float64(x)+0.5-c, float64(y)+0.5-c)
			var a float64
			switch {
			case d <= r-1.5:
				a = 1
			case d < r+1.5:
				a = (r + 1.5 - d) / 3
			}
			mask.Pix[y*mask.Stride+x] = uint8(a * 255)
		}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, cropCanvas, cropCanvas))
	draw.DrawMask(dst, dst.Bounds(), scaled, image.Point{}, mask, image.Point{}, draw.Over)
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		cropCachePut(data, data)
		return data
	}
	cropCachePut(data, buf.Bytes())
	return buf.Bytes()
}

// cropCanvas 裁圆输出画布边长（px）：3x 超采样覆盖 Retina 下 18pt 节点的物理像素需求。
const cropCanvas = 96

var (
	cropMu    sync.Mutex
	cropCache = map[string][]byte{}
)

func cropCacheGet(data []byte) ([]byte, bool) {
	cropMu.Lock()
	defer cropMu.Unlock()
	v, ok := cropCache[string(data)]
	return v, ok
}

func cropCachePut(data, out []byte) {
	cropMu.Lock()
	defer cropMu.Unlock()
	if len(cropCache) >= 256 {
		clear(cropCache) // 满则整体清空重建，防无界增长且避免后续每次重算
	}
	cropCache[string(data)] = out
}

// relativeTimeLabel 相对时间文案：今天/昨天/N天前 HH:mm（7 天内），更早显示完整日期；按自然日差计算。
func relativeTimeLabel(ms int64) string {
	t := time.UnixMilli(ms)
	now := time.Now()
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	days := int(time.Date(y2, m2, d2, 0, 0, 0, 0, time.Local).Sub(time.Date(y1, m1, d1, 0, 0, 0, 0, time.Local)).Hours() / 24)
	hm := t.Format("15:04")
	switch {
	case days <= 0:
		return "今天 " + hm
	case days == 1:
		return "昨天 " + hm
	case days < 7:
		return fmt.Sprintf("%d天前 %s", days, hm)
	default:
		return t.Format("2006-01-02") + " " + hm
	}
}

// buildTimelineRow 单条记录块：[轨道栏][时间行 + 列表行]；first/last 控制轴线在首末节点处收口（从节点中心起/止）。
func (p *PopupState) buildTimelineRow(cx *core.Scope, it history.Item, index int, selectPress func(int, core.PressEvent), first, last bool) core.Node {
	row := p.buildRow(cx, it, index, selectPress, true)
	return core.View{
		Style: core.Style{Direction: core.Row},
		Children: []core.Node{
			p.timelineRail(it, first, last),
			core.View{
				Style: core.Style{Direction: core.Column, FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					// Column 交叉轴水平：用 JustifyContent 垂直居中，左内边距 4 与行正文对齐
					core.View{
						Style:    core.Style{Height: core.Pt(timelineTimeH), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, 4)},
						Children: []core.Node{core.Text{Content: relativeTimeLabel(it.UpdatedAt), Style: core.Style{FontSize: 11, Color: p.textSecondary()}}},
					},
					// 高亮只包列表行（时间行/轨道不参与），与列表模式一致=悬停+多选命中
					p.wrapRowHighlight(row, it, index),
				},
			},
		},
	}
}

// rowHighlightStyle 行悬停/选中高亮基础样式：列表模式 ItemStyleFunc 子样式与时间轴行级包裹层共用
func rowHighlightStyle() core.Style {
	return core.Style{Background: accentBg, Color: accentText}
}

// wrapRowHighlight 行级高亮包裹层：仅列表行染底色（时间行/轨道不参与），高亮条件=悬停或多选命中（与列表模式 Hover/Selected 子样式语义一致）；悬停态存常驻信号，行重建不丢失
func (p *PopupState) wrapRowHighlight(row core.Node, it history.Item, index int) core.Node {
	return core.View{
		TestID:       "timeline-wrap-" + strconv.Itoa(index),
		OnMouseEnter: func(core.MouseEvent) { p.timelineHover.Set(it.ID) },
		OnMouseLeave: func(core.MouseEvent) {
			if p.timelineHover.Get() == it.ID { // 仅清自己，避免 enter 新行后旧行 leave 误清新行
				p.timelineHover.Set(-1)
			}
		},
		StyleFunc: func() core.Style {
			if p.timelineHover.Get() == it.ID || p.selector.Has(it.ID) {
				st := rowHighlightStyle()
				st.CornerRadius = accentRadius
				return st
			}
			return core.Style{}
		},
		Children: []core.Node{row},
	}
}

// timelineRail 左栏：绝对定位轴线段 + 骑轴节点；轴线纵向铺满 cell（首块自节点中心起，末块至节点中心止），相邻 cell 无缝衔接成连续轴。
func (p *PopupState) timelineRail(it history.Item, first, last bool) core.Node {
	centerY := core.Points(timelineTimeH / 2)
	axis := core.Style{
		Position:   core.Absolute,
		Left:       core.Pt(timelineAxisX),
		Width:      core.Pt(timelineAxisW),
		Background: p.borderColor(),
	}
	switch {
	case first && last:
		axis.Top, axis.Height = core.Pt(centerY), core.Pt(core.Zero)
	case first:
		axis.Top, axis.Bottom = core.Pt(centerY), core.Pt(core.Zero)
	case last:
		axis.Top, axis.Height = core.Pt(core.Zero), core.Pt(centerY)
	default:
		axis.Top, axis.Bottom = core.Pt(core.Zero), core.Pt(core.Zero)
	}
	return core.View{
		Style:    core.Style{Width: core.Pt(timelineRailW), Position: core.Relative},
		Children: []core.Node{core.View{Style: axis}, p.timelineNode(it, centerY)},
	}
}

// timelineNode 节点：来源应用图标本体裁圆（18pt，无边框衬底）；无来源/未加载完成用默认应用图标占位（圆形衬底避免轴线穿透）。
func (p *PopupState) timelineNode(it history.Item, centerY core.Points) core.Node {
	// 设置关闭应用图标时节点退化为圆点占位，不显示任何图标
	if !p.s.ShowAppIcons {
		const d = 8.0
		return core.View{Style: core.Style{
			Position: core.Absolute,
			Left:     core.Pt(timelineAxisX + timelineAxisW/2 - d/2),
			Top:      core.Pt(centerY - d/2),
			Width:    core.Pt(d), Height: core.Pt(d),
			CornerRadius: core.Points(d / 2),
			Background:   p.textSecondary(),
		}}
	}
	return core.View{
		Style: core.Style{
			Position: core.Absolute,
			Left:     core.Pt(timelineAxisX + timelineAxisW/2 - timelineNodeSize/2),
			Top:      core.Pt(centerY - timelineNodeSize/2),
			Width:    core.Pt(timelineNodeSize),
			Height:   core.Pt(timelineNodeSize),
		},
		Children: []core.Node{p.timelineNodeIcon(it)},
	}
}

// timelineNodeIcon 节点内容：Show 只跟踪信号并判定可用性（同 sourceIcon 模式，渲染路径不执行子进程），未命中异步预热后经 bump 补画。
func (p *PopupState) timelineNodeIcon(it history.Item) core.Node {
	app := it.SourceApp
	return core.Show{
		When: func() bool {
			p.iconReady.Get()
			p.iconBump.Get()
			if app != "" {
				if data, err := appicon.PNG(app); err == nil && len(data) > 0 {
					return true
				}
				appicon.WarmPNG(app)
			}
			return false
		},
		Then: func(cx *core.Scope) core.Node {
			data, _ := appicon.PNG(app) // When 已确认可用：此处恒内存命中
			// 像素级裁圆后直接铺满节点，父容器/自身圆角在此渲染路径不可靠
			return core.Image{
				Source:     core.ImageSource{Data: circularCrop(data)},
				ResizeMode: core.Contain,
				Style:      core.Style{Width: core.Pt(timelineNodeSize), Height: core.Pt(timelineNodeSize)},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			bg := core.RGBA(0xffffff, 1)
			if p.dark() {
				bg = core.RGBA(0x3a3a3c, 1)
			}
			return core.View{
				Style: core.Style{
					Width: core.Pt(timelineNodeSize), Height: core.Pt(timelineNodeSize),
					CornerRadius:   core.Points(timelineNodeSize / 2),
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{core.Icon{SVG: lucide.AppWindow(), Label: "未知应用", Style: core.Style{FontSize: 12, Color: p.textSecondary()}}},
			}
		},
	}
}
