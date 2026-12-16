//go:build darwin

// Package appicon 的 macOS 实现：本地应用目录扫描表。pngFromDesktop 为编译期占位，运行时 PNG() 的 Linux 分发不可达。
package appicon

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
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

// localizedAppName 读取中文本地化 InfoPlist.strings 的显示名（zh-Hans/zh_CN/zh 目录依次尝试），如微信、计算器；无中文本地化返回 ""。
func localizedAppName(appPath string) string {
	res := filepath.Join(appPath, "Contents", "Resources")
	for _, lproj := range []string{"zh-Hans.lproj", "zh_CN.lproj", "zh.lproj"} {
		sf := filepath.Join(res, lproj, "InfoPlist.strings")
		for _, key := range []string{"CFBundleDisplayName", "CFBundleName"} {
			if out, err := exec.Command("plutil", "-extract", key, "raw", sf).Output(); err == nil {
				if name := strings.TrimSpace(string(out)); name != "" {
					return name
				}
			}
		}
	}
	return ""
}

// appNameOf 读取 .app 的显示名：中文本地化名优先（用户诉求），回退 Info.plist 的 CFBundleDisplayName/CFBundleName，再回退 .app 文件名（去后缀）；全失败返回 ""。
func appNameOf(appPath string) string {
	if name := localizedAppName(appPath); name != "" {
		return name
	}
	plist := filepath.Join(appPath, "Contents", "Info.plist")
	for _, key := range []string{"CFBundleDisplayName", "CFBundleName"} {
		if out, err := exec.Command("plutil", "-extract", key, "raw", plist).Output(); err == nil {
			if name := strings.TrimSpace(string(out)); name != "" {
				return name
			}
		}
	}
	base := filepath.Base(appPath)
	return strings.TrimSuffix(base, ".app")
}

// appsFromDirs 扫描给定目录下的应用并并发提取 bundle id 与显示名（每应用一个 plutil 进程，按 CPU 数并发）；仅允许后台 goroutine 调用。
func appsFromDirs(dirs []string) []AppEntry {
	var apps []string
	for _, dir := range dirs {
		apps = append(apps, listApps(dir)...)
	}
	type result struct{ id, name string }
	jobs := make(chan string)
	results := make(chan result, len(apps))
	var wg sync.WaitGroup
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				if id := bundleIDOf(p); id != "" {
					results <- result{id, appNameOf(p)}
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

	seen := make(map[string]struct{}, len(apps))
	var out []AppEntry
	for r := range results {
		if _, dup := seen[r.id]; dup {
			continue
		}
		seen[r.id] = struct{}{}
		out = append(out, AppEntry{BundleID: r.id, Name: r.name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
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
