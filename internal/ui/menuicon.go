// Package ui 的菜单栏图标切换：按 MenuIcon 设置切换托盘图标（应用图标/剪切板图标/剪刀图标）。
// main 内嵌图标字节 ui 不可导入，由 app.go 经 ApplyMenuIcon 传入；剪切板/剪刀图标由 ASCII 掩码渲染成 18×18 模板 PNG。
package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// TrayIcons 亮/暗两版托盘应用图标字节对（main 内嵌资源，app.go 注入）。
type TrayIcons struct {
	Light []byte
	Dark  []byte
}

// WatchMenuIcon 缓存托盘图标字节并监听系统外观变化，主题切换时按 MenuIcon 重新应用。
func (pp *PopupPanel) WatchMenuIcon(cx *core.Scope, tray *desktop.Tray, icons TrayIcons) {
	pp.ApplyMenuIcon(tray, icons)
	cx.Effect(func() { pp.state.applyMenuIcon() })
}

// ApplyMenuIcon 缓存亮/暗托盘图标字节，并按当前 MenuIcon 与系统外观切换托盘图标。
func (pp *PopupPanel) ApplyMenuIcon(tray *desktop.Tray, icons TrayIcons) {
	if tray != nil {
		pp.state.tray = tray
	}
	pp.state.trayIcons = icons
	pp.state.applyMenuIcon()
}

// applyMenuIcon 按 MenuIcon 设置切换托盘图标（clipboard/scissors 为模板图标，默认 app 按系统外观选亮/暗图标）。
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
		icon := p.trayIcons.Light
		if p.cx.Dark() {
			icon = p.trayIcons.Dark
		}
		if len(icon) > 0 {
			p.tray.SetIcon(icon, false)
		}
	}
}

// trayIconSize 模板图标画布边长（像素）。
const trayIconSize = 18

// renderMaskPNG 把 ASCII 像素掩码渲染成 18×18 黑色带 alpha 的 PNG（'#' 实心、空格透明）。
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

// clipboardTrayMask 系统剪切板图标掩码。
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

// scissorsTrayMask 剪刀图标掩码。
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
