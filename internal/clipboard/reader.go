// Package clipboard 的剪贴板读取接口抽象（P7-8.2）：ReadClipboardItems 与分离 API 回退统一为 ClipboardReader 接口。
// StartPoller 只依赖接口，新平台适配只需实现接口而不修改 clipboard.go 核心逻辑。
package clipboard

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// ClipboardReader 抽象剪贴板读取操作：序列号门控 + 条目读取。
// 平台实现自己的读取逻辑，StartPoller 只依赖接口，便于测试和扩展。
type ClipboardReader interface {
	// ChangeCount 返回剪贴板变化序列号；-1 表示不可用（回退全量读取）。
	ChangeCount(callback func(count int64))
	// ReadItems 读取剪贴板全部条目（文本/文件/图片），回调在主线程执行。
	// err 非 nil 时表示平台不支持条目级读取（回退由 reader 实现内部处理，如 autoReader）。
	ReadItems(callback func(items []core.ClipboardItem, err error))
}

// nsgoReader 基于 nsgo 框架原生 ClipboardChangeCount + ReadClipboardItems 的实现（macOS/Windows）。
type nsgoReader struct {
	cx *core.Scope
}

// newNSGoReader 创建基于 nsgo 框架的剪贴板读取器。
func newNSGoReader(cx *core.Scope) ClipboardReader {
	return &nsgoReader{cx: cx}
}

func (r *nsgoReader) ChangeCount(callback func(count int64)) {
	r.cx.ClipboardChangeCount(callback)
}

func (r *nsgoReader) ReadItems(callback func(items []core.ClipboardItem, err error)) {
	r.cx.ReadClipboardItems(callback)
}

// fallbackReader Linux 等不支持 ReadClipboardItems 的平台：用分离 API 读取，
// 合成为 []core.ClipboardItem 走同一套 extractItems。
type fallbackReader struct {
	cx *core.Scope
}

// newFallbackReader 创建基于分离 API 的剪贴板读取器（Linux 回退路径）。
func newFallbackReader(cx *core.Scope) ClipboardReader {
	return &fallbackReader{cx: cx}
}

func (r *fallbackReader) ChangeCount(callback func(count int64)) {
	// Linux 等平台 ClipboardChangeCount 返回 -1（不可用），恒触发全量读取
	callback(-1)
}

func (r *fallbackReader) ReadItems(callback func(items []core.ClipboardItem, err error)) {
	// 三路异步读取，等全部完成后合成；2 秒总超时（L12 修复）：某路永不回调时按已到达数据兜底合成，防本轮结果静默丢失与闭包滞留
	const readTimeout = 2 * time.Second
	type result struct {
		text  string
		uris  []string
		png   []byte
		imgOK bool
	}
	var res result
	pending := 3
	fired := false

	fire := func() {
		if fired {
			return
		}
		fired = true
		// 全部三路都返回了（或超时兜底），按已到达的数据合成 ClipboardItem
		var reps []core.ClipboardRepresentation
		if res.text != "" {
			reps = append(reps, core.ClipboardRepresentation{
				Type: "public.utf8-plain-text",
				Data: []byte(res.text),
			})
		}
		for _, uri := range res.uris {
			reps = append(reps, core.ClipboardRepresentation{
				Type: "public.file-url",
				Data: []byte(uri),
			})
		}
		if res.imgOK && len(res.png) > 0 {
			reps = append(reps, core.ClipboardRepresentation{
				Type: "public.png",
				Data: res.png,
			})
		}
		if len(reps) == 0 {
			callback(nil, nil)
			return
		}
		items := []core.ClipboardItem{{Representations: reps}}
		callback(items, nil)
	}

	done := func() {
		pending--
		if pending > 0 {
			return
		}
		fire()
	}

	// 文本
	r.cx.ReadClipboard(func(text string) {
		res.text = strings.TrimSpace(text)
		done()
	})

	// 文件
	r.cx.ReadClipboardFiles(func(uris []string) {
		res.uris = uris
		done()
	})

	// 图片
	r.cx.ReadClipboardImage(func(img core.ClipboardImage, ok bool, err error) {
		if ok && err == nil {
			res.png = img.PNG
			res.imgOK = true
		}
		done()
	})

	// 三路未全部同步返回时挂主循环超时；fired 守卫保证 callback 恰好一次、迟到回调被吞
	if pending > 0 {
		r.cx.AfterFunc(readTimeout, fire)
	}
}

// autoReader 自动选择读取器：先尝试 nsgo 原生 ReadClipboardItems，
// 出错时回退到 fallback 分离 API。这是运行时默认使用的读取器。
type autoReader struct {
	primary  ClipboardReader // nsgo 原生读取器（macOS/Windows）
	fallback ClipboardReader // 分离 API 回退读取器（Linux）
}

// NewAutoReader 创建自动选择读取器：优先使用 nsgo 原生 API，出错时回退分离 API。
func NewAutoReader(cx *core.Scope) ClipboardReader {
	return &autoReader{
		primary:  newNSGoReader(cx),
		fallback: newFallbackReader(cx),
	}
}

func (r *autoReader) ChangeCount(callback func(count int64)) {
	r.primary.ChangeCount(callback)
}

func (r *autoReader) ReadItems(callback func(items []core.ClipboardItem, err error)) {
	r.primary.ReadItems(func(items []core.ClipboardItem, err error) {
		if err != nil {
			// 原生 API 不可用：回退到分离 API
			r.fallback.ReadItems(callback)
			return
		}
		callback(items, nil)
	})
}
