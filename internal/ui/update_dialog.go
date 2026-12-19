// Package ui 的更新窗口：发现新版本后打开的独立对话窗口。打开后默认不下载，点击「更新」后开始下载（进度条可取消），完成后显示「安装并重启」，出错可重试或关闭。
package ui

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/updater"
)

// updatePhase 更新流程的阶段。
type updatePhase int

const (
	phaseIdle        updatePhase = iota // 初始：未开始下载
	phaseDownloading                    // 下载中
	phaseReady                          // 下载完成，等待安装
	phaseInstalling                     // 安装中
	phaseError                          // 出错
)

// updateDialogState 更新窗口状态（updateWin 非 nil 且窗口未关闭时存在）。
// updateWinMaxH 更新窗口内容区高上限：短说明窗口随内容收紧无留白，长说明由说明区
// MaxHeight 200 + 内部滚动承载，窗口最高 400（r91/r99/r122）
const updateWinMaxH = 400

// updateNotesMaxH 更新说明区最大高度（长文本时内部滚动，短文本时自适应收紧）。
const updateNotesMaxH = 200

type updateDialogState struct {
	phase    *core.Signal[updatePhase] // 当前阶段
	progress *core.Signal[float64]     // 下载进度 0.0~1.0
	progText *core.Signal[string]      // 进度文本（如「3.2 MB / 14.5 MB (22%)」）
	errMsg   *core.Signal[string]      // 错误信息

	cancel  context.CancelFunc   // 取消下载（非 nil 表示下载进行中）
	info    *updater.ReleaseInfo // 发布信息
	asset   updater.Asset        // 选中的下载资产
	tmpFile string               // 下载的临时文件路径
	winH    float64              // 当前窗口内容区高（OnLayout 回填去重 + chrome 校准锚点，初始为 OpenWindow 的 Height）
}

// newUpdateDialogState 从发布信息初始化更新窗口状态（默认 phaseIdle：不自动下载）。
func newUpdateDialogState(cx *core.Scope, info *updater.ReleaseInfo) *updateDialogState {
	asset, _ := updater.SelectAsset(info)
	return &updateDialogState{
		phase:    core.NewSignal(cx, phaseIdle),
		progress: core.NewSignal(cx, 0.0),
		progText: core.NewSignal(cx, ""),
		errMsg:   core.NewSignal(cx, ""),
		info:     info,
		asset:    asset,
	}
}

// ensureUpdateDialog 建立更新窗口状态（已存在则复用），Set(true) 触发窗口内容重渲染。
// 信号建立在独立子作用域：窗口关闭 Dispose 释放，避免每次打开泄漏一组信号（P7-8.3：使用 auxiliaryWindow 管理 scope）。
func (p *PopupState) ensureUpdateDialog(info *updater.ReleaseInfo) *updateDialogState {
	if p.update.dialog == nil {
		p.update.aw.dispose() // 释放上轮残留作用域
		p.update.aw.scope = p.cx.Child()
		p.update.dialog = newUpdateDialogState(p.update.aw.scope, info)
		p.update.sig.Set(true)
	}
	return p.update.dialog
}

// releaseUpdateDialog 清理更新窗口状态并释放信号作用域（abortDownload 须在置 nil 前调用，r98）。
// 递增代次使旧窗口下载 goroutine 的过期回调失效（P7-8.3：使用 auxiliaryWindow 释放作用域）。
func (p *PopupState) releaseUpdateDialog() {
	p.abortDownload()
	p.update.gen++
	p.update.aw.dispose()
	p.update.dialog = nil
	p.update.sig.Set(false)
}

// openUpdateDialog 打开更新窗口：已有窗口时前置复用，否则创建独立窗口（P7-8.3：使用 auxiliaryWindow 管理生命周期）。
func (p *PopupState) openUpdateDialog(info *updater.ReleaseInfo) {
	if p.update.aw.showFront() {
		return
	}
	p.ensureUpdateDialog(info)
	// winH 初始为 OpenWindow 的 Height（内容区高），resizeUpdateWin 用 Frame.Height - winH 实测 chrome（r120）
	p.update.dialog.winH = updateWinMaxH
	p.update.aw.openWithScope(p.update.aw.scope, desktop.WindowOptions{
		Title:       "软件更新",
		Width:       440,
		Height:      updateWinMaxH, // 初始用上限高，OnLayout 回填后立即收紧
		Constraints: core.WindowConstraints{NoResize: true, NoMinimize: true, NoMaximize: true},
	}, p.buildUpdateWindowContent, func() {
		p.releaseUpdateDialog()
	})
}

