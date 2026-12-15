// Package appicon 的 Linux .desktop 图标解析核心：纯逻辑、无平台专属 API，
// 跨平台编译以便单测复用（r85）。扫描链：XDG 数据目录 applications 下收集
// .desktop → 解析 [Desktop Entry] 的 Icon=/StartupWMClass= → Icon 按 hicolor
// 主题解析为 PNG 绝对路径 → 表键为 desktop 文件 basename 与 StartupWMClass。
package appicon

import (
	"os"
	"path/filepath"
	"strings"
)

// desktopDirs XDG 数据目录（freedesktop 规范）+ flatpak 系统级导出目录。
func desktopDirs() []string {
	var dirs []string
	if home := os.Getenv("XDG_DATA_HOME"); home != "" {
		dirs = append(dirs, home)
	} else if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, ".local", "share"))
	}
	dataDirs := os.Getenv("XDG_DATA_DIRS")
	if dataDirs == "" {
		dataDirs = "/usr/local/share:/usr/share"
	}
	for _, d := range filepath.SplitList(dataDirs) {
		if d != "" {
			dirs = append(dirs, d)
		}
	}
	return append(dirs, "/var/lib/flatpak/exports/share")
}

// listDesktopFiles 列出各数据目录 applications 下的 .desktop 路径（含一层子目录）。
func listDesktopFiles(dataDirs []string) []string {
	var files []string
	for _, dd := range dataDirs {
		root := filepath.Join(dd, "applications")
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if strings.HasSuffix(name, ".desktop") {
				files = append(files, filepath.Join(root, name))
				continue
			}
			if e.IsDir() {
				sub, err := os.ReadDir(filepath.Join(root, name))
				if err != nil {
					continue
				}
				for _, se := range sub {
					if strings.HasSuffix(se.Name(), ".desktop") {
						files = append(files, filepath.Join(root, name, se.Name()))
					}
				}
			}
		}
	}
	return files
}

// parseDesktopKeys 解析 .desktop 内容中 [Desktop Entry] 节的 Icon= 与 StartupWMClass=
// （纯 Go 行解析，无子进程）；其余节（如 [Desktop Action]）不读取。
func parseDesktopKeys(data []byte) (icon, wmClass string) {
	inEntry := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			inEntry = line == "[Desktop Entry]"
			continue
		}
		if !inEntry {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Icon":
			icon = strings.TrimSpace(v)
		case "StartupWMClass":
			wmClass = strings.TrimSpace(v)
		}
	}
	return icon, wmClass
}

// hicolorSizes hicolor 主题查找尺寸（小尺寸优先：行首图标按 16pt 渲染，与 macOS
// 32px 源素材一致，文件小读取快）。
var hicolorSizes = []string{"32x32", "48x48", "64x64", "128x128", "256x256"}

// resolveDesktopIcon 将 Icon= 值解析为 PNG 绝对路径：绝对路径限 .png；图标名按
// hicolor 各尺寸 apps 目录与 pixmaps 兜底查找（SVG/XPM 无原生 PNG 路径，跳过返回 ""）。
func resolveDesktopIcon(dataDirs []string, icon string) string {
	if icon == "" {
		return ""
	}
	if filepath.IsAbs(icon) {
		if strings.EqualFold(filepath.Ext(icon), ".png") {
			return icon
		}
		return ""
	}
	// 名字形式：剥掉可能携带的扩展名（firefox.svg → firefox）后查 .png
	name := icon
	if ext := filepath.Ext(icon); ext != "" {
		name = strings.TrimSuffix(icon, ext)
	}
	for _, dd := range dataDirs {
		for _, sz := range hicolorSizes {
			p := filepath.Join(dd, "icons", "hicolor", sz, "apps", name+".png")
			if fileExists(p) {
				return p
			}
		}
		p := filepath.Join(dd, "pixmaps", name+".png")
		if fileExists(p) {
			return p
		}
	}
	return ""
}

// fileExists 报告路径存在且为普通文件。
func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// buildScanTableFrom 扫描给定数据目录下的 .desktop 构建 id→PNG 路径映射：
// 键为 desktop 文件 basename（去 .desktop）与 StartupWMClass（先到先得），
// Icon 解析失败的条目不入表。目录参数注入以便测试。
func buildScanTableFrom(dataDirs []string) map[string]string {
	m := make(map[string]string)
	for _, f := range listDesktopFiles(dataDirs) {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		icon, wmClass := parseDesktopKeys(data)
		p := resolveDesktopIcon(dataDirs, icon)
		if p == "" {
			continue
		}
		if base := strings.TrimSuffix(filepath.Base(f), ".desktop"); base != "" {
			if _, exists := m[base]; !exists {
				m[base] = p
			}
		}
		if wmClass != "" {
			if _, exists := m[wmClass]; !exists {
				m[wmClass] = p
			}
		}
	}
	return m
}
