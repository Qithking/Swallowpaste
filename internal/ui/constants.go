// Package ui 的集中常量定义：将散落在各文件的魔法数字统一管理，每条注释说明取值依据。
package ui

import "time"

// updateCheckInterval 后台周期静默检查间隔（L2 修复）：长期不开面板也能收到新版本提醒；与 GitHub API 限流友好。
const updateCheckInterval = 24 * time.Hour

// panelMinH 面板最小高度（pt）：保证搜索框 + 至少 3 行列表可用，低于此值交互不可用。
const panelMinH = 240

// panelMaxH 面板最大高度（pt）：宽松上限，超出时由内容区滚动；OpenPanel 高度上限在其基础上另加阴影留白。
const panelMaxH = 1000

// panelShadowPad 无材质面板卡片外的透明阴影留白（pt）：需覆盖远层阴影扩散尾部（offset 14 + blur 14 = 28）。
const panelShadowPad = 28

// panelCornerRadius 面板卡片圆角（pt）：卡片 CornerRadius、原生 layer 裁剪与玻璃原生圆角共用，须保持一致。
const panelCornerRadius = 12

// 圆角补设环窗口：16ms≈帧距、120 次≈2s，覆盖首开窗口构建与 backing layer 重建的慢速设备长尾。
const (
	panelShapeRetryDelay  = 16 * time.Millisecond
	panelShapeMaxAttempts = 120
)

// skipNextPollWindow 「点击复制自写内容」的跳过窗口：1 秒覆盖写入到系统通知的传播延迟，窗口内首次变化视为自写跳过，超窗自动失效避免吞掉外部复制。
const skipNextPollWindow = time.Second

// batchHintDuration 批量复制提示文字持续时间：1.2 秒平衡「用户能读完」与「不阻塞后续操作」。
const batchHintDuration = 1200 * time.Millisecond

// imageCacheMax 图片二进制 LRU 条目数上限：64 条覆盖一屏典型用量。
const imageCacheMax = 64

// imageCacheByteBudget Go 侧原始 PNG 字节的缓存预算（与 imageCacheMax 同由 lru.Cache 单点淘汰）：单条 512px PNG 实测约 100-300KB，大图时字节先到顶，小图（<96KB/条）时条数先到顶。
const imageCacheByteBudget int64 = 6 << 20

// platformImageCacheShownBytes nsgo 平台侧图片缓存预算（encoded 按源字节、Linux 解码与 shader texture 按 4 字节/像素计，仅计未显示条目）：默认 32MiB 对托盘常驻偏大，8MiB 足以覆盖一屏缩略图与预览列。
const platformImageCacheShownBytes int64 = 8 << 20

// previewChromeH 预览列固定占高估算（pt）：内边距+间距+工具栏+底部元数据合计约 150，图片可用高 = 面板内容高 − 该值，预览布局变化时需同步更新。
const previewChromeH = 150