// resizeUpdateWin 按内容实测高调整更新窗口高度（内层内容列 OnLayout 回调，r99/r120/r122）：
// 说明短时窗口随内容收紧（消除按钮下方留白）；长说明由说明区 MaxHeight 钳制，
// 窗口最高 400。同值去重避免 SetWindowFrame→布局→OnLayout 反馈环。
// cx 必须是更新窗口内容作用域：Frame/SetWindowFrame 操作该作用域对应的窗口。
func (p *PopupState) resizeUpdateWin(cx *core.Scope, h float64) {
	if p.update.dialog == nil || h <= 0 {
		return
	}
	// 钳制到设计上限：长说明由说明区 MaxHeight + 内部滚动承载
	if h > updateWinMaxH {
		h = updateWinMaxH
	}
	ud := p.update.dialog
	if ud.winH == h {
		return
	}
	f := desktop.Frame(cx)
	// SetWindowFrame 的 Height 是整窗高（含系统标题栏），winH 记的是内容区高：
	// 差值即 chrome，回填须补上，否则真机每轮矮一个标题栏单调收缩塌陷（r120）；
	// desktop.TitleBar 仅对 Hidden 标题栏有效，标准窗口返回 0 不能用
	chrome := f.Height - core.Points(ud.winH)
	if chrome < 0 {
		chrome = 0 // Frame 未就绪时兜底防负
	}
	ud.winH = h
	f.Height = core.Points(h) + chrome
	desktop.SetWindowFrame(cx, f)
}

// closeUpdateDialog 关闭更新窗口并清理（取消下载、清理临时文件、释放信号作用域）。
func (p *PopupState) closeUpdateDialog() {
	if p.update.aw.isOpen() {
		w := p.update.aw.win
		p.releaseUpdateDialog()
		w.Close() // Close 直接关窗不问 OnClosing，幂等由先行 releaseUpdateDialog 保证
		return
	}
	// 窗口尚未建立（如测试环境）：仅清理状态
	p.releaseUpdateDialog()
}

// abortDownload 取消进行中的下载并清理临时文件（主循环调用）。
func (p *PopupState) abortDownload() {
	if p.update.dialog == nil {
		return
	}
	ud := p.update.dialog
	if ud.cancel != nil {
		ud.cancel() // 下载 goroutine 收到取消后自行退出（结果回调按 ctx 取消忽略）
		ud.cancel = nil
	}
	if ud.tmpFile != "" {
		updater.CleanupTemp(ud.tmpFile)
		ud.tmpFile = ""
	}
}

// startDownload 开始下载安装包（phaseIdle/phaseError 时可触发）。防重入：已有下载进行中时直接返回。
func (p *PopupState) startDownload() {
	if p.update.dialog == nil || p.updater == nil || p.updater.Downloader == nil {
		return
	}
	ud := p.update.dialog
	// 防重入：已有下载进行中时拒绝
	if ud.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ud.cancel = cancel
	ud.phase.Set(phaseDownloading)
	ud.progress.Set(0)
	ud.progText.Set("准备下载…")
	ud.errMsg.Set("")
	gen := p.update.gen

	// 节流：进度回调高频触发，约 100ms 或到达 100% 才提交一次 UI 更新
	var lastPost time.Time
	throttled := func(pct float64, text string) {
		if time.Since(lastPost) < 100*time.Millisecond && pct < 1 {
			return
		}
		lastPost = time.Now()
		p.cx.Post(func() {
			// 用户已取消：不更新进度
			if ctx.Err() != nil {
				return
			}
			ud.progress.Set(pct)
			ud.progText.Set(text)
		})
	}

	go func() {
		path, err := p.updater.Downloader.Download(ctx, ud.asset.URL, ud.asset.Name, func(downloaded, total int64) {
			pct := 0.0
			if total > 0 {
				pct = float64(downloaded) / float64(total)
			}
			throttled(pct, updater.FormatProgress(downloaded, total))
		})
		p.cx.Post(func() {
			// 窗口已重建/关闭（代次变化）：丢弃旧窗口的结果回调
			if gen != p.update.gen {
				return
			}
			// 用户已取消：abortDownload 已切回 phaseIdle 并清理，此处不动状态
			if ctx.Err() != nil {
				return
			}
			cancel()        // 释放 WithCancel 资源（下载正常结束）
			ud.cancel = nil // 清除取消标记
			if err != nil {
				ud.phase.Set(phaseError)
				ud.errMsg.Set("下载失败：" + err.Error())
				return
			}
			ud.tmpFile = path
			ud.phase.Set(phaseReady)
			ud.progText.Set("下载完成，点击「安装并重启」继续")
		})
	}()
}

