//go:build linux

// Package appicon 的 Linux 实现：来源应用为 _GTK_APPLICATION_ID 或 WM_CLASS class，经 .desktop 扫描表映射到 hicolor PNG 路径直接读取。表已持久化且图标路径稳定，渲染路径仅 map 查找 + 读文件不做 PNG 内容缓存。
package appicon

import "os"

// buildScanTable 扫描 XDG applications 目录构建映射表（纯 Go 解析，毫秒级，顺序执行）。
func buildScanTable() map[string]string {
	return buildScanTableFrom(desktopDirs())
}

// warmScan Linux 无应用列表扫描（apps 域为空），图标表由 warmAll 的 ensureTable 路径预热（持久化命中零扫描）。
func warmScan() ([]AppEntry, map[string]string) { return nil, nil }

// pngFromDesktop 查扫描表读取应用图标 PNG；未命中/表未就绪/读取失败返回 nil。入参仅作表键查找不做 bundleIDPattern 校验（WM_CLASS 可含下划线等 cachePath 文件名规则之外的字符）。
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
