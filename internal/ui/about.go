// Package ui 的附属窗口：「关于」。展示应用图标、名称、版本，提供检查更新与 GitHub 链接；重复打开时前置已有窗口。
package ui

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// latestReleaseAPI GitHub 最新发布查询地址：检查更新以此为版本基准。
const latestReleaseAPI = "https://api.github.com/repos/Qithking/Swallowpaste/releases/latest"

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
		// Height 零值会取主窗口默认尺寸（约 700pt 高，内容下方大片空白），
		// 显式按内容高度收紧
		Height: 264,
		// 仅保留关闭按钮：禁止缩放/最小化/最大化（macOS 上 NoMaximize 同时禁全屏）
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
				// 检查更新按钮：以 GitHub 最新发布为版本基准
				linkRow("检查更新", func() {
					p.checkUpdate()
				}),
				// 检查结果行：有结果时显示；带 URL 时点击打开发布页
				core.Show{
					When: func() bool { return p.updResult.Get().Text != "" },
					Then: func(cx *core.Scope) core.Node {
						res := p.updResult.Get()
						return linkRow(res.Text, func() {
							if res.URL != "" {
								_ = exec.Command("open", res.URL).Start()
							}
						})
					},
				},
				// GitHub 仓库链接（系统浏览器打开）
				linkRow("GitHub", func() {
					_ = exec.Command("open", "https://github.com/Qithking/Swallowpaste").Start()
				}),
				core.Text{
					Content: "Copyright © 2026 thking",
					Style:   core.Style{FontSize: 11, Color: p.textSecondary()},
				},
			},
		}
	})
}

// linkRow 蓝色文本行（可点击）：关于窗口的链接/按钮通用样式，字号对齐 Maccy。
func linkRow(label string, onOpen func()) core.Node {
	return core.View{
		Style: core.Style{Cursor: core.CursorPointer},
		// 用 OnPress（标准点击回调）；OnPan 手势在普通窗口不触发
		OnPress: func(core.PressEvent) { onOpen() },
		Children: []core.Node{
			core.Text{
				Content: label,
				Style:   core.Style{FontSize: 11, Color: core.RGBA(0x0a84ff, 1)},
			},
		},
	}
}

// currentVersionLabel 展示用版本标签（无构建版本时显示「开发版」）。
func currentVersionLabel() string {
	if v := currentVersion(); v != "" {
		return v
	}
	return "开发版"
}

// openAbout 里的版本行与检查更新逻辑与偏好设置的「关于」卡片共用：
// currentVersionLabel / checkUpdate / updResult 信号（两处响应式同步）。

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
			// 结果行：检查中/已是最新/发现新版本（带链接时点击打开发布页）
			core.Show{
				When: func() bool { return p.updResult.Get().Text != "" },
				Then: func(cx *core.Scope) core.Node {
					res := p.updResult.Get()
					if res.URL != "" {
						return core.View{
							Style:   core.Style{Cursor: core.CursorPointer},
							OnPress: func(core.PressEvent) { _ = exec.Command("open", res.URL).Start() },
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

// checkUpdate 请求 GitHub 最新发布并与当前版本比较，结果经 updResult 信号回填关于窗口。
func (p *PopupState) checkUpdate() {
	p.updResult.Set(updateResult{Text: "检查中…"})
	go func() {
		res := updateResult{Text: "检查失败（网络错误）"}
		client := &http.Client{Timeout: 5 * time.Second}
		req, err := http.NewRequest("GET", latestReleaseAPI, nil)
		if err == nil {
			req.Header.Set("Accept", "application/vnd.github+json")
			var resp *http.Response
			resp, err = client.Do(req)
			if err == nil {
				defer resp.Body.Close()
				var rel struct {
					TagName string `json:"tag_name"`
					HTMLURL string `json:"html_url"`
				}
				if err = json.NewDecoder(resp.Body).Decode(&rel); err == nil && rel.TagName != "" {
					if newerSemver(rel.TagName, currentVersion()) {
						res = updateResult{Text: "发现新版本 " + rel.TagName, URL: rel.HTMLURL}
					} else {
						res = updateResult{Text: "已是最新版本"}
					}
				}
			}
		}
		// 信号 Set 须回主线程
		p.cx.Post(func() { p.updResult.Set(res) })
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

// newerSemver 判断 latest 是否比 cur 更新（按点分段数字比较；相等或更旧返回 false）。
func newerSemver(latest, cur string) bool {
	l, c := semverParts(latest), semverParts(cur)
	for i := 0; i < 3; i++ {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// semverParts 版本号拆为 [major, minor, patch]；缺段补 0，段内非数字后缀截断（如 1.2.3-beta 取 1.2.3）。
func semverParts(v string) [3]int {
	var out [3]int
	for i, seg := range strings.Split(strings.TrimPrefix(v, "v"), ".") {
		if i >= 3 {
			break
		}
		// 段内截断第一个非数字字符起的后缀（3-beta → 3），而非丢弃整段
		if end := strings.IndexFunc(seg, func(r rune) bool { return r < '0' || r > '9' }); end >= 0 {
			seg = seg[:end]
		}
		n, err := strconv.Atoi(seg)
		if err != nil {
			break
		}
		out[i] = n
	}
	return out
}
