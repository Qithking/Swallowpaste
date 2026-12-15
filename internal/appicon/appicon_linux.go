//go:build linux

// Package appicon 的 Linux 实现（r85）：来源应用为 _GTK_APPLICATION_ID（如
// org.gnome.Nautilus）或 WM_CLASS class（如 firefox），经 .desktop 扫描表映射到
// hicolor PNG 路径直接读取。表已持久化且图标路径稳定，渲染路径仅 map 查找 +
// 读文件，不做 PNG 内容缓存。
package appicon

import "os"

// buildScanTable 扫描 XDG applications 目录构建映射表（纯 Go 解析，毫秒级，顺序执行）。
func buildScanTable() map[string]string {
	return buildScanTableFrom(desktopDirs())
}

// pngFromDesktop 查扫描表读取应用图标 PNG；未命中/表未就绪/读取失败返回 nil。
// 入参仅作表键查找（无文件写入），不做 bundleIDPattern 校验（WM_CLASS 可含
// 下划线等 cachePath 文件名规则之外的字符）。
func pngFromDesktop(id string) []byte {
	p := ensureTable()[id]
	if p == "" {
		return nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	return data
}
