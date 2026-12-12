// Package appicon resolves macOS application icons (as PNG bytes) by bundle
// identifier, with an on-disk cache. Resolution order: cache → local app
// directory scan → LaunchServices (osascript "path to application") → largest
// .icns in Resources → sips → PNG.
//
// 本文件职责：来源应用图标解析（列表行首图标）。核心难点：全盘扫描
// （数百个 plutil 子进程）是秒级操作，绝不能阻塞渲染路径——扫描表异步
// 构建（table 全局状态），未就绪时调用方拿到空结果，就绪回调触发 UI
// 重渲染补画。缓存落盘（~/Library/Caches/dev.thking.swallowpaste/appicons/
// <bundleID>.png），跨启动复用。
// 内容清单：
//   - table（全局扫描表：RWMutex 保护的 map + loading 标记 + onReady 回调）
//   - tableCachePath / saveScanTableTo / loadScanTableFrom / ensureTable：
//     扫描表 JSON 持久化与就绪保证（有缓存读缓存，无缓存后台 buildScanTable）
//   - SetReadyCallback / Warmup：初始化入口（app.go 启动时 Warmup 异步预热）
//   - cachePath / PNG：对外主入口——bundle id 校验（bundleIDPattern 防路径
//     穿越）→ 磁盘缓存 → locateApp 定位 → findIconFile 取 .icns → sips
//     转 PNG 写缓存
//   - locateApp / scanLocateApp：定位 app bundle（osascript → 本地扫描）
//   - appDirs / listApps / bundleIDOf / buildScanTable：/Applications 等目录
//     遍历，Info.plist 读 bundle id，构建 bundleID→路径 全表
//   - parseOSAPath / findIconFile：osascript 输出清洗、Resources 内取
//     最大的 .icns
package appicon

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// cacheDirName 与应用标识一致，缓存位于用户缓存目录下。
const cacheDirName = "dev.thking.swallowpaste/appicons"

