// Package ui 的更新对话框：发现新版本后弹出带进度条的模态对话框，
// 显示下载进度与「安装并重启」按钮，点击后自动下载、安装并重启。
package ui

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/updater"
)

// updatePhase 更新流程的阶段。
type updatePhase int

const (
	phaseIdle         updatePhase = iota // 空闲
	phaseDownloading                     // 下载中
	phaseReady                           // 下载完成，等待安装
	phaseInstalling                      // 安装中
	phaseError                           // 出错
)

// updateDialogState 更新对话框状态。
type updateDialogState struct {
	open     *core.Signal[bool]     // 对话框开关
	phase    *core.Signal[updatePhase] // 当前阶段
	progress *core.Signal[float64]    // 下载进度 0.0~1.0
	progText *core.Signal[string]     // 进度文本（如「3.2 MB / 14.5 MB (22%)」）
	errMsg   *core.Signal[string]     // 错误信息

	info    *updater.ReleaseInfo // 发布信息
	asset   updater.Asset        // 选中的下载资产
	tmpFile string               // 下载的临时文件路径
}

// newUpdateDialogState 从发布信息初始化对话框状态。
func newUpdateDialogState(cx *core.Scope, info *updater.ReleaseInfo) *updateDialogState {
	asset, _ := updater.SelectAsset(info)
	return &updateDialogState{
		open:     core.NewSignal(cx, true),
		phase:    core.NewSignal(cx, phaseIdle),
		progress: core.NewSignal(cx, 0.0),
		progText: core.NewSignal(cx, ""),
		errMsg:   core.NewSignal(cx, ""),
		info:     info,
		asset:    asset,
	}
}

// openUpdateDialog 打开更新对话框。
func (p *PopupState) openUpdateDialog(info *updater.ReleaseInfo) {
	if p.updateDialog != nil && p.updateDialog.open.Get() {
		return // 已有对话框打开
	}
	p.updateDialog = newUpdateDialogState(p.cx, info)
	p.updateDialogSig.Set(true)
}

// closeUpdateDialog 关闭更新对话框并清理。
func (p *PopupState) closeUpdateDialog() {
	if p.updateDialog == nil {
		return
	}
	p.updateDialog.open.Set(false)
	// 清理临时文件
	if p.updateDialog.tmpFile != "" {
		updater.CleanupTemp(p.updateDialog.tmpFile)
		p.updateDialog.tmpFile = ""
	}
	p.updateDialog = nil
	p.updateDialogSig.Set(false)
}

// startDownload 开始下载安装包。
func (p *PopupState) startDownload() {
	if p.updateDialog == nil || p.updater == nil || p.updater.Downloader == nil {
		return
	}
	ud := p.updateDialog
	ud.phase.Set(phaseDownloading)
	ud.progress.Set(0)
	ud.progText.Set("准备下载…")
	ud.errMsg.Set("")

	go func() {
		path, err := p.updater.Downloader.Download(ud.asset.URL, ud.asset.Name, func(downloaded, total int64) {
			pct := 0.0
			if total > 0 {
				pct = float64(downloaded) / float64(total)
			}
			text := updater.FormatProgress(downloaded, total)
			p.cx.Post(func() {
				ud.progress.Set(pct)
				ud.progText.Set(text)
			})
		})
		if err != nil {
			p.cx.Post(func() {
				ud.phase.Set(phaseError)
				ud.errMsg.Set("下载失败：" + err.Error())
			})
			return
		}
		p.cx.Post(func() {
			ud.tmpFile = path
			ud.phase.Set(phaseReady)
			ud.progText.Set("下载完成，点击「安装并重启」继续")
		})
	}()
}

