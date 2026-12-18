// Command swallowpaste 是基于 NSGo 的 macOS 剪贴板历史管理器：托盘图标 + 弹出面板（搜索/历史列表/预览侧栏），键盘优先操作。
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
	"go.yaml.in/yaml/v3"

	"github.com/thking/swallowpaste/internal/appicon"
	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/logpath"
	"github.com/thking/swallowpaste/internal/settings"
	"github.com/thking/swallowpaste/internal/ui"
	"github.com/thking/swallowpaste/internal/updater"
)

//go:embed assets/tray-icon-light.png
var trayIconLight []byte

//go:embed assets/tray-icon-dark.png
var trayIconDark []byte

//go:embed assets/app-icon.png
var appIcon []byte

//go:embed nsgo.yaml
var nsgoManifestYAML []byte

// nsgoManifest 仅取 nsgo.yaml 的 version 字段（release.sh 打 tag 前回写，与 GitHub tag 同源）。
type nsgoManifest struct {
	Version string `yaml:"version"`
}

func main() {
	// 内嵌 nsgo.yaml 版本：开发构建也显示真实版本号并具备检查更新基准（与 GitHub tag 同源）
	var m nsgoManifest
	if err := yaml.Unmarshal(nsgoManifestYAML, &m); err == nil && m.Version != "" {
		ui.SetEmbeddedVersion(m.Version)
	}
	// 调试日志输出到文件（macOS GUI 应用 stderr 不到统一日志系统），退出时关闭句柄
	// 跨平台日志路径见 logpath 包；0700 一步到位满足 XDG state 目录私有建议（macOS/Windows 无副作用）
	var debugLogFile *os.File
	if logDir := logpath.LogDir(); logDir != "" {
		if mkErr := os.MkdirAll(logDir, 0o700); mkErr == nil {
			if f, err := os.OpenFile(filepath.Join(logDir, "swallowpaste-debug.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
				log.SetOutput(f)
				debugLogFile = f
			}
		}
	}
	defer func() {
		if debugLogFile != nil {
			_ = debugLogFile.Close()
		}
	}()
	// GC 目标压半：heap 上限减半换 GC 稍频繁（托盘应用 CPU 富余），配合 GODEBUG=madvdontneed=1 降低常驻内存
	debug.SetGCPercent(50)
	// HideDock 使应用不出现在 Dock（等价 LSUIElement=true），纯托盘应用
	nsgo.Run(func(cx *core.Scope) {
		// 加载设置
		s := settings.Load()

		// 开机自启：按设置注册系统登录项（macOS SMAppService/LaunchAgent、Windows Run 键、Linux XDG autostart）。
		// 文档第 13 项：settings 开关 + 平台实现；nsgo 已封装三平台 API。
		desktop.SetLaunchAtLogin(cx, s.LaunchAtLogin)

		// 打开历史库：打开失败降级内存库时记录原因，供关于页提示
		store := history.OpenStore(s.MaxItems)
		if warn := store.OpenWarning(); warn != "" {
			log.Printf("历史库降级: %s", warn)
		}

		// 所有窗口关闭后保持运行（托盘应用）
		desktop.SetShutdownMode(cx, desktop.ShutdownOnExplicit)

		// 构建弹出面板（初始隐藏）
		panel := ui.NewPopupPanel(cx, store, s)

		// 注入更新器（检查/下载/安装/重启）
		panel.SetUpdater(&updater.Updater{
			Checker:    updater.NewChecker(s.UpdateChannel, s.UpdateTrack),
			Downloader: updater.NewDownloader(),
			Installer:  updater.NewInstaller(),
			Restarter:  updater.NewRestarter(),
			Channel:    s.UpdateChannel,
		})

		// 启动统一预热（r160 立项）：一次全盘扫描同时建图标表与显示名/应用列表缓存，子进程峰值
		// 较原双链减半；推迟到首次打开偏好设置会因 plutil 子进程风暴拖慢该窗口首帧（实测 ~1s）。
		appicon.WarmupAll()
		// openperf 取证构建（-tags openperf）的驱动安装，生产构建为空操作
		ui.InstallOpenPerf(cx, panel)

		// 启动剪贴板轮询器：有新条目入库后刷新面板列表；忽略回调（来源应用/生成器类型/内容正则）读最新名单
		clipboard.StartPoller(cx, s, store, panel.Refresh, panel.Paused, panel.ConsumeIgnoreNext, panel.IgnoredSource, panel.IgnoredTypes, panel.IgnoredContent, panel.Sensitive, panel.CheckIntervalMS)

		// 按系统外观选择托盘图标（初始值，后续由 WatchMenuIcon 监听主题变化自动更新）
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
				panel.Toggle()
			},
			Menu: func() []desktop.MenuItem {
				return panel.TrayMenu()
			},
		})

		// 面板显示时对齐托盘图标下方
		panel.SetTray(tray)

		// 应用主图标注入关于窗口
		panel.SetAboutIcon(appIcon)

		// 应用菜单栏图标设置并监听系统主题变化（主题切换时按 MenuIcon 重新应用）
		panel.WatchMenuIcon(cx, tray, ui.TrayIcons{Light: trayIconLight, Dark: trayIconDark})

		// 暂停状态变化时更新托盘 Tooltip（禁用态提示）
		panel.UpdateTrayIcon(tray, "Swallowpaste — clipboard history")

		// 注册全局热键；设置变更时由 reloadSettings 触发运行时重注册，失败状态经托盘/关于页提示
		panel.RegisterHotkeys(cx)
	}, nsgo.HideDock())
}
