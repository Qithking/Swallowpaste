// Package ui 的附属窗口：「关于」。展示应用图标、名称、版本，提供检查更新与 GitHub 链接；重复打开时前置已有窗口。
package ui

import (
	"os/exec"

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
func (p *PopupState) openAbout() {
	if showFront(p.aboutWin) {
		return
	}
	// 版本号取 nsgo build 注入的应用身份（nsgo.yaml 的 version）；开发构建显示「开发版」
	version := currentVersionLabel()
	p.aboutWin = desktop.OpenWindow(p.cx, desktop.WindowOptions{
		Title: "关于 Swallowpaste",
		Width: 280,
		Height: 300,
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
				// 检查更新按钮：用 base.Button 替代裸 View.OnPress（普通窗口中 OnPress 可能不触发）
				base.Button{
					TestID:  "checkUpdate",
					OnPress: func(core.PressEvent) { p.checkUpdate() },
					Style:   core.Style{FontSize: 11, Padding: core.Symmetric(2, 8), CornerRadius: core.Points(6), Cursor: core.CursorPointer},
					Children: []core.Node{
						core.Text{Content: "检查更新", Style: core.Style{FontSize: 11, Color: core.RGBA(0x0a84ff, 1)}},
					},
				},
				// 检查结果行：有结果时显示
				core.Show{
					When: func() bool { return p.updResult.Get().Text != "" },
					Then: func(cx *core.Scope) core.Node {
						res := p.updResult.Get()
						if res.URL != "" {
							return base.Button{
								OnPress: func(core.PressEvent) {
									_ = exec.Command("open", res.URL).Start()
								},
								Style: core.Style{Padding: core.Symmetric(0, 0), Cursor: core.CursorPointer},
								Children: []core.Node{
									core.Text{Content: res.Text, Style: core.Style{FontSize: 11, Color: core.RGBA(0x0a84ff, 1)}},
								},
							}
						}
						return core.Text{Content: res.Text, Style: core.Style{FontSize: 11, Color: p.textSecondary()}}
					},
				},
				// GitHub 仓库链接
				base.Button{
					OnPress: func(core.PressEvent) {
						_ = exec.Command("open", "https://github.com/Qithking/Swallowpaste").Start()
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
				// 更新对话框挂载点：检查更新入口在本窗口，对话框必须渲染在本窗口内才可见
				p.mountUpdateDialog(),
			},
		}
	})
}

// currentVersionLabel 展示用版本标签（无构建版本时显示「开发版」）。
func currentVersionLabel() string {
	if v := currentVersion(); v != "" {
		return v
	}
	return "开发版"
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
				OnPress: func(core.PressEvent) { p.checkUpdate() },
				Style:   core.Style{FontSize: 12, Padding: core.Symmetric(4, 12), CornerRadius: core.Points(6), Cursor: core.CursorPointer},
				Children: []core.Node{
					core.Text{Content: "检查更新", Style: core.Style{FontSize: 12}},
				},
			},
			// 结果行
			core.Show{
				When: func() bool { return p.updResult.Get().Text != "" },
				Then: func(cx *core.Scope) core.Node {
					res := p.updResult.Get()
					if res.URL != "" {
						return base.Button{
							OnPress: func(core.PressEvent) {
								if res.URL != "" {
									_ = exec.Command("open", res.URL).Start()
								}
							},
							Style: core.Style{Padding: core.Symmetric(0, 0), Cursor: core.CursorPointer},
							Children: []core.Node{
								core.Text{Content: res.Text, Style: core.Style{FontSize: 12, Color: core.RGBA(0x0a84ff, 1)}},
							},
						}
					}
					return core.Text{Content: res.Text, Style: core.Style{FontSize: 12, Color: p.textSecondary()}}
				},
			},
		},
	}
	return version, check
}

// checkUpdate 通过 updater 接口检查新版本。开发构建下直接提示无法检查。
func (p *PopupState) checkUpdate() {
	// 开发构建无版本基准
	if currentVersion() == "" {
		p.updResult.Set(updateResult{Text: "开发版无法检查更新"})
		return
	}
	p.updResult.Set(updateResult{Text: "检查中…"})
	go func() {
		var res updateResult
		if p.updater == nil || p.updater.Checker == nil {
			res = updateResult{Text: "检查失败（更新器未初始化）"}
		} else {
			info, err := p.updater.Checker.Check()
			if err != nil {
				res = updateResult{Text: "检查失败：" + err.Error()}
			} else if updater.NewerSemver(info.TagName, currentVersion()) {
				res = updateResult{
					Text:    "发现新版本 " + info.TagName,
					URL:     info.HTMLURL,
					Version: info.TagName,
					Release: info,
				}
			} else {
				res = updateResult{Text: "已是最新版本"}
			}
		}
		p.cx.Post(func() {
			p.updResult.Set(res)
			// 发现新版本时打开更新对话框
			if res.Release != nil {
				p.openUpdateDialog(res.Release)
			}
		})
	}()
}

// currentVersion 当前版本号：取应用身份里的 version（nsgo build 经 ldflags 注入 nsgo.yaml 的
// version，与 GitHub 发布 tag 同源）；开发构建（nsgo dev / go build）无版本返回空串。
func currentVersion() string {
	return currentVersionFrom(core.App())
}

// currentVersionFrom 由应用身份得出版本基准（拆出便于测试）：仅发布构建且有版本号时返回版本。
func currentVersionFrom(app core.AppInfo) string {
	if !app.Development && app.Version != "" {
		return app.Version
	}
	return ""
}

// newerSemver 判断 latest 是否比 cur 更新（委托给 updater 包）。
func newerSemver(latest, cur string) bool {
	return updater.NewerSemver(latest, cur)
}

// semverParts 版本号拆为 [major, minor, patch]；委托给 updater 包。
func semverParts(v string) [3]int {
	return updater.SemverParts(v)
}


