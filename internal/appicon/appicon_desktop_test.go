// appicon_desktop.go 测试（r85）：.desktop 键解析、hicolor 图标查找顺序、扫描表构建（含 StartupWMClass 索引）；纯逻辑跨平台测试，用 t.TempDir 构造伪 .desktop 与伪图标文件，macOS 本机即可验证 Linux 扫描核心。
package appicon

import (
	"os"
	"path/filepath"
	"testing"
)

// TestParseDesktopKeys 解析 [Desktop Entry] 节：Icon/StartupWMClass 提取正确，其余节（Desktop Action）不污染，注释与空行跳过。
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

	icon, wm = parseDesktopKeys([]byte("[Desktop Entry]\nIcon=org.gnome.Nautilus\n"))
	if icon != "org.gnome.Nautilus" || wm != "" {
		t.Errorf("got (%q, %q), want (org.gnome.Nautilus, \"\")", icon, wm)
	}

	icon, wm = parseDesktopKeys([]byte("[Other Section]\nIcon=x\n"))
	if icon != "" || wm != "" {
		t.Errorf("损坏文件应返回空串，got (%q, %q)", icon, wm)
	}
}

// TestResolveDesktopIcon hicolor 查找顺序（小尺寸优先）、pixmaps 兜底、名字带扩展名剥离、绝对路径限 .png、SVG/XPM 跳过。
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

	want32 := "icons/hicolor/32x32/apps/app.png"
	want48 := "icons/hicolor/48x48/apps/app.png"
	mk(want32, "png32")
	mk(want48, "png48")
	if got := resolveDesktopIcon(dirs, "app"); got != filepath.Join(root, want32) {
		t.Errorf("应优先 32x32，got %s", got)
	}

	mk("icons/hicolor/256x256/apps/big.png", "png256")
	if got := resolveDesktopIcon(dirs, "big"); got != filepath.Join(root, "icons/hicolor/256x256/apps/big.png") {
		t.Errorf("仅大尺寸应命中 256x256，got %s", got)
	}

	mk("pixmaps/legacy.png", "pngpix")
	if got := resolveDesktopIcon(dirs, "legacy"); got != filepath.Join(root, "pixmaps/legacy.png") {
		t.Errorf("pixmaps 兜底失败，got %s", got)
	}

	mk("icons/hicolor/48x48/apps/withext.png", "png")
	if got := resolveDesktopIcon(dirs, "withext.svg"); got != filepath.Join(root, "icons/hicolor/48x48/apps/withext.png") {
		t.Errorf("名字带扩展名应剥离后查找，got %s", got)
	}

	abs := filepath.Join(root, "custom.png")
	mk("custom.png", "pngabs")
	if got := resolveDesktopIcon(dirs, abs); got != abs {
		t.Errorf("绝对路径应直接返回，got %s", got)
	}

	if got := resolveDesktopIcon(dirs, filepath.Join(root, "icon.svg")); got != "" {
		t.Errorf("绝对路径 SVG 应返回空，got %s", got)
	}

	mk("icons/hicolor/32x32/apps/only.svg", "svg")
	if got := resolveDesktopIcon(dirs, "only"); got != "" {
		t.Errorf("仅 SVG 应返回空，got %s", got)
	}

	if got := resolveDesktopIcon(dirs, ""); got != "" {
		t.Errorf("空 Icon 应返回空，got %s", got)
	}
}

// TestBuildScanTableFrom 扫描表构建：basename 键 + StartupWMClass 索引键、Icon 解析失败不入表、子目录一层扫描。
func TestBuildScanTableFrom(t *testing.T) {
	root := t.TempDir()
	dirs := []string{root}
	appDir := filepath.Join(root, "applications")

	nautilusIcon := filepath.Join(root, "nautilus.png")
	if err := os.WriteFile(nautilusIcon, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}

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
	mk("firefox.desktop",
		"[Desktop Entry]\nType=Application\nName=Firefox\nIcon=firefox\nStartupWMClass=Navigator\n")
	mk("kde/org.kde.kate.desktop",
		"[Desktop Entry]\nType=Application\nName=Kate\nIcon="+nautilusIcon+"\n")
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
