//go:build windows

package appicon

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"
)

var procExtractIconExW = shell32.NewProc("ExtractIconExW")

// TestPNGFromExeRejectsNonExe 验证非 exe 标识（UWP AUMID、错误扩展名、空串）被扩展名守卫直接拒掉，不进入系统调用
func TestPNGFromExeRejectsNonExe(t *testing.T) {
	for _, id := range []string{
		"Microsoft.WindowsCalculator_8wekyb3d8bbwe!App",
		filepath.Join(os.Getenv("WINDIR"), "System32", "shell32.dll"),
		"",
	} {
		if got := pngFromExe(id); got != nil {
			t.Errorf("%q 应返回 nil，实际产出 %d 字节", id, len(got))
		}
	}
}

// TestWindowsIconExtractDiag 逐环节复现提取链，并断言产出为可解码的非空图标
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

	var hIcon uintptr
	hr, _, _ := shDefExtractIconW.Call(uintptr(unsafe.Pointer(w)), 0, 0,
		uintptr(unsafe.Pointer(&hIcon)), 0, uintptr(uint32(iconSize)))
	t.Logf("[b] SHDefExtractIconW size=%d -> hr=0x%08X hIcon=0x%X", iconSize, uint32(hr), hIcon)
	if hIcon == 0 {
		n, _, _ := procExtractIconExW.Call(uintptr(unsafe.Pointer(w)), ^uintptr(0), 0, 0, 0)
		t.Errorf("断点在 [b]：取不到 HICON，对照 ExtractIconExW 图标计数=%d（%s）", n, exe)
		return
	}
	defer destroyIcon.Call(hIcon)

	var ii iconInfo
	if r, _, _ := getIconInfo.Call(hIcon, uintptr(unsafe.Pointer(&ii))); r == 0 || ii.hbmColor == 0 {
		t.Errorf("断点在 [c]：GetIconInfo r 或 hbmColor 异常（%s）", exe)
		return
	}
	defer deleteObject.Call(ii.hbmMask)
	defer deleteObject.Call(ii.hbmColor)

	var bm winBitmap
	if r, _, _ := getObjectW.Call(ii.hbmColor, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); r == 0 {
		t.Errorf("断点在 [e]：GetObject 失败（%s）", exe)
		return
	}
	t.Logf("[e] GetObject(hbmColor) w=%d h=%d bpp=%d", bm.Width, bm.Height, bm.BitsPixel)

	data := extractIconPNG(exe, iconSize)
	t.Logf("[h] extractIconPNG 产出 len=%d", len(data))
	if len(data) == 0 {
		t.Errorf("断点确认在提取链：产出为空（%s）", exe)
		return
	}

	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Errorf("产出的 PNG 无法解码: %v", err)
		return
	}
	b := img.Bounds()
	ink, opaque := inkStats(img)
	t.Logf("[i] 解码后 %dx%d 有色像素=%d 非透明像素=%d", b.Dx(), b.Dy(), ink, opaque)
	if ink == 0 || opaque == 0 {
		t.Errorf("图标为全空白（有色=%d 非透明=%d），修复未真正生效（%s）", ink, opaque, exe)
	}
	if b.Dx() != iconSize || b.Dy() != iconSize {
		t.Errorf("尺寸应为 %dx%d，实际 %dx%d", iconSize, iconSize, b.Dx(), b.Dy())
	}
	// 顶行与底行都应有内容过渡；仅底行有色说明上下颠倒
	top, bottom := rowInk(img, b.Min.Y), rowInk(img, b.Max.Y-1)
	t.Logf("[j] 顶行有色=%v 底行有色=%v", top, bottom)
	if !top && bottom {
		t.Errorf("图标上下颠倒（顶行全空、底行有色）：%s", exe)
	}
}

func inkStats(img image.Image) (ink, opaque int) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bb, a := img.At(x, y).RGBA()
			if r|g|bb != 0 {
				ink++
			}
			if a != 0 {
				opaque++
			}
		}
	}
	return ink, opaque
}

// rowInk 判断某一行是否存在有色像素，用于识别上下颠倒
func rowInk(img image.Image, y int) bool {
	b := img.Bounds()
	for x := b.Min.X; x < b.Max.X; x++ {
		r, g, bb, _ := img.At(x, y).RGBA()
		if r|g|bb != 0 {
			return true
		}
	}
	return false
}
