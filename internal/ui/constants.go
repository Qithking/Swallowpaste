// Package ui 的集中常量定义：将散落在各文件的魔法数字统一管理，每条注释说明取值依据。
package ui

import "time"

// ─── 面板高度 ───

// panelMinH 面板最小高度（pt）：保证搜索框 + 至少 3 行列表可用，低于此值交互不可用。
const panelMinH = 240

// panelMaxH 面板最大高度（pt）：与 OpenPanel 的 Height 宽松上限一致，超出时由内容区滚动。
const panelMaxH = 1000

// panelShadowPad 无材质面板的四周阴影留白（pt）：透明窗口阴影只能画在 bounds 内，
// 卡片外需让出≥远层阴影扩散范围（offset 5 + blur/2 6 = 11）的边距，取 12。
const panelShadowPad = 12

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
