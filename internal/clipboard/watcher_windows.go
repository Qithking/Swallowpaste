//go:build windows

package clipboard

import (
	"errors"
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
	procPostQuitMessage               = clipUser32.NewProc("PostQuitMessage")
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
	// WM_APP_STOP 触发 wndProc 调 PostQuitMessage 产生 WM_QUIT（MSDN 规定的合规停止路径）。
	WM_APP_STOP = 0x8001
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

// winWatcher 是 Windows 平台的剪贴板事件监听器，事件独占（启动成功后轮询停止）。
type winWatcher struct {
	mu       sync.Mutex
	hwnd     uintptr
	stopped  bool
	onChange func()
	stopOnce sync.Once
}

// newPlatformWatcher 创建 Windows 剪贴板监听器。
func newPlatformWatcher() clipboardWatcher {
	return &winWatcher{}
}

// Start 同步创建监听窗口并注册剪贴板监听：成功返回 nil（事件独占），失败返回 error 由 StartPoller 回退轮询。
// 窗口创建与消息循环必须同线程，故在锁定 OS 线程的 goroutine 内创建，经就绪 channel 等待结果。
func (w *winWatcher) Start(cx *core.Scope, onChange func()) error {
	w.mu.Lock()
	w.onChange = onChange
	w.mu.Unlock()
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		hwnd, err := w.setupWindow()
		if err != nil {
			ready <- err
			return
		}
		ready <- nil
		w.messageLoop(hwnd)
	}()
	return <-ready
}

// setupWindow 注册窗口类、创建 message-only 窗口并注册剪贴板格式监听（锁定 OS 线程上调用）。
func (w *winWatcher) setupWindow() (uintptr, error) {
	className, _ := syscall.UTF16PtrFromString("SwallowpasteClipboardWatcher")
	wc := wndClassExW{
		Size:      uint32(unsafe.Sizeof(wndClassExW{})),
		WndProc:   syscall.NewCallback(w.wndProc),
		ClassName: className,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, ok := w.createClipboardWindow(className)
	if !ok {
		return 0, errors.New("clipboard: create clipboard window failed")
	}
	if r, _, _ := procAddClipboardFormatListener.Call(hwnd); r == 0 {
		procDestroyWindow.Call(hwnd)
		return 0, errors.New("clipboard: AddClipboardFormatListener failed")
	}
	return hwnd, nil
}

// messageLoop 在窗口所属线程泵消息；GetMessageW 仅 >0 继续（MSDN：0=WM_QUIT、-1=错误均退出，
// 避免窗口被外部销毁后持续 -1 忙循环）。
func (w *winWatcher) messageLoop(hwnd uintptr) {
	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			procRemoveClipboardFormatListener.Call(hwnd)
			procDestroyWindow.Call(hwnd)
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// createClipboardWindow 与 Stop 用同一把锁序列化「停止检查/窗口发布」：
// 消灭 hwnd 就绪前 Stop 导致消息循环永久阻塞的泄漏路径。
func (w *winWatcher) createClipboardWindow(className *uint16) (uintptr, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return 0, false
	}
	title, _ := syscall.UTF16PtrFromString("")
	mod, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, _ := procCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)),
		0, 0, 0, 0, 0, HWND_MESSAGE, 0, mod, 0,
	)
	w.hwnd = hwnd
	return hwnd, hwnd != 0
}

// wndProc 处理窗口消息：WM_CLIPBOARDUPDATE 触发 onChange，WM_APP_STOP 产生 WM_QUIT 结束循环。
func (w *winWatcher) wndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case WM_CLIPBOARDUPDATE:
		fireOnChange(&w.mu, &w.onChange)
	case WM_APP_STOP:
		// wndProc 运行在窗口所属线程，此处调 PostQuitMessage 是 MSDN 规定的 WM_QUIT 合规产生方式
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return r
}

// Stop 停止监听：清空 onChange 防止后续 WM_CLIPBOARDUPDATE 调用已失效的回调；窗口已就绪则投递 WM_APP_STOP，未就绪则置 stopped 由 run 在创建前检查退出。
func (w *winWatcher) Stop() {
	w.stopOnce.Do(func() {
		w.mu.Lock()
		w.stopped = true
		w.onChange = nil // 清空回调：Stop 后 wndProc 可能仍收到 WM_CLIPBOARDUPDATE，置 nil 使 fireOnChange 跳过
		hwnd := w.hwnd
		w.mu.Unlock()
		if hwnd != 0 {
			procPostMessageW.Call(hwnd, WM_APP_STOP, 0, 0)
		}
	})
}
