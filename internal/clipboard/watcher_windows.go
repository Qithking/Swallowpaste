//go:build windows

// Windows 事件驱动剪贴板监听（文档第 12 项）：
// 创建隐藏消息窗口，用 AddClipboardFormatListener 注册，
// 在窗口消息循环中监听 WM_CLIPBOARDUPDATE，替代纯轮询压低常驻 CPU。
package clipboard

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"
)

var (
	clipUser32   = syscall.NewLazyDLL("user32.dll")
	clipKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procAddClipboardFormatListener    = clipUser32.NewProc("AddClipboardFormatListener")
	procRemoveClipboardFormatListener = clipUser32.NewProc("RemoveClipboardFormatListener")
	procCreateWindowExW               = clipUser32.NewProc("CreateWindowExW")
	procRegisterClassExW              = clipUser32.NewProc("RegisterClassExW")
	procDefWindowProcW                = clipUser32.NewProc("DefWindowProcW")
	procGetMessageW                   = clipUser32.NewProc("GetMessageW")
	procTranslateMessage              = clipUser32.NewProc("TranslateMessage")
	procDispatchMessageW              = clipUser32.NewProc("DispatchMessageW")
	procPostMessageW                  = clipUser32.NewProc("PostMessageW")
	procDestroyWindow                 = clipUser32.NewProc("DestroyWindow")
	procGetModuleHandleW              = clipKernel32.NewProc("GetModuleHandleW")
)

const (
	// WM_CLIPBOARDUPDATE 是剪贴板内容变化通知消息（Windows Vista+）。
	WM_CLIPBOARDUPDATE = 0x031D
	// HWND_MESSAGE 使窗口成为 message-only 窗口，不可见、不接收用户输入。
	HWND_MESSAGE = ^uintptr(0)
	// WM_QUIT 让 GetMessageW 返回 0，终止消息循环。
	WM_QUIT = 0x0012
)

// wndClassExW 是 RegisterClassExW 的参数结构。
type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	CbClsExtra int32
	CbWndExtra int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

// msg 是 GetMessageW/DispatchMessageW 的消息结构。
type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

// winWatcher 是 Windows 平台的剪贴板事件监听器。
type winWatcher struct {
	mu       sync.Mutex
	hwnd     uintptr
	onChange func()
	done     chan struct{}
	stopOnce sync.Once
}

// newPlatformWatcher 创建 Windows 剪贴板监听器。
func newPlatformWatcher() clipboardWatcher {
	return &winWatcher{done: make(chan struct{})}
}

// Start 在独立 OS 线程上创建隐藏消息窗口并运行消息循环，监听 WM_CLIPBOARDUPDATE。
// onChange 在检测到剪贴板变化时调用（由调用方负责 post 到引擎 goroutine）。
func (w *winWatcher) Start(cx *core.Scope, onChange func()) {
	w.mu.Lock()
	w.onChange = onChange
	w.mu.Unlock()
	go w.run()
}

// run 在锁定的 OS 线程上创建窗口并运行消息循环。
func (w *winWatcher) run() {
	// Windows 窗口和消息循环必须在其创建的线程上运行。
	// LockOSThread 确保 goroutine 不迁移到其他线程；此 goroutine 永不解锁，随进程退出而终止。
	runtime.LockOSThread()

	// 注册窗口类
	className, _ := syscall.UTF16PtrFromString("SwallowpasteClipboardWatcher")
	wc := wndClassExW{
		Size:      uint32(unsafe.Sizeof(wndClassExW{})),
		WndProc:   syscall.NewCallback(w.wndProc),
		ClassName: className,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	// 创建 message-only 隐藏窗口
	title, _ := syscall.UTF16PtrFromString("")
	mod, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, _ := procCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)),
		0, 0, 0, 0, 0, HWND_MESSAGE, 0, mod, 0,
	)
	if hwnd == 0 {
		return
	}
	w.mu.Lock()
	w.hwnd = hwnd
	w.mu.Unlock()

	// 注册剪贴板格式监听器
	procAddClipboardFormatListener.Call(hwnd)

	// 消息循环
	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 { // WM_QUIT
			procRemoveClipboardFormatListener.Call(hwnd)
			procDestroyWindow.Call(hwnd)
			return
		}
		// 检查停止信号（非阻塞）：done 关闭时退出循环
		select {
		case <-w.done:
			procRemoveClipboardFormatListener.Call(hwnd)
			procDestroyWindow.Call(hwnd)
			return
		default:
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// wndProc 处理窗口消息：WM_CLIPBOARDUPDATE 时触发 onChange。
func (w *winWatcher) wndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	if message == WM_CLIPBOARDUPDATE {
		w.mu.Lock()
		cb := w.onChange
		w.mu.Unlock()
		if cb != nil {
			cb()
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return r
}

// Stop 停止监听：向窗口发送 WM_QUIT 让消息循环退出。
func (w *winWatcher) Stop() {
	w.stopOnce.Do(func() {
		close(w.done)
		w.mu.Lock()
		hwnd := w.hwnd
		w.mu.Unlock()
		if hwnd != 0 {
			// PostMessageW 向窗口所属线程的消息队列发送 WM_QUIT（PostQuitMessage 只发当前线程）。
			procPostMessageW.Call(hwnd, WM_QUIT, 0, 0)
		}
	})
}
