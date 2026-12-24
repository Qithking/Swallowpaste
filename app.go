// Command swallowpaste 是基于 NSGo 的全端剪贴板历史管理器：托盘常驻 + 弹出面板，键盘优先操作。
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
	var m nsgoManifest
	if err := yaml.Unmarshal(nsgoManifestYAML, &m); err == nil && m.Version != "" {
		ui.SetEmbeddedVersion(m.Version)
	}
	// 调试日志写文件（GUI 应用 stderr 不进统一日志）；跨平台路径见 logpath 包，退出时关闭句柄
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
	// GC 目标压半换更低常驻内存（托盘应用 CPU 富余）；HideDock 等价 LSUIElement，纯托盘不占 Dock
	debug.SetGCPercent(50)
	// 软上限只作无界累积的护栏（稳态回收由上面的 GCPercent 负责）：主路径经平台解码器缩放无全尺寸峰值，但 Go 回退路径全尺寸解 8192² TIFF 需 256MiB 再叠 PNG 缓冲，取值须高于该峰值否则诱发 GC 抖动
	debug.SetMemoryLimit(512 << 20)
	nsgo.Run(func(cx *core.Scope) {
		s := settings.Load()

		// 开机自启：按设置注册系统登录项（macOS SMAppService / Windows Run 键 / Linux XDG autostart）
		desktop.SetLaunchAtLogin(cx, s.LaunchAtLogin)

		// 历史库打开失败会降级内存库，记录原因供关于页提示
		store := history.OpenStore(s.MaxItems)
		if warn := store.OpenWarning(); warn != "" {
			log.Printf("历史库降级: %s", warn)
		}

		// 关窗不退出：托盘应用保持运行
		desktop.SetShutdownMode(cx, desktop.ShutdownOnExplicit)

		panel := ui.NewPopupPanel(cx, store, s)

		panel.SetUpdater(&updater.Updater{
			Checker:    updater.NewChecker(s.UpdateChannel, s.UpdateTrack),
			Downloader: updater.NewDownloader(),
			Installer:  updater.NewInstaller(),
			Restarter:  updater.NewRestarter(),
			Channel:    s.UpdateChannel,
		})

		// 统一预热（r160）：单次全盘扫描同时建图标表与应用列表缓存；推迟到首次开偏好会因子进程风暴拖慢首帧
		appicon.WarmupAll()
		// openperf 取证构建（-tags openperf）驱动安装，生产构建空操作
		ui.InstallOpenPerf(cx, panel)

		// 剪贴板采集：新条目入库即刷新列表；忽略回调（来源/类型/正则）实时读最新名单
		clipboard.StartPoller(cx, s, store, panel.Refresh, panel.Paused, panel.ConsumeIgnoreNext, panel.IgnoredSource, panel.IgnoredTypes, panel.IgnoredContent, panel.Sensitive, panel.CheckIntervalMS)

		// 初始按系统外观选托盘图标，之后由 WatchMenuIcon 跟随主题
		icon := trayIconLight
		if cx.Dark() {
			icon = trayIconDark
		}

		// 不用 Panel 托管（异步重摆会跳动），手动 Toggle 使面板直接以对齐位置显示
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

		panel.SetTray(tray)
		panel.SetAboutIcon(appIcon)

		// 菜单栏图标按 MenuIcon 设置并跟随系统主题切换
		panel.WatchMenuIcon(cx, tray, ui.TrayIcons{Light: trayIconLight, Dark: trayIconDark})
		panel.UpdateTrayIcon(tray, "Swallowpaste — clipboard history")

		// 注册全局热键；设置变更时重注册，失败状态经托盘 Tooltip / 关于页提示
		panel.RegisterHotkeys(cx)
	}, nsgo.HideDock())
}
