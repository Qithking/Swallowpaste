// Package ui 的附属窗口：「关于」。展示应用图标、名称、版本，提供检查更新与 GitHub 链接；重复打开时前置已有窗口。
package ui

import (
	"errors"
	"log"
	"os/exec"
	"runtime"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/updater"
)

// showFront 已有未关闭窗口时显示并前置聚焦，返回 true 表示已复用。
func showFront(w *core.Window) bool {
	if w == nil || w.Closed() {
		return false
	}
	if !w.Visible() {
		w.Show()
	}
	w.Focus()
	return true
}

// ─── 关于窗口 ───

// openAbout 打开「关于」窗口（参考 Maccy 关于页：居中图标、名称、版本、检查更新、链接与版权）。
// 窗口信号建立在独立子作用域，关闭时 Dispose 释放。
func (p *PopupState) openAbout() {
	if showFront(p.aboutWin) {
		return
	}
	if p.aboutScope != nil {
		p.aboutScope.Dispose()
	}
	var scope *core.Scope
	p.cx.Run(func() { scope = p.cx.Child() }) // 窗口 scope 挂应用根，避免主面板重建级联销毁
	p.aboutScope = scope
	// 版本号取 nsgo build 注入的应用身份（nsgo.yaml 的 version）；开发构建显示「开发版」
	version := currentVersionLabel()
	p.aboutWin = desktop.OpenWindow(scope, desktop.WindowOptions{
		Title:       "关于 Swallowpaste",
		Width:       280,
		Height:      300,
		Constraints: core.WindowConstraints{NoResize: true, NoMinimize: true, NoMaximize: true},
	}, func(cx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{
				Direction:  core.Column,
				AlignItems: core.AlignCenter,
				Padding:    core.Symmetric(16, 24),
				Gap:        8,
			},
			Children: []core.Node{
				// 应用图标 64pt（app.go embed 注入，未注入时隐藏）
				core.Show{
					When: func() bool { return len(p.aboutIcon) > 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.Image{
							Source: core.ImageSource{Data: p.aboutIcon},
							Style:  core.Style{Width: core.Pt(64), Height: core.Pt(64)},
						}
					},
				},
				core.Text{
					Content: "Swallowpaste",
					Style:   core.Style{FontSize: 17, FontWeight: core.FontWeightSemibold, Color: p.textPrimary()},
				},
				core.Text{
					Content: "版本 " + version,
					Style:   core.Style{FontSize: 11, Color: p.textSecondary()},
				},
				// 运行状态提示：热键注册失败 / 历史库降级（仅异常时显示）
				p.aboutWarningRow(),
				// 检查更新按钮：用 base.Button 替代裸 View.OnPress（普通窗口中 OnPress 可能不触发）
				base.Button{
					TestID:  "checkUpdate",
					OnPress: func(core.PressEvent) { p.checkUpdate(false) },
					Style:   core.Style{FontSize: 11, Padding: core.Symmetric(2, 8), CornerRadius: core.Points(6), Cursor: core.CursorPointer},
					Children: []core.Node{
						core.Text{Content: "检查更新", Style: core.Style{FontSize: 11, Color: core.RGBA(0x0a84ff, 1)}},
					},
				},
				// 检查结果行：发现新版本可点击打开更新对话框（其余为状态文本）
				p.updateResultRow(11),
				// GitHub 仓库链接
				base.Button{
					OnPress: func(core.PressEvent) {
						openURL("https://github.com/Qithking/Swallowpaste")
					},
					Style: core.Style{Padding: core.Symmetric(0, 0), Cursor: core.CursorPointer},
					Children: []core.Node{
						core.Text{Content: "GitHub", Style: core.Style{FontSize: 11, Color: core.RGBA(0x0a84ff, 1)}},
					},
				},
				core.Text{
					Content: "Copyright © 2026 thking",
					Style:   core.Style{FontSize: 11, Color: p.textSecondary()},
				},
			},
		}
	})
	// 窗口关闭：释放信号作用域
	p.aboutWin.OnClosing(p.cx, func(*core.WindowClosing) {
		if p.aboutScope != nil {
			p.aboutScope.Dispose()
			p.aboutScope = nil
		}
	})
}

// aboutWarningRow 关于页运行状态行：热键注册失败与历史库降级原因，均正常时隐藏。
func (p *PopupState) aboutWarningRow() core.Node {
	warn := ""
	if w := p.hotkeyWarn.Get(); w != "" {
		warn = w
	}
	if w := p.store.OpenWarning(); w != "" {
		if warn != "" {
			warn += "\n"
		}
		warn += "历史库降级：" + w
	}
	if warn == "" {
		return core.View{}
	}
	return core.Text{
		Content: warn,
		Style:   core.Style{FontSize: 10, Color: core.RGBA(0xD9534F, 1), TextAlign: core.TextAlignCenter},
	}
}

// openURL 跨平台打开外部链接（逻辑审查 2.10）：hardcode "open" 只在 macOS 可用，Windows/Linux 静默失败。
func openURL(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	default:
		cmd = exec.Command("open", url)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("打开链接失败 %s: %v", url, err)
	}
}

// currentVersionLabel 展示用版本标签（无构建版本时显示「开发版」）。
func currentVersionLabel() string {
	if v := currentVersion(); v != "" {
		return v
	}
	return "开发版"
}

