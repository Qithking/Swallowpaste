//go:build darwin

package clipboard

import (
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type foundationClassSet struct {
	nsurl, nsstring, autoreleasePool objc.ID
}

type foundationSelectorSet struct {
	urlWithString, stringWithUTF8String, path objc.SEL
	newPool, drain                            objc.SEL
	utf8String, lengthOfBytesUsingEncoding    objc.SEL
}

// Foundation 的 NSURL 能把 macOS 内核文件引用 URL（file:///.file/id=...）
// 解析为真实文件系统路径；open(2) 无法打开 /.file 别名（ENOTDIR），故这里
// 走 Foundation 而不是系统调用。
var foundationClasses = sync.OnceValue(func() foundationClassSet {
	// dlopen 失败时类查找返回 0，调用方按解析失败处理。
	_, _ = purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	return foundationClassSet{
		nsurl:           objc.ID(objc.GetClass("NSURL")),
		nsstring:        objc.ID(objc.GetClass("NSString")),
		autoreleasePool: objc.ID(objc.GetClass("NSAutoreleasePool")),
	}
})

// fileReferenceSel 缓存 Objective-C 选择器；RegisterName 需要全局锁，不宜
// 每次解析都重复注册。
var fileReferenceSel = sync.OnceValue(func() foundationSelectorSet {
	return foundationSelectorSet{
		urlWithString:              objc.RegisterName("URLWithString:"),
		stringWithUTF8String:       objc.RegisterName("stringWithUTF8String:"),
		path:                       objc.RegisterName("path"),
		newPool:                    objc.RegisterName("new"),
		drain:                      objc.RegisterName("drain"),
		utf8String:                 objc.RegisterName("UTF8String"),
		lengthOfBytesUsingEncoding: objc.RegisterName("lengthOfBytesUsingEncoding:"),
	}
})

// resolveFileReferencePath 用 Foundation 解析 /.file/id=... 内核文件引用
// 路径，返回真实的文件系统全路径；解析失败（文件已删除、路径非法等）返回
// 空串。普通路径不调用 Foundation，直接返回原值。
func resolveFileReferencePath(path string) string {
	if !strings.Contains(path, "/.file/id=") {
		return path
	}
	classes := foundationClasses()
	if classes.nsurl == 0 || classes.nsstring == 0 {
		return ""
	}
	sel := fileReferenceSel()

	// NSURL 便捷构造返回 autorelease 对象：放进私有池，避免 Go 线程上没有
	// 自动释放池时对象泄漏。
	var pool objc.ID
	if classes.autoreleasePool != 0 {
		pool = classes.autoreleasePool.Send(sel.newPool)
	}
	defer func() {
		if pool != 0 {
			pool.Send(sel.drain)
		}
	}()

	rawURL := "file://" + path
	str := classes.nsstring.Send(sel.stringWithUTF8String, rawURL)
	if str == 0 {
		return ""
	}
	url := classes.nsurl.Send(sel.urlWithString, str)
	if url == 0 {
		return ""
	}
	resolved := url.Send(sel.path)
	if resolved == 0 {
		return ""
	}
	ptr := objc.Send[*byte](resolved, sel.utf8String)
	if ptr == nil {
		return ""
	}
	n := objc.Send[uint](resolved, sel.lengthOfBytesUsingEncoding, uint(4))
	return string(unsafe.Slice(ptr, n))
}