// cancelDownload 取消下载：中断下载、清半成品并回到「更新」按钮状态（窗口保留）。
func (p *PopupState) cancelDownload() {
	if p.update.dialog == nil {
		return
	}
	p.abortDownload()
	ud := p.update.dialog
	ud.phase.Set(phaseIdle)
	ud.progress.Set(0)
	ud.progText.Set("")
	ud.errMsg.Set("")
}

// installAndRestart 执行安装并重启。
func (p *PopupState) installAndRestart() {
	if p.update.dialog == nil || p.updater == nil {
		return
	}
	ud := p.update.dialog
	// 主循环内先取临时文件路径，goroutine 不再直接访问 ud.tmpFile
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
				if err := p.updater.Restarter.Restart(); err != nil {
					log.Printf("[updater] 重启接力失败（磁盘可能已是新版，用户需手动打开）: %v", err)
				}
			}
			p.quitCleanup()
			p.CloseStore()
			p.deps.RequestQuit(p.cx)
		})
	}()
}

// retryDownload 重新下载（出错后重试）。
func (p *PopupState) retryDownload() {
	if p.update.dialog == nil {
		return
	}
	p.startDownload()
}

// buildUpdateWindowContent 更新窗口内容：Dynamic 跟踪窗口状态建立信号与阶段/进度信号响应式渲染。
func (p *PopupState) buildUpdateWindowContent(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		p.update.sig.Get()
		return p.buildUpdateBody(cx)
	})
}

// buildUpdateBody 构建更新窗口主体（版本行、大小、更新说明、进度、错误、按钮）。
func (p *PopupState) buildUpdateBody(cx *core.Scope) core.Node {
	if p.update.dialog == nil {
		return core.View{}
	}
	ud := p.update.dialog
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

	// 更新说明（完整显示，超长由 MaxHeight 200 + 滚动承载——r122 恢复 MaxHeight 钳制）
	notes := ud.info.Body
	var notesRow core.Node
	if notes != "" {
		notesRow = core.View{
			Style: core.Style{
				Padding: core.All(8), BorderWidth: 1, BorderColor: p.borderColor(),
				CornerRadius: core.Points(8),
				MaxHeight:    core.Pt(updateNotesMaxH), // r122：钳制说明区高度，短文本自适应收紧，长文本内部滚动
			},
			Children: []core.Node{
				core.Scroll{
					Children: []core.Node{
						core.Text{
							Content: notes,
							Style:   core.Style{FontSize: 12, Color: p.textSecondary()},
						},
					},
				},
			},
		}
	}

	// 进度条 + 进度文本（下载中/完成/安装中显示）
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

	// 按钮行（分阶段：初始「更新」→ 下载中「取消」→ 完成「安装并重启」）
	var buttons []core.Node
	switch phase {
	case phaseIdle:
		// 初始状态：仅显示「更新」按钮，点击后才开始下载
		buttons = append(buttons, base.Button{
			TestID:  "updateStart",
			OnPress: func(core.PressEvent) { p.startDownload() },
			Style: core.Style{
				FontSize: 13, Padding: core.Symmetric(4, 12),
				CornerRadius: core.Points(6), Cursor: core.CursorPointer, Background: accentBg,
			},
			Children: []core.Node{
				core.Text{Content: "更新", Style: core.Style{FontSize: 13, Color: accentText}},
			},
		})
	case phaseDownloading:
		// 下载中：取消按钮（中断下载，回到「更新」按钮状态）
		buttons = append(buttons, base.Button{
			TestID:  "cancelDownload",
			OnPress: func(core.PressEvent) { p.cancelDownload() },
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
		Style:    core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
		Children: buttons,
	}

	// 文件大小信息（r134：点击「更新」进入下载流程后才展示，初始 phaseIdle 不显示）
	sizeText := ""
	if phase != phaseIdle && ud.asset.Size > 0 {
		sizeText = fmt.Sprintf("下载大小: %s", updater.FormatProgress(0, ud.asset.Size))
	}

	// 外层 View 作为窗口根节点（被 stretch 填满窗口内容区），
	// 内层内容列的 OnLayout 报告内容固有高（Column 主轴按内容排列，不被 stretch）
	return core.View{
		Style: core.Style{Direction: core.Column},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction: core.Column,
					Padding:   core.All(20),
					Gap:       12,
					MaxHeight: core.Pt(updateWinMaxH), // 内容不超窗口上限
				},
				OnLayout: func(b core.Bounds) { p.resizeUpdateWin(cx, float64(b.Size.Height)) },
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
			},
		},
	}
}