// updateResultRow 检查结果行（关于窗口/设置页共用）：Dynamic 跟踪 updResult 信号驱动重建，发现新版本时渲染为可点击按钮打开更新对话框，其余为状态文本。
func (p *PopupState) updateResultRow(fontSize core.Points) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		res := p.updResult.Get()
		if res.Text == "" {
			return core.View{}
		}
		if res.Release != nil {
			return base.Button{
				TestID:  "updateResult",
				OnPress: func(core.PressEvent) { p.openUpdateDialog(res.Release) },
				Style:   core.Style{Padding: core.Symmetric(0, 0), Cursor: core.CursorPointer},
				Children: []core.Node{
					core.Text{Content: res.Text, Style: core.Style{FontSize: fontSize, Color: core.RGBA(0x0a84ff, 1)}},
				},
			}
		}
		return core.Text{Content: res.Text, Style: core.Style{FontSize: fontSize, Color: p.textSecondary()}}
	})
}

// aboutControls 偏好设置「关于」分组的两个控件：版本信息与检查更新。
func (p *PopupState) aboutControls() (core.Node, core.Node) {
	version := core.Text{
		Content: "版本 " + currentVersionLabel(),
		Style:   core.Style{FontSize: 12, Color: p.textSecondary()},
	}
	check := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
		Children: []core.Node{
			base.Button{
				TestID:  "checkUpdate",
				OnPress: func(core.PressEvent) { p.checkUpdate(false) },
				Style:   core.Style{FontSize: 12, Padding: core.Symmetric(4, 12), CornerRadius: core.Points(6), Cursor: core.CursorPointer},
				Children: []core.Node{
					core.Text{Content: "检查更新", Style: core.Style{FontSize: 12}},
				},
			},
			// 结果行：发现新版本可点击打开更新对话框（其余为状态文本）
			p.updateResultRow(12),
		},
	}
	return version, check
}

// checkUpdate 通过 updater 接口检查新版本。silent=false 手动检查（显示检查中与失败原因），silent=true 自动检查（仅发现新版本时弹出对话框）。
func (p *PopupState) checkUpdate(silent bool) {
	// 无版本基准（内嵌版本解析失败且非发布构建）
	if currentVersion() == "" {
		if !silent {
			p.updResult.Set(updateResult{Text: "开发版无法检查更新"})
		}
		return
	}
	// 检查进行中防重入：自动检查与手动点击可能并发触发
	if p.checking {
		return
	}
	p.checking = true
	if !silent {
		p.updResult.Set(updateResult{Text: "检查中…"})
	}
	// 主循环内取检查器快照传给 goroutine，避免 reloadSettings 并发重建 Checker 导致数据竞争
	var checker updater.Checker
	if p.updater != nil {
		checker = p.updater.Checker
	}
	go func() {
		var res updateResult
		if checker == nil {
			res = updateResult{Text: "检查失败（更新器未初始化）"}
		} else {
			info, err := checker.Check()
			if errors.Is(err, updater.ErrNotModified) {
				res = updateResult{Text: "已是最新版本"}
			} else if err != nil {
				res = updateResult{Text: "检查失败：" + err.Error()}
			} else if updater.NewerSemver(info.TagName, currentVersion()) {
				res = updateResult{
					Text:    "发现新版本 " + info.TagName,
					Version: info.TagName,
					Release: info,
				}
			} else {
				res = updateResult{Text: "已是最新版本"}
			}
		}
		p.cx.Post(func() {
			p.checking = false
			// 自动检查静默：失败或已是最新不打扰，发现新版本才提示
			if silent && res.Release == nil {
				return
			}
			log.Printf("[update] %s", res.Text)
			p.updResult.Set(res)
			// r133：自动检查发现新版本不直接弹独立更新窗口——新窗口抢焦点会触发主面板 HideOnBlur 自动收起；
			// 只更新页脚版本号 badge，用户点击 badge 或关于页再打开独立更新窗口
			if silent {
				return
			}
			// 手动检查（关于窗口内发起）发现新版本时打开更新对话框
			if res.Release != nil {
				p.openUpdateDialog(res.Release)
			}
		})
	}()
}

// autoCheckUpdate 面板每次显示时的自动检查（设置开启才检查，静默模式）。
func (p *PopupState) autoCheckUpdate() {
	if p.s.CheckForUpdatesAuto {
		p.checkUpdate(true)
	}
}

// embeddedVersion 应用内嵌的 nsgo.yaml version（main 包 embed 解析后注入），与 GitHub 发布 tag 同源。
var embeddedVersion string

// SetEmbeddedVersion 注入 nsgo.yaml 的 version 字段。
func SetEmbeddedVersion(v string) { embeddedVersion = v }

// currentVersion 当前版本号：发布构建取 ldflags 注入的应用身份，开发构建回退到内嵌 embeddedVersion。
func currentVersion() string {
	return currentVersionFrom(core.App())
}

// currentVersionFrom 由应用身份得出版本基准（拆出便于测试）。
func currentVersionFrom(app core.AppInfo) string {
	if !app.Development && app.Version != "" {
		return app.Version
	}
	return embeddedVersion
}

// newerSemver 判断 latest 是否比 cur 更新（委托给 updater 包）。
func newerSemver(latest, cur string) bool {
	return updater.NewerSemver(latest, cur)
}

// semverParts 版本号拆为 [major, minor, patch]；委托给 updater 包。
func semverParts(v string) [3]int {
	return updater.SemverParts(v)
}
