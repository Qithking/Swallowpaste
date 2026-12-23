//go:build darwin

// Package appicon 的 macOS 实现：本地应用目录扫描表。pngFromDesktop 为编译期占位，运行时 PNG() 的 Linux 分发不可达。
package appicon

import (
	"encoding/json"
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

// plistInfo 单次 plutil 将（二进制/XML/strings 旧式）plist 转 JSON，一次解析出 bundle id 与显示名键；失败/键缺省返回空串（阶段 2）。
func plistInfo(plist string) (id, displayName, bundleName string) {
	out, err := exec.Command("plutil", "-convert", "json", "-o", "-", plist).Output()
	if err != nil {
		return "", "", ""
	}
	var raw struct {
		BundleIdentifier  string `json:"CFBundleIdentifier"`
		BundleDisplayName string `json:"CFBundleDisplayName"`
		BundleName        string `json:"CFBundleName"`
	}
	if json.Unmarshal(out, &raw) != nil {
		return "", "", ""
	}
	return raw.BundleIdentifier, raw.BundleDisplayName, raw.BundleName
}

// localizedAppName 读取中文本地化 InfoPlist.strings 的显示名（zh-Hans/zh_CN/zh 目录依次尝试，单文件单进程）；如微信、计算器；无中文本地化返回 ""。
func localizedAppName(appPath string) string {
	res := filepath.Join(appPath, "Contents", "Resources")
	for _, lproj := range []string{"zh-Hans.lproj", "zh_CN.lproj", "zh.lproj"} {
		_, displayName, bundleName := plistInfo(filepath.Join(res, lproj, "InfoPlist.strings"))
		if displayName != "" {
			return displayName
		}
		if bundleName != "" {
			return bundleName
		}
	}
	return ""
}

// scanOne 单应用扫描：主 Info.plist 一次 plutil 拿 id 与显示名键，中文本地化补名（用户诉求），最终回退文件名去后缀；id 为空忽略。
func scanOne(appPath string) (scanEntry, bool) {
	id, displayName, bundleName := plistInfo(filepath.Join(appPath, "Contents", "Info.plist"))
	if id == "" {
		return scanEntry{}, false
	}
	if n := localizedAppName(appPath); n != "" {
		displayName = n // 中文本地化名最优先
	} else if displayName == "" {
		displayName = bundleName
	}
	if displayName == "" {
		displayName = strings.TrimSuffix(filepath.Base(appPath), ".app")
	}
	return scanEntry{appPath, id, displayName}, true
}

// scanEntry 单次扫描条目：应用路径、bundle id、显示名，供图标表与应用列表双侧投影。
type scanEntry struct {
	path, id, name string
}

// scanApps 一次目录遍历 + 按 CPU 数并发的单并发框架：每应用 1~4 个 plutil（主 plist 单进程 JSON 化 + 中文本地化补名），同批结果供 buildScanTable 与 appsFromDirs 投影（r160 立项阶段 1/2 合并双链）。
func scanApps(dirs []string) []scanEntry {
	var apps []string
	for _, dir := range dirs {
		apps = append(apps, listApps(dir)...)
	}
	jobs := make(chan string)
	results := make(chan scanEntry, len(apps))
	var wg sync.WaitGroup
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				if e, ok := scanOne(p); ok {
					results <- e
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
	var out []scanEntry
	for e := range results {
		if _, dup := seen[e.id]; dup {
			continue
		}
		seen[e.id] = struct{}{}
		out = append(out, e)
	}
	return out
}

// projectTable 投影 bundle id→路径表（同 id 保首个路径，与原 buildScanTable 语义一致）。
func projectTable(ents []scanEntry) map[string]string {
	m := make(map[string]string, len(ents))
	for _, e := range ents {
		if _, exists := m[e.id]; !exists {
			m[e.id] = e.path
		}
	}
	return m
}

// projectApps 投影应用列表（按显示名排序，与原 appsFromDirs 语义一致）。
func projectApps(ents []scanEntry) []AppEntry {
	out := make([]AppEntry, 0, len(ents))
	for _, e := range ents {
		out = append(out, AppEntry{BundleID: e.id, Name: e.name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// warmScan 一次全盘扫描同时产出应用列表与 bundle id→路径表（r160 立项：合并双链，仅 darwin 生效）。
func warmScan() ([]AppEntry, map[string]string) {
	ents := scanApps(appDirs())
	return projectApps(ents), projectTable(ents)
}

// appsFromDirs 扫描给定目录下的应用并提取 bundle id 与显示名（每应用 1~4 个 plutil，按 CPU 数并发）；仅允许后台 goroutine 调用。
func appsFromDirs(dirs []string) []AppEntry {
	return projectApps(scanApps(dirs))
}

// buildScanTable 扫描映射表：基于 scanApps 单次扫描投影（每应用 1~4 个 plutil）；仅允许后台 goroutine 调用。
func buildScanTable() map[string]string {
	return projectTable(scanApps(appDirs()))
}
