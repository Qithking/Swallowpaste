// Package clipboard 的 Linux 回退：当 ReadClipboardItems 不可用时（Linux 平台
// 不支持 clipboardItems），用 ReadClipboard + ReadClipboardFiles + ReadClipboardImage
// 三路分离 API 读取，合成为 []core.ClipboardItem 走同一套 extractItems。
package clipboard

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// readClipboardFallback 在 ReadClipboardItems 不可用的平台上，用分离 API 读取
// 剪贴板文本、文件和图片，合成为 ClipboardItem 列表后调用 processItems。
// src 为变化确认时刻的前台应用快照（r93），透传给 processItems。
func readClipboardFallback(cx *core.Scope, processItems func([]core.ClipboardItem, core.FrontmostAppInfo), src core.FrontmostAppInfo) {
	// 三路异步读取，等全部完成后合成
	type result struct {
		text  string
		uris  []string
		png   []byte
		imgOK bool
	}
	var r result
	var pending int

	done := func() {
		pending--
		if pending > 0 {
			return
		}
		// 全部三路都返回了，合成 ClipboardItem
		var reps []core.ClipboardRepresentation
		if r.text != "" {
			reps = append(reps, core.ClipboardRepresentation{
				Type: "public.utf8-plain-text",
				Data: []byte(r.text),
			})
		}
		for _, uri := range r.uris {
			reps = append(reps, core.ClipboardRepresentation{
				Type: "public.file-url",
				Data: []byte(uri),
			})
		}
		if r.imgOK && len(r.png) > 0 {
			reps = append(reps, core.ClipboardRepresentation{
				Type: "public.png",
				Data: r.png,
			})
		}
		if len(reps) == 0 {
			processItems(nil, src)
			return
		}
		items := []core.ClipboardItem{{Representations: reps}}
		processItems(items, src)
	}

	// 文本
	pending++
	cx.ReadClipboard(func(text string) {
		r.text = strings.TrimSpace(text)
		done()
	})

	// 文件
	pending++
	cx.ReadClipboardFiles(func(uris []string) {
		r.uris = uris
		done()
	})

	// 图片
	pending++
	cx.ReadClipboardImage(func(img core.ClipboardImage, ok bool, err error) {
		if ok && err == nil {
			r.png = img.PNG
			r.imgOK = true
		}
		done()
	})
}
