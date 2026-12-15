// appicon_desktop.go 测试（r85）：.desktop 键解析、hicolor 图标查找顺序、扫描表构建
// （含 StartupWMClass 索引）。纯逻辑跨平台测试：t.TempDir 构造伪 .desktop 与伪图标
// 文件，不依赖 Linux 环境，macOS 本机即可验证 Linux 扫描核心。
package appicon

import (
	"os"
	"path/filepath"
	"testing"
)

// TestParseDesktopKeys 解析 [Desktop Entry] 节：Icon/StartupWMClass 提取正确，其余节
// （Desktop Action）不污染，注释与空行跳过。
func TestParseDesktopKeys(t *testing.T) {
	data := []byte(`[Desktop Entry]
Type=Application
# 注释行
Name=Firefox Web Browser
Icon=firefox
StartupWMClass=Navigator

[Desktop Action new-window]
Name=New Window
Icon=should-not-leak
`)
	icon, wm := parseDesktopKeys(data)
	if icon != "firefox" {
		t.Errorf("Icon = %q, want firefox", icon)
	}
	if wm != "Navigator" {
		t.Errorf("StartupWMClass = %q, want Navigator", wm)
	}

	// 无 StartupWMClass：返回空串
	icon, wm = parseDesktopKeys([]byte("[Desktop Entry]\nIcon=org.gnome.Nautilus\n"))
	if icon != "org.gnome.Nautilus" || wm != "" {
		t.Errorf("got (%q, %q), want (org.gnome.Nautilus, \"\")", icon, wm)
	}

	// 无 [Desktop Entry] 节（损坏文件）：全空
	icon, wm = parseDesktopKeys([]byte("[Other Section]\nIcon=x\n"))
	if icon != "" || wm != "" {
		t.Errorf("损坏文件应返回空串，got (%q, %q)", icon, wm)
	}
}

// TestResolveDesktopIcon hicolor 查找顺序（小尺寸优先）、pixmaps 兜底、名字带扩展名
// 剥离、绝对路径限 .png、SVG/XPM 跳过。
func TestResolveDesktopIcon(t *testing.T) {
	root := t.TempDir()
	dirs := []string{root}
	mk := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 多尺寸共存：按 hicolorSizes 顺序 32x32 最优先
	want32 := "icons/hicolor/32x32/apps/app.png"
	want48 := "icons/hicolor/48x48/apps/app.png"
	mk(want32, "png32")
	mk(want48, "png48")
	if got := resolveDesktopIcon(dirs, "app"); got != filepath.Join(root, want32) {
		t.Errorf("应优先 32x32，got %s", got)
	}

	// 仅大尺寸：回退命中
	mk("icons/hicolor/256x256/apps/big.png", "png256")
	if got := resolveDesktopIcon(dirs, "big"); got != filepath.Join(root, "icons/hicolor/256x256/apps/big.png") {
		t.Errorf("仅大尺寸应命中 256x256，got %s", got)
	}

	// pixmaps 兜底：icons 下无同名时查 pixmaps
	mk("pixmaps/legacy.png", "pngpix")
	if got := resolveDesktopIcon(dirs, "legacy"); got != filepath.Join(root, "pixmaps/legacy.png") {
		t.Errorf("pixmaps 兜底失败，got %s", got)
	}

	// 名字带扩展名（firefox.svg）：剥离后仍查 .png
	mk("icons/hicolor/48x48/apps/withext.png", "png")
	if got := resolveDesktopIcon(dirs, "withext.svg"); got != filepath.Join(root, "icons/hicolor/48x48/apps/withext.png") {
		t.Errorf("名字带扩展名应剥离后查找，got %s", got)
	}

	// 绝对路径 .png：直接返回
	abs := filepath.Join(root, "custom.png")
	mk("custom.png", "pngabs")
	if got := resolveDesktopIcon(dirs, abs); got != abs {
		t.Errorf("绝对路径应直接返回，got %s", got)
	}

	// 绝对路径 .svg：跳过
	if got := resolveDesktopIcon(dirs, filepath.Join(root, "icon.svg")); got != "" {
		t.Errorf("绝对路径 SVG 应返回空，got %s", got)
	}

	// 名字只存在 .svg：无 PNG 可查返回空
	mk("icons/hicolor/32x32/apps/only.svg", "svg")
	if got := resolveDesktopIcon(dirs, "only"); got != "" {
		t.Errorf("仅 SVG 应返回空，got %s", got)
	}

	// 空值：直接返回空
	if got := resolveDesktopIcon(dirs, ""); got != "" {
		t.Errorf("空 Icon 应返回空，got %s", got)
	}
}

// TestBuildScanTableFrom 扫描表构建：basename 键 + StartupWMClass 索引键、Icon 解析
// 失败不入表、子目录一层扫描。
func TestBuildScanTableFrom(t *testing.T) {
	root := t.TempDir()
	dirs := []string{root}
	appDir := filepath.Join(root, "applications")

	// 伪 PNG 图标（绝对路径形式）
	nautilusIcon := filepath.Join(root, "nautilus.png")
	if err := os.WriteFile(nautilusIcon, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}

	// hicolor 内的 firefox 图标（名字形式）
	fireIcon := filepath.Join(appDir, "..", "icons", "hicolor", "32x32", "apps", "firefox.png")
	if err := os.MkdirAll(filepath.Dir(fireIcon), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fireIcon, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}

	mk := func(rel, content string) {
		p := filepath.Join(appDir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// GTK 应用：_GTK_APPLICATION_ID 即 desktop basename（org.gnome.Nautilus）
	mk("org.gnome.Nautilus.desktop",
		"[Desktop Entry]\nType=Application\nName=Files\nIcon="+nautilusIcon+"\n")
	// WM_CLASS 应用：StartupWMClass 提供第二索引键
	mk("firefox.desktop",
		"[Desktop Entry]\nType=Application\nName=Firefox\nIcon=firefox\nStartupWMClass=Navigator\n")
	// 一层子目录内的 .desktop
	mk("kde/org.kde.kate.desktop",
		"[Desktop Entry]\nType=Application\nName=Kate\nIcon="+nautilusIcon+"\n")
	// Icon 解析失败（不存在的图标名）：不入表
	mk("broken.desktop",
		"[Desktop Entry]\nType=Application\nName=Broken\nIcon=no-such-icon-anywhere\n")

	m := buildScanTableFrom(dirs)
	if len(m) != 4 {
		t.Fatalf("表应有 4 个键（basename×3 + StartupWMClass×1），got %d: %v", len(m), m)
	}
	if m["org.gnome.Nautilus"] != nautilusIcon {
		t.Errorf("org.gnome.Nautilus = %q, want %q", m["org.gnome.Nautilus"], nautilusIcon)
	}
	if m["firefox"] != fireIcon {
		t.Errorf("firefox = %q, want %q", m["firefox"], fireIcon)
	}
	if m["Navigator"] != fireIcon {
		t.Errorf("StartupWMClass 索引键 Navigator = %q, want %q", m["Navigator"], fireIcon)
	}
	if m["org.kde.kate"] != nautilusIcon {
		t.Errorf("子目录 .desktop 未入表：org.kde.kate = %q", m["org.kde.kate"])
	}
	if _, exists := m["broken"]; exists {
		t.Error("Icon 解析失败的条目不应入表")
	}
}
