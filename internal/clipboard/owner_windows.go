//go:build windows

// 剪贴板写入者进程（owner）查询：前台快照在「写入者≠前台应用」场景（RDP 等远程剪贴板同步）会记成上次前台应用，owner 才是真正写入剪贴板的进程。
package clipboard

import (
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"
)

var (
	ownerVersionDLL              = syscall.NewLazyDLL("version.dll")
	procGetClipboardOwner        = clipUser32.NewProc("GetClipboardOwner")
	procGetWindowThreadProcessID = clipUser32.NewProc("GetWindowThreadProcessId")
	procOwnerOpenProcess         = clipKernel32.NewProc("OpenProcess")
	procOwnerQueryFullImageName  = clipKernel32.NewProc("QueryFullProcessImageNameW")
	procOwnerCloseHandle         = clipKernel32.NewProc("CloseHandle")
	procOwnerFileVersionInfoSize = ownerVersionDLL.NewProc("GetFileVersionInfoSizeW")
	procOwnerFileVersionInfo     = ownerVersionDLL.NewProc("GetFileVersionInfoW")
	procOwnerVerQueryValue       = ownerVersionDLL.NewProc("VerQueryValueW")
)

// processQueryLimitedInformation 仅查询进程基本信息的最低权限（不受 UWP 拒绝影响）。
const processQueryLimitedInformation = 0x1000

// ownerNames exe 路径 → 显示名缓存（owner 查询在事件处理热路径上，避免重复读版本资源）。
var ownerNames = struct {
	sync.Mutex
	m map[string]string
}{m: map[string]string{}}

// clipboardOwnerApp 返回当前剪贴板 owner 窗口所属进程的应用信息；无 owner 或路径不可得返回零值（调用方回退前台快照）。
func clipboardOwnerApp() core.FrontmostAppInfo {
	hwnd, _, _ := procGetClipboardOwner.Call()
	if hwnd == 0 {
		return core.FrontmostAppInfo{}
	}
	var pid uint32
	procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return core.FrontmostAppInfo{}
	}
	path := ownerProcessPath(pid)
	if path == "" {
		return core.FrontmostAppInfo{}
	}
	return core.FrontmostAppInfo{ID: path, Name: ownerAppName(path), PID: int(pid)}
}

// ownerProcessPath 进程可执行文件完整路径（QueryFullProcessImageNameW），失败返回 ""。
func ownerProcessPath(pid uint32) string {
	h, _, _ := procOwnerOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer procOwnerCloseHandle.Call(h)
	buf := make([]uint16, syscall.MAX_LONG_PATH)
	size := uint32(len(buf))
	if r, _, _ := procOwnerQueryFullImageName.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:size])
}

// ownerAppName exe 显示名：版本资源 FileDescription 优先，回退文件名去扩展名，结果缓存。
func ownerAppName(path string) string {
	ownerNames.Lock()
	defer ownerNames.Unlock()
	if name, ok := ownerNames.m[path]; ok {
		return name
	}
	name := ownerFileDescription(path)
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	ownerNames.m[path] = name
	return name
}

// ownerFileDescription 读 exe 版本资源的 FileDescription（首个语言），无则 ""。
func ownerFileDescription(path string) string {
	file, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	size, _, _ := procOwnerFileVersionInfoSize.Call(uintptr(unsafe.Pointer(file)), 0)
	if size == 0 {
		return ""
	}
	data := make([]byte, size)
	if r, _, _ := procOwnerFileVersionInfo.Call(uintptr(unsafe.Pointer(file)), 0, size, uintptr(unsafe.Pointer(&data[0]))); r == 0 {
		return ""
	}
	var block unsafe.Pointer
	var n uint32
	if r, _, _ := procOwnerVerQueryValue.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(ownerWide(`\VarFileInfo\Translation`))),
		uintptr(unsafe.Pointer(&block)), uintptr(unsafe.Pointer(&n))); r == 0 || n < 4 {
		return ""
	}
	lang, codepage := *(*uint16)(block), *(*uint16)(unsafe.Add(block, 2))
	key := `\StringFileInfo\` + ownerHex4(lang) + ownerHex4(codepage) + `\FileDescription`
	if r, _, _ := procOwnerVerQueryValue.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(ownerWide(key))),
		uintptr(unsafe.Pointer(&block)), uintptr(unsafe.Pointer(&n))); r == 0 || n == 0 {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(unsafe.Slice((*uint16)(block), n)))
}

// ownerWide 字符串转 UTF-16 指针（版本资源 API 的 LPCWSTR 入参）。
func ownerWide(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

// ownerHex4 v 为四位小写十六进制（版本资源语言/码页路径段）。
func ownerHex4(v uint16) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[v>>12], digits[v>>8&0xf], digits[v>>4&0xf], digits[v&0xf]})
}
