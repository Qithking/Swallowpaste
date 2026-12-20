//go:build windows

package appicon

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"
)

var (
	procExtractIconExW = shell32.NewProc("ExtractIconExW")
	procGetObjectW     = gdi32.NewProc("GetObjectW")
)

// diagBitmap 对应 Win32 BITMAP，用于读取 hbmColor 真实高度的正负
type diagBitmap struct {
	Type, Width, Height, WidthBytes int32
	Planes, BitsPixel               uint16
	Bits                            uintptr
}

// TestWindowsIconExtractDiag 逐环节复现提取链，定位图标拿不到的真实断点
func TestWindowsIconExtractDiag(t *testing.T) {
	windir := os.Getenv("WINDIR")
	exes := []string{
		filepath.Join(windir, "System32", "notepad.exe"),
		filepath.Join(windir, "explorer.exe"),
		filepath.Join(windir, "System32", "cmd.exe"),
	}
	probed := 0
	for _, exe := range exes {
		if _, err := os.Stat(exe); err != nil {
			t.Logf("跳过 %s: %v", exe, err)
			continue
		}
		probed++
		diagExe(t, exe)
	}
	if probed == 0 {
		t.Fatal("未探测到任何带图标的系统 exe，取证无效")
	}
}

func diagExe(t *testing.T, exe string) {
	t.Helper()
	t.Logf("========== %s ==========", exe)

	w, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		t.Errorf("UTF16 转换失败: %v", err)
		return
	}

	t.Logf("[a] SHDefExtractIconW 尺寸扫描:")
	for _, sz := range []uint32{16, 32, 48, 256} {
		var hi uintptr
		hr, _, _ := shDefExtractIconW.Call(uintptr(unsafe.Pointer(w)), 0, 0,
			uintptr(unsafe.Pointer(&hi)), 0, uintptr(sz))
		if hi != 0 {
			destroyIcon.Call(hi)
		}
		t.Logf("      size=%-3d hr=0x%08X hIcon=0x%X", sz, uint32(hr), hi)
	}

	var hIcon uintptr
	hr, _, _ := shDefExtractIconW.Call(uintptr(unsafe.Pointer(w)), 0, 0,
		uintptr(unsafe.Pointer(&hIcon)), 0, uintptr(uint32(iconSize)))
	t.Logf("[b] 现行请求 size=%d -> hr=0x%08X hIcon=0x%X", iconSize, uint32(hr), hIcon)
	if hIcon == 0 {
		n, _, _ := procExtractIconExW.Call(uintptr(unsafe.Pointer(w)), ^uintptr(0), 0, 0, 0)
		t.Errorf("断点在 [b]：SHDefExtractIconW 取不到 HICON，对照 ExtractIconExW 图标计数=%d（%s）", n, exe)
		return
	}
	defer destroyIcon.Call(hIcon)

	var ii iconInfo
	r, _, _ := getIconInfo.Call(hIcon, uintptr(unsafe.Pointer(&ii)))
	t.Logf("[c] GetIconInfo r=%d fIcon=%d hbmMask=0x%X hbmColor=0x%X", r, ii.fIcon, ii.hbmMask, ii.hbmColor)
	if r == 0 {
		t.Errorf("断点在 [c]：GetIconInfo 失败（%s）", exe)
		return
	}
	defer deleteObject.Call(ii.hbmMask)
	defer deleteObject.Call(ii.hbmColor)
	if ii.hbmColor == 0 {
		t.Errorf("断点在 [c]：hbmColor=0，单色掩码图标未处理（%s）", exe)
		return
	}

	hdc, _, _ := createCompatibleDC.Call(0)
	t.Logf("[d] CreateCompatibleDC(NULL) hdc=0x%X", hdc)
	if hdc == 0 {
		t.Errorf("断点在 [d]：CreateCompatibleDC 返回 0，无桌面会话（%s）", exe)
		return
	}
	defer deleteDC.Call(hdc)

	var bm diagBitmap
	procGetObjectW.Call(ii.hbmColor, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
	t.Logf("[e] GetObject(hbmColor) w=%d h=%d bpp=%d  <- h 为负即 top-down", bm.Width, bm.Height, bm.BitsPixel)

	var bmi bitmapInfoHeader
	bmi.Size = uint32(unsafe.Sizeof(bmi))
	bmi.Planes, bmi.BitCount = 1, 32
	getDIBits.Call(hdc, ii.hbmColor, 0, 0, 0, uintptr(unsafe.Pointer(&bmi)), dibRGBColors)
	t.Logf("[f] GetDIBits(header) w=%d h=%d compression=%d bitCount=%d", bmi.Width, bmi.Height, bmi.Compression, bmi.BitCount)
	t.Logf("[g] 现行守卫 `if w<=0 || h<=0 { return nil }` 命中? %v   *** 核心结论行 ***",
		bmi.Width <= 0 || bmi.Height <= 0)

	data := extractIconPNG(exe, iconSize)
	t.Logf("[h] extractIconPNG 现行实现产出 len=%d", len(data))
	if len(data) == 0 {
		t.Errorf("断点确认在提取链：现行实现产出为空（%s）", exe)
		return
	}
	// 现行代码能出图，说明断点不在提取链
	t.Logf("[i] pngFromExe 产出 len=%d", len(pngFromExe(exe)))
}

// TestWindowsIDShapeHypothesis 验证非 exe 形态的 ID 是否必然取不到图标（H1）
func TestWindowsIDShapeHypothesis(t *testing.T) {
	for _, id := range []string{"Chrome", "Microsoft.WindowsTerminal_8wekyb3d8bbwe!App", "notepad"} {
		if b := pngFromExe(id); b != nil {
			t.Errorf("意外：非 exe 路径的 ID %q 竟然取到了图标", id)
			continue
		}
		t.Logf("ID=%-45q -> pngFromExe=nil（扩展名检查直接拒掉）", id)
	}
}
