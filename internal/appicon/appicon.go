// Package appicon 按 bundle id 解析 macOS 应用图标 PNG（列表行首图标，落盘缓存于用户缓存目录，跨启动复用）。
// 解析链：缓存 → 本地扫描表 → LaunchServices → Resources 最大 .icns → sips 转 PNG；全盘扫描是秒级操作，异步构建扫描表且绝不阻塞渲染路径（未就绪返回空，就绪回调触发 UI 补画）。
package appicon

import (
	"crypto/sha256"
	"encoding/hex"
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

// table 扫描表状态：全盘扫描是秒级操作，表未就绪时 PNG/locateApp 立即返回空，就绪回调触发 UI 重渲染补画。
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

// ensureTable 返回就绪表；未就绪时启动（持久化加载或后台构建）并返回 nil，渲染路径永不阻塞。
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

// SetReadyCallback 注册表就绪回调（UI 补画图标用）；表已就绪时立即同步调用 fn。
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
// Windows 图标走 exe 资源提取，无需扫描表，直接跳过。
func Warmup() {
	if runtime.GOOS == "windows" {
		return
	}
	ensureTable()
}

// iconCacheKey 图标缓存键：src 的 SHA-256 前 16 hex。Windows 的 exe 路径含 : \ 等字符
// 不能直接作缓存文件名，统一哈希。
func iconCacheKey(src string) string {
	sum := sha256.Sum256([]byte(src))
	return hex.EncodeToString(sum[:8])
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

// PNG 返回来源应用图标 PNG 字节，无法解析返回 nil；渲染路径安全：缓存命中或表未就绪立即返回，绝不触发慢子进程。
// macOS 入参为 bundle id；Windows 入参为 exe 绝对路径（FrontmostApp 填充，r83）。
func PNG(bundleID string) ([]byte, error) {
	// Windows：走 SHDefExtractIcon 从 exe 资源提取（无 bundle id 概念）
	if runtime.GOOS == "windows" {
		return pngFromExe(bundleID), nil
	}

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

// locateApp 定位 bundle id 对应的 .app：优先本地扫描表；表未就绪不执行 osascript（未授权时返回 -1743 且是同步子进程），表就绪未命中才回退 LaunchServices（覆盖自定义安装位置）。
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

// parseOSAPath 清洗 osascript 输出：去空白与结尾斜杠。
func parseOSAPath(out string) string {
	p := strings.TrimSpace(out)
	return strings.TrimSuffix(p, "/")
}

// findIconFile 在 .app 的 Resources 中返回最大的 .icns（主应用图标通常体积最大）；没有则返回 ""。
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
