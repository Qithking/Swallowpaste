//go:build openperf

package ui

// openperf 构建标签下的临时取证钩子：按 SWALLOWPASTE_TARGET 在指定延迟后打开
// 对应「非主界面」页面并输出首帧耗时；仅用于性能诊断，生产构建由 openperf_noop.go 空实现。

import (
	"log"
	"os"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/thking/swallowpaste/internal/appicon"
	"github.com/thking/swallowpaste/internal/updater"
)

// InstallOpenPerf 安装自检驱动（openperf 构建）。
func InstallOpenPerf(cx *core.Scope, panel *PopupPanel) {
	p := panel.state
	target := os.Getenv("SWALLOWPASTE_TARGET")
	if target == "" {
		return
	}
	delayMS := 3000
	if s := os.Getenv("SWALLOWPASTE_DELAY_MS"); s != "" {
		if v, err := strconv.Atoi(s); err == nil && v >= 0 {
			delayMS = v
		}
	}
	go func() {
		time.Sleep(time.Duration(delayMS) * time.Millisecond)
		log.Printf("[DEBUG-openperf] target=%s delay=%dms", target, delayMS)
		switch target {
		case "prefs":
			cx.Post(p.openPreferences)
		case "about":
			cx.Post(p.openAbout)
		case "update":
			cx.Post(func() {
				p.openUpdateDialog(&updater.ReleaseInfo{
					TagName: "v9.9.9",
					HTMLURL: "https://example.com",
					Body:    "更新说明测试文本",
					Assets:  []updater.Asset{{Name: "Swallowpaste.dmg", URL: "https://example.com/a.dmg", Size: 1024, Platform: "macos_universal"}},
				})
			})
		case "picker":
			// 真实路径：打开偏好设置 → 触发「选择应用…」对话框
			cx.Post(p.openPreferences)
			time.Sleep(1 * time.Second) // 等偏好设置首帧完成
			cx.Post(func() {
				ps := debugPrefs
				log.Printf("[DEBUG-openperf] picker debugPrefs nil=%v", ps == nil)
				if ps != nil {
					ps.openAppPicker("ignore")
				}
			})
		case "picker-fast":
			// 冷启动窄窗：启动后尽快打开偏好设置并立即点「选择应用…」
			cx.Post(p.openPreferences)
			time.Sleep(150 * time.Millisecond)
			cx.Post(func() {
				if ps := debugPrefs; ps != nil {
					ps.openAppPicker("ignore")
				}
			})
		case "scanwin":
			// 复现「打开窗口的同时触发全盘扫描」场景：验证扫描与首帧并发的影响
			go func() {
				_ = appicon.ListInstalledApps()
				log.Printf("[DEBUG-openperf] scanwin 后台全盘扫描完成")
			}()
			t0 := time.Now()
			laidOut := false
			w := desktop.OpenWindow(cx, desktop.WindowOptions{Title: "scanwin", Width: 640, Height: 600}, func(cx *core.Scope) core.Node {
				return core.View{Style: ui.FillRest, Children: []core.Node{core.Text{Content: "x"}}, OnLayout: func(b core.Bounds) {
					if !laidOut {
						laidOut = true
						log.Printf("[DEBUG-openperf] scanwin FIRST LAYOUT %dms", time.Since(t0).Milliseconds())
					}
				}}
			})
			time.Sleep(3 * time.Second)
			w.Close()
		}
		time.Sleep(2 * time.Second)
		log.Printf("[DEBUG-openperf] done")
	}()
}
