// Package ui 的菜单栏图标切换：按 MenuIcon 设置切换托盘图标（应用图标/系统剪切板图标/剪刀图标）。
// main 内嵌图标字节 ui 不可导入，由 app.go 经 ApplyMenuIcon 传入；剪切板/剪刀图标由 ASCII 掩码渲染成 18×18 模板 PNG（菜单栏自动适配亮暗）。
package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sync"

	"github.com/nsgo-dev/nsgo/desktop"
)

// ApplyMenuIcon 应用菜单栏图标设置：缓存应用图标 PNG 字节（app.go 已按系统亮暗选好）并按当前 MenuIcon 设置切换托盘图标。
func (pp *PopupPanel) ApplyMenuIcon(tray *desktop.Tray, appIcon []byte) {
	if tray != nil {
		pp.state.tray = tray
	}
	pp.state.trayAppIcon = appIcon
	pp.state.applyMenuIcon()
}

// applyMenuIcon 按 MenuIcon 设置切换托盘图标（clipboard/scissors 为模板图标，默认 app 用应用图标）；托盘未创建时跳过。
func (p *PopupState) applyMenuIcon() {
	if p.tray == nil {
		return
	}
	switch p.s.MenuIcon {
	case "clipboard":
		p.tray.SetIcon(clipboardTrayIconPNG(), true)
	case "scissors":
		p.tray.SetIcon(scissorsTrayIconPNG(), true)
	default: // "app"
		if len(p.trayAppIcon) > 0 {
			p.tray.SetIcon(p.trayAppIcon, false)
		}
	}
}

// trayIconSize 模板图标画布边长（像素）。
const trayIconSize = 18

// renderMaskPNG 把 ASCII 像素掩码渲染成 18×18 黑色带 alpha 的 PNG（'#' 实心、空格透明）；模板图标由系统按外观着色，只关心轮廓。
func renderMaskPNG(mask []string) []byte {
	img := image.NewRGBA(image.Rect(0, 0, trayIconSize, trayIconSize))
	black := color.RGBA{A: 0xff}
	for y, row := range mask {
		if y >= trayIconSize {
			break
		}
		for x := 0; x < len(row) && x < trayIconSize; x++ {
			if row[x] == '#' {
				img.Set(x, y, black)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	return buf.Bytes()
}

// clipboardTrayMask 系统剪切板图标掩码：带顶夹的板形轮廓。
var clipboardTrayMask = []string{
	"                  ",
	"      ######      ",
	"      #    #      ",
	"   ############   ",
	"   #          #   ",
	"   #          #   ",
	"   #          #   ",
	"   #          #   ",
	"   #          #   ",
	"   #          #   ",
	"   #          #   ",
	"   #          #   ",
	"   #          #   ",
	"   #          #   ",
	"   #          #   ",
	"   #          #   ",
	"   ############   ",
	"                  ",
}

// scissorsTrayMask 剪刀图标掩码：两个圆环（左）+ 两条交叉刀身（右）。
var scissorsTrayMask = []string{
	"                  ",
	"                  ",
	"    ###         # ",
	"   #   #       #  ",
	"  #     #     #   ",
	"  #     #    #    ",
	"   #   #    #     ",
	"    ####   #      ",
	"        # #       ",
	"         #        ",
	"    ### # #       ",
	"   #   #   #      ",
	"  #     #   #     ",
	"  #     #    #    ",
	"   #   #      #   ",
	"    ###       #   ",
	"                # ",
	"                  ",
}

var (
	clipboardTrayIconOnce sync.Once
	clipboardTrayIconData []byte
	scissorsTrayIconOnce  sync.Once
	scissorsTrayIconData  []byte
)

// clipboardTrayIconPNG 返回菜单栏「系统剪切板」模板图标 PNG（缓存）。
func clipboardTrayIconPNG() []byte {
	clipboardTrayIconOnce.Do(func() {
		clipboardTrayIconData = renderMaskPNG(clipboardTrayMask)
	})
	return clipboardTrayIconData
}

// scissorsTrayIconPNG 返回菜单栏「剪刀」模板图标 PNG（缓存）。
func scissorsTrayIconPNG() []byte {
	scissorsTrayIconOnce.Do(func() {
		scissorsTrayIconData = renderMaskPNG(scissorsTrayMask)
	})
	return scissorsTrayIconData
}