// installAndRestart 执行安装并重启。
func (p *PopupState) installAndRestart() {
	if p.updateDialog == nil || p.updater == nil {
		return
	}
	ud := p.updateDialog
	// 主循环内先取临时文件路径，goroutine 不再直接访问 ud.tmpFile（与 closeUpdateDialog 竞争）
	tmpPath := ud.tmpFile
	ud.phase.Set(phaseInstalling)
	ud.progText.Set("正在安装…")

	go func() {
		var err error
		if p.updater.Installer != nil {
			err = p.updater.Installer.Install(tmpPath)
		}
		if err != nil {
			p.cx.Post(func() {
				ud.phase.Set(phaseError)
				ud.errMsg.Set("安装失败：" + err.Error())
			})
			return
		}
		// 安装成功：清理临时文件、重启、退出均回到引擎线程执行（消除数据竞争）
		p.cx.Post(func() {
			updater.CleanupTemp(tmpPath)
			ud.tmpFile = ""
			// 重启
			if p.updater.Restarter != nil {
				_ = p.updater.Restarter.Restart()
			}
			p.quitCleanup()
			desktop.RequestQuit(p.cx)
		})
	}()
}

// retryDownload 重新下载（出错后重试）。
func (p *PopupState) retryDownload() {
	if p.updateDialog == nil {
		return
	}
	p.startDownload()
}

// mountUpdateDialog 各窗口共用的对话框挂载点：Dynamic 跟踪对话框开关信号，
// 打开时在该窗口内容树内渲染对话框。检查更新入口所在的窗口（关于/偏好设置/主面板）
// 必须挂载它，否则对话框不在可见窗口的内容树中，用户看不到。
func (p *PopupState) mountUpdateDialog() core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		p.updateDialogSig.Get()
		return p.buildUpdateDialog()
	})
}

