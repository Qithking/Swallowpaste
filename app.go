// Command swallowpaste 是基于 NSGo 的 macOS 剪贴板历史管理器：
// 托盘图标 + 弹出面板（搜索/历史列表/预览侧栏），键盘优先操作。
package main

import (
	_ "embed"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/appicon"
	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
	"github.com/thking/swallowpaste/internal/ui"
)

//go:embed assets/tray-icon-light.png
var trayIconLight []byte

//go:embed assets/tray-icon-dark.png
var trayIconDark []byte

//go:embed assets/app-icon.png
var appIcon []byte

func main() {
	// 调试日志输出到文件（macOS GUI 应用 stderr 不到统一日志系统）
	if logDir := filepath.Join(os.Getenv("HOME"), "Library", "Logs"); logDir != "" {
		if f, err := os.OpenFile(filepath.Join(logDir, "swallowpaste-debug.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
			log.SetOutput(f)
		}
	}
	log.Printf("[DEBUG-c4f2] ====== main 函数入口 ======")
	// GC 目标压半：heap 上限减半换 GC 稍频繁（托盘应用 CPU 富余），
	// 配合 GODEBUG=madvdontneed=1（Info.plist LSEnvironment）降低常驻内存
	debug.SetGCPercent(50)
	// HideDock 使应用不出现在 Dock（等价 LSUIElement=true），纯托盘应用
	nsgo.Run(func(cx *core.Scope) {
		log.Printf("[DEBUG-c4f2] 应用启动开始")
		// 加载设置
		s := settings.Load()
		log.Printf("[DEBUG-c4f2] 设置加载完成: maxItems=%d", s.MaxItems)

		// 打开历史库
		store := history.OpenStore(s.MaxItems)
		log.Printf("[DEBUG-c4f2] 历史库打开完成")

		// 所有窗口关闭后保持运行（托盘应用）
		desktop.SetShutdownMode(cx, desktop.ShutdownOnExplicit)
		log.Printf("[DEBUG-c4f2] ShutdownMode 已设为 ShutdownOnExplicit")

		// 构建弹出面板（初始隐藏）
		panel := ui.NewPopupPanel(cx, store, s)
		log.Printf("[DEBUG-c4f2] 面板创建完成, window=%v", panel.Window != nil)

		// 预热应用图标扫描表：优先毫秒级读持久化 JSON，否则后台全盘扫描，不阻塞主线程
		appicon.Warmup()

		// 启动剪贴板轮询器：有新条目入库后刷新面板列表
		clipboard.StartPoller(cx, s, store, panel.Refresh, panel.Paused, panel.ConsumeIgnoreNext)

		// 按系统外观选择托盘图标
		icon := trayIconLight
		if cx.Dark() {
			icon = trayIconDark
		}

		// 不用 Panel 托管模式（showAt 沿图标居中→异步重摆有跳动），OnClick 手动 Toggle 使面板直接以对齐位置显示
		tray := desktop.NewTray(cx, desktop.TrayOptions{
			Icon:     icon,
			Template: false,
			Tooltip:  "Swallowpaste — clipboard history",
			OnClick: func() {
				log.Printf("[DEBUG-c4f2] 托盘图标被点击，调用 Toggle")
				panel.Toggle()
				log.Printf("[DEBUG-c4f2] Toggle 返回，window.Visible=%v", panel.Window != nil && panel.Window.Visible())
			},
			Menu: func() []desktop.MenuItem {
				return panel.TrayMenu()
			},
		})
		log.Printf("[DEBUG-c4f2] 托盘图标创建完成")

		// 面板显示时对齐托盘图标下方
		panel.SetTray(tray)

		// 应用主图标注入关于窗口
		panel.SetAboutIcon(appIcon)

		// 应用菜单栏图标设置，并缓存亮暗适配后的应用图标字节供切换回「应用图标」用
		panel.ApplyMenuIcon(tray, icon)

		// 暂停状态变化时更新托盘 Tooltip（禁用态提示）
		baseTooltip := "Swallowpaste — clipboard history"
		panel.UpdateTrayIcon(tray, baseTooltip)

		// 注册全局热键（默认 ⇧⌘C），回调驱动 toggle/cycle 状态机
		desktop.RegisterHotKey(cx, s.Hotkey(), func() {
			panel.OnHotKey()
		})
	}, nsgo.HideDock())
	log.Printf("[DEBUG-c4f2] nsgo.Run 已返回（应用退出）")
}
