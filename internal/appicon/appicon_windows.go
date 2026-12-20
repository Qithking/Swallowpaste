//go:build windows

// Package appicon 的 Windows 实现：从 exe 资源提取主图标转 PNG。链路：缓存（路径哈希键）→ SHDefExtractIconW 32px HICON → GetIconInfo + GetDIBits 读 BGRA 像素 → NRGBA 转 PNG → 落缓存。全程同步系统调用无子进程毫秒级，渲染路径可安全调用。
package appicon

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	shell32           = syscall.NewLazyDLL("shell32.dll")
	shDefExtractIconW = shell32.NewProc("SHDefExtractIconW")

	user32      = syscall.NewLazyDLL("user32.dll")
	getIconInfo = user32.NewProc("GetIconInfo")
	destroyIcon = user32.NewProc("DestroyIcon")

	gdi32              = syscall.NewLazyDLL("gdi32.dll")
	createCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	deleteDC           = gdi32.NewProc("DeleteDC")
	getObjectW         = gdi32.NewProc("GetObjectW")
	selectObject       = gdi32.NewProc("SelectObject")
	getDIBits          = gdi32.NewProc("GetDIBits")
	deleteObject       = gdi32.NewProc("DeleteObject")
)

// iconSize 提取尺寸（行首图标源素材，与 macOS PNG 的 32px 缩放一致，UI 侧按 16pt 渲染）。
const iconSize = 32

const dibRGBColors = 0 // DIB_RGB_COLORS

// iconInfo 对应 Windows ICONINFO 结构（BOOL + 两个 DWORD 热点 + 掩码/彩色位图句柄）。
type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  uintptr
	hbmColor uintptr
}

// winBitmap 对应 Win32 BITMAP，取图标色位图的真实宽高与位深
type winBitmap struct {
	Type, Width, Height, WidthBytes int32
	Planes, BitsPixel               uint16
	Bits                            uintptr
}

// bitmapInfoHeader 对应 Windows BITMAPINFOHEADER（40 字节，字段均 4 字节无对齐问题）。
type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// iconCachePath exe 路径对应的缓存 PNG 路径（键为路径哈希）；解析失败返回 ""。
func iconCachePath(src string) string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, cacheDirName, iconCacheKey(src)+".png")
}

// buildScanTable Windows 空占位（WarmupAll 短路、图标走 exe 提取），满足编译期引用。
func buildScanTable() map[string]string { return nil }

// warmScan Windows 无扫描（图标走 exe 提取），满足编译期引用。
func warmScan() ([]AppEntry, map[string]string) { return nil, nil }

// pngFromDesktop Windows 占位（编译期符号，运行时 PNG() 的 Linux 分发不可达）。
func pngFromDesktop(id string) []byte {
	return nil
}

// pngFromExe 从 exe 提取应用图标 PNG 字节；非 exe 路径（UWP AUMID 等）或提取失败返回 nil。
func pngFromExe(src string) []byte {
	if !strings.EqualFold(filepath.Ext(src), ".exe") {
		return nil
	}
	// 缓存命中直接返回（跨启动复用）
	dst := iconCachePath(src)
	if dst == "" {
		return nil
	}
	if data, err := os.ReadFile(dst); err == nil && len(data) > 0 {
		return data
	}

	data := extractIconPNG(src, iconSize)
	if len(data) == 0 {
		return nil
	}
	// 落缓存（失败不影响本次返回）
	if os.MkdirAll(filepath.Dir(dst), 0o755) == nil {
		_ = os.WriteFile(dst, data, 0o600)
	}
	return data
}

// extractIconPNG 提取 exe 主图标（索引 0）并转 PNG 字节；失败返回 nil。
func extractIconPNG(exe string, size int) []byte {
	wpath, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		return nil
	}
	// SHDefExtractIconW：nIconSize 低字=大图标请求尺寸；S_OK/S_FALSE 才可能产出可用 HICON
	var hIcon uintptr
	if hr, _, _ := shDefExtractIconW.Call(uintptr(unsafe.Pointer(wpath)), 0, 0,
		uintptr(unsafe.Pointer(&hIcon)), 0, uintptr(uint32(size))); hr != 0 && hr != 1 {
		return nil
	}
	if hIcon == 0 {
		return nil
	}
	defer destroyIcon.Call(hIcon)

	var ii iconInfo
	if r, _, _ := getIconInfo.Call(hIcon, uintptr(unsafe.Pointer(&ii))); r == 0 {
		return nil
	}
	if ii.hbmColor == 0 {
		deleteObject.Call(ii.hbmMask)
		return nil
	}
	defer deleteObject.Call(ii.hbmMask)
	defer deleteObject.Call(ii.hbmColor)

	hdc, _, _ := createCompatibleDC.Call(0)
	if hdc == 0 {
		return nil
	}
	defer deleteDC.Call(hdc)

	// 实机验证需先把位图选入 DC 否则 GetDIBits 一律失败（与 MSDN「不得选入」相反，勿按文档改回）；尺寸以 GetObject 为准（header 探测不可靠）
	var bm winBitmap
	if r, _, _ := getObjectW.Call(ii.hbmColor, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); r == 0 {
		return nil
	}
	w, h := int(bm.Width), int(bm.Height)
	if h < 0 {
		h = -h // top-down 位图负高归一化
	}
	if w <= 0 || h <= 0 {
		return nil
	}
	prev, _, _ := selectObject.Call(hdc, ii.hbmColor)
	defer selectObject.Call(hdc, prev)

	// 负高表示请求 top-down BGRA，与 image.NRGBA 行序一致
	bmi := bitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(w), Height: -int32(h),
		Planes: 1, BitCount: 32,
	}
	pix := make([]byte, w*h*4)
	if r, _, _ := getDIBits.Call(hdc, ii.hbmColor, 0, uintptr(h), uintptr(unsafe.Pointer(&pix[0])),
		uintptr(unsafe.Pointer(&bmi)), dibRGBColors); r == 0 {
		return nil
	}

	// BGRA → RGBA（非预乘）；无 alpha 的旧式图标兜底为不透明
	hasAlpha := false
	for i := 3; i < len(pix); i += 4 {
		if pix[i] != 0 {
			hasAlpha = true
			break
		}
	}
	for i := 0; i < len(pix); i += 4 {
		pix[i], pix[i+2] = pix[i+2], pix[i]
		if !hasAlpha {
			pix[i+3] = 0xff
		}
	}

	img := &image.NRGBA{Pix: pix, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return nil
	}
	return buf.Bytes()
}
