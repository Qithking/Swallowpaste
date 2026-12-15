//go:build darwin

// Package appicon 的 macOS 实现：本地应用目录扫描表（r85 自 appicon.go 拆出，
// 与 Linux 的 .desktop 扫描同名分平台实现）。pngFromDesktop 为编译期占位，
// 运行时 PNG() 的 Linux 分发不可达。
package appicon

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// pngFromDesktop macOS 占位（编译期符号，运行时不可达）。
func pngFromDesktop(id string) []byte {
	return nil
}

// appDirs 本地应用目录（扫描范围）。
func appDirs() []string {
	dirs := []string{"/Applications", "/System/Applications"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	return dirs
}

// listApps 列出目录下的 .app 路径（含一层子目录，如 /Applications/Microsoft/）。
func listApps(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var apps []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".app") {
			apps = append(apps, filepath.Join(dir, name))
			continue
		}
		if e.IsDir() {
			sub, err := os.ReadDir(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			for _, se := range sub {
				if strings.HasSuffix(se.Name(), ".app") {
					apps = append(apps, filepath.Join(dir, name, se.Name()))
				}
			}
		}
	}
	return apps
}

// bundleIDOf 读取 .app 的 Info.plist 提取 CFBundleIdentifier（plutil 解析，兼容 XML/二进制）；失败返回 ""。
func bundleIDOf(appPath string) string {
	out, err := exec.Command("plutil", "-extract", "CFBundleIdentifier", "raw",
		filepath.Join(appPath, "Contents", "Info.plist")).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// buildScanTable 并发读取各 .app 的 bundle id 建立映射表（每应用一个 plutil 进程，按 CPU 数并发）；仅允许后台 goroutine 调用。
func buildScanTable() map[string]string {
	var apps []string
	for _, dir := range appDirs() {
		apps = append(apps, listApps(dir)...)
	}

	type result struct{ id, path string }
	jobs := make(chan string)
	results := make(chan result, len(apps))
	var wg sync.WaitGroup
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				if id := bundleIDOf(p); id != "" {
					results <- result{id, p}
				}
			}
		}()
	}
	for _, p := range apps {
		jobs <- p
	}
	close(jobs)
	wg.Wait()
	close(results)

	m := make(map[string]string, len(apps))
	for r := range results {
		if _, exists := m[r.id]; !exists {
			m[r.id] = r.path
		}
	}
	return m
}