// buildUpdateDialog 构建更新对话框 Dialog。
func (p *PopupState) buildUpdateDialog() core.Node {
	if p.updateDialog == nil || !p.updateDialog.open.Get() {
		return core.View{}
	}
	ud := p.updateDialog
	phase := ud.phase.Get()

	// 版本信息行
	versionRow := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
		Children: []core.Node{
			core.Text{
				Content: "发现新版本 " + ud.info.TagName,
				Style:   core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, Color: p.textPrimary()},
			},
		},
	}

	// 更新说明（截断前 200 字符）
	notes := ud.info.Body
	if len(notes) > 200 {
		notes = notes[:200] + "…"
	}
	var notesRow core.Node
	if notes != "" {
		notesRow = core.View{
			Style: core.Style{
				Padding: core.All(8), BorderWidth: 1, BorderColor: p.borderColor(),
				CornerRadius: core.Points(8), MaxHeight: core.Pt(100),
			},
			Children: []core.Node{
				core.Text{
					Content: notes,
					Style:   core.Style{FontSize: 12, Color: p.textSecondary()},
				},
			},
		}
	}

	// 进度条 + 进度文本（下载中/安装中/完成时显示）
	var progressArea core.Node
	if phase == phaseDownloading || phase == phaseReady || phase == phaseInstalling {
		pct := ud.progress.Get()
		barPts := core.Points(360 * pct)
		if barPts < 2 {
			barPts = 2 // 最小可见宽度
		}
		barWidth := core.Pt(barPts)
		progressArea = core.View{
			Style: core.Style{Direction: core.Column, Gap: 6},
			Children: []core.Node{
				// 进度条容器（灰底）
				core.View{
					Style: core.Style{
						Width: core.Pt(360), Height: core.Pt(8),
						Background: p.borderColor(), CornerRadius: core.Points(4),
					},
					Children: []core.Node{
						// 进度填充（蓝底）
						core.View{
							Style: core.Style{
								Width: barWidth, Height: core.Pt(8),
								Background: accentBg, CornerRadius: core.Points(4),
							},
						},
					},
				},
				core.Text{
					Content: ud.progText.Get(),
					Style:   core.Style{FontSize: 11, Color: p.textSecondary()},
				},
			},
		}
	}

	// 错误信息
	var errorRow core.Node
	if phase == phaseError {
		errMsg := ud.errMsg.Get()
		errorRow = core.View{
			Style: core.Style{
				Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6,
				Padding: core.Symmetric(6, 8), BorderWidth: 1,
				BorderColor: core.RGBA(0xff3b30, 0.3), CornerRadius: core.Points(6),
			},
			Children: []core.Node{
				core.Text{Content: "⚠", Style: core.Style{FontSize: 13, Color: core.RGBA(0xff3b30, 1)}},
				core.Text{Content: errMsg, Style: core.Style{FontSize: 12, Color: core.RGBA(0xff3b30, 1)}},
			},
		}
	}

	// 按钮行
	var buttons []core.Node
	switch phase {
	case phaseIdle:
		// 初始状态：安装并重启按钮
		buttons = append(buttons, base.Button{
			TestID:  "installAndRestart",
			OnPress: func(core.PressEvent) { p.startDownload() },
			Style: core.Style{
				FontSize: 13, Padding: core.Symmetric(4, 12),
				CornerRadius: core.Points(6), Cursor: core.CursorPointer, Background: accentBg,
			},
			Children: []core.Node{
				core.Text{Content: "安装并重启", Style: core.Style{FontSize: 13, Color: accentText}},
			},
		})
	case phaseDownloading:
		// 下载中：取消按钮（禁用安装）
		buttons = append(buttons, base.Button{
			OnPress: func(core.PressEvent) { p.closeUpdateDialog() },
			Style: core.Style{
				FontSize: 13, Padding: core.Symmetric(4, 12),
				CornerRadius: core.Points(6), Cursor: core.CursorPointer,
			},
			Children: []core.Node{
				core.Text{Content: "取消", Style: core.Style{FontSize: 13, Color: p.textPrimary()}},
			},
		})
	case phaseReady:
		// 下载完成：安装并重启
		buttons = append(buttons, base.Button{
			TestID:  "installAndRestart",
			OnPress: func(core.PressEvent) { p.installAndRestart() },
			Style: core.Style{
				FontSize: 13, Padding: core.Symmetric(4, 12),
				CornerRadius: core.Points(6), Cursor: core.CursorPointer, Background: accentBg,
			},
			Children: []core.Node{
				core.Text{Content: "安装并重启", Style: core.Style{FontSize: 13, Color: accentText}},
			},
		})
	case phaseError:
		// 出错：重试 + 关闭
		buttons = append(buttons, base.Button{
			TestID:  "retryDownload",
			OnPress: func(core.PressEvent) { p.retryDownload() },
			Style: core.Style{
				FontSize: 13, Padding: core.Symmetric(4, 12),
				CornerRadius: core.Points(6), Cursor: core.CursorPointer, Background: accentBg,
			},
			Children: []core.Node{
				core.Text{Content: "重试", Style: core.Style{FontSize: 13, Color: accentText}},
			},
		})
		buttons = append(buttons, base.Button{
			OnPress: func(core.PressEvent) { p.closeUpdateDialog() },
			Style: core.Style{
				FontSize: 13, Padding: core.Symmetric(4, 12),
				CornerRadius: core.Points(6), Cursor: core.CursorPointer,
			},
			Children: []core.Node{
				core.Text{Content: "关闭", Style: core.Style{FontSize: 13, Color: p.textPrimary()}},
			},
		})
	case phaseInstalling:
		// 安装中：无按钮（等待自动重启）
		buttons = append(buttons, core.Text{
			Content: "安装中，请稍候…",
			Style:   core.Style{FontSize: 12, Color: p.textSecondary()},
		})
	}

	buttonRow := core.View{
		Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
		Children: buttons,
	}

	// 文件大小信息
	sizeText := ""
	if ud.asset.Size > 0 {
		sizeText = fmt.Sprintf("下载大小: %s", updater.FormatProgress(0, ud.asset.Size))
	}

	return base.Dialog{
		Open: ud.open.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && ud.phase.Get() != phaseInstalling {
				p.closeUpdateDialog()
			}
		},
		Label:                  "软件更新",
		NoCloseOnEscape:        ud.phase.Get() == phaseInstalling,
		NoCloseOnBackdropPress: true,
		PopupStyle: core.Style{
			Width:        core.Pt(420),
			MinHeight:    core.Pt(200),
			Padding:      core.All(20),
			Gap:          12,
			Background:   p.panelTint(),
			CornerRadius: core.Points(12),
		},
		Children: []core.Node{
			versionRow,
			core.Show{
				When: func() bool { return sizeText != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						Content: sizeText,
						Style:   core.Style{FontSize: 11, Color: p.textSecondary()},
					}
				},
			},
			notesRow,
			progressArea,
			errorRow,
			buttonRow,
		},
	}
}