// bundleIDPattern 合法 bundle id：字母数字点连字符，防路径穿越。
var bundleIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-]*$`)

// table 扫描表状态：持久化 JSON + 异步构建 + 就绪回调。
// 全盘扫描（数百个 plutil 子进程）是秒级操作，绝不能阻塞面板渲染路径：
// 表未就绪时 PNG/locateApp 立即返回空，就绪回调触发 UI 重渲染补画图标。
var table struct {
	mu      sync.RWMutex
	m       map[string]string // 就绪表；nil = 尚未就绪
	loading bool              // 后台构建进行中
	onReady func()            // 表就绪回调（构建完成后触发一次）
}

// tableCachePath 扫描表持久化路径；解析失败返回 ""（不持久化）。
func tableCachePath() string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, cacheDirName, "scan_table.json")
}

// saveScanTableTo 持久化扫描表（JSON）。
func saveScanTableTo(path string, m map[string]string) error {
	if path == "" {
		return os.ErrInvalid
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// loadScanTableFrom 读回扫描表；文件缺失/损坏返回 nil。
func loadScanTableFrom(path string) map[string]string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		return nil
	}
	return m
}

// ensureTable 返回就绪表；未就绪时启动（持久化加载或后台构建）并返回 nil。
// 渲染路径安全：永不阻塞。
func ensureTable() map[string]string {
	table.mu.Lock()
	defer table.mu.Unlock()
	if table.m != nil {
		return table.m
	}
	if table.loading {
		return nil // 已在后台构建
	}
	table.loading = true
	// 先试持久化表：跨进程复用上一次全盘扫描结果（毫秒级读盘）
	if m := loadScanTableFrom(tableCachePath()); len(m) > 0 {
		table.m = m
		table.loading = false
		return m
	}
	// 无持久化表：后台全盘扫描（秒级），完成后持久化并通知
	go func() {
		built := buildScanTable()
		_ = saveScanTableTo(tableCachePath(), built)
		table.mu.Lock()
		table.m = built
		table.loading = false
		cb := table.onReady
		table.mu.Unlock()
		if cb != nil {
			cb()
		}
	}()
	return nil
}

// SetReadyCallback 注册表就绪回调（UI 用于触发重渲染补画图标）。
// 表已就绪时立即同步调用 fn。
func SetReadyCallback(fn func()) {
	table.mu.Lock()
	defer table.mu.Unlock()
	if table.m != nil {
		if fn != nil {
			fn()
		}
		return
	}
	table.onReady = fn
}

// Warmup 启动预热：尽早加载/构建扫描表（应用启动时调用，不阻塞主线程）。
func Warmup() {
	ensureTable()
}

// setTableForTest / resetTableForTest 测试注入（跳过加载与构建）。
func setTableForTest(m map[string]string) {
	table.mu.Lock()
	table.m = m
	table.loading = false
	table.mu.Unlock()
}

func resetTableForTest() {
	table.mu.Lock()
	table.m = nil
	table.loading = false
	table.onReady = nil
	table.mu.Unlock()
}

// cachePath 返回 bundle id 对应的缓存 PNG 路径；非法 id 返回错误。
func cachePath(bundleID string) (string, error) {
	if !bundleIDPattern.MatchString(bundleID) {
		return "", os.ErrInvalid
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, cacheDirName, bundleID+".png"), nil
}

// PNG 返回 bundle id 对应应用图标的 PNG 字节；无法解析时返回 nil 与 nil 错误。
// 渲染路径安全：磁盘缓存命中（毫秒级）或表未就绪时立即返回，绝不触发
// 全盘扫描 / osascript 等慢子进程。
func PNG(bundleID string) ([]byte, error) {
	if !bundleIDPattern.MatchString(bundleID) {
		return nil, nil
	}

	dst, err := cachePath(bundleID)
	if err != nil {
		return nil, nil
	}
	if data, err := os.ReadFile(dst); err == nil && len(data) > 0 {
		return data, nil
	}

	// LaunchServices 定位 .app（不依赖 Spotlight 索引，系统应用也可用）
	appPath := locateApp(bundleID)
	if appPath == "" {
		return nil, nil
	}
	iconPath, err := findIconFile(appPath)
	if err != nil || iconPath == "" {
		return nil, nil
	}

	// sips 转换并缩放到 32px（行首图标尺寸），落缓存
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, nil
	}
	cmd := exec.Command("sips", "-s", "format", "png", "--resampleWidth", "32",
		iconPath, "--out", dst)
	if err := cmd.Run(); err != nil {
		return nil, nil
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		return nil, nil
	}
	return data, nil
}

// locateApp 定位 bundle id 对应的 .app 路径。
// 优先本地扫描表（跨进程持久化 + 异步构建，见 ensureTable）：osascript
// "path to application" 会向目标应用发送 Apple 事件，未授权时返回 -1743
// 错误，且是同步子进程——表未就绪时不兜底（等就绪回调重渲染再解析），
// 表就绪但未命中时才回退 LaunchServices（覆盖自定义安装位置）。
func locateApp(bundleID string) string {
	if p := scanLocateApp(bundleID); p != "" {
		return p
	}
	if ensureTable() == nil {
		return "" // 表未就绪：不在渲染路径执行 osascript
	}
	out, err := exec.Command("osascript", "-e",
		`POSIX path of (path to application id "`+bundleID+`")`).Output()
	if err != nil {
		return ""
	}
	return parseOSAPath(string(out))
}

// scanLocateApp 在本地应用目录扫描表中查找 bundle id；找不到返回 ""。
func scanLocateApp(bundleID string) string {
	if !bundleIDPattern.MatchString(bundleID) {
		return ""
	}
	return ensureTable()[bundleID]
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

// bundleIDOf 读取 .app 的 Info.plist 提取 CFBundleIdentifier（plutil 解析，
// 兼容 XML/二进制格式）；失败返回 ""。
func bundleIDOf(appPath string) string {
	out, err := exec.Command("plutil", "-extract", "CFBundleIdentifier", "raw",
		filepath.Join(appPath, "Contents", "Info.plist")).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// buildScanTable 并发读取各 .app 的 bundle id 建立映射表。
// 应用数量数百个，每应用启动一个 plutil 进程，按 CPU 数并发执行。
// 只允许在后台 goroutine 调用（ensureTable 的构建路径）。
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

// parseOSAPath 清洗 osascript 输出：去空白与结尾斜杠。
func parseOSAPath(out string) string {
	p := strings.TrimSpace(out)
	return strings.TrimSuffix(p, "/")
}

// findIconFile 在 .app 的 Resources 中返回最大的 .icns 文件路径；没有则返回 ""。
// 主应用图标通常是体积最大的 icns。
func findIconFile(appPath string) (string, error) {
	res := filepath.Join(appPath, "Contents", "Resources")
	matches, err := filepath.Glob(filepath.Join(res, "*.icns"))
	if err != nil || len(matches) == 0 {
		return "", err
	}
	type sized struct {
		path string
		size int64
	}
	items := make([]sized, 0, len(matches))
	for _, m := range matches {
		st, err := os.Stat(m)
		if err != nil {
			continue
		}
		items = append(items, sized{m, st.Size()})
	}
	if len(items) == 0 {
		return "", nil
	}
	sort.Slice(items, func(i, j int) bool { return items[i].size > items[j].size })
	return items[0].path, nil
}
