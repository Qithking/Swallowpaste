//go:build windows

package clipboard

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"testing"
	"unicode/utf16"
)

// utf16LE 把字符串编码为 UTF-16LE 字节（含尾 NUL）。
func utf16LE(s string) []byte {
	out := make([]byte, 0, (len(s)+1)*2)
	for _, u := range utf16.Encode([]rune(s)) {
		out = append(out, byte(u), byte(u>>8))
	}
	return append(out, 0, 0)
}

func TestDecodeCFUnicodeText(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"空输入", nil, ""},
		{"单字节", []byte{0x68}, ""},
		{"ascii 双 NUL 结尾", append(utf16LE("hi"), 0, 0), "hi"},
		{"中文", utf16LE("剪贴板"), "剪贴板"},
		{"尾随多个 NUL", append(utf16LE("ab"), 0, 0, 0, 0), "ab"},
	}
	for _, c := range cases {
		if got := decodeCFUnicodeText(c.data); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

// dropFiles 构造 DROPFILES 头（20 字节）+ 路径负载。
func dropFiles(offset uint32, fWide bool, body []byte) []byte {
	buf := make([]byte, 20)
	binary.LittleEndian.PutUint32(buf[0:4], offset)
	if fWide {
		binary.LittleEndian.PutUint32(buf[16:20], 1)
	}
	return append(buf, body...)
}

func TestDecodeCFHDrop(t *testing.T) {
	if got := decodeCFHDrop(nil); got != nil {
		t.Errorf("空输入应返回 nil, got %v", got)
	}
	if got := decodeCFHDrop(make([]byte, 10)); got != nil {
		t.Errorf("短于 DROPFILES 头应返回 nil, got %v", got)
	}
	// offset 越界
	bad := dropFiles(100, true, utf16LE("C:\\a.txt"))
	if got := decodeCFHDrop(bad); got != nil {
		t.Errorf("offset 越界应返回 nil, got %v", got)
	}
	// UTF-16 双路径
	body := append(append(utf16LE("C:\\a.txt"), utf16LE("C:\\b.txt")...), 0, 0)
	got := decodeCFHDrop(dropFiles(20, true, body))
	if len(got) != 2 || got[0] != "C:\\a.txt" || got[1] != "C:\\b.txt" {
		t.Errorf("UTF-16 路径列表解析错误: %v", got)
	}
	// ANSI 兜底分支
	ansi := []byte("C:\\a.txt\x00C:\\b.txt\x00\x00")
	got = decodeCFHDrop(dropFiles(20, false, ansi))
	if len(got) != 2 || got[0] != "C:\\a.txt" || got[1] != "C:\\b.txt" {
		t.Errorf("ANSI 路径列表解析错误: %v", got)
	}
}

// dib24bpp 构造 BITMAPINFOHEADER(40) + 24bpp 像素的 CF_DIB；topDown 时高度取负。
func dib24bpp(w, h int, topDown bool) []byte {
	hdr := make([]byte, 40)
	binary.LittleEndian.PutUint32(hdr[0:4], 40)
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(w))
	hh := int32(h)
	if topDown {
		hh = -hh
	}
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(hh))
	binary.LittleEndian.PutUint16(hdr[12:14], 1) // planes
	binary.LittleEndian.PutUint16(hdr[14:16], 24)
	row := ((w*3 + 3) / 4) * 4
	binary.LittleEndian.PutUint32(hdr[20:24], uint32(row*h))
	px := make([]byte, row*h)
	for i := range px {
		px[i] = byte(i%251 + 1)
	}
	return append(hdr, px...)
}

func pngSize(t *testing.T, data []byte) (int, int) {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("PNG 解码失败: %v", err)
	}
	b := img.Bounds()
	return b.Dx(), b.Dy()
}

func TestDecodeCFDib(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		ok   bool
	}{
		{"空输入", nil, false},
		{"短于头", make([]byte, 39), false},
		{"headerSize 不足 40", func() []byte {
			dib := dib24bpp(2, 2, false)
			binary.LittleEndian.PutUint32(dib[0:4], 20)
			return dib
		}(), false},
		{"宽为 0", dib24bpp(0, 2, false), false},
		{"宽超限", dib24bpp(32769, 2, false), false},
		{"2x2 bottom-up", dib24bpp(2, 2, false), true},
		{"2x2 top-down 负高", dib24bpp(2, 2, true), true},
		{"3x4", dib24bpp(3, 4, false), true},
	}
	for _, c := range cases {
		pngData, ok := decodeCFDib(c.data)
		if ok != c.ok {
			t.Errorf("%s: ok=%v want %v", c.name, ok, c.ok)
			continue
		}
		if !ok {
			continue
		}
		dx, dy := pngSize(t, pngData)
		wantW := int(int32(binary.LittleEndian.Uint32(c.data[4:8])))
		wantH := int(int32(binary.LittleEndian.Uint32(c.data[8:12])))
		if wantH < 0 {
			wantH = -wantH
		}
		if dx != wantW || dy != wantH {
			t.Errorf("%s: PNG 尺寸 %dx%d want %dx%d", c.name, dx, dy, wantW, wantH)
		}
	}
}

func TestExtractWindowsFormats(t *testing.T) {
	var out windowsFormatData
	if extractWindowsFormats("CF_UNKNOWN", nil, &out) {
		t.Error("未知格式应返回 false")
	}
	if !extractWindowsFormats("CF_UNICODETEXT", utf16LE("文本"), &out) || out.Text != "文本" {
		t.Errorf("CF_UNICODETEXT 分发错误: text=%q", out.Text)
	}
	out = windowsFormatData{}
	if !extractWindowsFormats("CF_TEXT", []byte("plain"), &out) || out.Text != "plain" {
		t.Errorf("CF_TEXT 分发错误: text=%q", out.Text)
	}
	out = windowsFormatData{}
	body := append(utf16LE("C:\\a.txt"), 0, 0)
	if !extractWindowsFormats("CF_HDROP", dropFiles(20, true, body), &out) || len(out.Paths) != 1 {
		t.Errorf("CF_HDROP 分发错误: paths=%v", out.Paths)
	}
	out = windowsFormatData{}
	if !extractWindowsFormats("CF_DIB", dib24bpp(2, 2, false), &out) || len(out.PNGData) == 0 {
		t.Error("CF_DIB 分发错误: PNGData 为空")
	}
	if _, img, err := image.Decode(bytes.NewReader(out.PNGData)); err != nil || img.Bounds().Dx() != 2 {
		t.Errorf("CF_DIB 产物应可解码: %v", err)
	}
	// 无效 DIB：格式识别返回 true，但不产出 PNG
	out = windowsFormatData{}
	if !extractWindowsFormats("CF_DIB", make([]byte, 10), &out) || len(out.PNGData) != 0 {
		t.Error("无效 DIB 应识别格式但不出 PNG")
	}
}
