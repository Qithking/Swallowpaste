// Package ui 的集中常量定义：将散落在各文件的魔法数字统一管理，每条注释说明取值依据。
package ui

import "time"

// ─── 更新检查 ───

// updateCheckInterval 后台周期静默检查间隔（L2 修复）：长期不开面板也能收到新版本提醒；与 GitHub API 限流友好。
const updateCheckInterval = 24 * time.Hour

// ─── 面板高度 ───

// panelMinH 面板最小高度（pt）：保证搜索框 + 至少 3 行列表可用，低于此值交互不可用。
const panelMinH = 240

// panelMaxH 面板最大高度（pt）：宽松上限，超出时由内容区滚动；OpenPanel 高度上限在其基础上另加阴影留白。
const panelMaxH = 1000

// panelShadowPad 无材质面板卡片外的透明阴影留白（pt）：需覆盖远层阴影扩散尾部（offset 5 + blur 12）。
const panelShadowPad = 20

// ─── 剪贴板轮询 ───

// skipNextPollWindow 「点击复制自写内容」的跳过窗口：1 秒足够覆盖写入到系统通知传播延迟，
// 窗口内首次剪贴板变化视为自写跳过记录；超窗口自动失效，避免吞掉下一次真正的外部复制。
const skipNextPollWindow = time.Second

// ─── 批量复制提示 ───

// batchHintDuration 批量复制提示文字持续时间：1.2 秒平衡「用户能读完」与「不阻塞后续操作」。
const batchHintDuration = 1200 * time.Millisecond

// ─── 图片缓存 ───

// imageCacheMax 图片二进制 LRU 缓存条目数上限：64 条覆盖典型历史列表一屏用量，
// 单条约 10-50KB（缩略图），总内存峰值约 3MB 可接受。
const imageCacheMax = 64

// ─── 预览列 ───

// previewChromeH 预览列固定占高估算（pt）：内边距+间距+工具栏+底部元数据合计约 150，
// 图片可用高 = 面板当前内容高 − 该值；预览布局变化时需同步更新。
const previewChromeH = 150
